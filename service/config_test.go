package service

import (
	"testing"

	"github.com/entigolabs/entigo-infralib-agent/model"
)

func TestProcessStepsRootVpc(t *testing.T) {
	rootVpc := model.VPC{Id: "vpc-root", SubnetIds: "[subnet-a,subnet-b]", SecurityGroupIds: "[sg-root]"}
	tests := []struct {
		name    string
		rootVpc model.VPC
		step    model.Step
		want    model.VPC
	}{
		{
			name:    "terraform step inherits root vpc",
			rootVpc: rootVpc,
			step:    model.Step{Type: model.StepTypeTerraform},
			want:    model.VPC{Attach: new(true), Id: "vpc-root", SubnetIds: "[subnet-a,subnet-b]", SecurityGroupIds: "[sg-root]"},
		},
		{
			name:    "argocd step inherits root vpc",
			rootVpc: rootVpc,
			step:    model.Step{Type: model.StepTypeArgoCD},
			want:    model.VPC{Attach: new(true), Id: "vpc-root", SubnetIds: "[subnet-a,subnet-b]", SecurityGroupIds: "[sg-root]"},
		},
		{
			name:    "explicit detach wins over root vpc",
			rootVpc: rootVpc,
			step:    model.Step{Type: model.StepTypeTerraform, Vpc: model.VPC{Attach: new(false)}},
			want:    model.VPC{Attach: new(false)},
		},
		{
			name:    "step vpc fields win over root vpc fields",
			rootVpc: rootVpc,
			step:    model.Step{Type: model.StepTypeTerraform, Vpc: model.VPC{SecurityGroupIds: "[sg-step]"}},
			want:    model.VPC{Attach: new(true), Id: "vpc-root", SubnetIds: "[subnet-a,subnet-b]", SecurityGroupIds: "[sg-step]"},
		},
		{
			name: "step vpc fields without root vpc get module defaults",
			step: model.Step{Type: model.StepTypeTerraform, Vpc: model.VPC{Attach: new(true), Id: "vpc-step"}},
			want: model.VPC{Attach: new(true), Id: "vpc-step",
				SubnetIds:        "[{{ .toptout.vpc.control_subnets | .toutput.vpc.private_subnets }}]",
				SecurityGroupIds: "[{{ .toutput.vpc.pipeline_security_group }}]"},
		},
		{
			name: "no root vpc keeps terraform step detached",
			step: model.Step{Type: model.StepTypeTerraform},
			want: model.VPC{Attach: new(false)},
		},
		{
			name: "no root vpc gives argocd step the module defaults",
			step: model.Step{Type: model.StepTypeArgoCD},
			want: model.VPC{Attach: new(true), Id: "{{ .toutput.vpc.vpc_id }}",
				SubnetIds:        "[{{ .toptout.vpc.control_subnets | .toutput.vpc.private_subnets }}]",
				SecurityGroupIds: "[{{ .toutput.vpc.pipeline_security_group }}]"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			config := model.Config{Vpc: tt.rootVpc, Steps: []model.Step{tt.step}}
			processSteps(&config, model.AWS)
			got := config.Steps[0].Vpc
			if *got.Attach != *tt.want.Attach || got.Id != tt.want.Id || got.SubnetIds != tt.want.SubnetIds ||
				got.SecurityGroupIds != tt.want.SecurityGroupIds {
				t.Errorf("got %+v (attach %t), want %+v (attach %t)", got, *got.Attach, tt.want, *tt.want.Attach)
			}
		})
	}
}

func TestAgentVpcConfig(t *testing.T) {
	config, err := AgentVpcConfig(model.VPC{})
	if err != nil || config != nil {
		t.Fatalf("empty vpc: got %+v, %v, want nil", config, err)
	}
	config, err = AgentVpcConfig(model.VPC{Attach: new(false), Id: "vpc-1", SubnetIds: "[subnet-a,subnet-b]"})
	if err != nil {
		t.Fatal(err)
	}
	if *config.VpcId != "vpc-1" || len(config.Subnets) != 2 || config.Subnets[1] != "subnet-b" || len(config.SecurityGroupIds) != 0 {
		t.Errorf("unexpected config %+v", config)
	}
	if _, err = AgentVpcConfig(model.VPC{SubnetIds: "[{{ .toutput.vpc.private_subnets[0] }}]"}); err == nil {
		t.Error("expected an error for an unresolved tag")
	}
}

func TestAddNotifierCABundles(t *testing.T) {
	cert := []byte("pem-content")
	config := model.Config{
		Certs: []model.File{{Name: "ca-certificates/ca.pem", Content: cert}},
		Notifications: []model.ConfigNotification{
			{Name: "slack", Slack: &model.Slack{}},
			{Name: "plain", Api: &model.NotificationApi{URL: "https://a"}},
			{Name: "custom-ca", Api: &model.NotificationApi{URL: "https://b", CAFile: "ca.pem"}},
		},
	}
	if err := addNotifierCABundles(&config); err != nil {
		t.Fatalf("addNotifierCABundles: %v", err)
	}
	if config.Notifications[1].Api.CABundle != nil {
		t.Errorf("plain notifier CABundle = %q, want nil", config.Notifications[1].Api.CABundle)
	}
	if string(config.Notifications[2].Api.CABundle) != string(cert) {
		t.Errorf("custom-ca notifier CABundle = %q, want %q", config.Notifications[2].Api.CABundle, cert)
	}

	config.Notifications[2].Api.CAFile = "missing.pem"
	if err := addNotifierCABundles(&config); err == nil {
		t.Error("want error for missing CA file")
	}
}

func TestValidateStepAllowedValues(t *testing.T) {
	tests := []struct {
		name    string
		step    model.Step
		wantErr bool
	}{
		{name: "valid", step: model.Step{Name: "s", Type: model.StepTypeArgoCD, RunApprove: model.ManualApproveNever,
			UpdateApprove: model.ManualApproveReject}},
		{name: "valid deprecated approve", step: model.Step{Name: "s", Type: model.StepTypeTerraform, Approve: model.ApproveForce}},
		{name: "unknown type", step: model.Step{Name: "s", Type: "Terraform"}, wantErr: true},
		{name: "unknown approve", step: model.Step{Name: "s", Type: model.StepTypeTerraform, Approve: "changes"}, wantErr: true},
		{name: "unknown manual_approve_run", step: model.Step{Name: "s", Type: model.StepTypeTerraform, RunApprove: "force"},
			wantErr: true},
		{name: "unknown manual_approve_update", step: model.Step{Name: "s", Type: model.StepTypeTerraform, UpdateApprove: "minor"},
			wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := validateStep(tt.step); (err != nil) != tt.wantErr {
				t.Errorf("validateStep() error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

func TestValidateNotifierMessageTypes(t *testing.T) {
	slack := &model.Slack{Token: "token", ChannelId: "channel"}
	tests := []struct {
		name    string
		types   []model.MessageType
		wantErr bool
	}{
		{name: "default", types: nil},
		{name: "all config types", types: model.ConfigMessageTypes},
		{name: "internal type", types: []model.MessageType{model.MessageTypeUnknown}, wantErr: true},
		{name: "unknown type", types: []model.MessageType{"approval"}, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			notifier := model.ConfigNotification{Name: "n", MessageTypes: tt.types, Slack: slack}
			if err := validateNotifier(0, notifier); (err != nil) != tt.wantErr {
				t.Errorf("validateNotifier() error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}
