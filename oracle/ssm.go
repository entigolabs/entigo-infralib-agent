package oracle

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"log"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/entigolabs/entigo-infralib-agent/model"
	"github.com/entigolabs/entigo-infralib-agent/util"
	ocicommon "github.com/oracle/oci-go-sdk/v65/common"
	"github.com/oracle/oci-go-sdk/v65/secrets"
	"github.com/oracle/oci-go-sdk/v65/vault"
)

const (
	// OCI secret mutations are ASYNCHRONOUS: the secret sits in a transient state
	// after the call returns and a second mutation before it settles is rejected 409
	// IncorrectState. So every write waits for ACTIVE first (up to secretActiveTimeout)
	// and retries a few times if it still races the transition.
	secretActiveTimeout = 5 * time.Minute
	defaultSecretPoll   = 3 * time.Second
	secretUpdateRetries = 5
	// A just-revived vault reports ACTIVE to KMS minutes before the secrets service
	// stops rejecting its secret mutations with 409 IncorrectState; 3 min wasn't enough.
	secretCancelTimeout = 10 * time.Minute
)

// errSecretPendingDeletion is returned by readSecret for a secret scheduled for deletion,
// e.g. by its vault's deletion cascade, which the agent leaves for the user to restore.
var errSecretPendingDeletion = errors.New("pending deletion")

// readRetryPolicy is the SDK default minus IncorrectState, which a pending-deletion secret
// returns permanently — retrying it only stalls each read for ~1.5 min.
var readRetryPolicy = ocicommon.NewRetryPolicyWithOptions(
	ocicommon.ReplaceWithValuesFromRetryPolicy(ocicommon.DefaultRetryPolicyWithoutEventualConsistency()),
	ocicommon.WithShouldRetryOperation(func(r ocicommon.OCIOperationResponse) bool {
		return !isIncorrectState(r.Error) && ocicommon.DefaultShouldRetryOperation(r)
	}),
)

// SSM implements model.SSM over OCI Vault secrets, encrypted with the agent-owned
// master key (see KMS). Both parameters and secrets are stored as Vault secrets,
// keeping all sensitive material off the bucket and under the customer-managed key.
// A Vault secret cannot be hard-deleted, so Delete* schedules deletion.
type SSM struct {
	ctx           context.Context
	vaultClient   vaultSecretsAPI
	secretsClient secretsReadAPI
	compartmentId string
	vaultId       string
	keyId         string
	secretPoll    time.Duration // poll interval while waiting for a secret to settle; overridable in tests
}

// vaultSecretsAPI / secretsReadAPI are the subsets of the OCI Vault management and
// secret-retrieval clients the SSM uses, extracted so it can be unit tested with
// a fake in-memory vault.
type vaultSecretsAPI interface {
	ListSecrets(context.Context, vault.ListSecretsRequest) (vault.ListSecretsResponse, error)
	CreateSecret(context.Context, vault.CreateSecretRequest) (vault.CreateSecretResponse, error)
	UpdateSecret(context.Context, vault.UpdateSecretRequest) (vault.UpdateSecretResponse, error)
	ScheduleSecretDeletion(context.Context, vault.ScheduleSecretDeletionRequest) (vault.ScheduleSecretDeletionResponse, error)
	CancelSecretDeletion(context.Context, vault.CancelSecretDeletionRequest) (vault.CancelSecretDeletionResponse, error)
}

type secretsReadAPI interface {
	GetSecretBundleByName(context.Context, secrets.GetSecretBundleByNameRequest) (secrets.GetSecretBundleByNameResponse, error)
}

// secretResolver is the subset of SSM the Builder uses to turn an env var into a
// Vault secret OCID (for build-spec vaultVariables) — kept small so the Builder
// doesn't depend on the whole model.SSM surface.
type secretResolver interface {
	secretOCID(name string) (string, error)
	ensureSecret(name, value string) (string, error)
}

