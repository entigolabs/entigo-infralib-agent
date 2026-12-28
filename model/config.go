package model

import (
	"fmt"
	"log/slog"
	"time"

	"github.com/entigolabs/entigo-infralib-agent/common"
	"github.com/hashicorp/go-version"
	"gopkg.in/yaml.v3"
)

type Config struct {
	// prefix used for AWS/GCloud/Oracle resources, bucket folders/files and OpenTofu resources, limit 10 characters,
	// overwritten by the prefix flag/env var
	Prefix string `yaml:"prefix,omitempty"`
	// list of source repositories for Entigo Infralib modules
	Sources []ConfigSource `yaml:"sources,omitempty"`
	// image version of Entigo Infralib Agent to use
	AgentVersion string `yaml:"agent_version,omitempty" hint:"latest | semver"`
	// source of Entigo Infralib Base Image to use
	BaseImageSource string `yaml:"base_image_source,omitempty"`
	// image version of Entigo Infralib Base Image to use, default uses the version from step
	BaseImageVersion string `yaml:"base_image_version,omitempty" hint:"stable | semver"`
	// make Infralib use OpenTofu instead of Terraform.
	//
	// Deprecated: OpenTofu is always used, remove the field.
	EnableOpenTofu *bool `yaml:"enable_opentofu,omitempty" default:"true"`
	// replace OCI source url host with proxy if registry proxy module has been applied, excluding modules that are part
	// of the same step as the proxy module
	UseOCIProxy bool `yaml:"use_oci_proxy,omitempty"`
	// list of destinations where the agent will push the generated step files, in addition to the default bucket
	Destinations []ConfigDestination `yaml:"destinations,omitempty"`
	// send notifications with selected types, each notifier can only use one subtype
	Notifications []ConfigNotification `yaml:"notifications,omitempty"`
	// allows scheduling CodePipeline/Cloud Run Job executions
	Schedule Schedule `yaml:"schedule,omitempty" readme:"[Scheduling](#scheduling)"`
	// provider values to add for all OpenTofu steps
	Provider Provider `yaml:"provider,omitempty"`
	// default vpc for the agent run and update jobs and for the steps. Steps attach to it unless `attach` is set to
	// `false`, step vpc fields override the matching root fields and the module output based step defaults are only used
	// without a root vpc. Only config and custom output replacement tags are supported, because the agent jobs are
	// created before any module outputs exist. Removing it also removes the vpc from the agent jobs. Oracle agent
	// pipelines only pick up changes on bootstrap. Azure agent jobs move to the Container Apps environment of the
	// subnet, which must already exist; a job with a running execution isn't moved, run bootstrap after it finishes. The
	// root vpc doesn't use `attach`
	Vpc VPC `yaml:"vpc,omitempty"`
	// list of steps to execute
	Steps []Step `yaml:"steps,omitempty"`
	Certs []File `yaml:"-"`
}

const TofuTfTool = "tofu"

