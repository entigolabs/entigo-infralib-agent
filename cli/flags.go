package cli

import (
	"github.com/entigolabs/entigo-infralib-agent/common"
	"github.com/entigolabs/entigo-infralib-agent/model"
	"github.com/urfave/cli/v3"
)

func cliFlags(cmd common.Command) []cli.Flag {
	var flags []cli.Flag
	flags = appendBaseFlags(flags)
	flags = appendCmdSpecificFlags(flags, cmd)
	return flags
}

func appendBaseFlags(flags []cli.Flag) []cli.Flag {
	return append(flags, &loggingFlag)
}

func appendCmdSpecificFlags(baseFlags []cli.Flag, cmd common.Command) []cli.Flag {
	switch cmd {
	case common.DeleteCommand:
		return append(append(baseFlags, getProviderFlags(existingConfigFlag)...), &yesFlag, &deleteBucketFlag, &deleteSAFlag)
	case common.UpdateCommand:
		return append(append(baseFlags, getProviderFlags(&configFlag)...), &stepsFlag, &pipelineTypeFlag,
			&logsPathFlag, &printLogsFlag, &terraformCacheFlag, &skipBucketDelayFlag, &offlineTrustBundleFlag)
	case common.RunCommand:
		return append(append(baseFlags, getProviderFlags(&configFlag)...), &allowParallelFlag, &stepsFlag,
			&pipelineTypeFlag, &logsPathFlag, &printLogsFlag, &terraformCacheFlag, &skipBucketDelayFlag,
			&offlineTrustBundleFlag)
	case common.PullCommand:
		return append(append(baseFlags, getProviderFlags(existingConfigFlag)...), &forceFlag)
	case common.SACommand:
		return append(append(baseFlags, getProviderFlags(existingConfigFlag)...), &rotateCredentialsFlag, &removeUserFlag, &trustRoleFlag)
	case common.ListCustomCommand:
		return append(baseFlags, getProviderFlags(existingConfigFlag)...)
	case common.StateCommand:
		return append(append(baseFlags, getProviderFlags(stateConfigFlag)...), &statePullFlag, &statePushFlag,
			&stateFileNameFlag, stateForceFlag, stateYesFlag)
	case common.BootstrapCommand:
		return append(append(baseFlags, getProviderFlags(&configFlag)...), &terraformCacheFlag, &startFlag)
	case common.DestroyCommand:
		return append(append(baseFlags, getProviderFlags(existingConfigFlag)...), &yesFlag, destroyStepsFlag,
			&pipelineTypeFlag, &logsPathFlag, &printLogsFlag, &deletePipelinesFlag)
	case common.AddCustomCommand:
		return append(append(baseFlags, getProviderFlags(existingConfigFlag)...), &keyFlag, &valueFlag, &overwriteFlag)
	case common.DeleteCustomCommand, common.GetCustomCommand:
		return append(append(baseFlags, getProviderFlags(existingConfigFlag)...), &keyFlag)
	case common.MigratePlanCommand:
		return append(baseFlags, &stateFileFlag, importFileFlag(true), &planFileFlag, &typesFileFlag)
	case common.MigrateValidateCommand:
		return append(baseFlags, newStateFileFlag, importFileFlag(true), &planFileFlag)
	case common.MigrateConfigCommand:
		return append(baseFlags, &stateFileFlag, importFileFlag(false))
	case common.ProvisionCommand:
		return append(baseFlags, &wrapperConfigFlag, &stepFlag, &commandFlag, &entrypointFlag, &prefixStepFlag,
			&campaignIdFlag, &pipelineIndexFlag, &insecureFlag)
	default:
		return baseFlags
	}
}

func getProviderFlags(config cli.Flag) []cli.Flag {
	return []cli.Flag{
		config,
		&prefixFlag,
		&projectIdFlag,
		&locationFlag,
		&zoneFlag,
		&gcloudCredentialsJsonFlag,
		&awsRoleArnFlag,
		&oracleRegionFlag,
		&oracleCompartmentIdFlag,
		&oracleProfileFlag,
		&oracleConfigFileFlag,
		&azureSubscriptionIdFlag,
		&azureLocationFlag,
		&azureResourceGroupFlag,
		&azureManagedIdentityIdFlag,
	}
}

