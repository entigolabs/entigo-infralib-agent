package service

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"log/slog"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"dario.cat/mergo"
	"github.com/entigolabs/entigo-infralib-agent/agentstream"
	"github.com/entigolabs/entigo-infralib-agent/common"
	"github.com/entigolabs/entigo-infralib-agent/generator"
	"github.com/entigolabs/entigo-infralib-agent/git"
	"github.com/entigolabs/entigo-infralib-agent/model"
	"github.com/entigolabs/entigo-infralib-agent/oci"
	"github.com/entigolabs/entigo-infralib-agent/util"
	"github.com/google/uuid"
	"github.com/hashicorp/go-version"
	"github.com/hashicorp/hcl/v2/hclwrite"
	"golang.org/x/sync/singleflight"
	"gopkg.in/yaml.v3"
)

const (
	StateFile       = "state.yaml"
	ssmPrefix       = "/entigo-infralib"
	ociManifestFile = "manifest.json"
	// minDigestImageVersion is the first release whose manifest lists base image digests.
	minDigestImageVersion = "v1.25.7"
)

type Updater interface {
	Process() (bool, error)
}

type updater struct {
	ctx           context.Context
	cmd           common.Command
	config        model.Config
	steps         []model.Step
	stepChecksums model.StepsChecksums
	resources     model.Resources
	terraform     generator.Terraform
	argocd        generator.ArgoCD
	destinations  map[string]model.Destination
	state         *model.State
	stateLock     sync.Mutex
	pipelineFlags common.Pipeline
	localPipeline *LocalPipeline
	manager       model.NotificationManager
	approvals     *agentstream.Approvals
	moduleSources map[string]model.SourceKey
	sources       map[model.SourceKey]*model.Source
	firstRunDone  map[string]bool

	proxyRegistries sync.Map
	proxyGroup      singleflight.Group

	manifests     sync.Map
	manifestGroup singleflight.Group

	verifier    oci.Verifier
	verified    sync.Map
	verifyGroup singleflight.Group
}

func NewUpdater(ctx context.Context, flags *common.Flags, resources model.Resources, manager model.NotificationManager, command common.Command, campaignId uuid.UUID, approvals *agentstream.Approvals) (Updater, error) {
	config, err := GetFullConfig(resources.GetSSM(), resources.GetCloudPrefix(), flags.Config, resources.GetBucket())
	if err != nil {
		return nil, err
	}
	state, err := GetLatestState(resources.GetBucket())
	if err != nil {
		return nil, err
	}
	if err = ValidateConfig(config, state); err != nil {
		return nil, fmt.Errorf("failed to validate config: %v", err)
	}
	ProcessConfig(&config, resources.GetProviderType())
	steps, err := getRunnableSteps(config, flags.Steps)
	if err != nil {
		return nil, err
	}
	sources, moduleSources, err := createSources(ctx, steps, config, state, resources)
	if err != nil {
		return nil, err
	}
	destinations, err := createDestinations(ctx, config)
	if err != nil {
		return nil, err
	}
	pipeline := ProcessPipelineFlags(flags.Pipeline)
	if pipeline.Type != string(common.PipelineTypeLocal) {
		wrapperConfigured, err := upsertWrapperConfig(config.Notifications, resources.GetCloudPrefix(), resources.GetSSM())
		if err != nil {
			return nil, err
		}
		if wrapperConfigured {
			resources.GetPipeline().SetCampaignId(campaignId.String())
		}
		if approvals != nil {
			resources.GetPipeline().SetApprovals(approvals)
		}
	}
	return &updater{
		ctx:           ctx,
		config:        config,
		steps:         steps,
		stepChecksums: model.NewStepsChecksums(),
		resources:     resources,
		terraform:     generator.NewTerraform(resources.GetProviderType(), config.Sources, sources, config.Provider),
		argocd:        generator.NewArgoCD(resources.GetProviderType()),
		destinations:  destinations,
		state:         state,
		pipelineFlags: pipeline,
		localPipeline: getLocalPipeline(ctx, resources, pipeline, flags, manager, config, campaignId.String()),
		manager:       manager,
		approvals:     approvals,
		moduleSources: moduleSources,
		sources:       sources,
		firstRunDone:  make(map[string]bool),
		cmd:           command,
		verifier:      oci.NewCosignVerifier(flags.OfflineTrustBundle),
	}, nil
}

func GetLatestState(bucket model.Bucket) (*model.State, error) {
	file, err := bucket.GetFile(StateFile)
	if err != nil {
		return nil, fmt.Errorf("failed to get state file: %v", err)
	}
	if file == nil {
		return &model.State{}, nil
	}
	var state model.State
	err = yaml.Unmarshal(file, &state)
	if err != nil {
		return nil, fmt.Errorf("failed to unmarshal state file: %v", err)
	}
	return &state, nil
}

func getRunnableSteps(config model.Config, stepsFlag []string) ([]model.Step, error) {
	if len(stepsFlag) == 0 {
		return config.Steps, nil
	}
	steps := model.NewSet[string]()
	for _, step := range stepsFlag {
		steps.Add(step)
	}
	runnableSteps := make([]model.Step, 0)
	for _, step := range config.Steps {
		if steps.Contains(step.Name) {
			runnableSteps = append(runnableSteps, step)
			steps.Remove(step.Name)
		}
	}
	if len(steps) > 0 {
		return nil, fmt.Errorf("runnable steps not found: %s", steps.String())
	}
	return runnableSteps, nil
}

func createSources(ctx context.Context, steps []model.Step, config model.Config, state *model.State, resources model.Resources) (map[model.SourceKey]*model.Source, map[string]model.SourceKey, error) {
	sources := make(map[model.SourceKey]*model.Source)
	ssm := resources.GetSSM()
	for _, source := range config.Sources {
		if err := resolveSourceAuth(&source, resources); err != nil {
			return nil, nil, err
		}
		storage, stableVersion, err := getSourceStorage(ctx, source, config.Certs)
		if err != nil {
			return nil, nil, err
		}
		if source.Username != "" {
			if err := upsertSourceCredentials(source, ssm); err != nil {
				return nil, nil, err
			}
		}
		var forcedVersion string
		if source.ForceVersion {
			forcedVersion = source.Version
		}
		sources[model.SourceKey{URL: source.URL, ForcedVersion: forcedVersion}] = &model.Source{
			URL:             source.URL,
			StableVersion:   stableVersion,
			ForcedVersion:   forcedVersion,
			Modules:         model.NewSet[string](),
			Includes:        model.ToSet(source.Include),
			Excludes:        model.ToSet(source.Exclude),
			Storage:         storage,
			Auth:            model.SourceAuth{Username: source.Username, Password: source.Password},
			UseOCIDigests:   source.UseOCIDigests,
			VerifySignature: source.VerifySignature,
		}
	}
	moduleSources, err := addSourceModules(steps, config.Sources, sources, state)
	if err != nil {
		return nil, nil, err
	}
	err = addSourceReleases(steps, config.Sources, state, sources)
	return sources, moduleSources, err
}

func getSourceStorage(ctx context.Context, source model.ConfigSource, certs []model.File) (model.Storage, *version.Version, error) {
	switch util.GetSourceType(source.URL) {
	case model.SourceTypeLocal:
		return git.NewLocalPath(source.URL), nil, nil
	case model.SourceTypeOCI:
		return newRemoteStorage(source, certs, func(CABundle []byte) (model.SourceRepository, error) {
			return oci.NewSourceClient(ctx, source, CABundle)
		})
	default:
		return newRemoteStorage(source, certs, func(CABundle []byte) (model.SourceRepository, error) {
			return git.NewSourceClient(ctx, source, CABundle)
		})
	}
}

func newRemoteStorage(source model.ConfigSource, certs []model.File, newClient func(CABundle []byte) (model.SourceRepository, error)) (model.Storage, *version.Version, error) {
	CABundle, err := getCABundle(source.CAFile, certs)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to get CABundle for source %s: %v", source.CAFile, err)
	}
	sourceClient, err := newClient(CABundle)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to create source client %s: %v", source.URL, err)
	}
	if !source.ForceVersion {
		stableVersion, err := sourceClient.GetLatestReleaseTag()
		if err != nil {
			return nil, nil, fmt.Errorf("failed to get latest release for %s: %s", source.URL, err)
		}
		return sourceClient, stableVersion, nil
	}
	return sourceClient, nil, nil
}

func getCABundle(file string, certs []model.File) ([]byte, error) {
	if file == "" {
		return nil, nil
	}
	for _, cert := range certs {
		if filepath.Base(cert.Name) == file {
			return cert.Content, nil
		}
	}
	return nil, fmt.Errorf("CA file %s not found", file)
}

func upsertWrapperConfig(notifiers []model.ConfigNotification, prefix string, ssm model.SSM) (bool, error) {
	notifierApi := getWrapperConfig(notifiers)
	if notifierApi == nil {
		if err := ssm.DeleteSecret(model.WrapperConfigSecretName(prefix)); err != nil {
			slog.Warn("failed to delete wrapper config secret", "error", err)
		}
		return false, nil
	}
	// Marshal as single-line JSON, not YAML: the value is stored as a cloud secret
	// and, on Oracle, delivered through an OCI DevOps vaultVariable that is truncated
	// at the first newline. Multi-line YAML value would reach the container missing
	// wrapper_url. JSON is a YAML subset, so the wrapper still parses it with yaml.Unmarshal.
	notifierJSON, err := json.Marshal(notifierApi)
	if err != nil {
		return false, fmt.Errorf("failed to marshal wrapper notifier config: %v", err)
	}
	if err = ssm.PutSecret(model.WrapperConfigSecretName(prefix), string(notifierJSON)); err != nil {
		return false, fmt.Errorf("failed to upsert wrapper config secret: %v", err)
	}
	return true, nil
}

func getWrapperConfig(notifiers []model.ConfigNotification) *model.NotificationApi {
	for _, notifier := range notifiers {
		if notifier.Api == nil {
			continue
		}
		if notifier.Api.WrapperURL == "" {
			continue
		}
		return notifier.Api
	}
	return nil
}

func resolveSourceAuth(source *model.ConfigSource, resources model.Resources) error {
	if source.Username != "" || util.GetSourceType(source.URL) != model.SourceTypeOCI {
		return nil
	}
	registry := ociHost(source.URL)
	auth, err := resources.GetRegistryAuth(registry)
	if err != nil {
		return fmt.Errorf("failed to get registry credentials for source %s: %w", source.URL, err)
	}
	if auth == nil {
		return nil
	}
	log.Printf("Using the agent's %s credentials for source %s\n", registry, source.URL)
	source.Username = auth.Username
	source.Password = auth.Password
	return nil
}

