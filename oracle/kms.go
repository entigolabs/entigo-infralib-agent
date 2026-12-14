package oracle

import (
	"context"
	"fmt"
	"log"
	"sync"
	"time"

	"github.com/entigolabs/entigo-infralib-agent/model"
	"github.com/entigolabs/entigo-infralib-agent/util"
	ocicommon "github.com/oracle/oci-go-sdk/v65/common"
	"github.com/oracle/oci-go-sdk/v65/keymanagement"
)

const (
	kmsPollInterval  = 10 * time.Second
	kmsCreateTimeout = 15 * time.Minute
	// kmsKeyLengthBytes is 32 == AES-256.
	kmsKeyLengthBytes = 32
	// scheduleDeletionDelay is the earliest OCI allows a vault/key deletion to be
	// scheduled (the minimum of the 7–30 day window).
	scheduleDeletionDelay = 7.5 * 24 * time.Hour
	// maxScheduleDeletionDelay is the end of the window, needed when the shared vault
	// holds keys a module scheduled for deletion later than scheduleDeletionDelay.
	maxScheduleDeletionDelay = 30 * 24 * time.Hour
)

// kmsState holds the agent-owned vault + master key, resolved once per process
// (found by name, nothing persisted).
type kmsState struct {
	VaultId            string
	KeyId              string
	ManagementEndpoint string
}

// KMS provisions and owns the agent's own KMS vault and master key, deliberately
// independent of any OpenTofu kms module: the agent's resources (bucket
// encryption + the Vault secret store) point at a key no module can delete out
// from under them (the race AWS suffers when its kms module is removed). One
// DEFAULT vault and one AES-256 key, both named <prefix>-infralib, found-or-created
// by name each process.
type KMS struct {
	ctx           context.Context
	provider      ocicommon.ConfigurationProvider
	vaultClient   keymanagement.KmsVaultClient
	region        string
	compartmentId string
	cloudPrefix   string
	once          sync.Once
	err           error
	state         kmsState
}

func NewKMS(ctx context.Context, provider ocicommon.ConfigurationProvider, region, compartmentId, cloudPrefix string) (*KMS, error) {
	vaultClient, err := keymanagement.NewKmsVaultClientWithConfigurationProvider(provider)
	if err != nil {
		return nil, err
	}
	if region != "" {
		vaultClient.SetRegion(region)
	}
	return &KMS{
		ctx:           ctx,
		provider:      provider,
		vaultClient:   vaultClient,
		region:        region,
		compartmentId: compartmentId,
		cloudPrefix:   cloudPrefix,
	}, nil
}

func (k *KMS) getVaultName() string {
	return fmt.Sprintf("%s-%s", k.cloudPrefix, k.region)
}

func (k *KMS) getKeyName() string {
	return fmt.Sprintf("%s-%s-agent", k.cloudPrefix, k.region)
}

// ScheduleDeletion schedules the agent-owned vault for deletion at the earliest
// allowed time; OCI cascades to the master key and every secret. There is no hard
// delete — it can be reverted in the console until the scheduled time. The vault
// encrypts the state bucket, so the caller must delete (or keep) the bucket first.
// A vault that is absent or already scheduled is a no-op.
// The vault is SHARED with the infralib modules (a region allows only 10 free
// vaults), so the cascade also takes any key or secret a module put in it — it runs
// after destroy, when those are expected to be gone.
func (k *KMS) ScheduleDeletion() error {
	name := k.getVaultName()
	existing, err := k.findVault(name)
	if err != nil {
		return err
	}
	if existing == nil {
		log.Printf("No active KMS vault %s found; skipping (already scheduled for deletion or never created)\n", name)
		return nil
	}
	when, err := k.scheduleVaultDeletion(*existing.Id, scheduleDeletionDelay)
	if isConflictStatus(err) {
		when, err = k.scheduleVaultDeletion(*existing.Id, maxScheduleDeletionDelay)
	}
	if err != nil {
		return fmt.Errorf("failed to schedule deletion of kms vault %s: %w", name, err)
	}
	log.Printf("Scheduled Oracle KMS vault %s (and its key + secrets) for deletion on %s\n",
		name, when.Format("2006-01-02"))
	return nil
}