func withUsage[T any, C any, VC cli.ValueCreator[T, C]](flag *cli.FlagBase[T, C, VC], usage string) *cli.FlagBase[T, C, VC] {
	copied := *flag
	copied.Usage = usage
	return &copied
}

var existingConfigFlag = withUsage(&configFlag, "config file path and name, only needed when overriding an existing config")

var stateConfigFlag = withUsage(&configFlag, "config file path and name, used to read the prefix")

var destroyStepsFlag = withUsage(&stepsFlag, "comma separated list of steps to destroy")

var stateForceFlag = withUsage(&forceFlag, "overwrite an existing local file on pull")

var stateYesFlag = withUsage(&yesFlag, "skip the push confirmation prompt")

var newStateFileFlag = withUsage(&stateFileFlag, "path to the new OpenTofu state file")

var azureSubscriptionIdFlag = cli.StringFlag{
	Name:        "azure-subscription-id",
	Aliases:     []string{"asid"},
	Sources:     cli.EnvVars(common.AzureSubscriptionIdEnv),
	Value:       "",
	Usage:       "azure subscription id where resources are created, selects the azure provider when set",
	Destination: &flags.Azure.SubscriptionId,
	Required:    false,
}

var azureLocationFlag = cli.StringFlag{
	Name:        "azure-location",
	Aliases:     []string{"aloc"},
	Sources:     cli.EnvVars(model.AzureRegion),
	Value:       "",
	Usage:       "azure location used when creating resources, required with azure-subscription-id",
	Destination: &flags.Azure.Location,
	Required:    false,
}

var azureResourceGroupFlag = cli.StringFlag{
	Name:        "azure-resource-group",
	Aliases:     []string{"arg"},
	Sources:     cli.EnvVars(common.AzureResourceGroupEnv),
	Value:       "",
	Usage:       "existing azure resource group for the agent resources, defaults to <prefix>-<location> which the agent creates and deletes when empty; a provided group must not be shared by the same prefix in another location",
	Destination: &flags.Azure.ResourceGroup,
	Required:    false,
}

var azureManagedIdentityIdFlag = cli.StringFlag{
	Name:        "azure-managed-identity-id",
	Aliases:     []string{"amid"},
	Sources:     cli.EnvVars(common.AzureManagedIdentityIdEnv),
	Value:       "",
	Usage:       "resource id of an existing user-assigned managed identity the jobs run as, instead of the agent-created <prefix>-agent; the agent assigns it the same roles and removes them on delete, but doesn't delete the identity",
	Destination: &flags.Azure.ManagedIdentityId,
	Required:    false,
}

var oracleRegionFlag = cli.StringFlag{
	Name:        "oci-region",
	Aliases:     []string{"or"},
	Sources:     cli.EnvVars(model.OracleRegion),
	Value:       "",
	Usage:       "oracle cloud region used when creating oracle resources",
	Destination: &flags.Oracle.Region,
	Required:    false,
}

var oracleCompartmentIdFlag = cli.StringFlag{
	Name:        "oci-compartment-id",
	Aliases:     []string{"oci-comp"},
	Sources:     cli.EnvVars(common.OracleCompartmentIdEnv),
	Value:       "",
	Usage:       "oracle cloud compartment ocid where resources are created, selects the oracle provider when set",
	Destination: &flags.Oracle.CompartmentId,
	Required:    false,
}

var oracleProfileFlag = cli.StringFlag{
	Name:        "oci-profile",
	Aliases:     []string{"op"},
	Sources:     cli.EnvVars(common.OracleProfileEnv),
	Value:       "",
	Usage:       "oracle cloud config file profile used for credentials, empty uses the default profile",
	Destination: &flags.Oracle.Profile,
	Required:    false,
}