func upsertSourceCredentials(source model.ConfigSource, ssm model.SSM) error {
	hash := util.HashCode(source.URL)
	err := ssm.PutSecret(fmt.Sprintf(model.GitSourceFormat, hash), source.URL)
	if err != nil {
		return fmt.Errorf("failed to upsert secret %s: %v", fmt.Sprintf(model.GitSourceFormat, hash), err)
	}
	err = ssm.PutSecret(fmt.Sprintf(model.GitUsernameFormat, hash), source.Username)
	if err != nil {
		return fmt.Errorf("failed to upsert secret %s: %v", fmt.Sprintf(model.GitUsernameFormat, hash), err)
	}
	err = ssm.PutSecret(fmt.Sprintf(model.GitPasswordFormat, hash), source.Password)
	if err != nil {
		return fmt.Errorf("failed to upsert secret %s: %v", fmt.Sprintf(model.GitPasswordFormat, hash), err)
	}
	return nil
}

func addSourceModules(steps []model.Step, configSources []model.ConfigSource, sources map[model.SourceKey]*model.Source, state *model.State) (map[string]model.SourceKey, error) {
	moduleSources := make(map[string]model.SourceKey)
	for _, step := range steps {
		stepState := GetStepState(state, step.Name)
		for _, module := range step.Modules {
			if util.IsClientModule(module) {
				continue
			}
			if !moduleSources[module.Source].IsEmpty() {
				continue
			}
			moduleSource, err := getModuleSource(configSources, step, module, sources, GetModuleState(stepState, module.Name))
			if err != nil {
				return nil, fmt.Errorf("module %s in step %s source not found: %v", module.Name, step.Name, err)
			}
			moduleSources[module.Source] = moduleSource
		}
	}
	return moduleSources, nil
}

func getModuleSource(configSources []model.ConfigSource, step model.Step, module model.Module, sources map[model.SourceKey]*model.Source, moduleState *model.StateModule) (model.SourceKey, error) {
	for _, configSource := range configSources {
		sourceKey := configSource.GetSourceKey()
		source := sources[sourceKey]
		appliedVersion := getAppliedVersion(moduleState, source.URL)
		fallbackVersion := getFallbackVersion(configSource, source, module, moduleState)
		if len(source.Includes) > 0 {
			if !source.Includes.Contains(module.Source) {
				continue
			}
			err := moduleMustExist(source, step.Type, module, appliedVersion, fallbackVersion)
			if err != nil {
				return model.SourceKey{}, err
			}
			sources[sourceKey].Modules.Add(module.Source)
			return sourceKey, nil
		}
		if source.Excludes.Contains(module.Source) {
			continue
		}
		exists, err := moduleExists(source, step.Type, module, appliedVersion, fallbackVersion)
		if err != nil {
			return model.SourceKey{}, err
		}
		if exists {
			sources[sourceKey].Modules.Add(module.Source)
			return sourceKey, nil
		}
	}
	return model.SourceKey{}, fmt.Errorf("no source contains module %s", module.Source)
}

func getAppliedVersion(moduleState *model.StateModule, sourceURL string) string {
	if moduleState == nil || moduleState.AppliedVersion == nil || moduleSourceChanged(moduleState.Source, sourceURL) {
		return ""
	}
	return *moduleState.AppliedVersion
}

// getFallbackVersion returns the version the module would be deployed with. Applied modules keep
// checking the latest release so that existing environments don't switch module sources.
func getFallbackVersion(configSource model.ConfigSource, source *model.Source, module model.Module, moduleState *model.StateModule) string {
	if (moduleState == nil || moduleState.AppliedVersion == nil) && module.Version != StableVersion {
		if module.Version != "" {
			return getFormattedVersionString(module.Version)
		}
		if configSource.Version != "" && configSource.Version != StableVersion {
			return getFormattedVersionString(configSource.Version)
		}
	}
	return getStableVersion(source)
}

func getStableVersion(source *model.Source) string {
	if source.StableVersion == nil {
		return ""
	}
	return source.StableVersion.Original()
}

func moduleMustExist(source *model.Source, stepType model.StepType, module model.Module, version, fallbackVersion string) error {
	exists, err := moduleExists(source, stepType, module, version, fallbackVersion)
	if err != nil {
		return err
	}
	if exists {
		return nil
	}
	if version != "" {
		return fmt.Errorf("source %s includes module %s, but module path not found for version %s",
			source.URL, module.Source, version)
	}
	return fmt.Errorf("source %s includes module %s, but module path not found",
		source.URL, module.Source)
}

func getModulePath(stepType model.StepType, moduleSource string) string {
	if stepType == model.StepTypeArgoCD {
		return fmt.Sprintf("modules/k8s/%s", moduleSource)
	}
	return fmt.Sprintf("modules/%s", moduleSource)
}

func moduleExists(source *model.Source, stepType model.StepType, module model.Module, version, fallbackVersion string) (bool, error) {
	moduleKey := getModulePath(stepType, module.Source)
	if source.ForcedVersion != "" {
		exists, err := source.Storage.PathExists(moduleKey, source.ForcedVersion)
		if err != nil {
			return false, fmt.Errorf("failed to check if module %s exists in source %s with version %s: %w",
				module.Name, source.URL, source.ForcedVersion, err)
		}
		return exists, nil
	}
	for _, release := range []string{version, fallbackVersion} {
		if release == "" {
			continue
		}
		exists, err := source.Storage.PathExists(moduleKey, release)
		if err != nil {
			return false, fmt.Errorf("failed to check if module %s exists in source %s with version %s: %w",
				module.Name, source.URL, release, err)
		}
		if exists {
			return true, nil
		}
	}
	return false, nil
}

func addSourceReleases(steps []model.Step, configSources []model.ConfigSource, state *model.State, sources map[model.SourceKey]*model.Source) error {
	for _, configSource := range configSources {
		if configSource.ForceVersion {
			continue
		}
		source := sources[configSource.GetSourceKey()]
		upperVersion := source.StableVersion
		if configSource.Version != "" && configSource.Version != StableVersion {
			var err error
			upperVersion, err = version.NewVersion(configSource.Version)
			if err != nil {
				return fmt.Errorf("failed to parse version %s: %s", configSource.Version, err)
			}
		}
		source.Version = upperVersion
		if len(source.Modules) == 0 {
			log.Printf("No modules found for Source %s\n", configSource.URL)
		}
		newestVersion, releases, err := getSourceReleases(steps, source, state)
		if err != nil {
			return fmt.Errorf("failed to get releases: %v", err)
		}
		source.NewestVersion = newestVersion
		source.Releases = releases
	}
	return nil
}

func createDestinations(ctx context.Context, config model.Config) (map[string]model.Destination, error) {
	dests := make(map[string]model.Destination)
	for _, destination := range config.Destinations {
		if destination.Git == nil {
			continue
		}
		CABundle, err := getCABundle(destination.Git.CAFile, config.Certs)
		if err != nil {
			return nil, fmt.Errorf("failed to get CABundle for destination %s: %v", destination.Name, err)
		}
		client, err := git.NewDestClient(ctx, destination.Name, *destination.Git, CABundle)
		if err != nil {
			return nil, fmt.Errorf("destination %s failed to create git client: %v", destination.Name, err)
		}
		dests[destination.Name] = client
	}
	return dests, nil
}

func getLocalPipeline(ctx context.Context, resources model.Resources, pipeline common.Pipeline, flags *common.Flags, manager model.NotificationManager, config model.Config, campaignId string) *LocalPipeline {
	if pipeline.Type == string(common.PipelineTypeLocal) {
		return NewLocalPipeline(ctx, resources, pipeline, flags, manager, config, campaignId)
	}
	return nil
}

func (u *updater) Process() (bool, error) {
	index := 0
	mostReleases := 1
	u.manager.Sources(u.sources, u.cmd)
	if u.cmd == common.UpdateCommand {
		index = 1
		mostReleases = u.getMostReleases()
		if mostReleases < 2 {
			log.Println("No updates found")
			return false, nil
		}
	}
	for ; index < mostReleases; index++ {
		u.setPipelineIndex(index)
		sourceVersions := u.getNotifySourceVersions(index)
		u.manager.PipelineState(model.ApplyStatusStarting, sourceVersions, nil)
		err := u.processRelease(index)
		if err != nil {
			u.manager.PipelineState(model.ApplyStatusFailure, sourceVersions, err)
			return true, fmt.Errorf("failed to process release: %w", err)
		}
		u.manager.PipelineState(model.ApplyStatusSuccess, sourceVersions, nil)
	}
	return true, nil
}

func (u *updater) setPipelineIndex(index int) {
	pipelineIndex := index
	if u.cmd == common.RunCommand {
		pipelineIndex = 1
	}
	u.manager.SetCurrentPipelineIndex(pipelineIndex)
	if u.approvals != nil {
		u.approvals.SetPipelineIndex(pipelineIndex)
	}
	if u.resources.GetPipeline() != nil {
		u.resources.GetPipeline().SetPipelineIndex(pipelineIndex)
	}
	if u.localPipeline != nil {
		u.localPipeline.SetPipelineIndex(pipelineIndex)
	}
}

func (u *updater) processRelease(index int) error {
	u.logReleases(index)
	u.updateState()
	if u.cmd == common.UpdateCommand {
		if err := u.updateChecksums(index); err != nil {
			return err
		}
	}
	wg := new(model.SafeCounter)
	errChan := make(chan string, len(u.steps))
	var failedSteps []string
	retrySteps := make([]model.Step, 0)
	for _, step := range u.steps {
		retry, err := u.processStep(index, step, wg, errChan)
		if err != nil {
			if errors.Is(err, context.Canceled) {
				wg.Wait()
				return err
			}
			slog.Error(common.PrefixError(err))
			failedSteps = append(failedSteps, step.Name)
			break
		}
		if retry {
			retrySteps = append(retrySteps, step)
		}
	}
	wg.Wait()
	close(errChan)
	if u.ctx.Err() != nil {
		return u.ctx.Err()
	}
	time.Sleep(1 * time.Second)
	err := u.putStateFileOrDie()
	if err != nil {
		return err
	}
	if len(failedSteps) == 0 {
		failedSteps = getFailedSteps(errChan)
	}
	if len(failedSteps) > 0 {
		return fmt.Errorf("failed to apply steps %s", strings.Join(failedSteps, ", "))
	}
	err = u.retrySteps(index, retrySteps, wg)
	if err != nil {
		return err
	}
	if u.cmd == common.UpdateCommand {
		for i, source := range u.sources {
			u.sources[i].PreviousChecksums = source.CurrentChecksums
		}
	}
	return nil
}

