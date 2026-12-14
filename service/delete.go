package service

import (
	"context"
	"errors"
	"fmt"
	"log"
	"log/slog"
	"slices"

	"github.com/entigolabs/entigo-infralib-agent/common"
	"github.com/entigolabs/entigo-infralib-agent/model"
	"github.com/entigolabs/entigo-infralib-agent/util"
	"gopkg.in/yaml.v3"
)

type Deleter interface {
	Delete() error
	Destroy() error
}

type deleter struct {
	ctx                  context.Context
	flags                *common.Flags
	config               model.Config
	steps                []model.Step
	provider             model.CloudProvider
	resources            model.Resources
	deleteBucket         bool
	deleteServiceAccount bool
	deletePipelines      bool
	replaceErr           error
}

func NewDeleter(ctx context.Context, flags *common.Flags) (Deleter, error) {
	provider, err := GetCloudProvider(ctx, flags)
	if err != nil {
		return nil, err
	}
	resources, err := provider.GetResources()
	if err != nil {
		return nil, err
	}
	repo, err := resources.GetBucket().GetRepoMetadata()
	if err != nil {
		return nil, fmt.Errorf("failed to get repository metadata: %s", err)
	}
	if repo == nil && flags.Config == "" {
		return &deleter{
			ctx:       ctx,
			flags:     flags,
			config:    model.Config{},
			provider:  provider,
			resources: resources,
		}, nil
	}
	config, err := getBaseConfig(flags.Config, resources.GetBucket())
	if err != nil {
		return nil, err
	}
	// Destroy can remove the custom parameters, delete only needs the source URLs
	replaced, replaceErr := replaceConfigValues(resources.GetSSM(), resources.GetCloudPrefix(), config)
	if replaceErr != nil {
		replaceErr = fmt.Errorf("failed to replace config values: %w", replaceErr)
	} else {
		config = replaced
	}
	if err = ValidateConfig(config, nil); err != nil {
		return nil, fmt.Errorf("failed to validate config: %v", err)
	}
	resolveSourcesAuth(config.Sources, resources)
	steps, err := getRunnableSteps(config, flags.Steps)
	if err != nil {
		return nil, err
	}
	return &deleter{
		ctx:                  ctx,
		flags:                flags,
		config:               config,
		steps:                steps,
		provider:             provider,
		resources:            resources,
		deleteBucket:         flags.Delete.DeleteBucket,
		deleteServiceAccount: flags.Delete.DeleteServiceAccount,
		deletePipelines:      flags.Delete.DeletePipelines,
		replaceErr:           replaceErr,
	}, nil
}

func resolveSourcesAuth(sources []model.ConfigSource, resources model.Resources) {
	for i := range sources {
		if err := resolveSourceAuth(&sources[i], resources); err != nil {
			slog.Warn(common.PrefixWarning(err.Error()))
		}
	}
}

func getBaseConfig(configFile string, bucket model.Bucket) (model.Config, error) {
	if configFile != "" {
		return getLocalConfigFile(configFile)
	}
	return getRemoteConfigFile(bucket)
}

func (d *deleter) Delete() error {
	if d.replaceErr != nil {
		slog.Warn(common.PrefixWarning(d.replaceErr.Error()))
	}
	for _, step := range slices.Backward(d.config.Steps) {
		d.deleteStepPipeline(step)
	}
	d.deleteSourceSecrets()
	d.deleteSecret(model.WrapperConfigSecretName(d.resources.GetCloudPrefix()))
	return d.provider.DeleteResources(d.deleteBucket, d.deleteServiceAccount)
}

func (d *deleter) deleteStepPipeline(step model.Step) {
	projectName := fmt.Sprintf("%s-%s", d.resources.GetCloudPrefix(), step.Name)
	err := d.resources.GetPipeline().DeletePipeline(projectName)
	if err != nil {
		slog.Warn(common.PrefixWarning(fmt.Sprintf("Failed to delete pipeline %s: %s", projectName, err)))
	}
	err = d.resources.GetBuilder().DeleteProject(projectName, step)
	if err != nil {
		slog.Warn(common.PrefixWarning(fmt.Sprintf("Failed to delete project %s: %s", projectName, err)))
	}
}