var oracleConfigFileFlag = cli.StringFlag{
	Name:        "oci-config-file",
	Aliases:     []string{"ocf"},
	Sources:     cli.EnvVars(common.OracleConfigFileEnv),
	Value:       "",
	Usage:       "path to the oracle cloud config file used for credentials, empty uses ~/.oci/config",
	Destination: &flags.Oracle.ConfigFile,
	Required:    false,
}

var offlineTrustBundleFlag = cli.StringFlag{
	Name:        "offline-trust-bundle",
	Aliases:     []string{"otb"},
	Sources:     cli.EnvVars("OFFLINE_TRUST_BUNDLE"),
	DefaultText: "",
	Value:       "",
	Usage:       "path to a sigstore trusted root JSON for offline OCI signature verification; empty fetches it via TUF",
	Destination: &flags.OfflineTrustBundle,
	Required:    false,
}

var loggingFlag = cli.StringFlag{
	Name:        "logging",
	Aliases:     []string{"l"},
	Sources:     cli.EnvVars("LOGGING"),
	DefaultText: "info",
	Value:       "info",
	Usage:       "logging level (debug | info | warn | error)",
	Destination: &flags.LogLevel,
}

var configFlag = cli.StringFlag{
	Name:        "config",
	Aliases:     []string{"c"},
	Sources:     cli.EnvVars("CONFIG"),
	Value:       "",
	Usage:       "config file path and name, only needed for first run or when overriding an existing config",
	Destination: &flags.Config,
	Required:    false,
}

var prefixFlag = cli.StringFlag{
	Name:        "prefix",
	Aliases:     []string{"p", "ap", "aws-prefix"},
	Sources:     cli.EnvVars(common.AwsPrefixEnv, common.PrefixEnv),
	DefaultText: "",
	Value:       "",
	Usage:       "prefix used when creating cloud resources, defaults to the config prefix",
	Destination: &flags.Prefix,
	Required:    false,
}

var awsRoleArnFlag = cli.StringFlag{
	Name:        "role-arn",
	Aliases:     []string{"ra"},
	Sources:     cli.EnvVars("ROLE_ARN"),
	DefaultText: "",
	Value:       "",
	Usage:       "role arn for assume role, used when creating aws resources in external account",
	Destination: &flags.AWS.RoleArn,
	Required:    false,
}

var projectIdFlag = cli.StringFlag{
	Name:        "project-id",
	Aliases:     []string{"pid"},
	Sources:     cli.EnvVars(common.GCloudProjectIdEnv),
	DefaultText: "",
	Value:       "",
	Usage:       "project id used when creating gcloud resources",
	Destination: &flags.GCloud.ProjectId,
	Required:    false,
}

var locationFlag = cli.StringFlag{
	Name:        "location",
	Aliases:     []string{"loc"},
	Sources:     cli.EnvVars(common.GCloudLocationEnv),
	DefaultText: "",
	Value:       "",
	Usage:       "location used when creating gcloud resources",
	Destination: &flags.GCloud.Location,
}

var zoneFlag = cli.StringFlag{
	Name:        "zone",
	Aliases:     []string{"z"},
	Sources:     cli.EnvVars(common.GCloudZoneEnv),
	DefaultText: "",
	Value:       "",
	Usage:       "zone used in gcloud run jobs",
	Destination: &flags.GCloud.Zone,
}

var gcloudCredentialsJsonFlag = cli.StringFlag{
	Name:        "google-application-credentials-json",
	Aliases:     []string{"gcj"},
	Sources:     cli.EnvVars("GOOGLE_APPLICATION_CREDENTIALS_JSON"),
	DefaultText: "",
	Value:       "",
	Usage:       "gcloud service account credentials JSON string",
	Destination: &flags.GCloud.CredentialsJson,
}

var allowParallelFlag = cli.BoolFlag{
	Name:        "allow-parallel",
	Aliases:     []string{"apl"},
	Sources:     cli.EnvVars("ALLOW_PARALLEL"),
	Value:       true,
	Usage:       "allow running steps in parallel on first execution cycle",
	Destination: &flags.Pipeline.AllowParallel,
}