func (u *updater) getMostReleases() int {
	mostReleases := 0
	for _, source := range u.sources {
		if source.ForcedVersion != "" {
			slog.Warn(common.PrefixWarning(fmt.Sprintf("Source %s has forced version %s", source.URL,
				source.ForcedVersion)))
		}
		if len(source.Releases) > mostReleases {
			mostReleases = len(source.Releases)
		}
	}
	return mostReleases
}

func (u *updater) logReleases(index int) {
	var sourceReleases []string
	for _, source := range u.sources {
		if source.ForcedVersion != "" {
			sourceReleases = append(sourceReleases, fmt.Sprintf("%s %s", source.URL, source.ForcedVersion))
			continue
		}
		if index < len(source.Releases) {
			release := source.Releases[index]
			sourceReleases = append(sourceReleases, fmt.Sprintf("%s %s", source.URL, release.Original()))
		}
	}
	log.Printf("Applying releases: %s", strings.Join(sourceReleases, ", "))
}

func (u *updater) getNotifySourceVersions(index int) []model.SourceVersion {
	var sourceVersions []model.SourceVersion
	for _, source := range u.sources {
		sourceVersion := model.SourceVersion{
			URL:           source.URL,
			ForcedVersion: source.ForcedVersion,
		}
		if index < len(source.Releases) {
			sourceVersion.Version = source.Releases[index]
		} else if len(source.Releases) > 0 {
			sourceVersion.Version = source.Releases[len(source.Releases)-1]
		}
		sourceVersions = append(sourceVersions, sourceVersion)
	}
	return sourceVersions
}

func getFailedSteps(errChan chan string) []string {
	var failedSteps []string
	for stepName := range errChan {
		if stepName == "" {
			continue
		}
		failedSteps = append(failedSteps, stepName)
	}
	return failedSteps
}

func (u *updater) updateState() {
	if len(u.state.Steps) == 0 {
		createState(u.config, u.state)
		return
	}
	removeUnusedSteps(u.resources.GetCloudPrefix(), u.config, u.state, u.resources.GetBucket())
	addNewSteps(u.config, u.state)
}

func (u *updater) processStep(index int, step model.Step, wg *model.SafeCounter, errChan chan<- string) (bool, error) {
	stepState, err := u.getStepState(step)
	if err != nil {
		return false, err
	}
	moduleVersions, err := u.updateModuleVersions(step, stepState, index)
	if err != nil {
		u.postCallback(model.ApplyStatusFailure, *stepState, err)
		return false, err
	}
	u.postCallback(model.ApplyStatusStarting, *stepState, nil)
	step, err = u.processModules(step, moduleVersions)
	if err != nil {
		u.postCallback(model.ApplyStatusFailure, *stepState, err)
		return false, err
	}
	step, err = u.replaceConfigStepValues(step, index)
	if err != nil {
		u.postCallback(model.ApplyStatusFailure, *stepState, err)
		var parameterError *model.ParameterNotFoundError
		if wg.HasCount() && errors.As(err, &parameterError) {
			slog.Warn(common.PrefixWarning(err.Error()))
			log.Printf("Step %s will be retried if others succeed\n", step.Name)
			return true, nil
		}
		return false, err
	}
	if !u.firstRunDone[step.Name] {
		err = u.updateCertFiles(step.Name)
		if err != nil {
			u.postCallback(model.ApplyStatusFailure, *stepState, err)
			return false, err
		}
	}
	executePipelines, providers, files, err := u.updateStepFiles(step, moduleVersions, index)
	if err != nil {
		u.postCallback(model.ApplyStatusFailure, *stepState, err)
		return false, err
	}
	u.updateStepChecksums(step, files)
	err = u.applyRelease(!u.firstRunDone[step.Name], executePipelines, step, stepState, index, providers, wg, errChan, files)
	if err != nil {
		return false, err
	}
	u.firstRunDone[step.Name] = true
	return false, nil
}

func (u *updater) retrySteps(index int, retrySteps []model.Step, wg *model.SafeCounter) error {
	if len(retrySteps) == 0 {
		return nil
	}
	u.pipelineFlags.AllowParallel = false
	for _, step := range retrySteps {
		log.Printf("Retrying step %s\n", step.Name)
		_, err := u.processStep(index, step, wg, nil)
		if err != nil {
			slog.Error(common.PrefixError(err))
			return fmt.Errorf("failed to apply step %s", step.Name)
		}
	}
	return u.putStateFileOrDie()
}

func (u *updater) updateDestinationsPlanFiles(step model.Step, files map[string]model.File) {
	u.updateDestinationsFiles(step, git.PlanBranch, files)
}

func (u *updater) updateDestinationsApplyFiles(step model.Step, files map[string]model.File) {
	u.updateDestinationsFiles(step, git.ApplyBranch, files)
}

func (u *updater) updateDestinationsFiles(step model.Step, branch string, files map[string]model.File) {
	folder := fmt.Sprintf("steps/%s-%s", u.resources.GetCloudPrefix(), step.Name)
	for name, destination := range u.destinations {
		log.Printf("Step %s updating %s files for destination %s\n", step.Name, branch, name)
		err := destination.UpdateFiles(branch, folder, files)
		if err != nil {
			slog.Warn(common.PrefixWarning(fmt.Sprintf("Step %s failed to update %s files for destination %s: %s",
				step.Name, branch, name, err)))
			continue
		}
	}
}

func (u *updater) applyRelease(firstRun bool, executePipelines bool, step model.Step, stepState *model.StateStep, index int, providers map[model.SourceKey]model.Set[string], wg *model.SafeCounter, errChan chan<- string, files map[string]model.File) error {
	if !executePipelines && !firstRun {
		log.Printf("Skipping step %s because all applied module versions are newer or older than current releases\n", step.Name)
		u.postCallBackWithMetadata(stepState, step, model.ApplyStatusSkipped, index)
		return nil
	}
	u.updateDestinationsPlanFiles(step, files)
	if !firstRun {
		if !u.hasChanged(step, providers) {
			log.Printf("Skipping step %s\n", step.Name)
			return u.putAppliedStateFile(stepState, step, model.ApplyStatusSkipped, index)
		}
		return u.executePipeline(firstRun, step, stepState, index, files)
	}
	if !u.pipelineFlags.AllowParallel || !u.appliedVersionMatchesRelease(step, *stepState, index) {
		return u.executePipeline(firstRun, step, stepState, index, files)
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		err := u.executePipeline(firstRun, step, stepState, index, files)
		if err != nil {
			slog.Error(common.PrefixError(err))
			errChan <- step.Name
		}
	}()
	return nil
}

func (u *updater) hasChanged(step model.Step, providers map[model.SourceKey]model.Set[string]) bool {
	changed := u.getChangedProviders(providers)
	if len(changed) > 0 {
		log.Printf("Step %s providers have changed: %s\n", step.Name, strings.Join(changed, ", "))
		return true
	}
	changed = u.getChangedModules(step)
	if len(changed) > 0 {
		log.Printf("Step %s modules have changed: %s\n", step.Name, strings.Join(changed, ", "))
		return true
	}
	changed = u.getChangedStepModules(step)
	if len(changed) > 0 {
		log.Printf("Step %s module inputs have changed: %s\n", step.Name, strings.Join(changed, ", "))
		return true
	}
	changed = u.getChangedStepFiles(step)
	if len(changed) > 0 {
		log.Printf("Step %s files have changed: %s\n", step.Name, strings.Join(changed, ", "))
		return true
	}
	return false
}

func (u *updater) getChangedProviders(repoProviders map[model.SourceKey]model.Set[string]) []string {
	changed := make([]string, 0)
	if repoProviders == nil {
		return changed
	}
	for sourceKey, providers := range repoProviders {
		providerSource := u.sources[sourceKey]
		for provider := range providers {
			providerKey := fmt.Sprintf("providers/%s.tf", provider)
			previousChecksum, ok := providerSource.PreviousChecksums[providerKey]
			if !ok {
				slog.Debug(fmt.Sprintf("Provider %s not found in previous checksums", provider))
				changed = append(changed, provider)
				continue
			}
			currentChecksum, ok := providerSource.CurrentChecksums[providerKey]
			if !ok {
				slog.Debug(fmt.Sprintf("Provider %s not found in current checksums", provider))
				changed = append(changed, provider)
				continue
			}
			if !bytes.Equal(previousChecksum, currentChecksum) {
				slog.Debug(fmt.Sprintf("Provider %s has changed, previous %s, current %s", provider,
					hex.EncodeToString(previousChecksum), hex.EncodeToString(currentChecksum)))
				changed = append(changed, provider)
			}
		}
	}
	return changed
}

func (u *updater) getChangedModules(step model.Step) []string {
	changed := make([]string, 0)
	if step.Modules == nil {
		return changed
	}
	for _, module := range step.Modules {
		if util.IsClientModule(module) {
			continue
		}
		moduleSource := u.getModuleSource(module.Source)
		if moduleSource.PreviousChecksums == nil || moduleSource.CurrentChecksums == nil {
			slog.Debug(fmt.Sprintf("Module %s source is missing checksums", module.Name))
			changed = append(changed, module.Name)
			continue
		}
		moduleKey := getModulePath(step.Type, module.Source)
		previousChecksum, ok := moduleSource.PreviousChecksums[moduleKey]
		if !ok {
			slog.Debug(fmt.Sprintf("Module %s not found in previous checksums", module.Name))
			changed = append(changed, module.Name)
			continue
		}
		currentChecksum, ok := moduleSource.CurrentChecksums[moduleKey]
		if !ok {
			slog.Debug(fmt.Sprintf("Module %s not found in current checksums", module.Name))
			changed = append(changed, module.Name)
			continue
		}
		if !bytes.Equal(previousChecksum, currentChecksum) {
			slog.Debug(fmt.Sprintf("Module %s has changed, previous %s, current %s", module.Name,
				hex.EncodeToString(previousChecksum), hex.EncodeToString(currentChecksum)))
			changed = append(changed, module.Name)
		}
	}
	return changed
}

