package model

import (
	"fmt"

	"github.com/entigolabs/entigo-infralib-agent/common"
)

const ProjectImage = "public.ecr.aws/entigolabs/entigo-infralib-base"
const ProjectImageAWS = "public.ecr.aws/entigolabs/entigo-infralib-aws"
const ProjectImageDocker = "docker.io/entigolabs/entigo-infralib-base"
const ProjectImageGCloud = "docker.io/entigolabs/entigo-infralib-google"
const ProjectImageOracle = "docker.io/entigolabs/entigo-infralib-oracle"
const ProjectImageAzure = "docker.io/entigolabs/entigo-infralib-azure"
const AgentImage = "public.ecr.aws/entigolabs/entigo-infralib-agent"

// const AgentImageDocker = "docker.io/entigolabs/entigo-infralib-agent"
const AgentImageGCloud = "europe-north1-docker.pkg.dev/entigo-infralib2/entigolabs/entigo-infralib-agent"

// AgentImageOracle is provisional; final home is OCIR once the oracle base image build lands.
const AgentImageOracle = "docker.io/entigolabs/entigo-infralib-agent"
const AgentImageAzure = "docker.io/entigolabs/entigo-infralib-agent"
const LatestImageVersion = "latest"
const AgentSource = "agent-source.zip"

type ProviderType string

const (
	AWS    ProviderType = "AWS"
	GCLOUD ProviderType = "GCLOUD"
	ORACLE ProviderType = "ORACLE"
	AZURE  ProviderType = "AZURE"
)

const (
	AWSRegion    = "AWS_REGION"
	GoogleRegion = "GOOGLE_REGION"
	OracleRegion = "OCI_REGION"
	AzureRegion  = "AZURE_LOCATION"
)

const (
	ResourceTagKey   = "created-by"
	ResourceTagValue = "entigo-infralib-agent"
)

const (
	GitSourceFormat   = "entigo-infralib-source-%s-source"
	GitUsernameFormat = "entigo-infralib-source-%s-username"
	GitPasswordFormat = "entigo-infralib-source-%s-password"

	GitSourceEnvFormat   = "GIT_AUTH_SOURCE_%s"
	GitUsernameEnvFormat = "GIT_AUTH_USERNAME_%s"
	GitPasswordEnvFormat = "GIT_AUTH_PASSWORD_%s"

	WrapperConfigEnv = "WRAPPER_CONFIG"

	// CampaignSentinelNone is the on-the-wire value used when there is no
	// active campaign. AWS CodePipeline rejects empty DefaultValue on pipeline
	// variables, so we can't represent "no campaign" as "". The wrapper treats
	// this sentinel identically to an empty CAMPAIGN_ID — transparent mode.
	CampaignSentinelNone = "none"
)

func DefaultProjectImage(provider ProviderType) string {
	switch provider {
	case GCLOUD:
		return ProjectImageGCloud
	case ORACLE:
		return ProjectImageOracle
	case AZURE:
		return ProjectImageAzure
	default:
		return ProjectImageAWS
	}
}

func WrapperConfigSecretName(prefix string) string {
	return fmt.Sprintf("entigo-infralib-%s-wrapper-config", prefix)
}

type CloudProvider interface {
	SetupResources(manager NotificationManager, config Config) (Resources, error)
	SetupMinimalResources() (Resources, error)
	GetResources() (Resources, error)
	PrepareDestroy(resources Resources) (Resources, error)
	DeleteResources(deleteBucket bool, deleteServiceAccount bool) error
	CreateServiceAccount(SAFlags common.ServiceAccount, getConfig ConfigGetter) error
	AddEncryption(moduleName string, outputs map[string]TFOutput) error
	IsRunningLocally() bool
}

type ResourceProvider interface {
	GetProviderType() ProviderType
	GetSSM() (SSM, error)
	GetBucket(prefix string) (Bucket, error)
}

