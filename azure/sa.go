package azure

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"log"
	"log/slog"
	"math/big"
	"strings"
	"time"

	"github.com/Azure/azure-sdk-for-go/sdk/resourcemanager/authorization/armauthorization/v2"
	"github.com/Azure/azure-sdk-for-go/sdk/resourcemanager/msi/armmsi"
	"github.com/entigolabs/entigo-infralib-agent/common"
	"github.com/entigolabs/entigo-infralib-agent/model"
)

const (
	federatedCredentialName = "trust"
	federatedAudience       = "api://AzureADTokenExchange"
	certificateName         = "infralib"
	certificateKeyBits      = 3072
	// certificateLifetimeYears is long enough to not expire in practice. Entra ID rejects the RFC 5280
	// no-expiry year 9999 and doesn't document its limit, 100 years is accepted.
	certificateLifetimeYears = 100
	// policyLifetimeMargin keeps a policy-limited certificate inside the limit however the
	// policy counts calendar units, e.g. a year in a leap year.
	policyLifetimeMargin = 24 * time.Hour
)

// serviceAccountRoles are scoped to the agent's resource group, like the AWS service account
// policy is scoped to the agent's resources: enough to run a bootstrapped deployment, but not
// to create role assignments, so bootstrap needs the operator.
var serviceAccountRoles = []string{roleContributor, roleKeyVaultAdministrator, roleStorageBlobDataContributor}

type certificate struct {
	der     []byte
	pem     []byte
	expires time.Time
}

func serviceAccountName(prefix string) string {
	return prefix + "-sa"
}

// parseTrust splits a trust role "<issuer>|<subject>" into its OIDC issuer and subject.
func parseTrust(trustRole string) (string, string, error) {
	issuer, subject, found := strings.Cut(trustRole, "|")
	issuer, subject = strings.TrimSpace(issuer), strings.TrimSpace(subject)
	if !found || !strings.HasPrefix(issuer, "https://") || subject == "" {
		return "", "", fmt.Errorf("azure trust role must be \"<issuer url>|<subject>\", e.g. " +
			"\"https://token.actions.githubusercontent.com|repo:org/repo:ref:refs/heads/main\"")
	}
	return issuer, subject, nil
}

// CreateServiceAccount creates an app registration with a certificate for external CI/CD.
// With a trust role it creates a managed identity instead, which has no secrets, so the CI/CD
// system signs in with its own OIDC token through a federated credential.
func (a *azureService) CreateServiceAccount(SAFlags common.ServiceAccount, _ model.ConfigGetter) error {
	var issuer, subject string
	if SAFlags.TrustRole != "" {
		var err error
		if issuer, subject, err = parseTrust(SAFlags.TrustRole); err != nil {
			return err
		}
	}
	executor, err := currentPrincipal(a.ctx, a.credential)
	if err != nil {
		return err
	}
	iam, err := a.ensureResourceGroup()
	if err != nil {
		return err
	}
	graph := NewGraph(a.ctx, a.credential)
	if SAFlags.TrustRole == "" {
		return a.createServiceApplication(SAFlags, iam, graph, executor.TenantId)
	}
	a.removeServiceApplication(iam, graph, SAFlags.RemoveUser)
	return a.createServiceIdentity(SAFlags, iam, issuer, subject, executor.TenantId)
}

func (a *azureService) createServiceApplication(SAFlags common.ServiceAccount, iam *IAM, graph *Graph, tenantId string) error {
	name := serviceAccountName(a.cloudPrefix)
	tag := a.serviceAccountTag()
	app, err := graph.GetApplication(tag)
	if err != nil {
		return err
	}
	newKey := app == nil || len(app.KeyCredentials) == 0 || SAFlags.RotateCredentials
	var cert certificate
	if newKey {
		if app, cert, err = uploadCertificate(graph, app, name, tag); err != nil {
			return err
		}
	}
	sp, err := graph.EnsureServicePrincipal(app.AppId)
	if err != nil {
		return err
	}
	if err = assignServiceAccountRoles(iam, principal{ObjectId: sp.Id, Name: name,
		Type: armauthorization.PrincipalTypeServicePrincipal}); err != nil {
		return err
	}
	if !newKey {
		log.Printf("Service account %s already exists, use rotate-credentials flag to generate new credentials\n", name)
		return nil
	}
	printServiceAccount(name, app.AppId, a.subscriptionId, tenantId)
	fmt.Printf(`Save the certificate below (expires %s), including its private key, to a file and set AZURE_CLIENT_ID,
AZURE_TENANT_ID, AZURE_SUBSCRIPTION_ID and AZURE_CLIENT_CERTIFICATE_PATH (the file's path) environment variables for the agent.
Generated credentials take a bit of time to propagate.
%s`, cert.expires.UTC().Format(time.DateOnly), cert.pem)
	return nil
}