func (u *updater) getChangedStepModules(step model.Step) []string {
	changed := make([]string, 0)
	if step.Modules == nil {
		return changed
	}
	previousChecksums, exists := u.stepChecksums.PreviousChecksums[step.Name]
	if !exists {
		slog.Debug(fmt.Sprintf("Step %s is missing previous checksums", step.Name))
		for _, module := range step.Modules {
			changed = append(changed, module.Name)
		}
		return changed
	}
	currentChecksums, exists := u.stepChecksums.CurrentChecksums[step.Name]
	if !exists {
		slog.Debug(fmt.Sprintf("Step %s is missing current checksums", step.Name))
		for _, module := range step.Modules {
			changed = append(changed, module.Name)
		}
		return changed
	}
	for _, module := range step.Modules {
		if util.IsClientModule(module) {
			changed = append(changed, module.Name)
		}
		previous := previousChecksums.ModuleChecksums[module.Name]
		current := currentChecksums.ModuleChecksums[module.Name]
		if !bytes.Equal(previous, current) {
			changed = append(changed, module.Name)
			slog.Debug(fmt.Sprintf("Module %s inputs have changed, previous %s, current %s", module.Name,
				hex.EncodeToString(previous), hex.EncodeToString(current)))

		}
	}
	return changed
}

func (u *updater) getChangedStepFiles(step model.Step) []string {
	changed := make([]string, 0)
	if step.Files == nil {
		return changed
	}
	previousChecksums, exists := u.stepChecksums.PreviousChecksums[step.Name]
	if !exists {
		slog.Debug(fmt.Sprintf("Step %s is missing previous checksums", step.Name))
		for _, file := range step.Files {
			changed = append(changed, file.Name)
		}
		return changed
	}
	currentChecksums, exists := u.stepChecksums.CurrentChecksums[step.Name]
	if !exists {
		slog.Debug(fmt.Sprintf("Step %s is missing current checksums", step.Name))
		for _, file := range step.Files {
			changed = append(changed, file.Name)
		}
		return changed
	}
	for name, file := range currentChecksums.FileChecksums {
		previous := previousChecksums.FileChecksums[name]
		if !bytes.Equal(previous, file) {
			changed = append(changed, name)
			slog.Debug(fmt.Sprintf("File %s has changed, previous %s, current %s", name, string(previous),
				string(file)))
		}
	}
	return changed
}

func (u *updater) appliedVersionMatchesRelease(step model.Step, stepState model.StateStep, index int) bool {
	for _, moduleState := range stepState.Modules {
		if moduleState.Type != nil && *moduleState.Type == model.ModuleTypeCustom {
			continue
		}
		if moduleState.AppliedVersion == nil {
			return false
		}
		module := getModule(moduleState.Name, step.Modules)
		if module == nil {
			return false
		}
		moduleSource := u.getModuleSource(module.Source)
		if moduleSource.ForcedVersion != "" {
			return true // Always allow parallel execution for forced versions
		}
		release := moduleSource.Releases[util.MinInt(index, len(moduleSource.Releases)-1)].Original()
		if *moduleState.AppliedVersion != release {
			return false
		}
	}
	return true
}

func (u *updater) executePipeline(firstRun bool, step model.Step, stepState *model.StateStep, index int, files map[string]model.File) error {
	log.Printf("Applying release for step %s\n", step.Name)
	autoApprove := getAutoApprove(*stepState)
	var err error
	if u.pipelineFlags.Type == string(common.PipelineTypeLocal) {
		err = u.localPipeline.executeLocalPipeline(step, autoApprove, u.getStepAuthSources(step), u.getManualApproval(step),
			u.applyingCallback(stepState))
	} else if firstRun {
		err = u.createExecuteStepPipelines(step, stepState, autoApprove, index)
	} else {
		err = u.executeStepPipelines(step, stepState, autoApprove, index)
	}
	if err != nil {
		u.postCallback(model.ApplyStatusFailure, *stepState, err)
		return err
	}
	log.Printf("release applied successfully for step %s\n", step.Name)
	err = u.putAppliedStateFile(stepState, step, model.ApplyStatusSuccess, index)
	if err == nil {
		u.updateDestinationsApplyFiles(step, files)
	}
	return err
}

func (u *updater) getStepState(step model.Step) (*model.StateStep, error) {
	stepState := GetStepState(u.state, step.Name)
	if stepState == nil {
		return nil, fmt.Errorf("failed to get state for step %s", step.Name)
	}
	return stepState, nil
}

func (u *updater) updateCertFiles(stepName string) error {
	folder := fmt.Sprintf("steps/%s-%s", u.resources.GetCloudPrefix(), stepName)
	if len(u.config.Certs) == 0 {
		return removeFolder(u.resources.GetBucket(), fmt.Sprintf("%s/%s", folder, certsFolder))
	}
	allFiles := model.NewSet[string]()
	for _, file := range u.config.Certs {
		filePath := fmt.Sprintf("%s/%s", folder, file.Name)
		err := u.resources.GetBucket().PutFile(filePath, file.Content)
		if err != nil {
			return err
		}
		allFiles.Add(filePath)
	}
	bucketFiles, err := u.resources.GetBucket().ListFolderFiles(fmt.Sprintf("%s/%s", folder, certsFolder))
	if err != nil {
		return fmt.Errorf("failed to list folder allFiles: %w", err)
	}
	for _, bucketFile := range bucketFiles {
		if allFiles.Contains(bucketFile) {
			continue
		}
		err = u.resources.GetBucket().DeleteFile(bucketFile)
		if err != nil {
			return fmt.Errorf("failed to delete file %s: %w", bucketFile, err)
		}
	}
	return nil
}

func (u *updater) updateStepChecksums(step model.Step, files map[string]model.File) {
	sums, exists := u.stepChecksums.CurrentChecksums[step.Name]
	if exists {
		u.stepChecksums.PreviousChecksums[step.Name] = sums
	}
	moduleChecksums := make(map[string][]byte)
	for _, module := range step.Modules {
		moduleChecksums[module.Name] = module.InputsChecksum
	}
	fileChecksums := make(map[string][]byte)
	for _, file := range step.Files {
		fileChecksums[file.Name] = file.Checksum
	}
	for _, file := range files {
		if file.Checksum == nil {
			continue
		}
		fileChecksums[file.Name] = file.Checksum
	}
	stepChecksum := model.StepChecksums{
		ModuleChecksums: moduleChecksums,
		FileChecksums:   fileChecksums,
	}
	u.stepChecksums.CurrentChecksums[step.Name] = stepChecksum
}

func (u *updater) updateStepFiles(step model.Step, moduleVersions map[string]model.ModuleVersion, index int) (bool, map[model.SourceKey]model.Set[string], map[string]model.File, error) {
	switch step.Type {
	case model.StepTypeTerraform:
		return u.updateTerraformFiles(step, moduleVersions, index)
	case model.StepTypeArgoCD:
		execute, files, err := u.updateArgoCDFiles(step, moduleVersions)
		return execute, nil, files, err
	default:
		return false, nil, nil, fmt.Errorf("step type %s not supported", step.Type)
	}
}

func (u *updater) createExecuteStepPipelines(step model.Step, stepState *model.StateStep, autoApprove bool, index int) error {
	bucket := u.resources.GetBucket()
	repoMetadata, err := bucket.GetRepoMetadata()
	if err != nil {
		return err
	}

	stepName := fmt.Sprintf("%s-%s", u.resources.GetCloudPrefix(), step.Name)

	vpcConfig := u.getVpcConfig(step)
	imageVersion, imageSource, err := u.getBaseImage(step, index)
	if err != nil {
		return err
	}
	sources := u.getStepAuthSources(step)
	err = u.resources.GetBuilder().CreateProject(stepName, repoMetadata.URL, stepName, step, imageVersion, imageSource,
		vpcConfig, sources)
	if err != nil {
		return fmt.Errorf("failed to create %s: %w", u.resources.GetProjectService(), err)
	}
	return u.createExecutePipelines(stepName, stepName, step, stepState, autoApprove, bucket, sources)
}

func (u *updater) getVpcConfig(step model.Step) *model.VpcConfig {
	if u.pipelineFlags.Type == string(common.PipelineTypeLocal) {
		return nil
	}
	if !*step.Vpc.Attach {
		return nil
	}
	return toVpcConfig(step.Vpc)
}

func toVpcConfig(vpc model.VPC) *model.VpcConfig {
	return &model.VpcConfig{
		VpcId:            &vpc.Id,
		Subnets:          util.ToList(vpc.SubnetIds),
		SecurityGroupIds: util.ToList(vpc.SecurityGroupIds),
	}
}

func (u *updater) createExecutePipelines(projectName string, stepName string, step model.Step, stepState *model.StateStep, autoApprove bool, bucket model.Bucket, authSources map[string]model.SourceAuth) error {
	executionId, err := u.resources.GetPipeline().CreatePipeline(projectName, stepName, step, bucket, authSources)
	if err != nil {
		return fmt.Errorf("failed to create pipeline %s: %w", projectName, err)
	}
	err = u.resources.GetPipeline().WaitPipelineExecution(projectName, projectName, executionId, autoApprove, step,
		u.getManualApproval(step), u.applyingCallback(stepState))
	if err != nil {
		return fmt.Errorf("failed to wait for pipeline %s execution: %w", projectName, err)
	}
	return nil
}

func (u *updater) getManualApproval(step model.Step) model.ManualApprove {
	if step.Approve != "" {
		return ""
	}
	if step.RunApprove == "" && step.UpdateApprove == "" {
		return ""
	}
	if u.cmd == common.RunCommand {
		if step.RunApprove == "" {
			return model.ManualApproveChanges
		}
		return step.RunApprove
	} else {
		if step.UpdateApprove == "" {
			return model.ManualApproveRemoves
		}
		return step.UpdateApprove
	}
}

func (u *updater) getStepAuthSources(step model.Step) map[string]model.SourceAuth {
	authSources := make(map[string]model.SourceAuth)
	for _, module := range step.Modules {
		if util.IsClientModule(module) {
			continue
		}
		moduleSource := u.getModuleSource(module.Source)
		if moduleSource.Auth.Username == "" {
			continue
		}
		authSources[moduleSource.URL] = moduleSource.Auth
	}
	return authSources
}

func (u *updater) executeStepPipelines(step model.Step, stepState *model.StateStep, autoApprove bool, index int) error {
	stepName := fmt.Sprintf("%s-%s", u.resources.GetCloudPrefix(), step.Name)
	vpcConfig := u.getVpcConfig(step)
	imageVersion, imageSource, err := u.getBaseImage(step, index)
	if err != nil {
		return err
	}
	bucket := u.resources.GetBucket()
	repoMetadata, err := bucket.GetRepoMetadata()
	if err != nil {
		return err
	}
	sources := u.getStepAuthSources(step)
	err = u.resources.GetBuilder().UpdateProject(stepName, repoMetadata.URL, stepName, step, imageVersion, imageSource,
		vpcConfig, sources)
	if err != nil {
		return err
	}
	err = u.updatePipelines(stepName, step, repoMetadata.Name)
	if err != nil {
		return err
	}
	executionId, err := u.resources.GetPipeline().StartPipelineExecution(stepName, stepName, step, repoMetadata.Name)
	if err != nil {
		return fmt.Errorf("failed to start pipeline %s execution: %w", stepName, err)
	}
	return u.resources.GetPipeline().WaitPipelineExecution(stepName, stepName, executionId, autoApprove, step,
		u.getManualApproval(step), u.applyingCallback(stepState))
}