type Resources interface {
	GetProviderType() ProviderType
	GetBucket() Bucket
	GetPipeline() Pipeline
	GetBuilder() Builder
	GetProjectService() string
	GetSSM() SSM
	GetCloudPrefix() string
	GetBucketName() string
	GetBackendConfigVars(string) map[string]string
	GetRegion() string
	GetAccount() string
	GetOrganizationId() string
	GetVaultId() (string, error)
	GetResourceGroup() (string, error)
	GetProviderDomain() string
	GetRegistryAuth(registry string) (*SourceAuth, error)
}

// ConfigGetter returns the config, the bucket is used when no local config file is given.
type ConfigGetter func(bucket Bucket) (Config, error)

type RegistryAuthResolver interface {
	GetRegistryAuth(registry string) (*SourceAuth, error)
}

type Bucket interface {
	GetRepoMetadata() (*RepositoryMetadata, error)
	BucketExists() (bool, error)
	PutFile(file string, content []byte) error
	GetFile(file string) ([]byte, error)
	DeleteFile(file string) error
	DeleteFiles(files []string) error
	CheckFolderExists(folder string) (bool, error)
	ListFolderFiles(folder string) ([]string, error)
	ListFolderFilesWithExclude(folder string, excludeFolders Set[string]) ([]string, error)
	Delete() error
}

type Pipeline interface {
	CreatePipeline(projectName, stepName string, step Step, bucket Bucket, authSources map[string]SourceAuth) (*string, error)
	CreateAgentPipelines(prefix, projectName, bucket string, run bool) error
	UpdatePipeline(pipelineName, stepName string, step Step, bucket string, authSources map[string]SourceAuth) error
	StartAgentExecution(pipelineName string) error
	StartPipelineExecution(pipelineName, stepName string, step Step, customRepo string) (*string, error)
	WaitPipelineExecution(pipelineName, projectName string, executionId *string, autoApprove bool, step Step, approve ManualApprove, applying func()) error
	DeletePipeline(projectName string) error
	StartDestroyExecution(projectName string, step Step) error
	// Empty campaignId means "no campaign" — wrapper runs transparently.
	SetCampaignId(campaignId string)
	SetPipelineIndex(index int)
	SetApprovals(approvals ApprovalRegistry)
}

// Approver applies an external approval decision to a step waiting on manual approval.
type Approver func(approve bool) error

type ApprovalRegistry interface {
	Register(step string, approver Approver) ApprovalWait
}

type ApprovalWait interface {
	// Resolve records a decision observed by the wait loop, e.g. one made in the provider console.
	Resolve(approved bool)
	Close()
}

type noopApprovalWait struct{}

func (noopApprovalWait) Resolve(bool) {}
func (noopApprovalWait) Close()       {}

func RegisterApproval(registry ApprovalRegistry, step string, approver Approver) ApprovalWait {
	if registry == nil {
		return noopApprovalWait{}
	}
	return registry.Register(step, approver)
}

type Builder interface {
	CreateProject(projectName, repoURL, stepName string, step Step, imageVersion, imageSource string, vpcConfig *VpcConfig, authSources map[string]SourceAuth) error
	CreateAgentProject(projectName string, awsPrefix string, imageVersion string, cmd common.Command, vpcConfig *VpcConfig) error
	GetProject(projectName string) (*Project, error)
	UpdateAgentProject(projectName, version, cloudPrefix string, vpcConfig *VpcConfig) error
	UpdateProject(projectName, repoURL, stepName string, step Step, imageVersion, imageSource string, vpcConfig *VpcConfig, authSources map[string]SourceAuth) error
	DeleteProject(projectName string, step Step) error
}

type SSM interface {
	AddEncryptionKeyId(keyId string)
	GetParameter(name string) (*Parameter, error)
	// GetCustomParameter reads a user-managed parameter referenced by the config.
	GetCustomParameter(name string) (*Parameter, error)
	ParameterExists(name string) (bool, error)
	PutParameter(name string, value string) error
	ListParameters() ([]string, error)
	DeleteParameter(name string) error
	PutSecret(name string, value string) error
	DeleteSecret(name string) error
}

type Destination interface {
	UpdateFiles(branch, folder string, files map[string]File) error
}

// BackendEnvProvider is optionally implemented by Resources whose OpenTofu
// backend needs extra environment variables at execution time — e.g. Oracle's
// S3-compatible Object Storage endpoint and region for the s3 backend. Providers
// that need nothing extra simply don't implement it.
type BackendEnvProvider interface {
	GetBackendEnv() map[string]string
}