func (k *KMS) scheduleVaultDeletion(vaultId string, delay time.Duration) (time.Time, error) {
	when := ocicommon.SDKTime{Time: time.Now().Add(delay)}
	_, err := k.vaultClient.ScheduleVaultDeletion(k.ctx, keymanagement.ScheduleVaultDeletionRequest{
		VaultId:        &vaultId,
		TimeOfDeletion: &when,
	})
	return when.Time, err
}

// Ensure resolves the vault + master key once per process (found-or-created by name).
func (k *KMS) Ensure(skipDelay bool) error {
	k.once.Do(func() { k.err = k.ensure(skipDelay) })
	return k.err
}

// authorized reports whether the caller may list the compartment's vaults, what Ensure does
// first — used to wait out IAM policy propagation.
func (k *KMS) authorized() error {
	_, err := k.vaultClient.ListVaults(k.ctx, keymanagement.ListVaultsRequest{
		CompartmentId: &k.compartmentId,
		Limit:         new(1),
	})
	return err
}

func (k *KMS) KeyId() string   { return k.state.KeyId }
func (k *KMS) VaultId() string { return k.state.VaultId }

// Resolve looks up the existing vault + master key by name WITHOUT creating them,
// for read-only / destroy / delete flows that must not provision anything. Reports
// whether the vault was found; if not, the ids stay empty and a Vault-backed SSM
// on them operates best-effort. Callers use Resolve OR Ensure, never both.
func (k *KMS) Resolve() (bool, error) {
	vault, err := k.findVault(k.getVaultName())
	if err != nil {
		return false, err
	}
	if vault == nil {
		return false, nil
	}
	// A vault still being created has no management endpoint yet; Resolve is
	// find-only and must not wait, so treat it as unresolved (best-effort).
	if vault.ManagementEndpoint == nil {
		return false, nil
	}
	mgmt, err := keymanagement.NewKmsManagementClientWithConfigurationProvider(k.provider, *vault.ManagementEndpoint)
	if err != nil {
		return false, err
	}
	// A key scheduled for deletion returns "" (findKey skips it); the vault id in
	// the state is all the read/schedule-delete paths need.
	keyId, err := k.findKey(mgmt, k.getKeyName())
	if err != nil {
		return false, err
	}
	k.state = kmsState{VaultId: *vault.Id, KeyId: keyId, ManagementEndpoint: *vault.ManagementEndpoint}
	return true, nil
}

func (k *KMS) ensure(skipDelay bool) error {
	vault, err := k.ensureVault(skipDelay)
	if err != nil {
		return err
	}
	// The management client is scoped to the vault's endpoint, which encodes the
	// region — no SetRegion.
	mgmt, err := keymanagement.NewKmsManagementClientWithConfigurationProvider(k.provider, *vault.ManagementEndpoint)
	if err != nil {
		return err
	}
	keyId, err := k.ensureKey(mgmt)
	if err != nil {
		return err
	}
	k.state = kmsState{VaultId: *vault.Id, KeyId: keyId, ManagementEndpoint: *vault.ManagementEndpoint}
	return nil
}

// ensureVault finds a live vault by name, else revives one pending deletion, else creates
// a DEFAULT one, polling until ACTIVE — DEFAULT-vault creation takes minutes on the first run.
func (k *KMS) ensureVault(skipDelay bool) (*keymanagement.Vault, error) {
	name := k.getVaultName()
	vaults, err := k.listVaults(name)
	if err != nil {
		return nil, err
	}
	if existing := liveVault(vaults); existing != nil {
		return k.waitForVaultActive(*existing.Id)
	}
	if pending := revivableVault(vaults); pending != nil {
		return k.reviveVault(name, *pending.Id)
	}
	util.DelayResourceCreation("vault", k.getVaultName(), skipDelay)
	created, err := k.vaultClient.CreateVault(k.ctx, keymanagement.CreateVaultRequest{
		CompartmentId: &k.compartmentId,
		DisplayName:   &name,
		VaultType:     keymanagement.CreateVaultDetailsVaultTypeDefault,
		FreeformTags:  map[string]string{model.ResourceTagKey: model.ResourceTagValue},
	})
	if err != nil {
		return nil, fmt.Errorf("failed to create kms vault %s: %w", name, err)
	}
	log.Printf("Creating Oracle KMS vault %s (this can take a few minutes)\n", name)
	return k.waitForVaultActive(*created.Id)
}

