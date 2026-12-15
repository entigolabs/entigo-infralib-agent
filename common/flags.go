package common

import (
	"strconv"
)

const (
	AwsPrefixEnv       = "AWS_PREFIX"
	PrefixEnv          = "PREFIX"
	GCloudProjectIdEnv = "PROJECT_ID"
	GCloudLocationEnv  = "LOCATION"
	GCloudZoneEnv      = "ZONE"

	OracleCompartmentIdEnv = "OCI_COMPARTMENT_ID"
	OracleProfileEnv       = "OCI_PROFILE"
	OracleConfigFileEnv    = "OCI_CONFIG_FILE"

	AzureSubscriptionIdEnv    = "AZURE_SUBSCRIPTION_ID"
	AzureResourceGroupEnv     = "AZURE_RESOURCE_GROUP"
	AzureManagedIdentityIdEnv = "AZURE_MANAGED_IDENTITY_ID"
)

type Flags struct {
	LogLevel                string
	Config                  string
	Prefix                  string
	Force                   bool
	SkipBucketCreationDelay bool
	Start                   bool
	Steps                   []string
	RotateCredentials       bool
	Pipeline                Pipeline
	GCloud                  GCloud
	AWS                     AWS
	Oracle                  Oracle
	Azure                   Azure
	ServiceAccount          ServiceAccount
	Delete                  DeleteFlags
	Params                  Params
	Migrate                 Migrate
	Wrapper                 Wrapper
	State                   State
	OfflineTrustBundle      string
}

func (f *Flags) Setup(cmd Command) error {
	return f.validate(cmd)
}

type GCloud struct {
	ProjectId       string
	Location        string
	Zone            string
	CredentialsJson string
}

type AWS struct {
	RoleArn string
}

// Oracle holds OCI (Oracle Cloud) resource placement. CompartmentId selects the
// Oracle provider when set. Credentials are resolved ambiently by the SDK
// (~/.oci/config / config env vars), or via resource principal in-container — see
// oracle.newConfigProvider. ConfigFile and Profile pin the config file and its
// profile when the ambient defaults aren't what's wanted.
type Oracle struct {
	Region        string
	CompartmentId string
	Profile       string
	ConfigFile    string
}

// Azure holds the subscription and location the agent's resources are created in.
// SubscriptionId selects the Azure provider when set. Credentials are resolved by the
// SDK default chain: environment, managed identity or the Azure CLI login.
// ResourceGroup is an existing group to use instead of the agent-owned <prefix>-<location>.
// ManagedIdentityId is the resource id of an existing user-assigned identity jobs run as
// instead of the agent-owned <prefix>-agent.
type Azure struct {
	SubscriptionId    string
	Location          string
	ResourceGroup     string
	ManagedIdentityId string
}

type ServiceAccount struct {
	RemoveUser        bool
	RotateCredentials bool
	TrustRole         string
}

type State struct {
	Pull bool
	Push bool
	File string
}

type DeleteFlags struct {
	DeleteBucket         bool
	DeleteServiceAccount bool
	DeletePipelines      bool
	SkipConfirmation     bool
}

type Pipeline struct {
	Type           string
	LogsPath       string
	PrintLogs      bool
	TerraformCache BoolPtrFlag
	AllowParallel  bool
}

type Migrate struct {
	StateFile  string
	ImportFile string
	PlanFile   string
	TypesFile  string
}

type Wrapper struct {
	Config        string
	Step          string
	Command       string
	Entrypoint    string
	PrefixStep    string
	PlanPath      string
	CampaignId    string
	PipelineIndex string
	Insecure      bool
}

type PipelineType string

const (
	PipelineTypeLocal PipelineType = "local"
	PipelineTypeCloud PipelineType = "cloud"
)

type Params struct {
	Key       string
	Value     string
	Overwrite bool
}

type BoolPtrFlag struct {
	Value *bool
}

func (b *BoolPtrFlag) Get() any {
	return b.Value
}

func (b *BoolPtrFlag) Set(value string) error {
	boolValue, err := strconv.ParseBool(value)
	if err != nil {
		return err
	}
	b.Value = &boolValue
	return nil
}

func (b *BoolPtrFlag) String() string {
	if b.Value == nil {
		return ""
	}
	return strconv.FormatBool(*b.Value)
}

func (b *BoolPtrFlag) SchemaType() string {
	return "boolean"
}