type ConfigSource struct {
	// url of the source repository or path to the local directory. Path must start with `./` or `../`. Path will set
	// force_version to true and use `local` as the version. Path only works with the local pipeline execution type
	URL string `yaml:"url" required:"true" hint:"oci://public.ecr.aws/entigolabs/entigo-infralib-release | path"`
	// highest version of Entigo Infralib modules to use, semver, branch or `stable` which means the latest release of
	// the source repository. Overwritten by module version
	Version string `yaml:"version,omitempty" default:"stable" hint:"stable | semver | branch"`
	// sets the specified version to all modules that use this source, useful for specifying a branch or tag instead of
	// semver or digest for OCI. Modules with forced version always allow running in parallel during executions.
	// **Warning!** Before changing from true to false, force a version that follows semver
	ForceVersion bool `yaml:"force_version,omitempty"`
	// list of module sources to exclusively include from the source repository
	Include []string `yaml:"include,omitempty"`
	// list of module sources to exclude from the source repository
	Exclude []string `yaml:"exclude,omitempty"`
	// username for git or OCI registry authentication. Not needed for private Amazon ECR registries, the agent uses an
	// authorization token from its AWS credentials. Cross-account registries require repository policies that allow the
	// agent's principal to pull. The token is valid for 12 hours, manually started pipelines fail after that until the
	// agent runs again
	Username string `yaml:"username,omitempty"`
	// password for git or OCI registry authentication, it's recommended to use custom replacement tags, e.g. `"{{
	// .output-custom.git-password }}"`
	Password string `yaml:"password,omitempty"`
	// skip certificate verification for the git or OCI registry connection
	Insecure bool `yaml:"insecure,omitempty"`
	// path to the git repository root directory, default uses Go's TempDir to create a directory named after the
	// repository url. Use debug logging to see the path. **Warning!** Agent prunes the repo to match the remote
	RepoPath string `yaml:"repo_path,omitempty"`
	// name of the CA certificate file in the `./ca-certificates` folder to use for git authentication
	CAFile string `yaml:"ca_file,omitempty"`
	// use OCI digests for module sources instead of version tags when using OCI source with version tag. For the Entigo
	// Infralib release source this also pins the step base images to the digests from the release manifest starting from
	// release v1.25.7, unless base_image_version is set
	UseOCIDigests bool `yaml:"use_oci_digests,omitempty"`
	// verify the OCI index signature of an OCI source, true value forces use_oci_digests to true as well. The index must
	// be signed by the Release workflow of the GitHub repository the source is released from, found by naming
	// convention: a source `<registry>/<org>/<name>-release` must be signed by `github.com/<org>/<name>` or
	// `github.com/<org>/<name>-source`, any other source `<registry>/<org>/<name>` by `github.com/<org>/<name>`. Non-OCI
	// sources and sources without an `<org>/<name>` path are skipped with a warning
	VerifySignature bool `yaml:"verify_signature,omitempty"`
}

func (s ConfigSource) GetSourceKey() SourceKey {
	if s.ForceVersion {
		return SourceKey{URL: s.URL, ForcedVersion: s.Version}
	}
	return SourceKey{URL: s.URL}
}

func GetAgentPrefix(prefix string) string {
	return prefix + "-agent"
}

func GetAgentProjectName(agentPrefix string, cmd common.Command) string {
	return fmt.Sprintf("%s-%s", agentPrefix, cmd)
}

type ConfigDestination struct {
	// name of the destination
	Name string `yaml:"name,omitempty"`
	// git repository must be accessible by the agent. For authentication, use either key or username/password. For the
	// key and password, it's recommended to use custom replacement tags, e.g. `"{{ .output-custom.git-key }}"`
	Git *Git `yaml:"git,omitempty"`
}

type Git struct {
	// url of the git repository
	URL string `yaml:"url,omitempty"`
	// PEM encoded private key for authentication
	Key string `yaml:"key,omitempty"`
	// password for the private key
	KeyPassword string `yaml:"key_password,omitempty"`
	// accept any host key when using private key
	InsecureHostKey bool `yaml:"insecure_host_key,omitempty"`
	// username for authentication
	Username string `yaml:"username,omitempty"`
	// password for authentication
	Password string `yaml:"password,omitempty"`
	// author name for commits
	AuthorName string `yaml:"author_name,omitempty" default:"Entigo Infralib Agent"`
	// author email for commits
	AuthorEmail string `yaml:"author_email,omitempty" default:"no-reply@localhost"`
	// allow insecure connection
	Insecure bool `yaml:"insecure,omitempty"`
	// name of the CA certificate file in the `./ca-certificates` folder to use for git authentication
	CAFile string `yaml:"ca_file,omitempty"`
}

type ConfigNotification struct {
	// name of the notifier
	Name string `yaml:"name,omitempty"`
	// extra context added to the notification
	Context string `yaml:"context,omitempty"`
	// list of types of messages to send
	MessageTypes []MessageType `yaml:"message_types,omitempty" default:"[approvals, failure]" readme:"[Message types](#message-types)"`
	// send notifications to slack
	Slack *Slack `yaml:"slack,omitempty"`
	// send notifications to teams
	Teams *Teams `yaml:"teams,omitempty"`
	// send notifications to a custom API
	Api *NotificationApi `yaml:"api,omitempty"`
}

type Slack struct {
	// slack access token, it's recommended to use custom replacement tags, e.g. `"{{ .output-custom.slack-token }}"`
	Token string `yaml:"token,omitempty"`
	// slack channel id
	ChannelId string `yaml:"channel_id,omitempty"`
}