var yesFlag = cli.BoolFlag{
	Name:        "yes",
	Aliases:     []string{"y"},
	Sources:     cli.EnvVars("YES"),
	Usage:       "skip confirmation prompt",
	DefaultText: "false",
	Value:       false,
	Destination: &flags.Delete.SkipConfirmation,
}

var skipBucketDelayFlag = cli.BoolFlag{
	Name:        "skip-bucket-creation-delay",
	Aliases:     []string{"sb"},
	Sources:     cli.EnvVars("SKIP_BUCKET_CREATION_DELAY"),
	Usage:       "skip bucket creation delay",
	DefaultText: "false",
	Value:       false,
	Destination: &flags.SkipBucketCreationDelay,
}

var deleteBucketFlag = cli.BoolFlag{
	Name:        "delete-bucket",
	Aliases:     []string{"db"},
	Sources:     cli.EnvVars("DELETE_BUCKET"),
	Usage:       "delete the bucket used by OpenTofu state. For Oracle, the agent-owned KMS vault and key that encrypt the bucket are scheduled for deletion (revertible in the console for ~7 days) only when the bucket is deleted",
	Destination: &flags.Delete.DeleteBucket,
}

var deleteSAFlag = cli.BoolFlag{
	Name:        "delete-service-account",
	Aliases:     []string{"dsa"},
	Sources:     cli.EnvVars("DELETE_SERVICE_ACCOUNT"),
	Usage:       "delete the service account created by service-account command. On Azure the app registration is also purged from deleted items, which needs the Application Administrator or Cloud Application Administrator role, otherwise it stays restorable for 30 days",
	Destination: &flags.Delete.DeleteServiceAccount,
}

var deletePipelinesFlag = cli.BoolFlag{
	Name:        "delete-pipelines",
	Aliases:     []string{"dp"},
	Sources:     cli.EnvVars("DELETE_PIPELINES"),
	Usage:       "delete the step pipelines after the step is destroyed successfully. Needed when a later destroyed step removes resources used by the pipelines of earlier destroyed steps, e.g. the Azure container apps environment for the VPN",
	Destination: &flags.Delete.DeletePipelines,
}

var stepsFlag = cli.StringSliceFlag{
	Name:        "steps",
	Aliases:     []string{"s"},
	Sources:     cli.EnvVars("STEPS"),
	Usage:       "comma separated list of steps to run",
	Destination: &flags.Steps,
}

var pipelineTypeFlag = cli.StringFlag{
	Name:        "pipeline-type",
	Aliases:     []string{"pt"},
	Sources:     cli.EnvVars("PIPELINE_TYPE"),
	DefaultText: string(common.PipelineTypeCloud),
	Value:       string(common.PipelineTypeCloud),
	Usage:       "pipeline execution type (local | cloud), local is meant to be run inside the infralib image",
	Destination: &flags.Pipeline.Type,
	Required:    false,
}

var logsPathFlag = cli.StringFlag{
	Name:        "logs-path",
	Aliases:     []string{"lp"},
	Sources:     cli.EnvVars("LOGS_PATH"),
	DefaultText: "",
	Value:       "",
	Usage:       "path for storing OpenTofu/helm logs when running local pipelines",
	Destination: &flags.Pipeline.LogsPath,
	Required:    false,
}

var printLogsFlag = cli.BoolFlag{
	Name:        "print-logs",
	Aliases:     []string{"pl"},
	Sources:     cli.EnvVars("PRINT_LOGS"),
	Usage:       "print OpenTofu/helm logs to stdout when using local execution",
	Value:       true,
	DefaultText: "true",
	Destination: &flags.Pipeline.PrintLogs,
	Required:    false,
}

var terraformCacheFlag = cli.GenericFlag{
	Name:        "terraform-cache",
	Aliases:     []string{"tc"},
	Sources:     cli.EnvVars("TERRAFORM_CACHE"),
	Usage:       "use OpenTofu caching, pipeline-type local overrides the default to false",
	DefaultText: "true",
	Value:       &flags.Pipeline.TerraformCache,
	Required:    false,
}

