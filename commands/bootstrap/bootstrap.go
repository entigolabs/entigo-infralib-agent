package bootstrap

import (
	"context"
	"fmt"
	"log"

	"github.com/entigolabs/entigo-infralib-agent/common"
	"github.com/entigolabs/entigo-infralib-agent/model"
	"github.com/entigolabs/entigo-infralib-agent/notify"
	"github.com/entigolabs/entigo-infralib-agent/service"
	"github.com/google/uuid"
)

func Bootstrap(ctx context.Context, flags *common.Flags) error {
	provider, err := service.GetCloudProvider(ctx, flags)
	if err != nil {
		return err
	}
	resources, err := provider.SetupMinimalResources()
	if err != nil {
		return err
	}
	config, err := service.GetConfig(resources.GetSSM(), resources.GetCloudPrefix(), flags.Config, resources.GetBucket(), false)
	if err != nil {
		return err
	}
	agentVpcConfig, err := service.AgentVpcConfig(config.Vpc)
	if err != nil {
		return err
	}
	manager, err := notify.NewNotificationManager(ctx, config.Notifications, uuid.New())
	if err != nil {
		return err
	}
	resources, err = provider.SetupResources(manager, config)
	if err != nil {
		return fmt.Errorf("failed to setup resources: %v", err)
	}
	agentVersion := model.LatestImageVersion
	if config.AgentVersion != "" {
		agentVersion = config.AgentVersion
	}

	log.Printf("Agent version: %s\n", agentVersion)
	agent := service.NewAgent(resources, getTerraformCache(flags.Pipeline), agentVpcConfig)
	return agent.CreatePipeline(agentVersion, flags.Start)
}

func getTerraformCache(pipeline common.Pipeline) bool {
	if pipeline.TerraformCache.Value != nil {
		return *pipeline.TerraformCache.Value
	}
	return true
}