type Teams struct {
	// webhook url for the teams channel, possible options include Teams Workflow or Power Automate, more info in
	// [go-teams-notify
	// GitHub](https://github.com/atc0005/go-teams-notify?tab=readme-ov-file#using-teams-client-workflows-context-option)
	WebhookUrl string `yaml:"webhook_url,omitempty"`
}

type NotificationApi struct {
	// url for the api
	URL string `yaml:"url,omitempty" json:"url,omitempty"`
	// enables gRPC connection while provisioning for sending logs and plan summaries. Full URL of the backend endpoint
	// (`https://host[:port][/path]`). The path segment is preserved and prepended to gRPC method names. When omitted,
	// provision runs the entrypoint transparently. When set, the config is stored in Secret Manager and injected into
	// each pipeline execution as the `WRAPPER_CONFIG` env var
	WrapperURL string `yaml:"wrapper_url,omitempty" json:"wrapper_url,omitempty" readme:"[provision](#provision)"`
	// key-value pair of headers to add to the request
	Headers map[string]string `yaml:"headers,omitempty" json:"headers,omitempty"`
	// oauth2 configuration for the api
	OAuth *ApiOauth `yaml:"oauth,omitempty" json:"oauth,omitempty"`
	// skip certificate verification for the api and oauth token url, use plaintext for the wrapper gRPC connection
	Insecure bool `yaml:"insecure,omitempty" json:"insecure,omitempty"`
	// name of the CA certificate file in the `./ca-certificates` folder to trust for the api, wrapper and oauth token
	// url connections
	CAFile   string `yaml:"ca_file,omitempty" json:"-"`
	CABundle []byte `yaml:"-" json:"ca_bundle,omitempty"`
}

type ApiOauth struct {
	// oauth2 client id
	ClientId string `yaml:"client_id" json:"client_id" required:"true"`
	// oauth2 client secret, it's recommended to use custom replacement tags
	ClientSecret string `yaml:"client_secret" json:"client_secret" required:"true"`
	// oauth2 token endpoint url
	TokenURL string `yaml:"token_url" json:"token_url" required:"true"`
	// oauth2 scopes to request
	Scopes []string `yaml:"scopes,omitempty" json:"scopes,omitempty"`
}

type Schedule struct {
	// cron expression in UTC for scheduling agent update executions
	UpdateCron string `yaml:"update_cron,omitempty"`
}

type Step struct {
	// name of the step
	Name string `yaml:"name" required:"true"`
	// type of the step
	Type StepType `yaml:"type,omitempty" required:"true"`
	// approval type for the step.
	//
	// Deprecated: Replaced by manual_approve_run and manual_approve_update.
	Approve Approve `yaml:"approve,omitempty" default:"always" readme:"[Auto approval logic](#auto-approval-logic)"`
	// approval type for the step when using the run command
	RunApprove ManualApprove `yaml:"manual_approve_run,omitempty" default:"changes" readme:"[Auto approval logic](#auto-approval-logic)"`
	// approval type for the step when using the update command
	UpdateApprove ManualApprove `yaml:"manual_approve_update,omitempty" default:"removes" readme:"[Auto approval logic](#auto-approval-logic)"`
	// source of Entigo Infralib Base Image to use
	BaseImageSource string `yaml:"base_image_source,omitempty"`
	// image version of Entigo Infralib Base Image to use, default uses the newest module version
	BaseImageVersion string `yaml:"base_image_version,omitempty" hint:"stable | semver"`
	// vpc values to add for code build/cloud run job/container instance. Empty fields are filled from the root vpc or,
	// without a root vpc, from the typed output of a vpc module: id gcloud default `{{ .toutput.vpc.vpc_name }}`, aws,
	// oracle and azure default `{{ .toutput.vpc.vpc_id }}`; subnet_ids gcloud default `[{{
	// .toutput.vpc.private_subnets[0] }}]`, aws default `[{{ .toptout.vpc.control_subnets | .toutput.vpc.private_subnets
	// }}]`, oracle default `[{{ .toutput.vpc.private_subnets[0] }}]`, azure default `[{{
	// .toutput.vpc.container_apps_subnets[0] }}]` (the step runs in the Container Apps environment that already uses the
	// first subnet, the agent doesn't create one); security_group_ids aws default `[{{
	// .toutput.vpc.pipeline_security_group }}]`, others no default
	Vpc VPC `yaml:"vpc,omitempty"`
	// kubernetes cluster name for argocd-apps steps, gcloud default `{{ .toutput.gke.cluster_name }}`, aws default `{{
	// .toutput.eks.cluster_name }}`
	KubernetesClusterName string `yaml:"kubernetes_cluster_name,omitempty"`
	// kubernetes namespace for argocd-apps steps
	ArgocdNamespace string `yaml:"argocd_namespace,omitempty" default:"argocd"`
	// provider values to add
	Provider Provider `yaml:"provider,omitempty"`
	// list of modules to apply
	Modules []Module `yaml:"modules,omitempty"`
	Files   []File   `yaml:"-"`
}