func getAutoApprove(state model.StateStep) bool {
	for _, module := range state.Modules {
		if !module.AutoApprove {
			return false
		}
	}
	return true
}

func getSourceReleases(steps []model.Step, source *model.Source, state *model.State) (*version.Version, []*version.Version, error) {
	sourceClient, ok := source.Storage.(model.SourceRepository)
	if !ok {
		return nil, nil, fmt.Errorf("source %s storage does not support release enumeration", source.URL)
	}
	oldestVersion, err := getOldestVersion(steps, source, state)
	if err != nil {
		return nil, nil, err
	}
	if oldestVersion == StableVersion || oldestVersion == source.StableVersion.Original() {
		latestRelease := source.StableVersion
		log.Printf("Latest release for %s is %s\n", source.URL, latestRelease.Original())
		return latestRelease, []*version.Version{latestRelease}, nil
	}
	oldestRelease, err := sourceClient.GetRelease(getFormattedVersionString(oldestVersion))
	if err != nil {
		return nil, nil, fmt.Errorf("failed to get oldest release %s: %w", oldestVersion, err)
	}
	log.Printf("Oldest module version for %s is %s\n", source.URL, oldestRelease.Original())

	newestVersion, err := getNewestVersion(steps, source)
	if err != nil {
		return nil, nil, err
	}
	var newestRelease *version.Version
	if newestVersion != StableVersion {
		newestRelease, err = sourceClient.GetRelease(getFormattedVersionString(newestVersion))
		if err != nil {
			return nil, nil, fmt.Errorf("failed to get newest release %s: %w", oldestVersion, err)
		}
		log.Printf("Newest module version for %s is %s\n", source.URL, newestRelease.Original())
	}

	releases, err := sourceClient.GetReleases(oldestRelease, newestRelease)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to get newer releases: %w", err)
	}
	return releases[len(releases)-1], releases, nil
}

func getOldestVersion(steps []model.Step, source *model.Source, state *model.State) (string, error) {
	oldestVersion := source.Version.Original()
	var err error
	for _, step := range steps {
		stepState := GetStepState(state, step.Name)
		for _, module := range step.Modules {
			if util.IsClientModule(module) || !source.Modules.Contains(module.Source) {
				continue
			}
			oldestVersion, err = getOlderVersion(oldestVersion, module.Version)
			if err != nil {
				return "", err
			}
			if stepState == nil {
				continue
			}
			moduleState := GetModuleState(stepState, module.Name)
			if moduleState == nil {
				continue
			}
			if moduleState.Source != source.URL {
				continue
			}
			moduleStateVersion := ""
			if moduleState.AppliedVersion != nil {
				moduleStateVersion = *moduleState.AppliedVersion
			} else if moduleState.Version != "" {
				moduleStateVersion = moduleState.Version
			}
			oldestVersion, err = getOlderVersion(oldestVersion, moduleStateVersion)
			if err != nil {
				return "", err
			}
		}
	}
	return oldestVersion, nil
}

func getOlderVersion(oldestVersion string, compareVersion string) (string, error) {
	if compareVersion == "" || oldestVersion != StableVersion && compareVersion == StableVersion ||
		oldestVersion == StableVersion && compareVersion == StableVersion {
		return oldestVersion, nil
	} else if oldestVersion == StableVersion {
		return compareVersion, nil
	}
	version1, err := version.NewVersion(oldestVersion)
	if err != nil {
		return "", fmt.Errorf("failed to parse version %s: %w", oldestVersion, err)
	}
	version2, err := version.NewVersion(compareVersion)
	if err != nil {
		return "", fmt.Errorf("failed to parse version %s: %w", compareVersion, err)
	}
	if version1.LessThan(version2) {
		return oldestVersion, nil
	} else {
		return compareVersion, nil
	}
}

func getNewestVersion(steps []model.Step, source *model.Source) (string, error) {
	newestVersion := ""
	var err error
	for _, step := range steps {
		for _, module := range step.Modules {
			if util.IsClientModule(module) || !source.Modules.Contains(module.Source) {
				continue
			}
			if module.Version == StableVersion {
				return StableVersion, nil
			}
			moduleVersion := module.Version
			if moduleVersion == "" {
				moduleVersion = source.Version.Original()
			}
			newestVersion, err = getNewerVersion(newestVersion, moduleVersion)
			if err != nil {
				return "", err
			}
		}
	}
	return newestVersion, nil
}

func getNewerVersion(newestVersion string, moduleVersion string) (string, error) {
	if newestVersion == "" {
		return moduleVersion, nil
	}
	version1, err := version.NewVersion(newestVersion)
	if err != nil {
		return "", fmt.Errorf("failed to parse version %s: %w", newestVersion, err)
	}
	version2, err := version.NewVersion(moduleVersion)
	if err != nil {
		return "", fmt.Errorf("failed to parse version %s: %w", moduleVersion, err)
	}
	if version1.GreaterThan(version2) {
		return newestVersion, nil
	} else {
		return moduleVersion, nil
	}
}

func (u *updater) updateTerraformFiles(step model.Step, moduleVersions map[string]model.ModuleVersion, index int) (bool, map[model.SourceKey]model.Set[string], map[string]model.File, error) {
	files := make(map[string]model.File)
	mainPath, mainFile, err := u.createBackendConf(fmt.Sprintf("%s-%s", u.resources.GetCloudPrefix(), step.Name), u.resources.GetBucket())
	if err != nil {
		return false, nil, nil, err
	}
	files[mainPath] = model.File{Content: mainFile}
	changed, mainPath, mainBytes, err := u.createTerraformMain(step, moduleVersions)
	if err != nil {
		return false, nil, nil, err
	}
	files[mainPath] = model.File{Content: mainBytes}
	err = u.updateIncludedStepFiles(step, ReservedTFFiles, model.NewSet(terraformCache, certsFolder), files)
	if err != nil {
		return false, nil, nil, err
	}
	if len(moduleVersions) == 0 {
		return false, nil, nil, errors.New("no module versions found")
	}
	sourceVersions, err := u.getSourceVersions(step, moduleVersions, index)
	if err != nil {
		return false, nil, nil, err
	}
	provider, providers, err := u.terraform.GetTerraformProvider(step, moduleVersions, sourceVersions)
	if err != nil {
		return false, nil, nil, fmt.Errorf("failed to create OpenTofu provider: %w", err)
	}
	modifiedProvider, delayedKeyTypes, err := u.replaceStringValues(step, string(provider), index, make(paramCache))
	if err != nil {
		return false, nil, nil, fmt.Errorf("failed to replace provider values: %w", err)
	}
	providerChecksum := util.CalculateHash([]byte(modifiedProvider))
	modifiedProvider, err = u.replaceDelayedStringValues(step, modifiedProvider, index, make(paramCache), delayedKeyTypes)
	if err != nil {
		return false, nil, nil, fmt.Errorf("failed to replace delayed provider values: %w", err)
	}
	providerFile := fmt.Sprintf("steps/%s-%s/provider.tf", u.resources.GetCloudPrefix(), step.Name)
	files[providerFile] = model.File{Content: []byte(modifiedProvider), Checksum: providerChecksum}
	err = u.resources.GetBucket().PutFile(providerFile, []byte(modifiedProvider))
	return changed || len(step.Files) > 0, providers, files, err
}

func (u *updater) getSourceVersions(step model.Step, moduleVersions map[string]model.ModuleVersion, index int) (map[model.SourceKey]string, error) {
	sourceVersions := make(map[model.SourceKey]string)
	for _, module := range step.Modules {
		if util.IsClientModule(module) {
			continue
		}
		source := moduleVersions[module.Name].Source
		moduleVersion, err := version.NewVersion(moduleVersions[module.Name].Version)
		if err != nil {
			continue
		}
		if sourceVersions[source] == "" {
			sourceVersions[source] = moduleVersion.Original()
		}
		sourceVersion, err := version.NewVersion(sourceVersions[source])
		if err != nil {
			continue
		}
		if moduleVersion.GreaterThan(sourceVersion) {
			sourceVersions[source] = moduleVersion.Original()
		}
	}
	for key, source := range u.sources {
		if source.ForcedVersion != "" {
			sourceVersions[key] = source.ForcedVersion
			continue
		}
		_, exists := sourceVersions[key]
		if exists {
			continue
		}
		sourceVersions[key] = source.Releases[util.MinInt(index, len(source.Releases)-1)].Original()
	}
	return sourceVersions, nil
}

func (u *updater) updateArgoCDFiles(step model.Step, moduleVersions map[string]model.ModuleVersion) (bool, map[string]model.File, error) {
	executePipeline := false
	files := make(map[string]model.File)
	for _, module := range step.Modules {
		moduleVersion, found := moduleVersions[module.Name]
		if !found {
			return false, nil, fmt.Errorf("module %s version not found", module.Name)
		}
		inputs := module.Inputs
		if len(inputs) == 0 {
			inputs = make(map[string]any)
		}
		prefix := fmt.Sprintf("%s-%s-%s", u.resources.GetCloudPrefix(), step.Name, module.Name)
		err := util.SetChildStringValue(inputs, prefix, false, "global", "prefix")
		if err != nil {
			return false, nil, fmt.Errorf("failed to set prefix: %w", err)
		}
		inputBytes, err := getModuleInputBytes(inputs)
		if err != nil {
			return false, nil, err
		}
		executePipeline = true
		filePath, file, err := u.createArgoCDApp(module, step, moduleVersion.Version, inputBytes)
		if err != nil {
			return false, nil, err
		}
		files[filePath] = model.File{Content: file}
	}
	err := u.updateIncludedStepFiles(step, ReservedAppsFiles, model.NewSet(certsFolder), files)
	return executePipeline, files, err
}

func getModuleInputBytes(inputs map[string]any) ([]byte, error) {
	if len(inputs) == 0 {
		return []byte{}, nil
	}
	inputBytes, err := yaml.Marshal(inputs)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal inputs: %w", err)
	}
	return inputBytes, nil
}