func (k *KMS) findVault(name string) (*keymanagement.VaultSummary, error) {
	vaults, err := k.listVaults(name)
	if err != nil {
		return nil, err
	}
	return liveVault(vaults), nil
}

// listVaults returns every vault with the given display name. ListVaults has no name
// filter, so every page is scanned to avoid missing an existing vault and creating a
// duplicate.
func (k *KMS) listVaults(name string) ([]keymanagement.VaultSummary, error) {
	var vaults []keymanagement.VaultSummary
	var page *string
	for {
		response, err := k.vaultClient.ListVaults(k.ctx, keymanagement.ListVaultsRequest{
			CompartmentId: &k.compartmentId,
			Page:          page,
		})
		if err != nil {
			return nil, fmt.Errorf("failed to list kms vaults: %w", err)
		}
		for _, v := range response.Items {
			if v.DisplayName != nil && *v.DisplayName == name {
				vaults = append(vaults, v)
			}
		}
		if response.OpcNextPage == nil {
			return vaults, nil
		}
		page = response.OpcNextPage
	}
}

func liveVault(vaults []keymanagement.VaultSummary) *keymanagement.VaultSummary {
	for i := range vaults {
		if !vaultDeleted(vaults[i].LifecycleState) {
			return &vaults[i]
		}
	}
	return nil
}

// revivableVault returns the newest vault pending deletion. Pending vaults count against
// the regional vault limit, so reviving one instead of creating a new vault keeps a
// delete/redeploy cycle within it.
func revivableVault(vaults []keymanagement.VaultSummary) *keymanagement.VaultSummary {
	var newest *keymanagement.VaultSummary
	for i := range vaults {
		v := &vaults[i]
		if v.LifecycleState != keymanagement.VaultSummaryLifecycleStatePendingDeletion || v.TimeCreated == nil {
			continue
		}
		if newest == nil || v.TimeCreated.After(newest.TimeCreated.Time) {
			newest = v
		}
	}
	return newest
}

func vaultDeleted(state keymanagement.VaultSummaryLifecycleStateEnum) bool {
	switch state {
	case keymanagement.VaultSummaryLifecycleStateDeleting,
		keymanagement.VaultSummaryLifecycleStateDeleted,
		keymanagement.VaultSummaryLifecycleStatePendingDeletion,
		keymanagement.VaultSummaryLifecycleStateSchedulingDeletion:
		return true
	}
	return false
}

// reviveVault cancels a scheduled vault deletion; OCI restores the vault's keys with it,
// while its secrets stay pending deletion until rewritten.
func (k *KMS) reviveVault(name, vaultId string) (*keymanagement.Vault, error) {
	_, err := k.vaultClient.CancelVaultDeletion(k.ctx, keymanagement.CancelVaultDeletionRequest{VaultId: &vaultId})
	if err != nil {
		return nil, fmt.Errorf("failed to cancel scheduled deletion of kms vault %s: %w", name, err)
	}
	log.Printf("Restoring Oracle KMS vault %s from pending deletion\n", name)
	return k.waitForVaultActive(vaultId)
}

func (k *KMS) waitForVaultActive(vaultId string) (*keymanagement.Vault, error) {
	deadline := time.Now().Add(kmsCreateTimeout)
	for {
		response, err := k.vaultClient.GetVault(k.ctx, keymanagement.GetVaultRequest{VaultId: &vaultId})
		if err != nil {
			return nil, fmt.Errorf("failed to get kms vault %s: %w", vaultId, err)
		}
		switch response.LifecycleState {
		case keymanagement.VaultLifecycleStateActive:
			return &response.Vault, nil
		case keymanagement.VaultLifecycleStateCreating,
			keymanagement.VaultLifecycleStateUpdating,
			keymanagement.VaultLifecycleStateRestoring,
			keymanagement.VaultLifecycleStateCancellingDeletion:
			// keep waiting
		default:
			return nil, fmt.Errorf("kms vault %s is in unexpected state %s", vaultId, response.LifecycleState)
		}
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("timed out waiting for kms vault %s to become active", vaultId)
		}
		if err := util.Sleep(k.ctx, kmsPollInterval); err != nil {
			return nil, err
		}
	}
}