func (d *deleter) deleteSourceSecrets() {
	for _, source := range d.config.Sources {
		if source.Username == "" {
			continue
		}
		hash := util.HashCode(source.URL)
		d.deleteSecret(fmt.Sprintf(model.GitSourceFormat, hash))
		d.deleteSecret(fmt.Sprintf(model.GitUsernameFormat, hash))
		d.deleteSecret(fmt.Sprintf(model.GitPasswordFormat, hash))
	}
}

func (d *deleter) deleteSecret(secret string) {
	err := d.resources.GetSSM().DeleteSecret(secret)
	if err != nil {
		slog.Warn(common.PrefixWarning(fmt.Sprintf("Failed to delete secret %s: %s", secret, err)))
	}
}

func (d *deleter) Destroy() error {
	if d.replaceErr != nil {
		return d.replaceErr
	}
	// Resolve the state-backend credentials before building the local pipeline:
	// GetResources skips them, so without this the local terraform destroy has no
	// AWS_ACCESS_KEY_ID for the Oracle s3-compatible backend (no-op for AWS/GCloud).
	resources, err := d.provider.PrepareDestroy(d.resources)
	if err != nil {
		return err
	}
	d.resources = resources
	localPipeline := getLocalPipeline(d.ctx, resources, ProcessPipelineFlags(d.flags.Pipeline), d.flags, nil, d.config, "")
	state, err := GetLatestState(resources.GetBucket())
	if err != nil {
		slog.Warn(common.PrefixWarning(fmt.Sprintf("Failed to get latest state: %v", err)))
	}
	if localPipeline == nil {
		d.updateSourceSecrets()
	}
	for _, step := range slices.Backward(d.steps) {
		projectName := fmt.Sprintf("%s-%s", d.resources.GetCloudPrefix(), step.Name)
		log.Printf("Starting destroy execution pipeline for step %s\n", step.Name)
		step.Approve = model.ApproveForce
		var err error
		if localPipeline != nil {
			err = localPipeline.startDestroyExecution(step, d.getSourceAuths())
		} else {
			err = d.resources.GetPipeline().StartDestroyExecution(projectName, step)
		}
		if err != nil {
			if notFoundErr, ok := errors.AsType[model.NotFoundError](err); ok {
				slog.Warn(common.PrefixWarning(fmt.Sprintf("Step %s %s, skipping", step.Name, notFoundErr.Error())))
				continue
			}
			return fmt.Errorf("failed to run destroy pipeline %s: %s", projectName, err)
		}
		log.Printf("Successfully executed destroy pipeline for step %s\n", step.Name)
		if err = d.removeStepFromState(state, step); err != nil {
			slog.Warn(common.PrefixWarning(fmt.Sprintf("Failed to remove step %s from state: %v", step.Name, err)))
		}
		if d.deletePipelines {
			log.Printf("Deleting pipelines for step %s\n", step.Name)
			d.deleteStepPipeline(step)
		}
	}
	return nil
}

// updateSourceSecrets refreshes the secrets read by the cloud destroy pipelines, ECR tokens expire in 12 hours.
func (d *deleter) updateSourceSecrets() {
	for _, source := range d.config.Sources {
		if source.Username == "" {
			continue
		}
		if err := upsertSourceCredentials(source, d.resources.GetSSM()); err != nil {
			slog.Warn(common.PrefixWarning(err.Error()))
		}
	}
}

func (d *deleter) getSourceAuths() map[string]model.SourceAuth {
	authSources := make(map[string]model.SourceAuth)
	for _, source := range d.config.Sources {
		if source.Username == "" {
			continue
		}
		authSources[source.URL] = model.SourceAuth{
			Username: source.Username,
			Password: source.Password,
		}
	}
	return authSources
}

func (d *deleter) removeStepFromState(state *model.State, step model.Step) error {
	if state == nil || len(state.Steps) == 0 {
		return nil
	}
	stepRemoved := false
	for i, stepState := range slices.Backward(state.Steps) {
		if stepState.Name != step.Name {
			continue
		}
		stepRemoved = true
		state.Steps = append(state.Steps[:i], state.Steps[i+1:]...)
	}
	if !stepRemoved {
		return nil
	}
	stateBytes, err := yaml.Marshal(state)
	if err != nil {
		return fmt.Errorf("failed to marshal state: %w", err)
	}
	return d.resources.GetBucket().PutFile(StateFile, stateBytes)
}