func (u *updater) createBackendConf(path string, bucket model.Bucket) (string, []byte, error) {
	key := fmt.Sprintf("%s/terraform.tfstate", path)
	backendConfig := u.resources.GetBackendConfigVars(key)
	confBytes, err := util.CreateKeyValuePairs(backendConfig, "", "")
	if err != nil {
		return "", nil, fmt.Errorf("failed to convert backend config values: %w", err)
	}
	filePath := fmt.Sprintf("steps/%s/backend.conf", path)
	return filePath, confBytes, bucket.PutFile(filePath, confBytes)
}

func (u *updater) putStateFileOrDie() error {
	err := u.putStateFile()
	if err != nil {
		if !errors.Is(err, context.Canceled) {
			state, _ := yaml.Marshal(u.state)
			if state != nil {
				log.Println(string(state))
				log.Println("Update the state file manually to avoid reapplying steps")
			}
		}
		return fmt.Errorf("failed to put state file: %w", err)
	}
	return nil
}

func (u *updater) putStateFile() error {
	stateBytes, err := yaml.Marshal(u.state)
	if err != nil {
		return fmt.Errorf("failed to marshal state: %w", err)
	}
	return u.resources.GetBucket().PutFile(StateFile, stateBytes)
}

func (u *updater) putAppliedStateFile(stepState *model.StateStep, step model.Step, status model.ApplyStatus, index int) error {
	u.stateLock.Lock()
	defer u.stateLock.Unlock()

	stepState.AppliedAt = time.Now().UTC()
	for _, module := range stepState.Modules {
		module.AppliedVersion = new(module.Version)
	}
	if u.manager == nil || !u.manager.HasNotifier(model.MessageTypeProgress) {
		return u.putStateFile()
	}
	u.postCallBackWithMetadata(stepState, step, status, index)
	return u.putStateFile()
}

func (u *updater) postCallBackWithMetadata(stepState *model.StateStep, step model.Step, status model.ApplyStatus, index int) {
	modifiedStep, err := u.replaceStepMetadataValues(step, index)
	if err == nil {
		u.postCallbackWithStep(status, *stepState, &modifiedStep, nil)
	} else {
		slog.Error(common.PrefixError(fmt.Errorf("error replacing step %s metadata values: %v", step.Name, err)))
	}
}

func (u *updater) applyingCallback(stepState *model.StateStep) func() {
	return func() {
		u.postCallback(model.ApplyStatusApplying, *stepState, nil)
	}
}

func (u *updater) postCallback(status model.ApplyStatus, stepState model.StateStep, err error) {
	u.postCallbackWithStep(status, stepState, nil, err)
}

func (u *updater) postCallbackWithStep(status model.ApplyStatus, stepState model.StateStep, step *model.Step, err error) {
	if u.manager == nil || !u.manager.HasNotifier(model.MessageTypeProgress) {
		return
	}
	slog.Debug(fmt.Sprintf("Notifying step %s status '%s'", stepState.Name, status))
	u.manager.StepState(status, stepState, step, err)
}

func (u *updater) createTerraformMain(step model.Step, moduleVersions map[string]model.ModuleVersion) (bool, string, []byte, error) {
	file := hclwrite.NewEmptyFile()
	body := file.Body()
	changed := false
	for _, module := range step.Modules {
		moduleVersion, found := moduleVersions[module.Name]
		if !found {
			return false, "", nil, fmt.Errorf("module %s version not found", module.Name)
		}
		if moduleVersion.Changed {
			changed = true
		}
		source, err := u.getProxySource(moduleVersion.Source.URL, step)
		if err != nil {
			return false, "", nil, err
		}
		ociVersion, err := u.getOCIModuleVersion(moduleVersion.Source, module.Source, moduleVersion.Version)
		if err != nil {
			return false, "", nil, err
		}
		err = u.terraform.AddModule(u.resources.GetCloudPrefix(), body, step, module, moduleVersion, source, ociVersion)
		if err != nil {
			return false, "", nil, err
		}
		body.AppendNewline()
	}
	filePath := fmt.Sprintf("steps/%s-%s/main.tf", u.resources.GetCloudPrefix(), step.Name)
	fileBytes := file.Bytes()
	err := u.resources.GetBucket().PutFile(filePath, fileBytes)
	return changed, filePath, fileBytes, err
}

func (u *updater) createArgoCDApp(module model.Module, step model.Step, moduleVersion string, values []byte) (string, []byte, error) {
	moduleSource := u.getModuleSource(module.Source)
	source, err := u.getProxySource(moduleSource.URL, step)
	if err != nil {
		return "", nil, fmt.Errorf("failed to resolve OCI proxy source: %w", err)
	}
	ociVersion, err := u.getOCIModuleVersion(u.moduleSources[module.Source], fmt.Sprintf("k8s/%s", module.Source), moduleVersion)
	if err != nil {
		return "", nil, err
	}
	appBytes, err := u.argocd.GetApplicationFile(moduleSource.Storage, module, source, moduleVersion, ociVersion, values)
	if err != nil {
		return "", nil, fmt.Errorf("failed to create application file: %w", err)
	}
	filePath := fmt.Sprintf("steps/%s-%s/%s.yaml", u.resources.GetCloudPrefix(), step.Name, module.Name)
	return filePath, appBytes, u.resources.GetBucket().PutFile(filePath, appBytes)
}

// getProxySource keeps the oci scheme prefix intact so ArgoCD can still apply
// its OCI-specific logic to the returned source. Modules in the same step as the
// proxy itself are left unproxied, so a broken proxy can't fail its own step and
// prevent self-healing.
func (u *updater) getProxySource(source string, step model.Step) (string, error) {
	if !u.config.UseOCIProxy || !util.IsOCISource(source) {
		return source, nil
	}
	proxyStep, _ := getModuleByType(u.config, u.proxyModuleType())
	if proxyStep == nil || proxyStep.Name == step.Name {
		return source, nil
	}
	registry, err := u.getProxyRegistry(util.TrimOCIScheme(source))
	if err != nil {
		return "", err
	}
	if registry == "" {
		return source, nil
	}
	return replaceOCIRegistry(source, registry), nil
}

func (u *updater) proxyModuleType() string {
	if u.resources.GetProviderType() == model.GCLOUD {
		return "gar-proxy"
	} else if u.resources.GetProviderType() == model.ORACLE {
		return "ocir-proxy"
	} else if u.resources.GetProviderType() == model.AZURE {
		return "acr-proxy"
	}
	return "ecr-proxy"
}

// getProxyRegistry expects a bare (scheme-trimmed) OCI source. An empty string
// is a valid cached result meaning "no proxy applies".
func (u *updater) getProxyRegistry(source string) (string, error) {
	if val, ok := u.proxyRegistries.Load(source); ok {
		return val.(string), nil
	}
	registry, err, _ := u.proxyGroup.Do(source, func() (any, error) {
		if val, ok := u.proxyRegistries.Load(source); ok {
			return val.(string), nil
		}
		registry, err := u.resolveProxyRegistry(source)
		if err != nil {
			return nil, err
		}
		u.proxyRegistries.Store(source, registry)
		return registry, nil
	})
	if err != nil {
		return "", err
	}
	return registry.(string), nil
}

func (u *updater) resolveProxyRegistry(source string) (string, error) {
	isGHCRSource := util.IsGHCRSource(source)
	if !util.IsPublicECRSource(source) && !isGHCRSource {
		return "", nil
	}
	step, module := getModuleByType(u.config, u.proxyModuleType())
	if step == nil || module == nil {
		return "", nil
	}
	outputs, err := getModuleOutputs(*step, u.resources.GetCloudPrefix(), u.resources.GetBucket())
	if err != nil {
		return "", err
	}
	outputName := "ecr_registry"
	if isGHCRSource {
		outputName = "ghcr_registry"
	}
	return util.GetOutputStringValue(outputs, fmt.Sprintf("%s__%s", module.Name, outputName))
}

func replaceOCIRegistry(source, newRegistry string) string {
	newRegistry = strings.Trim(strings.TrimSpace(newRegistry), "/")
	prefix := ""
	for _, p := range []string{"oci://", "oci:", "oci@"} {
		if strings.HasPrefix(source, p) {
			prefix = p
			source = source[len(p):]
			break
		}
	}
	parts := strings.SplitN(strings.TrimSuffix(source, "/"), "/", 2)
	if len(parts) == 1 {
		return prefix + newRegistry
	}
	return prefix + newRegistry + "/" + parts[1]
}

// getOCIModuleVersion returns the reference to embed in a module's OCI source:
// the module's sha256 digest when digest mode applies and resolves, otherwise
// the release unchanged. Digest mode is on when the config source opts in with
// use_oci_digests or when the release is already a digest. The release stays the
// version used for storage lookups (outputs.tf, argo-apps.yaml); only the
// emitted reference switches to a digest.
func (u *updater) getOCIModuleVersion(sourceKey model.SourceKey, moduleSourcePath, release string) (string, error) {
	if !util.IsOCISource(sourceKey.URL) {
		return release, nil
	}
	source := u.sources[sourceKey]
	if source == nil {
		return release, nil
	}
	if !source.UseOCIDigests && !util.IsOCIDigest(release) {
		return release, nil
	}
	manifest, err := u.getOCIManifest(sourceKey, release)
	if err != nil {
		return "", err
	}
	if module, ok := manifest.GetModule(moduleSourcePath); ok {
		if digest := moduleDigest(module, sourceKey.URL); digest != "" {
			return digest, nil
		}
	}
	// No digest for this module in its own registry. Fall back to the release; a
	// wrong reference fails at apply and the user clears the image to recover.
	slog.Warn(common.PrefixWarning(fmt.Sprintf("no OCI digest for module %s in %s, using %s",
		moduleSourcePath, sourceKey, release)))
	return release, nil
}

// moduleDigest returns the module's package digest for the source's own
// registry, matched first by the ecr/ghcr label, then by the registry whose
// repository host equals the source host (so custom mirrors that publish their
// own repository URL resolve too). It never returns a different registry's
// digest.
func moduleDigest(module model.OCIManifestModule, sourceURL string) string {
	if registry := ociRegistryKind(sourceURL); registry != "" {
		if ref, ok := module.Registries[registry]; ok && ref.Package != "" {
			return ref.Package
		}
	}
	host := ociHost(sourceURL)
	for _, ref := range module.Registries {
		if ref.Package != "" && ociHost(ref.Repository) == host {
			return ref.Package
		}
	}
	return ""
}

func ociRegistryKind(source string) string {
	trimmed := util.TrimOCIScheme(source)
	switch {
	case util.IsPublicECRSource(trimmed):
		return "ecr"
	case util.IsGHCRSource(trimmed):
		return "ghcr"
	default:
		return ""
	}
}