func NewStepsChecksums() StepsChecksums {
	return StepsChecksums{
		PreviousChecksums: make(map[string]StepChecksums),
		CurrentChecksums:  make(map[string]StepChecksums),
	}
}

type StepsChecksums struct {
	PreviousChecksums map[string]StepChecksums
	CurrentChecksums  map[string]StepChecksums
}

type StepChecksums struct {
	ModuleChecksums map[string][]byte
	FileChecksums   map[string][]byte
}

type VPC struct {
	// attach vpc to code build/cloud run job, default **nil**. When nil, the value is `true` for `argocd-apps` steps and
	// for all steps when the root vpc is set
	Attach *bool `yaml:"attach,omitempty"`
	// vpc id, gcloud network name
	Id string `yaml:"id,omitempty"`
	// subnet ids, only the first one is used for gcloud, oracle and azure
	SubnetIds string `yaml:"subnet_ids,omitempty" hint:"multiline string"`
	// security group ids, oracle uses them as NSG ids, not used by gcloud and azure
	SecurityGroupIds string `yaml:"security_group_ids,omitempty" hint:"multiline string"`
}

func (v VPC) IsEmpty() bool {
	return v.Id == "" && v.SubnetIds == "" && v.SecurityGroupIds == ""
}

type Provider struct {
	// variables for provider tf file
	Inputs map[string]any `yaml:"inputs,omitempty"`
	// aws provider default tags, ignore tags and endpoints to add
	Aws AwsProvider `yaml:"aws,omitempty"`
	// kubernetes provider ignore annotations and labels to add
	Kubernetes KubernetesProvider `yaml:"kubernetes,omitempty"`
}

type AwsProvider struct {
	// tags the aws provider ignores
	IgnoreTags AwsIgnoreTags `yaml:"ignore_tags,omitempty"`
	// tags the aws provider adds to all resources
	DefaultTags AwsDefaultTags `yaml:"default_tags,omitempty"`
	// custom aws service endpoints, keyed by service name
	Endpoints map[string]string `yaml:"endpoints,omitempty"`
}

type AwsIgnoreTags struct {
	// tag key prefixes to ignore
	KeyPrefixes []string `yaml:"key_prefixes,omitempty"`
	// tag keys to ignore
	Keys []string `yaml:"keys,omitempty"`
}

type AwsDefaultTags struct {
	// tags to add
	Tags map[string]string `yaml:"tags,omitempty"`
}

type KubernetesProvider struct {
	// annotations the kubernetes provider ignores
	IgnoreAnnotations []string `yaml:"ignore_annotations,omitempty"`
	// labels the kubernetes provider ignores
	IgnoreLabels []string `yaml:"ignore_labels,omitempty"`
}

type File struct {
	Name     string `yaml:"-"`
	Content  []byte `yaml:"-"`
	Checksum []byte `yaml:"-"`
}

func (p Provider) IsEmpty() bool {
	return p.Aws.IsEmpty() && p.Kubernetes.IsEmpty()
}

func (a AwsProvider) IsEmpty() bool {
	return a.IgnoreTags.IsEmpty() && a.DefaultTags.IsEmpty() && len(a.Endpoints) == 0
}

func (i AwsIgnoreTags) IsEmpty() bool {
	return len(i.KeyPrefixes) == 0 && len(i.Keys) == 0
}

func (d AwsDefaultTags) IsEmpty() bool {
	return len(d.Tags) == 0
}

func (k KubernetesProvider) IsEmpty() bool {
	return len(k.IgnoreAnnotations) == 0 && len(k.IgnoreLabels) == 0
}