type CloudResources struct {
	ProviderType   ProviderType
	Bucket         Bucket
	Pipeline       Pipeline
	Builder        Builder
	ProjectService string
	SSM            SSM
	CloudPrefix    string
	BucketName     string
	Region         string
	Account        string
	OrganizationId string
	ProviderDomain string
	RegistryAuth   RegistryAuthResolver
}

func (c CloudResources) GetProviderType() ProviderType {
	return c.ProviderType
}

func (c CloudResources) GetBucket() Bucket {
	return c.Bucket
}

func (c CloudResources) GetPipeline() Pipeline {
	return c.Pipeline
}

func (c CloudResources) GetBuilder() Builder {
	return c.Builder
}

// GetProjectService names the cloud resource of a builder project in messages, e.g. "CodeBuild project".
func (c CloudResources) GetProjectService() string {
	return c.ProjectService
}

func (c CloudResources) GetSSM() SSM {
	return c.SSM
}

func (c CloudResources) GetCloudPrefix() string {
	return c.CloudPrefix
}

func (c CloudResources) GetBucketName() string {
	return c.BucketName
}

func (c CloudResources) GetRegion() string {
	return c.Region
}

func (c CloudResources) GetAccount() string {
	return c.Account
}

func (c CloudResources) GetOrganizationId() string {
	return c.OrganizationId
}

func (c CloudResources) GetVaultId() (string, error) {
	return "", fmt.Errorf("GetVaultId not supported by provider %s", c.ProviderType)
}

func (c CloudResources) GetResourceGroup() (string, error) {
	return "", fmt.Errorf("GetResourceGroup not supported by provider %s", c.ProviderType)
}

func (c CloudResources) GetProviderDomain() string {
	return c.ProviderDomain
}

func (c CloudResources) GetRegistryAuth(registry string) (*SourceAuth, error) {
	if c.RegistryAuth == nil {
		return nil, nil
	}
	return c.RegistryAuth.GetRegistryAuth(registry)
}

type RepositoryMetadata struct {
	Name string
	URL  string
}

type VpcConfig struct {
	SecurityGroupIds []string
	Subnets          []string
	VpcId            *string
}

type Project struct {
	Name           string
	Image          string
	TerraformCache string
}

type ActionCommand string

const (
	PlanCommand               ActionCommand = "plan"
	ApplyCommand              ActionCommand = "apply"
	PlanDestroyCommand        ActionCommand = "plan-destroy"
	ApplyDestroyCommand       ActionCommand = "apply-destroy"
	ArgoCDPlanCommand         ActionCommand = "argocd-plan"
	ArgoCDApplyCommand        ActionCommand = "argocd-apply"
	ArgoCDPlanDestroyCommand  ActionCommand = "argocd-plan-destroy"
	ArgoCDApplyDestroyCommand ActionCommand = "argocd-apply-destroy"
)

func GetCommands(stepType StepType) (ActionCommand, ActionCommand) {
	switch stepType {
	case StepTypeArgoCD:
		return ArgoCDPlanCommand, ArgoCDApplyCommand
	default:
		return PlanCommand, ApplyCommand
	}
}

func GetDestroyCommands(stepType StepType) (ActionCommand, ActionCommand) {
	switch stepType {
	case StepTypeArgoCD:
		return ArgoCDPlanDestroyCommand, ArgoCDApplyDestroyCommand
	default:
		return PlanDestroyCommand, ApplyDestroyCommand
	}
}

func GetStepCommands(stepType StepType) []ActionCommand {
	plan, apply := GetCommands(stepType)
	planDestroy, applyDestroy := GetDestroyCommands(stepType)
	return []ActionCommand{plan, apply, planDestroy, applyDestroy}
}

type TFOutput struct {
	Sensitive bool
	Type      any
	Value     any
}

type Parameter struct {
	Value *string
	Type  string
}

type PipelineChanges struct {
	Imported  int
	Added     int
	Changed   int
	Destroyed int
	NoChanges bool
}