func ociHost(ref string) string {
	trimmed := util.TrimOCIScheme(ref)
	if before, _, ok := strings.Cut(trimmed, "/"); ok {
		return before
	}
	return trimmed
}

// moduleSourceChanged reports whether a module's source moved in a way that
// should reset its applied version. Switching between infralib release sources
// (git <-> oci, or between them) preserves the version instead.
func moduleSourceChanged(previous, current string) bool {
	if previous == current {
		return false
	}
	return !isEntigoReleaseSource(previous) || !isEntigoReleaseSource(current)
}

func isEntigoReleaseSource(url string) bool {
	if util.GetSourceType(url) == model.SourceTypeOCI {
		trimmed := util.TrimOCIScheme(url)
		return trimmed == "public.ecr.aws/"+EntigoRepo || trimmed == "ghcr.io/"+EntigoRepo
	}
	return strings.Contains(url, EntigoSource)
}

// verifyIndexSignature validates the source's index image signature once per
// resolved image (deduped across steps/modules). The signer is derived from
// the source path (see oci.SignerRepositories); sources it cannot be derived
// for are skipped with a one-time warning.
func (u *updater) verifyIndexSignature(source *model.Source, release string) error {
	if !source.VerifySignature {
		return nil
	}
	signers := oci.SignerRepositories(util.TrimOCIScheme(source.URL))
	if util.GetSourceType(source.URL) != model.SourceTypeOCI || len(signers) == 0 {
		if _, loaded := u.verified.LoadOrStore("unverifiable:"+source.URL, struct{}{}); !loaded {
			slog.Warn(common.PrefixWarning(fmt.Sprintf("verify_signature is only supported for OCI sources with a <registry>/<org>/<name> path, skipping %s", source.URL)))
		}
		return nil
	}
	resolver, ok := source.Storage.(model.OCIImageResolver)
	if !ok {
		return fmt.Errorf("source %s does not support signature verification", source.URL)
	}
	image, err := resolver.GetImageReference(release)
	if err != nil {
		return err
	}
	if _, ok := u.verified.Load(image); ok {
		return nil
	}
	_, err, _ = u.verifyGroup.Do(image, func() (any, error) {
		if _, ok := u.verified.Load(image); ok {
			return nil, nil
		}
		if err := u.verifier.Verify(u.ctx, image, signers); err != nil {
			return nil, err
		}
		log.Printf("Verified OCI index image signature %s", image)
		u.verified.Store(image, struct{}{})
		return nil, nil
	})
	return err
}

// getOCIManifest parses manifest.json from the source's index for a release,
// caching per source+release.
func (u *updater) getOCIManifest(sourceKey model.SourceKey, release string) (*model.OCIManifest, error) {
	cacheKey := fmt.Sprintf("%s|%s", sourceKey, release)
	if val, ok := u.manifests.Load(cacheKey); ok {
		return val.(*model.OCIManifest), nil
	}
	result, err, _ := u.manifestGroup.Do(cacheKey, func() (any, error) {
		if val, ok := u.manifests.Load(cacheKey); ok {
			return val, nil
		}
		source := u.sources[sourceKey]
		if source == nil {
			return nil, fmt.Errorf("source %s not found", sourceKey)
		}
		data, err := source.Storage.GetFile(ociManifestFile, release)
		if err != nil {
			return nil, fmt.Errorf("failed to read OCI manifest for %s@%s: %w", sourceKey, release, err)
		}
		var manifest model.OCIManifest
		if err := json.Unmarshal(data, &manifest); err != nil {
			return nil, fmt.Errorf("failed to parse OCI manifest for %s@%s: %w", sourceKey, release, err)
		}
		u.manifests.Store(cacheKey, &manifest)
		return &manifest, nil
	})
	if err != nil {
		return nil, err
	}
	return result.(*model.OCIManifest), nil
}

func (u *updater) updateModuleVersions(step model.Step, stepState *model.StateStep, index int) (map[string]model.ModuleVersion, error) {
	u.stateLock.Lock()
	defer u.stateLock.Unlock()

	moduleVersions := make(map[string]model.ModuleVersion)
	for _, module := range step.Modules {
		moduleVersion, changed, err := u.getModuleVersion(module, stepState, index, step.Approve)
		if err != nil {
			return nil, err
		}
		if !util.IsClientModule(module) {
			source := u.getModuleSource(module.Source)
			if err = u.verifyIndexSignature(source, moduleVersion); err != nil {
				return nil, err
			}
			if changed {
				if err = moduleMustExist(source, step.Type, module, moduleVersion, getStableVersion(source)); err != nil {
					return nil, err
				}
			}
		}
		moduleVersions[module.Name] = model.ModuleVersion{
			Version: moduleVersion,
			Changed: changed,
			Source:  u.moduleSources[module.Source],
		}
	}
	err := u.putStateFile()
	if err != nil {
		return nil, err
	}
	return moduleVersions, nil
}

func (u *updater) getModuleVersion(module model.Module, stepState *model.StateStep, index int, approve model.Approve) (string, bool, error) {
	moduleVersion := module.Version
	moduleState, err := getModuleState(stepState, module)
	if err != nil {
		return "", false, err
	}
	moduleState.AutoApprove = getStepAutoApprove(approve)
	if util.IsClientModule(module) {
		moduleState.Version = module.Version
		return module.Version, true, nil
	}
	moduleSource := u.getModuleSource(module.Source)
	if moduleSource.ForcedVersion != "" {
		if moduleState.Source != moduleSource.URL {
			moduleState.Source = moduleSource.URL
			moduleState.AppliedVersion = nil
		}
		moduleState.Version = moduleSource.ForcedVersion
		return moduleSource.ForcedVersion, true, nil
	}
	var moduleSemver *version.Version
	switch moduleVersion {
	case "":
		moduleSemver = moduleSource.Version
	case StableVersion:
		moduleSemver = moduleSource.NewestVersion
	default:
		moduleSemver, err = version.NewVersion(moduleVersion)
		if err != nil {
			moduleSemver = moduleSource.NewestVersion
		}
	}
	if index > len(moduleSource.Releases)-1 {
		return getFormattedVersion(moduleSemver), false, nil
	}
	releaseTag := moduleSource.Releases[index]
	sourceChanged := moduleSourceChanged(moduleState.Source, moduleSource.URL)
	moduleState.Source = moduleSource.URL
	if moduleState.AppliedVersion == nil || sourceChanged {
		moduleState.AppliedVersion = nil
		if moduleSemver.GreaterThan(releaseTag) {
			moduleState.Version = getFormattedVersion(releaseTag)
			return getFormattedVersion(releaseTag), true, nil
		}
		moduleState.Version = getFormattedVersion(moduleSemver)
		return getFormattedVersion(moduleSemver), true, nil
	}
	var moduleStateSemver *version.Version
	moduleStateSemver, err = version.NewVersion(*moduleState.AppliedVersion)
	if err != nil {
		return "", false, fmt.Errorf("failed to parse module state applied version %s: %w", moduleVersion, err)
	}
	if moduleSemver.Equal(moduleStateSemver) && moduleSemver.LessThan(releaseTag) {
		return getFormattedVersion(moduleStateSemver), false, nil
	}
	if moduleStateSemver.GreaterThan(releaseTag) {
		return getFormattedVersion(moduleStateSemver), false, nil
	}
	moduleState.AutoApprove = getModuleAutoApprove(moduleStateSemver, releaseTag, approve)
	moduleState.Version = getFormattedVersion(releaseTag)
	return getFormattedVersion(releaseTag), true, nil
}

func getStepAutoApprove(approve model.Approve) bool {
	if approve == model.ApproveNever || approve == model.ApproveForce {
		return true
	}
	if approve == "" || approve == model.ApproveAlways || approve == model.ApproveReject {
		return false
	}
	return true
}

func getModuleAutoApprove(moduleVersion *version.Version, releaseTag *version.Version, approve model.Approve) bool {
	if approve == model.ApproveNever || approve == model.ApproveForce {
		return true
	}
	if approve == "" || approve == model.ApproveAlways || approve == model.ApproveReject {
		return false
	}
	releaseSegments := releaseTag.Segments()
	moduleSegments := moduleVersion.Segments()
	if approve == model.ApproveMajor {
		return moduleSegments[0] >= releaseSegments[0]
	}
	if approve == model.ApproveMinor {
		return moduleSegments[0] >= releaseSegments[0] && moduleSegments[1] >= releaseSegments[1]
	}
	return false
}

func (u *updater) getModuleSource(moduleSource string) *model.Source {
	sourceKey := u.moduleSources[moduleSource]
	return u.sources[sourceKey]
}

func (u *updater) updatePipelines(projectName string, step model.Step, bucket string) error {
	stepName := fmt.Sprintf("%s-%s", u.resources.GetCloudPrefix(), step.Name)
	sources := u.getStepAuthSources(step)
	err := u.resources.GetPipeline().UpdatePipeline(projectName, stepName, step, bucket, sources)
	if err != nil {
		return fmt.Errorf("failed to update pipeline %s: %w", projectName, err)
	}
	return nil
}

func (u *updater) getBaseImage(step model.Step, index int) (string, string, error) {
	imageSource := step.BaseImageSource
	if imageSource == "" {
		imageSource = u.config.BaseImageSource
	}
	imageVersion, err := u.getBaseImageVersion(step, index, imageSource)
	return imageVersion, imageSource, err
}

// getBaseImageVersion returns the image tag, or the image digest from the
// release manifest when the step's infralib release source uses OCI digests.
func (u *updater) getBaseImageVersion(step model.Step, index int, imageSource string) (string, error) {
	if step.BaseImageVersion != "" {
		return step.BaseImageVersion, nil
	}
	if u.config.BaseImageVersion != "" {
		return u.config.BaseImageVersion, nil
	}
	for _, module := range step.Modules {
		if util.IsClientModule(module) {
			continue
		}
		sourceKey := u.moduleSources[module.Source]
		source := u.sources[sourceKey]
		if !isEntigoReleaseSource(source.URL) {
			continue
		}
		release := source.ForcedVersion
		if release == "" {
			release = getFormattedVersion(source.Releases[util.MinInt(index, len(source.Releases)-1)])
		}
		if source.UseOCIDigests && util.IsOCISource(source.URL) && !util.IsVersionOlder(release, minDigestImageVersion) {
			digest, err := u.getBaseImageDigest(sourceKey, release, imageSource)
			if err != nil || digest != "" {
				return digest, err
			}
		}
		if source.ForcedVersion != "" {
			return model.LatestImageVersion, nil
		}
		return release, nil
	}
	return model.LatestImageVersion, nil
}