type Module struct {
	// name of the module
	Name string `yaml:"name" required:"true"`
	// source of the OpenTofu module, can be an external git repository beginning with git:: or git@
	Source string `yaml:"source,omitempty"`
	// username for external repository authentication
	HttpUsername string `yaml:"http_username,omitempty"`
	// password for external repository authentication
	HttpPassword string `yaml:"http_password,omitempty"`
	// highest version of the module to use
	Version string `yaml:"version,omitempty" hint:"stable | semver"`
	// when using `tmodule` replacement, default module will be used if multiple modules of the same type exist
	DefaultModule bool `yaml:"default_module,omitempty"`
	// map of inputs for the module, string values need to be quoted. If missing, inputs are optionally read from a yaml
	// file that must be located in the `./config/<stepName>` directory with a name `<moduleName>.yaml`
	Inputs         map[string]any    `yaml:"inputs,omitempty"`
	ConfigInputs   map[string]any    `yaml:"-"`
	InputsChecksum []byte            `yaml:"-"`
	InputsFile     string            `yaml:"-"`
	FileContent    []byte            `yaml:"-"`
	Metadata       map[string]string `yaml:"-"`
	Values         map[string]any    `yaml:"-"`
}

type StepType string

const (
	StepTypeTerraform StepType = "terraform"
	StepTypeArgoCD    StepType = "argocd-apps"
)

var StepTypes = []StepType{StepTypeTerraform, StepTypeArgoCD}

func (StepType) AllowedValues() []string {
	return enumValues(StepTypes)
}

type ReplaceType string

const (
	ReplaceTypeSSM             ReplaceType = "ssm"
	ReplaceTypeSSMCustom       ReplaceType = "ssm-custom"
	ReplaceTypeGCSM            ReplaceType = "gcsm"
	ReplaceTypeGCSMCustom      ReplaceType = "gcsm-custom"
	ReplaceTypeOutput          ReplaceType = "output"
	ReplaceTypeOutputOptional  ReplaceType = "optout"
	ReplaceTypeOutputCustom    ReplaceType = "output-custom"
	ReplaceTypeTOutput         ReplaceType = "toutput"
	ReplaceTypeTOutputOptional ReplaceType = "toptout"
	ReplaceTypeConfig          ReplaceType = "config"
	ReplaceTypeAgent           ReplaceType = "agent"
	ReplaceTypeStep            ReplaceType = "step"
	ReplaceTypeModuleType      ReplaceType = "tmodule"
	ReplaceTypeModuleOptional  ReplaceType = "toptmodule"
	ReplaceTypeStepModule      ReplaceType = "tsmodule"
	ReplaceTypeModule          ReplaceType = "module"
	ReplaceTypeInput           ReplaceType = "input"
	ReplaceTypeTInput          ReplaceType = "tinput"
	ReplaceTypeTInputOptional  ReplaceType = "toptin"
	ReplaceTypeSelfOutput      ReplaceType = "sout"
	ReplaceTypeRequired        ReplaceType = "required"
)

type AgentReplaceType string

const (
	AgentReplaceTypeVersion        AgentReplaceType = "version"
	AgentReplaceTypeAccountId      AgentReplaceType = "accountId"
	AgentReplaceTypeOrganizationId AgentReplaceType = "organizationId"
	AgentReplaceTypeRegion         AgentReplaceType = "region"
	AgentReplaceTypeVaultId        AgentReplaceType = "vaultId"
	AgentReplaceTypeProviderDomain AgentReplaceType = "providerDomain"
	AgentReplaceTypeResourceGroup  AgentReplaceType = "resourceGroup"
	AgentReplaceTypeUniqueSuffix   AgentReplaceType = "uniqueSuffix"
)

type Approve string

const (
	ApproveMinor  Approve = "minor"
	ApproveMajor  Approve = "major"
	ApproveAlways Approve = "always"
	ApproveNever  Approve = "never"
	ApproveForce  Approve = "force"
	ApproveReject Approve = "reject"
)

var Approves = []Approve{ApproveMinor, ApproveMajor, ApproveNever, ApproveAlways, ApproveForce, ApproveReject}

func (Approve) AllowedValues() []string {
	return enumValues(Approves)
}

type ManualApprove string

