package azure

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"time"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/policy"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/runtime"
	"github.com/entigolabs/entigo-infralib-agent/util"
)

const (
	graphScope               = "https://graph.microsoft.com/.default"
	graphEndpoint            = "https://graph.microsoft.com/v1.0"
	keyLifetimeRestriction   = "asymmetricKeyLifetime"
	restrictionEnabled       = "enabled"
	lifetimeViolationMessage = "Credential lifetime exceeds"
)

var isoDurationPattern = regexp.MustCompile(`^P(?:(\d+)Y)?(?:(\d+)M)?(?:(\d+)W)?(?:(\d+)D)?(?:T(?:(\d+)H)?(?:(\d+)M)?(?:(\d+)S)?)?$`)

// Graph manages Entra ID app registrations, which unlike managed identities can hold secrets.
type Graph struct {
	ctx      context.Context
	endpoint string
	pipeline runtime.Pipeline
}

type application struct {
	Id             string          `json:"id,omitempty"`
	AppId          string          `json:"appId,omitempty"`
	DisplayName    string          `json:"displayName"`
	Tags           []string        `json:"tags,omitempty"`
	KeyCredentials []keyCredential `json:"keyCredentials,omitempty"`
}

type keyCredential struct {
	DisplayName string `json:"displayName,omitempty"`
	Type        string `json:"type,omitempty"`
	Usage       string `json:"usage,omitempty"`
	Key         []byte `json:"key,omitempty"`
}

type servicePrincipal struct {
	Id    string `json:"id"`
	AppId string `json:"appId"`
}

type appManagementPolicy struct {
	IsEnabled               bool                   `json:"isEnabled"`
	Restrictions            credentialRestrictions `json:"restrictions"`
	ApplicationRestrictions credentialRestrictions `json:"applicationRestrictions"`
}

type credentialRestrictions struct {
	KeyCredentials []credentialRestriction `json:"keyCredentials"`
}

type credentialRestriction struct {
	RestrictionType string `json:"restrictionType"`
	State           string `json:"state"`
	MaxLifetime     string `json:"maxLifetime"`
}

// isoDuration keeps calendar units apart, since a year or a month has no fixed length.
type isoDuration struct {
	years, months, days int
	clock               time.Duration
}

func NewGraph(ctx context.Context, credential azcore.TokenCredential) *Graph {
	return newGraph(ctx, credential, graphEndpoint, nil)
}

func newGraph(ctx context.Context, credential azcore.TokenCredential, endpoint string, options *policy.ClientOptions) *Graph {
	return &Graph{
		ctx:      ctx,
		endpoint: endpoint,
		pipeline: runtime.NewPipeline("graph", "v1.0", runtime.PipelineOptions{
			PerRetry: []policy.Policy{runtime.NewBearerTokenPolicy(credential, []string{graphScope}, nil)},
		}, options),
	}
}

// GetApplication finds the application by tag, since display names aren't unique in a tenant.
func (g *Graph) GetApplication(tag string) (*application, error) {
	var result struct {
		Value []application `json:"value"`
	}
	filter := url.PathEscape(fmt.Sprintf("tags/any(t:t eq '%s')", tag))
	if err := g.do(http.MethodGet, "/applications?$filter="+filter, nil, &result, http.StatusOK); err != nil {
		return nil, fmt.Errorf("failed to list applications: %w", err)
	}
	switch len(result.Value) {
	case 0:
		return nil, nil
	case 1:
		return &result.Value[0], nil
	default:
		return nil, fmt.Errorf("found %d applications tagged %s, delete the extra ones", len(result.Value), tag)
	}
}

func (g *Graph) CreateApplication(name, tag string, key keyCredential) (application, error) {
	var created application
	body := application{DisplayName: name, Tags: []string{tag}, KeyCredentials: []keyCredential{key}}
	if err := g.do(http.MethodPost, "/applications", body, &created, http.StatusCreated); err != nil {
		return application{}, fmt.Errorf("failed to create application %s: %w", name, err)
	}
	log.Printf("Created application %s\n", name)
	return created, nil
}