// uploadCertificate creates the application with the certificate or replaces its certificates.
// When an app management policy limits the lifetime, the longest lifetime it allows is used.
func uploadCertificate(graph *Graph, app *application, name, tag string) (*application, certificate, error) {
	start := time.Now()
	cert, err := newCertificate(name, start, start.AddDate(certificateLifetimeYears, 0, 0))
	if err != nil {
		return nil, certificate{}, err
	}
	uploaded, err := putCertificate(graph, app, name, tag, cert)
	if isLifetimePolicyViolation(err) {
		return uploadPolicyLimitedCertificate(graph, app, name, tag, start, err)
	}
	return uploaded, cert, err
}

func uploadPolicyLimitedCertificate(graph *Graph, app *application, name, tag string, start time.Time, violation error) (*application, certificate, error) {
	limit, err := graph.CertificateExpiryLimit(app, start)
	if err != nil {
		return nil, certificate{}, fmt.Errorf("%w\nfailed to read the certificate lifetime limit, it needs the Global Reader role: %w", violation, err)
	}
	cert, err := newCertificate(name, start, limit.Add(-policyLifetimeMargin))
	if err != nil {
		return nil, certificate{}, err
	}
	log.Printf("An app management policy limits the certificate lifetime, the certificate expires %s\n", cert.expires.UTC().Format(time.DateOnly))
	uploaded, err := putCertificate(graph, app, name, tag, cert)
	return uploaded, cert, err
}

func putCertificate(graph *Graph, app *application, name, tag string, cert certificate) (*application, error) {
	if app == nil {
		created, err := graph.CreateApplication(name, tag, cert.credential())
		if err != nil {
			return nil, err
		}
		return &created, nil
	}
	if err := graph.ReplaceCertificates(*app, cert.credential()); err != nil {
		return nil, err
	}
	if len(app.KeyCredentials) > 0 {
		log.Printf("Deleted %d previous certificates of service account %s\n", len(app.KeyCredentials), name)
	}
	return app, nil
}

func (a *azureService) removeServiceApplication(iam *IAM, graph *Graph, remove bool) {
	app, err := graph.GetApplication(a.serviceAccountTag())
	if err != nil {
		slog.Warn(common.PrefixWarning(err.Error()))
		return
	}
	if app == nil {
		return
	}
	if !remove {
		slog.Warn(common.PrefixWarning(fmt.Sprintf("Service account application %s with certificates exists, use remove-user flag to delete it", app.DisplayName)))
		return
	}
	deleteServiceApplication(iam, graph, *app)
}

func (a *azureService) createServiceIdentity(SAFlags common.ServiceAccount, iam *IAM, issuer, subject, tenantId string) error {
	name := serviceAccountName(a.cloudPrefix)
	account, err := iam.EnsureIdentity(name)
	if err != nil {
		return err
	}
	if err = assignServiceAccountRoles(iam, account.principal()); err != nil {
		return err
	}
	credentials, err := armmsi.NewFederatedIdentityCredentialsClient(a.subscriptionId, a.credential, nil)
	if err != nil {
		return err
	}
	existing, err := credentials.Get(a.ctx, a.resourceGroup, name, federatedCredentialName, nil)
	if err != nil && !isNotFound(err) {
		return fmt.Errorf("failed to get federated credential of %s: %w", name, err)
	}
	if err == nil && existing.Properties != nil {
		if *existing.Properties.Issuer == issuer && *existing.Properties.Subject == subject {
			printServiceAccount(name, account.ClientId, a.subscriptionId, tenantId)
			return nil
		}
		if !SAFlags.RotateCredentials {
			slog.Error(common.PrefixError(fmt.Errorf("service account %s trusts a different subject %s, use rotate-credentials flag to update it",
				name, *existing.Properties.Subject)))
			return nil
		}
	}
	_, err = credentials.CreateOrUpdate(a.ctx, a.resourceGroup, name, federatedCredentialName, armmsi.FederatedIdentityCredential{
		Properties: &armmsi.FederatedIdentityCredentialProperties{
			Issuer:    &issuer,
			Subject:   &subject,
			Audiences: []*string{new(federatedAudience)},
		},
	}, nil)
	if err != nil {
		return fmt.Errorf("failed to create federated credential for %s: %w", name, err)
	}
	log.Printf("Service account %s trusts %s from %s\n", name, subject, issuer)
	printServiceAccount(name, account.ClientId, a.subscriptionId, tenantId)
	return nil
}