var startFlag = cli.BoolFlag{
	Name:        "start",
	Aliases:     []string{"st"},
	Sources:     cli.EnvVars("START"),
	Usage:       "start pipeline execution after creating",
	Value:       true,
	Destination: &flags.Start,
	Required:    false,
}

var forceFlag = cli.BoolFlag{
	Name:        "force",
	Aliases:     []string{"f"},
	Sources:     cli.EnvVars("FORCE"),
	Usage:       "overwrite existing local files. **Warning!** Force deletes the /config subfolder before writing",
	Value:       false,
	Destination: &flags.Force,
	Required:    false,
}

var keyFlag = cli.StringFlag{
	Name:        "key",
	Aliases:     []string{"k"},
	Sources:     cli.EnvVars("KEY"),
	Usage:       "key for the custom parameter",
	Value:       "",
	Destination: &flags.Params.Key,
	Required:    true,
}

var valueFlag = cli.StringFlag{
	Name:        "value",
	Aliases:     []string{"v"},
	Sources:     cli.EnvVars("VALUE"),
	Usage:       "value for the custom parameter",
	Value:       "",
	Destination: &flags.Params.Value,
	Required:    true,
}

var overwriteFlag = cli.BoolFlag{
	Name:        "overwrite",
	Aliases:     []string{"o"},
	Sources:     cli.EnvVars("OVERWRITE"),
	Usage:       "overwrite existing custom parameter value",
	Value:       false,
	Destination: &flags.Params.Overwrite,
	Required:    false,
}

var stateFileFlag = cli.StringFlag{
	Name:        "state-file",
	Aliases:     []string{"sf"},
	Sources:     cli.EnvVars("STATE_FILE"),
	DefaultText: "",
	Value:       "",
	Usage:       "path to the previous OpenTofu state file",
	Destination: &flags.Migrate.StateFile,
	Required:    true,
}

func importFileFlag(required bool) *cli.StringFlag {
	return &cli.StringFlag{
		Name:        "import-file",
		Aliases:     []string{"if"},
		Sources:     cli.EnvVars("IMPORT_FILE"),
		DefaultText: "",
		Value:       "",
		Usage:       "path to the import file",
		Destination: &flags.Migrate.ImportFile,
		Required:    required,
	}
}

var planFileFlag = cli.StringFlag{
	Name:        "plan-file",
	Aliases:     []string{"pl"},
	Sources:     cli.EnvVars("PLAN_FILE"),
	DefaultText: "",
	Value:       "",
	Usage:       "path to the OpenTofu plan file",
	Destination: &flags.Migrate.PlanFile,
	Required:    true,
}

var typesFileFlag = cli.StringFlag{
	Name:        "types-file",
	Aliases:     []string{"tf"},
	Sources:     cli.EnvVars("TYPES_FILE"),
	DefaultText: "",
	Value:       "",
	Usage:       "path for type identifications file",
	Destination: &flags.Migrate.TypesFile,
	Required:    false,
}

var rotateCredentialsFlag = cli.BoolFlag{
	Name:        "rotate-credentials",
	Aliases:     []string{"rc"},
	Sources:     cli.EnvVars("ROTATE_CREDENTIALS"),
	Usage:       "generate new credentials for an existing service account. **Warning!** This will delete any previous keys",
	Value:       false,
	Destination: &flags.ServiceAccount.RotateCredentials,
	Required:    false,
}

var removeUserFlag = cli.BoolFlag{
	Name:        "remove-user",
	Aliases:     []string{"ru"},
	Sources:     cli.EnvVars("REMOVE_USER"),
	Usage:       "used with trust-role, removes an existing service account user in AWS, credentials in GCloud or the app registration in Azure",
	Value:       false,
	Destination: &flags.ServiceAccount.RemoveUser,
	Required:    false,
}