func NewSSM(ctx context.Context, provider ocicommon.ConfigurationProvider, region, compartmentId, vaultId, keyId string) (*SSM, error) {
	vaultClient, err := vault.NewVaultsClientWithConfigurationProvider(provider)
	if err != nil {
		return nil, err
	}
	secretsClient, err := secrets.NewSecretsClientWithConfigurationProvider(provider)
	if err != nil {
		return nil, err
	}
	if region != "" {
		vaultClient.SetRegion(region)
		secretsClient.SetRegion(region)
	}
	return &SSM{
		ctx:           ctx,
		vaultClient:   vaultClient,
		secretsClient: secretsClient,
		compartmentId: compartmentId,
		vaultId:       vaultId,
		keyId:         keyId,
		secretPoll:    defaultSecretPoll,
	}, nil
}

// sanitizeKey maps an SSM key to a legal OCI Vault secret name (letters, digits,
// hyphens, underscores, periods); every other char becomes a hyphen.
func sanitizeKey(name string) string {
	name = strings.TrimLeft(name, "/")
	var b strings.Builder
	for _, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9',
			r == '-', r == '_', r == '.':
			b.WriteRune(r)
		default:
			b.WriteRune('-')
		}
	}
	return b.String()
}

// AddEncryptionKeyId is a no-op: the store is always encrypted with the agent's
// own key, injected at construction. Kept to satisfy model.SSM.
func (s *SSM) AddEncryptionKeyId(_ string) {}

func (s *SSM) GetParameter(name string) (*model.Parameter, error) {
	value, found, err := s.readSecret(sanitizeKey(name))
	if errors.Is(err, errSecretPendingDeletion) {
		return nil, &model.ParameterNotFoundError{Name: name, Err: err}
	}
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, &model.ParameterNotFoundError{Name: name}
	}
	return &model.Parameter{Value: &value}, nil
}

// GetCustomParameter revives a secret pending deletion: reviving a deleted vault leaves
// its secrets pending, and a secret the config still references is wanted back.
func (s *SSM) GetCustomParameter(name string) (*model.Parameter, error) {
	parameter, err := s.GetParameter(name)
	if _, ok := errors.AsType[*model.ParameterNotFoundError](err); !ok {
		return parameter, err
	}
	key := sanitizeKey(name)
	id, state, found, findErr := s.findSecret(key)
	if findErr != nil {
		return nil, findErr
	}
	if !found || !secretPendingDeletion(state) {
		return nil, err
	}
	if err = s.cancelDeletion(key, id); err != nil {
		return nil, err
	}
	log.Printf("Revived Vault secret %s from pending deletion\n", key)
	return s.GetParameter(name)
}

func (s *SSM) ParameterExists(name string) (bool, error) {
	id, err := s.secretOCID(sanitizeKey(name))
	if err != nil {
		return false, err
	}
	return id != "", nil
}

func (s *SSM) PutParameter(name string, value string) error {
	_, err := s.ensureSecret(name, value)
	return err
}

func (s *SSM) PutSecret(name string, value string) error {
	_, err := s.ensureSecret(name, value)
	return err
}

func (s *SSM) DeleteParameter(name string) error {
	return s.scheduleDeletion(sanitizeKey(name))
}

func (s *SSM) DeleteSecret(name string) error {
	return s.scheduleDeletion(sanitizeKey(name))
}

// ListParameters returns the names of the agent's Vault secrets (those tagged by
// the agent), used by the list-custom CLI. Secret names are the sanitized keys.
func (s *SSM) ListParameters() ([]string, error) {
	var names []string
	var page *string
	for {
		response, err := s.vaultClient.ListSecrets(s.ctx, vault.ListSecretsRequest{
			CompartmentId: &s.compartmentId,
			VaultId:       &s.vaultId,
			Page:          page,
		})
		if err != nil {
			return nil, fmt.Errorf("failed to list secrets: %w", err)
		}
		for _, item := range response.Items {
			if item.SecretName == nil || secretDeleted(item.LifecycleState) {
				continue
			}
			if item.FreeformTags[model.ResourceTagKey] != model.ResourceTagValue {
				continue
			}
			names = append(names, *item.SecretName)
		}
		if response.OpcNextPage == nil {
			break
		}
		page = response.OpcNextPage
	}
	return names, nil
}