// getBaseImageDigest finds the base image in the release manifest and returns it
// as tag@digest (the tag is informational), or an empty string when the manifest
// has no matching image.
func (u *updater) getBaseImageDigest(sourceKey model.SourceKey, release, imageSource string) (string, error) {
	manifest, err := u.getOCIManifest(sourceKey, release)
	if err != nil {
		return "", err
	}
	repository := imageSource
	if repository == "" {
		repository = model.DefaultProjectImage(u.resources.GetProviderType())
	}
	if tag, digest := imageDigest(manifest.Images, repository); digest != "" {
		slog.Debug(fmt.Sprintf("Using base image %s %s (%s)", repository, tag, digest))
		if tag == "" {
			return digest, nil
		}
		return tag + "@" + digest, nil
	}
	slog.Warn(common.PrefixWarning(fmt.Sprintf("no OCI digest for image %s in %s@%s, using tag",
		repository, sourceKey, release)))
	return "", nil
}

func imageDigest(images []model.OCIManifestImage, repository string) (string, string) {
	repository = normalizeImageRepository(repository)
	for _, image := range images {
		for _, ref := range image.Registries {
			if ref.Digest != "" && normalizeImageRepository(ref.Repository) == repository {
				return image.Tag, ref.Digest
			}
		}
	}
	return "", ""
}

func normalizeImageRepository(repository string) string {
	repository = util.TrimOCIScheme(repository)
	for _, prefix := range []string{"docker.io/", "index.docker.io/", "registry-1.docker.io/"} {
		if after, ok := strings.CutPrefix(repository, prefix); ok {
			return after
		}
	}
	return repository
}

func (u *updater) updateChecksums(index int) error {
	modulePaths := u.getSourceModulePaths()
	for key, source := range u.sources {
		if index != 1 && len(source.Releases)-1 < index {
			continue
		}
		release := source.ForcedVersion
		if release == "" {
			if index >= len(source.Releases) {
				release = source.Releases[len(source.Releases)-1].Original()
			} else {
				release = source.Releases[index].Original()
			}
		}
		checksums, err := source.Storage.CalculateChecksums(release, modulePaths[key])
		if err != nil {
			return fmt.Errorf("failed to get checksums for %s: %s", source.URL, err)
		}
		source.CurrentChecksums = checksums
		u.sources[key] = source
	}
	return nil
}

func (u *updater) getSourceModulePaths() map[model.SourceKey]model.Set[string] {
	paths := make(map[model.SourceKey]model.Set[string])
	for _, step := range u.steps {
		for _, module := range step.Modules {
			if util.IsClientModule(module) {
				continue
			}
			key := u.moduleSources[module.Source]
			if paths[key] == nil {
				paths[key] = model.NewSet[string]()
			}
			paths[key].Add(getModulePath(step.Type, module.Source))
		}
	}
	return paths
}

func (u *updater) updateIncludedStepFiles(step model.Step, reservedFiles, excludedFolders model.Set[string], includedFiles map[string]model.File) error {
	files := model.Set[string]{}
	folder := fmt.Sprintf("steps/%s-%s", u.resources.GetCloudPrefix(), step.Name)
	for _, file := range step.Files {
		target := fmt.Sprintf("%s/%s", folder, file.Name)
		err := u.resources.GetBucket().PutFile(target, file.Content)
		if err != nil {
			return err
		}
		files.Add(target)
		includedFiles[target] = model.File{Content: file.Content}
	}
	folderFiles, err := u.resources.GetBucket().ListFolderFilesWithExclude(folder, excludedFolders)
	if err != nil {
		return err
	}
	for _, file := range folderFiles {
		relativeFile := strings.TrimPrefix(file, folder+"/")
		if reservedFiles.Contains(relativeFile) {
			continue
		}
		if !files.Contains(file) {
			err = u.resources.GetBucket().DeleteFile(file)
			if err != nil {
				return err
			}
		}
	}
	return nil
}

func (u *updater) processModules(step model.Step, moduleVersions map[string]model.ModuleVersion) (model.Step, error) {
	for i, module := range step.Modules {
		if util.IsClientModule(module) {
			continue
		}
		moduleVersion, found := moduleVersions[module.Name]
		if !found {
			return step, fmt.Errorf("module %s version not found", module.Name)
		}
		source := u.getModuleSource(module.Source)
		moduleSource := module.Source
		if step.Type == model.StepTypeArgoCD {
			moduleSource = fmt.Sprintf("k8s/%s", module.Source)
		}
		inputs, err := u.getModuleInputs(module, moduleSource, source, moduleVersion.Version)
		if err != nil {
			return step, err
		}
		step.Modules[i].Inputs = inputs
		metadata, err := u.getModuleMetadata(module, moduleSource, source, moduleVersion.Version)
		if err != nil {
			return step, err
		}
		step.Modules[i].Metadata = metadata
		values, err := u.getModuleValues(step.Type, module, moduleSource, source, moduleVersion.Version)
		if err != nil {
			return step, err
		}
		step.Modules[i].Values = values
	}
	return step, nil
}

func (u *updater) getModuleInputs(module model.Module, moduleSource string, source *model.Source, moduleVersion string) (map[string]any, error) {
	filePath := fmt.Sprintf("modules/%s/agent_input.yaml", moduleSource)
	defaultInputs, err := u.getModuleFileMapValues(filePath, source, moduleVersion)
	if err != nil {
		return nil, err
	}
	filePath = fmt.Sprintf("modules/%s/agent_input_%s.yaml", moduleSource, u.getProviderFileType())
	providerInputs, err := u.getModuleFileMapValues(filePath, source, moduleVersion)
	if err != nil {
		return nil, err
	}

	inputs, err := mergeMaps(defaultInputs, providerInputs)
	if err != nil {
		return nil, fmt.Errorf("failed to merge inputs: %w", err)
	}
	inputs, err = mergeMaps(inputs, module.ConfigInputs)
	if err != nil {
		return nil, fmt.Errorf("failed to merge inputs: %w", err)
	}
	return replaceModuleValues(module, inputs)
}

func (u *updater) getModuleFileMapValues(filePath string, moduleSource *model.Source, moduleVersion string) (map[string]any, error) {
	defaultInputsRaw, err := moduleSource.Storage.GetFile(filePath, moduleVersion)
	if err != nil {
		if _, ok := errors.AsType[model.NotFoundError](err); ok {
			return nil, nil
		}
		return nil, fmt.Errorf("failed to get module file %s: %w", filePath, err)
	}
	var defaultInputs map[string]any
	err = yaml.Unmarshal(defaultInputsRaw, &defaultInputs)
	if err != nil {
		return nil, fmt.Errorf("failed to unmarshal default inputs: %w", err)
	}
	return defaultInputs, nil
}

func (u *updater) getModuleMetadata(module model.Module, moduleSource string, source *model.Source, moduleVersion string) (map[string]string, error) {
	if u.manager == nil || !u.manager.HasNotifier(model.MessageTypeProgress) {
		return nil, nil
	}
	filePath := fmt.Sprintf("modules/%s/agent.yaml", moduleSource)
	metadataRaw, err := source.Storage.GetFile(filePath, moduleVersion)
	if err != nil {
		if _, ok := errors.AsType[model.NotFoundError](err); ok {
			slog.Debug(fmt.Sprintf("Module %s agent file not found", module.Name))
			return nil, nil
		}
		return nil, fmt.Errorf("failed to get module file %s: %w", filePath, err)
	}
	agentFile, err := model.UnmarshalAgentYaml(metadataRaw)
	if err != nil {
		return nil, fmt.Errorf("failed to unmarshal module %s agent: %w", module.Name, err)
	}
	switch v := agentFile.(type) {
	case model.V1Agent:
		return v.Metadata, nil
	default:
		return nil, fmt.Errorf("unsupported agent file version: %T", v)
	}
}

func (u *updater) getModuleValues(stepType model.StepType, module model.Module, moduleSource string, source *model.Source, moduleVersion string) (map[string]any, error) {
	if stepType != model.StepTypeArgoCD {
		return nil, nil
	}
	filePath := fmt.Sprintf("modules/%s/values.yaml", moduleSource)
	defaultValues, err := u.getModuleFileMapValues(filePath, source, moduleVersion)
	if err != nil {
		return nil, err
	}
	filePath = fmt.Sprintf("modules/%s/values-%s.yaml", moduleSource, u.getProviderFileType())
	providerValues, err := u.getModuleFileMapValues(filePath, source, moduleVersion)
	if err != nil {
		return nil, err
	}

	values, err := mergeMaps(defaultValues, providerValues)
	if err != nil {
		return nil, fmt.Errorf("failed to merge inputs: %w", err)
	}
	// values-images.yaml is the last value file of the generated Application, so it is merged last here too.
	filePath = fmt.Sprintf("modules/%s/values-images.yaml", moduleSource)
	imageValues, err := u.getModuleFileMapValues(filePath, source, moduleVersion)
	if err != nil {
		return nil, err
	}
	values, err = mergeMaps(values, imageValues)
	if err != nil {
		return nil, fmt.Errorf("failed to merge inputs: %w", err)
	}
	values, err = mergeMaps(values, module.ConfigInputs)
	if err != nil {
		return nil, fmt.Errorf("failed to merge inputs: %w", err)
	}
	return values, nil
}

func (u *updater) getProviderFileType() string {
	providerType := u.resources.GetProviderType()
	switch providerType {
	case model.AWS:
		providerType = "aws"
	case model.GCLOUD:
		providerType = "google"
	case model.ORACLE:
		providerType = "oracle"
	case model.AZURE:
		providerType = "azure"
	}
	return string(providerType)
}

func mergeMaps(baseInputs map[string]any, patchInputs map[string]any) (map[string]any, error) {
	if baseInputs != nil && patchInputs == nil {
		return baseInputs, nil
	} else if baseInputs == nil && patchInputs != nil {
		return patchInputs, nil
	} else if baseInputs == nil {
		return nil, nil
	}
	err := mergo.Merge(&baseInputs, patchInputs, mergo.WithOverride)
	if err != nil {
		return nil, err
	}
	return baseInputs, nil
}

func getFormattedVersion(version *version.Version) string {
	if version == nil {
		return ""
	}
	return getFormattedVersionString(version.Original())
}

func getFormattedVersionString(original string) string {
	if strings.HasPrefix(original, "v") {
		return original
	}
	return fmt.Sprintf("v%s", original)
}

func getModuleState(stepState *model.StateStep, module model.Module) (*model.StateModule, error) {
	moduleState := GetModuleState(stepState, module.Name)
	if moduleState == nil {
		return nil, fmt.Errorf("failed to get state for module %s", module.Name)
	}
	return moduleState, nil
}