var trustRoleFlag = cli.StringFlag{
	Name:        "trust-role",
	Aliases:     []string{"tr"},
	Sources:     cli.EnvVars("TRUST_ROLE"),
	DefaultText: "",
	Value:       "",
	Usage:       "instead of generating keys adds a trust relationship in AWS role or allows impersonation of the service account in GCloud. Value needs to be arn for AWS and full principal for GCloud, e.g. serviceAccount:email or user:email. Not supported on Oracle Cloud (no impersonation), where the command always outputs an API signing key and a ready-to-paste ~/.oci/config profile. On Azure creates a managed identity instead, which has no secrets, so the CI/CD system signs in with its own OIDC token: the value is \"<oidc issuer url>|<subject>\", e.g. \"https://token.actions.githubusercontent.com|repo:org/repo:ref:refs/heads/main\", and the command outputs the client, tenant and subscription ids for the CI/CD system's Azure login",
	Destination: &flags.ServiceAccount.TrustRole,
	Required:    false,
}

var wrapperConfigFlag = cli.StringFlag{
	Name:        "wrapper-config",
	Aliases:     []string{"wc"},
	Sources:     cli.EnvVars(model.WrapperConfigEnv),
	Value:       "",
	Usage:       "wrapper api config yaml, resolved from secret manager by the pipeline",
	Destination: &flags.Wrapper.Config,
	Required:    false,
}

var stepFlag = cli.StringFlag{
	Name:        "step",
	Sources:     cli.EnvVars("INFRALIB_STEP"),
	Value:       "",
	Usage:       "step name for the current pipeline execution",
	Destination: &flags.Wrapper.Step,
	Required:    false,
}

var commandFlag = cli.StringFlag{
	Name:        "command",
	Sources:     cli.EnvVars("COMMAND"),
	Value:       "",
	Usage:       "infralib command to execute (plan | apply | plan-destroy | apply-destroy | argocd-plan | argocd-apply | argocd-plan-destroy | argocd-apply-destroy)",
	Destination: &flags.Wrapper.Command,
	Required:    false,
}

var entrypointFlag = cli.StringFlag{
	Name:        "entrypoint",
	Sources:     cli.EnvVars("INFRALIB_ENTRYPOINT"),
	Value:       "entrypoint-core.sh",
	Usage:       "path to the infralib-tool entrypoint script",
	Destination: &flags.Wrapper.Entrypoint,
	Required:    false,
}

var prefixStepFlag = cli.StringFlag{
	Name:        "prefix-step",
	Sources:     cli.EnvVars("TF_VAR_prefix"),
	Value:       "",
	Usage:       "step name with cloud prefix",
	Destination: &flags.Wrapper.PrefixStep,
	Required:    false,
}

var campaignIdFlag = cli.StringFlag{
	Name:        "campaign-id",
	Sources:     cli.EnvVars("CAMPAIGN_ID"),
	Value:       "",
	Usage:       "campaign id for the current agent-orchestrated execution, forwarded to the backend handshake; empty runs the wrapper in transparent mode",
	Destination: &flags.Wrapper.CampaignId,
	Required:    false,
}

var pipelineIndexFlag = cli.StringFlag{
	Name:        "pipeline-index",
	Sources:     cli.EnvVars("PIPELINE_INDEX"),
	Value:       "",
	Usage:       "release iteration index for the current pipeline execution, forwarded in the backend handshake",
	Destination: &flags.Wrapper.PipelineIndex,
	Required:    false,
}

var insecureFlag = cli.BoolFlag{
	Name:        "insecure",
	Aliases:     []string{"i"},
	Sources:     cli.EnvVars("INSECURE"),
	Usage:       "allow insecure connections for the wrapper grpc connection",
	Value:       false,
	Destination: &flags.Wrapper.Insecure,
	Required:    false,
}

var statePullFlag = cli.BoolFlag{
	Name:        "pull",
	Usage:       "download the agent state file",
	Value:       false,
	Destination: &flags.State.Pull,
	Required:    false,
}

var statePushFlag = cli.BoolFlag{
	Name:        "push",
	Usage:       "upload the agent state file",
	Value:       false,
	Destination: &flags.State.Push,
	Required:    false,
}

var stateFileNameFlag = cli.StringFlag{
	Name:        "file",
	Sources:     cli.EnvVars("AGENT_STATE_FILE"),
	Value:       "state.yaml",
	Usage:       "local agent state file path for pull and push",
	Destination: &flags.State.File,
	Required:    false,
}