// ensureSecret upserts a Vault secret and returns its OCID (a no-op write still
// returns the OCID, so it doubles as resolve-or-create for build-spec vaultVariables).
// A secret scheduled for deletion still occupies its name — CreateSecret would fail
// "name already exists" — so it's revived by cancelling the deletion before writing.
func (s *SSM) ensureSecret(name, value string) (string, error) {
	key := sanitizeKey(name)
	id, state, found, err := s.findSecret(key)
	if err != nil {
		return "", err
	}
	content := base64.StdEncoding.EncodeToString([]byte(value))
	if !found {
		return s.createSecret(key, content)
	}
	if secretPendingDeletion(state) {
		if err = s.cancelDeletion(key, id); err != nil {
			return "", err
		}
		// A just-revived secret can't be read back yet; always write the new value.
		return id, s.applyUpdate(key, id, content)
	}
	// Skip a no-op write only when the secret is settled and already holds the value;
	// a transient state (e.g. UPDATING from a prior write) can't be trusted to read.
	if state == vault.SecretSummaryLifecycleStateActive {
		current, ok, err := s.readSecret(key)
		if err != nil && !errors.Is(err, errSecretPendingDeletion) {
			return "", err
		}
		if ok && current == value {
			return id, nil
		}
	}
	return id, s.applyUpdate(key, id, content)
}

// applyUpdate writes the secret content, tolerating OCI's asynchronous state machine:
// it waits for ACTIVE before writing and retries if a still-in-flight mutation makes
// UpdateSecret fail 409 IncorrectState.
func (s *SSM) applyUpdate(name, id, content string) error {
	var lastErr error
	for range secretUpdateRetries {
		if err := s.waitForSecretActive(name); err != nil {
			return err
		}
		err := s.updateSecret(id, content)
		if err == nil {
			return nil
		}
		if !isIncorrectState(err) {
			return err
		}
		lastErr = err
		if waitErr := util.Sleep(s.ctx, s.secretPoll); waitErr != nil {
			return waitErr
		}
	}
	return lastErr
}

// waitForSecretActive polls until the named secret is ACTIVE (no in-flight mutation).
func (s *SSM) waitForSecretActive(name string) error {
	deadline := time.Now().Add(secretActiveTimeout)
	logged := false
	for {
		_, state, found, err := s.findSecret(name)
		if err != nil {
			return err
		}
		if !found {
			return fmt.Errorf("secret %s disappeared while waiting for it to become active", name)
		}
		if state == vault.SecretSummaryLifecycleStateActive {
			return nil
		}
		if !logged {
			log.Printf("Waiting for Vault secret %s to settle (state %s) before writing it\n", name, state)
			logged = true
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("timed out waiting for secret %s to become active (state %s)", name, state)
		}
		if err = util.Sleep(s.ctx, s.secretPoll); err != nil {
			return err
		}
	}
}

// findSecret locates the secret with the given name regardless of lifecycle state —
// unlike secretOCID, which hides any secret scheduled for deletion. Returns the OCID,
// the state and whether it exists; a fully deleted secret has freed its name (absent).
func (s *SSM) findSecret(name string) (string, vault.SecretSummaryLifecycleStateEnum, bool, error) {
	response, err := s.vaultClient.ListSecrets(s.ctx, vault.ListSecretsRequest{
		CompartmentId: &s.compartmentId,
		VaultId:       &s.vaultId,
		Name:          &name,
	})
	if err != nil {
		return "", "", false, fmt.Errorf("failed to list secret %s: %w", name, err)
	}
	for _, item := range response.Items {
		if item.Id == nil || item.SecretName == nil || *item.SecretName != name {
			continue
		}
		// Deleting is a one-way transient toward Deleted, so treat it as absent —
		// else ensureSecret would spin to its timeout on a secret that can never
		// settle. PendingDeletion/SchedulingDeletion are kept: still named, revivable.
		switch item.LifecycleState {
		case vault.SecretSummaryLifecycleStateDeleted,
			vault.SecretSummaryLifecycleStateDeleting:
			continue
		}
		return *item.Id, item.LifecycleState, true, nil
	}
	return "", "", false, nil
}