// ensureKey finds a live AES key by name in the vault or creates one, polling
// until ENABLED. The management client is scoped to the vault's endpoint.
func (k *KMS) ensureKey(mgmt keymanagement.KmsManagementClient) (string, error) {
	name := k.getKeyName()
	existing, err := k.findKey(mgmt, name)
	if err != nil {
		return "", err
	}
	if existing != "" {
		return k.waitForKeyEnabled(mgmt, existing)
	}
	length := kmsKeyLengthBytes
	created, err := mgmt.CreateKey(k.ctx, keymanagement.CreateKeyRequest{
		CompartmentId: &k.compartmentId,
		DisplayName:   &name,
		KeyShape: &keymanagement.KeyShape{
			Algorithm: keymanagement.KeyShapeAlgorithmAes,
			Length:    &length,
		},
		FreeformTags: map[string]string{model.ResourceTagKey: model.ResourceTagValue},
	})
	if err != nil {
		return "", fmt.Errorf("failed to create kms key %s: %w", name, err)
	}
	log.Printf("Created Oracle KMS key %s\n", name)
	return k.waitForKeyEnabled(mgmt, *created.Id)
}

// findKey returns the OCID of the first non-deleted key with the given display
// name, or "" if none exists. ListKeys has no name filter, so every page is
// scanned to avoid creating a duplicate that diverges from the key the bucket and
// secrets were encrypted with.
func (k *KMS) findKey(mgmt keymanagement.KmsManagementClient, name string) (string, error) {
	var page *string
	for {
		response, err := mgmt.ListKeys(k.ctx, keymanagement.ListKeysRequest{
			CompartmentId: &k.compartmentId,
			Page:          page,
		})
		if err != nil {
			return "", fmt.Errorf("failed to list kms keys: %w", err)
		}
		for i := range response.Items {
			key := response.Items[i]
			if key.DisplayName != nil && *key.DisplayName == name && !keyDeleted(key.LifecycleState) {
				return *key.Id, nil
			}
		}
		if response.OpcNextPage == nil {
			return "", nil
		}
		page = response.OpcNextPage
	}
}

func keyDeleted(state keymanagement.KeySummaryLifecycleStateEnum) bool {
	switch state {
	case keymanagement.KeySummaryLifecycleStateDeleting,
		keymanagement.KeySummaryLifecycleStateDeleted,
		keymanagement.KeySummaryLifecycleStatePendingDeletion,
		keymanagement.KeySummaryLifecycleStateSchedulingDeletion:
		return true
	}
	return false
}

func (k *KMS) waitForKeyEnabled(mgmt keymanagement.KmsManagementClient, keyId string) (string, error) {
	deadline := time.Now().Add(kmsCreateTimeout)
	for {
		response, err := mgmt.GetKey(k.ctx, keymanagement.GetKeyRequest{KeyId: &keyId})
		if err != nil {
			return "", fmt.Errorf("failed to get kms key %s: %w", keyId, err)
		}
		switch response.LifecycleState {
		case keymanagement.KeyLifecycleStateEnabled:
			return keyId, nil
		case keymanagement.KeyLifecycleStateCreating,
			keymanagement.KeyLifecycleStateEnabling,
			keymanagement.KeyLifecycleStateUpdating:
			// keep waiting
		default:
			return "", fmt.Errorf("kms key %s is in unexpected state %s", keyId, response.LifecycleState)
		}
		if time.Now().After(deadline) {
			return "", fmt.Errorf("timed out waiting for kms key %s to become enabled", keyId)
		}
		if err := util.Sleep(k.ctx, kmsPollInterval); err != nil {
			return "", err
		}
	}
}