// ReplaceCertificates uses an update, since addKey needs proof of possession of an existing
// valid certificate.
func (g *Graph) ReplaceCertificates(app application, key keyCredential) error {
	body := map[string][]keyCredential{"keyCredentials": {key}}
	if err := g.do(http.MethodPatch, "/applications/"+app.Id, body, nil, http.StatusNoContent); err != nil {
		return fmt.Errorf("failed to replace certificates of application %s: %w", app.DisplayName, err)
	}
	return nil
}

func (g *Graph) GetServicePrincipal(appId string) (*servicePrincipal, error) {
	var sp servicePrincipal
	err := g.do(http.MethodGet, fmt.Sprintf("/servicePrincipals(appId='%s')", appId), nil, &sp, http.StatusOK)
	if err != nil {
		if isNotFound(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("failed to get service principal for %s: %w", appId, err)
	}
	return &sp, nil
}

// EnsureServicePrincipal retries while a just-created application hasn't replicated yet.
func (g *Graph) EnsureServicePrincipal(appId string) (servicePrincipal, error) {
	existing, err := g.GetServicePrincipal(appId)
	if err != nil {
		return servicePrincipal{}, err
	}
	if existing != nil {
		return *existing, nil
	}
	var sp servicePrincipal
	err = g.retryUntilReplicated("creating its service principal", func() error {
		return g.do(http.MethodPost, "/servicePrincipals", map[string]string{"appId": appId}, &sp, http.StatusCreated)
	}, http.StatusBadRequest)
	if err != nil {
		return servicePrincipal{}, fmt.Errorf("failed to create service principal for %s: %w", appId, err)
	}
	return sp, nil
}

// CertificateExpiryLimit returns the latest expiry the app management policies allow for a
// certificate valid from start. Policies assigned to the application override the tenant default.
func (g *Graph) CertificateExpiryLimit(app *application, start time.Time) (time.Time, error) {
	var restrictions []credentialRestriction
	if app != nil {
		var assigned struct {
			Value []appManagementPolicy `json:"value"`
		}
		if err := g.do(http.MethodGet, "/applications/"+app.Id+"/appManagementPolicies", nil, &assigned, http.StatusOK); err != nil {
			return time.Time{}, fmt.Errorf("failed to get app management policies of %s: %w", app.DisplayName, err)
		}
		for _, assignedPolicy := range assigned.Value {
			if assignedPolicy.IsEnabled {
				restrictions = append(restrictions, assignedPolicy.Restrictions.KeyCredentials...)
			}
		}
	}
	if len(restrictions) == 0 {
		var tenantPolicy appManagementPolicy
		if err := g.do(http.MethodGet, "/policies/defaultAppManagementPolicy", nil, &tenantPolicy, http.StatusOK); err != nil {
			return time.Time{}, fmt.Errorf("failed to get the tenant app management policy: %w", err)
		}
		if tenantPolicy.IsEnabled {
			restrictions = tenantPolicy.ApplicationRestrictions.KeyCredentials
		}
	}
	return certificateExpiryLimit(restrictions, start)
}

// DeleteApplication also deletes its service principal. Both stay restorable in the directory's
// deleted items for 30 days, unless purged.
func (g *Graph) DeleteApplication(app application) error {
	err := g.do(http.MethodDelete, "/applications/"+app.Id, nil, nil, http.StatusNoContent)
	if err != nil && !isNotFound(err) {
		return fmt.Errorf("failed to delete application %s: %w", app.DisplayName, err)
	}
	return nil
}

// PurgeApplication retries while the deletion hasn't replicated to deleted items yet.
func (g *Graph) PurgeApplication(app application) error {
	err := g.retryUntilReplicated("purging it", func() error {
		return g.do(http.MethodDelete, "/directory/deletedItems/"+app.Id, nil, nil, http.StatusNoContent)
	}, http.StatusNotFound)
	if err != nil {
		return fmt.Errorf("failed to purge deleted application %s: %w", app.DisplayName, err)
	}
	return nil
}

// PurgeServicePrincipal ignores a service principal missing from deleted items.
func (g *Graph) PurgeServicePrincipal(sp servicePrincipal) error {
	err := g.do(http.MethodDelete, "/directory/deletedItems/"+sp.Id, nil, nil, http.StatusNoContent)
	if err != nil && !isNotFound(err) {
		return fmt.Errorf("failed to purge deleted service principal %s: %w", sp.Id, err)
	}
	return nil
}

func (g *Graph) do(method, path string, body, result any, statusCodes ...int) error {
	req, err := runtime.NewRequest(g.ctx, method, g.endpoint+path)
	if err != nil {
		return err
	}
	if body != nil {
		if err = runtime.MarshalAsJSON(req, body); err != nil {
			return err
		}
	}
	resp, err := g.pipeline.Do(req)
	if err != nil {
		return err
	}
	if !runtime.HasStatusCode(resp, statusCodes...) {
		return runtime.NewResponseError(resp)
	}
	if result == nil {
		return nil
	}
	return runtime.UnmarshalAsJSON(resp, result)
}

// retryUntilReplicated retries while a just-created application, written to another replica,
// is reported missing with one of the status codes.
func (g *Graph) retryUntilReplicated(action string, call func() error, statusCodes ...int) error {
	deadline := time.Now().Add(principalPropagationTimeout)
	logged := false
	for {
		err := call()
		if err == nil || !isStatus(err, statusCodes...) || time.Now().After(deadline) {
			return err
		}
		if !logged {
			log.Printf("Waiting for the application to replicate in Entra ID before %s\n", action)
			logged = true
		}
		if err = util.Sleep(g.ctx, pollInterval); err != nil {
			return err
		}
	}
}

func certificateExpiryLimit(restrictions []credentialRestriction, start time.Time) (time.Time, error) {
	var limit time.Time
	for _, restriction := range restrictions {
		if restriction.RestrictionType != keyLifetimeRestriction || restriction.State != restrictionEnabled || restriction.MaxLifetime == "" {
			continue
		}
		lifetime, err := parseISODuration(restriction.MaxLifetime)
		if err != nil {
			return time.Time{}, err
		}
		if expires := lifetime.after(start); limit.IsZero() || expires.Before(limit) {
			limit = expires
		}
	}
	if limit.IsZero() {
		return time.Time{}, errors.New("no certificate lifetime limit found in the readable app management policies")
	}
	return limit, nil
}

func parseISODuration(value string) (isoDuration, error) {
	match := isoDurationPattern.FindStringSubmatch(value)
	if match == nil || value == "P" || value[len(value)-1] == 'T' {
		return isoDuration{}, fmt.Errorf("unsupported ISO 8601 duration %q", value)
	}
	parts := make([]int, len(match)-1)
	for i, part := range match[1:] {
		if part == "" {
			continue
		}
		number, err := strconv.Atoi(part)
		if err != nil {
			return isoDuration{}, fmt.Errorf("invalid ISO 8601 duration %q: %w", value, err)
		}
		parts[i] = number
	}
	return isoDuration{
		years:  parts[0],
		months: parts[1],
		days:   parts[2]*7 + parts[3],
		clock:  time.Duration(parts[4])*time.Hour + time.Duration(parts[5])*time.Minute + time.Duration(parts[6])*time.Second,
	}, nil
}

func (d isoDuration) after(start time.Time) time.Time {
	return start.AddDate(d.years, d.months, d.days).Add(d.clock)
}

// isLifetimePolicyViolation matches the message, since Graph documents no error code for it.
func isLifetimePolicyViolation(err error) bool {
	responseError, ok := errors.AsType[*azcore.ResponseError](err)
	if !ok || responseError.StatusCode != http.StatusBadRequest || responseError.RawResponse == nil {
		return false
	}
	body, err := runtime.Payload(responseError.RawResponse)
	return err == nil && bytes.Contains(body, []byte(lifetimeViolationMessage))
}