// cancelDeletion reverses a scheduled deletion and waits for the secret to return
// to ACTIVE so a subsequent update doesn't race the state transition. A 409 is
// retried while the secret is still pending deletion (its vault is still restoring);
// a secret no longer pending was restored by its revived vault in the meantime.
func (s *SSM) cancelDeletion(name, id string) error {
	start := time.Now()
	deadline := start.Add(secretCancelTimeout)
	logged := false
	for {
		_, err := s.vaultClient.CancelSecretDeletion(s.ctx, vault.CancelSecretDeletionRequest{SecretId: &id})
		if err == nil {
			if logged {
				slog.Debug(fmt.Sprintf("Revived Vault secret %s after %s\n", name, time.Since(start).Round(time.Second)))
			}
			break
		}
		if !isIncorrectState(err) {
			return fmt.Errorf("failed to cancel scheduled deletion of secret %s: %w", name, err)
		}
		_, state, found, findErr := s.findSecret(name)
		if findErr != nil {
			return findErr
		}
		if !found || !secretPendingDeletion(state) {
			break
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("timed out after %s cancelling scheduled deletion of secret %s: %w", secretCancelTimeout, name, err)
		}
		if !logged {
			log.Printf("Waiting for Vault to allow reviving secret %s\n", name)
			logged = true
		}
		if err = util.Sleep(s.ctx, s.secretPoll); err != nil {
			return err
		}
	}
	return s.waitForSecretActive(name)
}

// isIncorrectState reports the OCI 409 "IncorrectState" a mutation returns while the
// secret is still transitioning from a previous mutation.
func isIncorrectState(err error) bool {
	failure, ok := asServiceError(err)
	return ok && failure.GetHTTPStatusCode() == http.StatusConflict && failure.GetCode() == "IncorrectState"
}

// secretPendingDeletion reports whether a scheduled deletion can still be cancelled
// (the secret keeps occupying its name until the deletion actually happens).
func secretPendingDeletion(state vault.SecretSummaryLifecycleStateEnum) bool {
	switch state {
	case vault.SecretSummaryLifecycleStatePendingDeletion,
		vault.SecretSummaryLifecycleStateSchedulingDeletion:
		return true
	}
	return false
}

func (s *SSM) createSecret(name, base64Content string) (string, error) {
	response, err := s.vaultClient.CreateSecret(s.ctx, vault.CreateSecretRequest{
		CompartmentId: &s.compartmentId,
		VaultId:       &s.vaultId,
		KeyId:         &s.keyId,
		SecretName:    &name,
		SecretContent: vault.Base64SecretContentDetails{Content: &base64Content},
		FreeformTags:  map[string]string{model.ResourceTagKey: model.ResourceTagValue},
	})
	if err != nil {
		return "", fmt.Errorf("failed to create secret %s: %w", name, err)
	}
	return *response.Id, nil
}

func (s *SSM) updateSecret(id, base64Content string) error {
	_, err := s.vaultClient.UpdateSecret(s.ctx, vault.UpdateSecretRequest{
		SecretId:      &id,
		SecretContent: vault.Base64SecretContentDetails{Content: &base64Content},
	})
	if err != nil {
		return fmt.Errorf("failed to update secret %s: %w", id, err)
	}
	return nil
}

// secretOCID returns the OCID of the live secret with the given (already
// sanitized) name, or "" if none exists.
func (s *SSM) secretOCID(name string) (string, error) {
	response, err := s.vaultClient.ListSecrets(s.ctx, vault.ListSecretsRequest{
		CompartmentId: &s.compartmentId,
		VaultId:       &s.vaultId,
		Name:          &name,
	})
	if err != nil {
		return "", fmt.Errorf("failed to list secret %s: %w", name, err)
	}
	for _, item := range response.Items {
		if item.SecretName != nil && *item.SecretName == name && !secretDeleted(item.LifecycleState) {
			return *item.Id, nil
		}
	}
	return "", nil
}