// newCertificate creates a self-signed certificate, the form Entra ID accepts as an application credential.
func newCertificate(name string, start, expires time.Time) (certificate, error) {
	key, err := rsa.GenerateKey(rand.Reader, certificateKeyBits)
	if err != nil {
		return certificate{}, fmt.Errorf("failed to generate certificate key: %w", err)
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return certificate{}, fmt.Errorf("failed to generate certificate serial number: %w", err)
	}
	template := &x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: name},
		NotBefore:    start,
		NotAfter:     expires,
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		return certificate{}, fmt.Errorf("failed to create certificate: %w", err)
	}
	privateKey, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return certificate{}, fmt.Errorf("failed to encode certificate key: %w", err)
	}
	pemData := append(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: privateKey}),
		pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})...)
	return certificate{der: der, pem: pemData, expires: expires}, nil
}

func (c certificate) credential() keyCredential {
	return keyCredential{DisplayName: certificateName, Type: "AsymmetricX509Cert", Usage: "Verify", Key: c.der}
}

// serviceAccountTag identifies the application, since an app registration is tenant-wide and
// the same prefix can be used in another subscription or resource group.
func (a *azureService) serviceAccountTag() string {
	return "entigo-infralib-" + deterministicUUID(a.subscriptionId, a.resourceGroup, serviceAccountName(a.cloudPrefix))
}

func assignServiceAccountRoles(iam *IAM, assignee principal) error {
	for _, role := range serviceAccountRoles {
		if err := iam.AssignRole(iam.resourceGroupScope(), assignee, role); err != nil {
			return err
		}
	}
	return nil
}

func printServiceAccount(name, clientId, subscriptionId, tenantId string) {
	fmt.Printf("Service account %s\nClient id:\n%s\nTenant id:\n%s\nSubscription id:\n%s\n", name, clientId, tenantId, subscriptionId)
}

func (a *azureService) deleteServiceAccount(iam *IAM) {
	graph := NewGraph(a.ctx, a.credential)
	app, err := graph.GetApplication(a.serviceAccountTag())
	if err != nil {
		slog.Warn(common.PrefixWarning(err.Error()))
	} else if app != nil {
		deleteServiceApplication(iam, graph, *app)
	}
	deleteIdentity(iam, serviceAccountName(a.cloudPrefix), serviceAccountRoleScopes(iam))
}

func deleteServiceApplication(iam *IAM, graph *Graph, app application) {
	sp, err := graph.GetServicePrincipal(app.AppId)
	if err != nil {
		slog.Warn(common.PrefixWarning(err.Error()))
		return
	}
	if sp != nil {
		deleteRoleAssignments(iam, identity{Name: app.DisplayName, PrincipalId: sp.Id}, serviceAccountRoleScopes(iam))
	}
	if err = graph.DeleteApplication(app); err != nil {
		slog.Warn(common.PrefixWarning(err.Error()))
		return
	}
	log.Printf("Deleted service account application %s\n", app.DisplayName)
	if err = graph.PurgeApplication(app); err != nil {
		slog.Warn(common.PrefixWarning(fmt.Sprintf("%s, it stays restorable in deleted items for 30 days", err)))
		return
	}
	if sp != nil {
		if err = graph.PurgeServicePrincipal(*sp); err != nil {
			slog.Warn(common.PrefixWarning(err.Error()))
			return
		}
	}
	log.Printf("Purged service account application %s from deleted items\n", app.DisplayName)
}

func serviceAccountRoleScopes(iam *IAM) map[string]string {
	roles := map[string]string{}
	for _, role := range serviceAccountRoles {
		roles[role] = iam.resourceGroupScope()
	}
	return roles
}