const (
	ManualApproveAlways  ManualApprove = "always"
	ManualApproveChanges ManualApprove = "changes"
	ManualApproveRemoves ManualApprove = "removes"
	ManualApproveNever   ManualApprove = "never"
	ManualApproveReject  ManualApprove = "reject"
)

var ManualApproves = []ManualApprove{ManualApproveAlways, ManualApproveChanges, ManualApproveRemoves, ManualApproveNever,
	ManualApproveReject}

func (ManualApprove) AllowedValues() []string {
	return enumValues(ManualApproves)
}

type State struct {
	Steps []*StateStep `yaml:"steps"`
}

type StateStep struct {
	Name      string         `yaml:"name"`
	AppliedAt time.Time      `yaml:"applied_at,omitempty"`
	Modules   []*StateModule `yaml:"modules"`
}

type StateModule struct {
	Name           string      `yaml:"name"`
	Version        string      `yaml:"version,omitempty"`
	AppliedVersion *string     `yaml:"applied_version,omitempty"`
	Source         string      `yaml:"source,omitempty"`
	Type           *ModuleType `yaml:"type,omitempty"`
	AutoApprove    bool        `yaml:"-"` // always omit
}

type ModuleType string

const (
	ModuleTypeCustom ModuleType = "custom"
)

type SourceKey struct {
	URL           string
	ForcedVersion string
}

func (s SourceKey) String() string {
	if s.ForcedVersion != "" {
		return fmt.Sprintf("%s@%s", s.URL, s.ForcedVersion)
	}
	return s.URL
}

func (s SourceKey) IsEmpty() bool {
	return s.URL == "" && s.ForcedVersion == ""
}

type SourceType string

const (
	SourceTypeLocal SourceType = "local"
	SourceTypeGit   SourceType = "git"
	SourceTypeOCI   SourceType = "oci"
)

type Source struct {
	URL               string
	Version           *version.Version
	ForcedVersion     string
	Storage           Storage
	Auth              SourceAuth
	NewestVersion     *version.Version
	StableVersion     *version.Version
	Releases          []*version.Version
	Modules           Set[string]
	PreviousChecksums map[string][]byte
	CurrentChecksums  map[string][]byte
	Includes          Set[string]
	Excludes          Set[string]
	UseOCIDigests     bool
	VerifySignature   bool
}

type SourceAuth struct {
	Username string
	Password string
}

type Storage interface {
	GetFile(path, release string) ([]byte, error)
	FileExists(path, release string) bool
	PathExists(path, release string) (bool, error)
	CalculateChecksums(release string, modules Set[string]) (map[string][]byte, error)
}

// SourceRepository is a Storage backed by a versioned remote (git tags or OCI
// index tags) that can enumerate and resolve releases. Local sources implement
// only Storage.
type SourceRepository interface {
	Storage
	GetLatestReleaseTag() (*version.Version, error)
	GetRelease(release string) (*version.Version, error)
	GetReleases(oldestRelease, newestRelease *version.Version) ([]*version.Version, error)
}

type ModuleVersion struct {
	Version string
	Changed bool
	Source  SourceKey
}

type V1Agent struct {
	Version     string            `json:"version" yaml:"version"`
	Metadata    map[string]string `json:"metadata" yaml:"metadata"`
	ModuleTypes []string          `json:"module_types" yaml:"module_types"`
}

func UnmarshalAgentYaml(yamlData []byte) (any, error) {
	var genericMap map[string]any
	err := yaml.Unmarshal(yamlData, &genericMap)
	if err != nil {
		return nil, fmt.Errorf("failed to unmarshal agent file yaml: %v", err)
	}

	metaVersion, ok := genericMap["version"].(string)
	if !ok {
		slog.Debug("agent file version not found in metadata, defaulting to v1")
		metaVersion = "v1"
	}

	switch metaVersion {
	case "v1":
		var v1 V1Agent
		err = yaml.Unmarshal(yamlData, &v1)
		if err != nil {
			return nil, fmt.Errorf("failed to unmarshal v1 agent file: %v", err)
		}
		return v1, nil
	default:
		return nil, fmt.Errorf("unsupported version: %s", metaVersion)
	}
}

func enumValues[T ~string](values []T) []string {
	result := make([]string, len(values))
	for i, v := range values {
		result[i] = string(v)
	}
	return result
}