// readSecret retries a 409 IncorrectState on a secret that isn't pending deletion: a
// just-revived vault rejects its secrets' reads until the secrets service catches up.
func (s *SSM) readSecret(name string) (string, bool, error) {
	deadline := time.Now().Add(secretCancelTimeout)
	logged := false
	for {
		value, found, err := s.getSecretBundle(name)
		if !isIncorrectState(err) {
			return value, found, err
		}
		// A secret whose deletion cascaded from its vault reads 409 IncorrectState, not
		// 404, once the vault is revived.
		_, state, exists, findErr := s.findSecret(name)
		if findErr != nil {
			return "", false, findErr
		}
		if !exists {
			return "", false, nil
		}
		if secretPendingDeletion(state) {
			return "", false, fmt.Errorf("vault secret %s is %w, cancel the deletion in the OCI console or recreate the secret",
				name, errSecretPendingDeletion)
		}
		if time.Now().After(deadline) {
			return "", false, fmt.Errorf("timed out after %s reading secret %s: %w", secretCancelTimeout, name, err)
		}
		if !logged {
			log.Printf("Waiting for Vault secret %s to become readable (state %s)\n", name, state)
			logged = true
		}
		if err = util.Sleep(s.ctx, s.secretPoll); err != nil {
			return "", false, err
		}
	}
}

func (s *SSM) getSecretBundle(name string) (string, bool, error) {
	response, err := s.secretsClient.GetSecretBundleByName(s.ctx, secrets.GetSecretBundleByNameRequest{
		SecretName:      &name,
		VaultId:         &s.vaultId,
		RequestMetadata: ocicommon.RequestMetadata{RetryPolicy: &readRetryPolicy},
	})
	if err != nil {
		if isNotFound(err) {
			return "", false, nil
		}
		return "", false, fmt.Errorf("failed to read secret %s: %w", name, err)
	}
	content, ok := response.SecretBundleContent.(secrets.Base64SecretBundleContentDetails)
	if !ok || content.Content == nil {
		return "", false, fmt.Errorf("secret %s has no base64 content", name)
	}
	decoded, err := base64.StdEncoding.DecodeString(*content.Content)
	if err != nil {
		return "", false, fmt.Errorf("failed to decode secret %s: %w", name, err)
	}
	return string(decoded), true, nil
}

// scheduleDeletion schedules the earliest-allowed deletion of the named secret; a
// missing secret is not an error. Hard delete is not possible on OCI.
func (s *SSM) scheduleDeletion(name string) error {
	// An empty vault id drops the ListSecrets vault filter, so the name would match
	// same-named secrets of other deployments' vaults in the compartment.
	if s.vaultId == "" {
		return nil
	}
	id, err := s.secretOCID(name)
	if err != nil {
		return err
	}
	if id == "" {
		return nil
	}
	// OCI requires ScheduledTimeOfDeletion at least 1 day out; now+24h lands just under
	// that once request latency counts (400 InvalidParameter), so leave a day of margin.
	when := ocicommon.SDKTime{Time: time.Now().Add(48 * time.Hour)}
	_, err = s.vaultClient.ScheduleSecretDeletion(s.ctx, vault.ScheduleSecretDeletionRequest{
		SecretId:       &id,
		TimeOfDeletion: &when,
	})
	if err != nil {
		return fmt.Errorf("failed to schedule deletion of secret %s: %w", name, err)
	}
	return nil
}

func secretDeleted(state vault.SecretSummaryLifecycleStateEnum) bool {
	switch state {
	case vault.SecretSummaryLifecycleStateDeleting,
		vault.SecretSummaryLifecycleStateDeleted,
		vault.SecretSummaryLifecycleStatePendingDeletion,
		vault.SecretSummaryLifecycleStateSchedulingDeletion:
		return true
	}
	return false
}
