package cli

import (
	"github.com/entigolabs/entigo-infralib-agent/common"
	"github.com/urfave/cli/v3"
)

func cliCommands() []*cli.Command {
	return []*cli.Command{
		&versionCommand,
		&runCommand,
		&updateCommand,
		&bootstrapCommand,
		&destroyCommand,
		&deleteCommand,
		&SACommand,
		&pullCommand,
		&addCustomCommand,
		&deleteCustomCommand,
		&getCustomCommand,
		&listCustomCommand,
		&migrateConfigCommand,
		&migratePlanCommand,
		&migrateValidateCommand,
		&provisionCommand,
		&stateCommand,
	}
}

var versionCommand = cli.Command{
	Name:        string(common.VersionCommand),
	Aliases:     []string{""},
	Usage:       "show version info",
	Description: "Prints the agent version, build date and commit hash.",
	Action:      action(common.VersionCommand),
	Flags:       cliFlags(common.VersionCommand),
}

var runCommand = cli.Command{
	Name:        string(common.RunCommand),
	Aliases:     []string{""},
	Usage:       "run agent",
	Description: "Processes config steps, creates and executes the step pipelines which apply Entigo Infralib OpenTofu modules.\nRun command only executes a single cycle of the pipeline. Can be used to apply config changes.",
	Action:      action(common.RunCommand),
	Flags:       cliFlags(common.RunCommand),
}

var updateCommand = cli.Command{
	Name:        string(common.UpdateCommand),
	Aliases:     []string{"up"},
	Usage:       "update modules",
	Description: "Processes config steps, creates and executes the step pipelines which apply Entigo Infralib OpenTofu modules.\nUpdate command updates all modules to the latest or specified versions. Returns if there are no updates available.",
	Action:      action(common.UpdateCommand),
	Flags:       cliFlags(common.UpdateCommand),
}

var bootstrapCommand = cli.Command{
	Name:        string(common.BootstrapCommand),
	Aliases:     []string{"bs"},
	Usage:       "bootstraps agent pipeline and build job",
	Description: "Creates the required cloud resources and pipelines for executing the agent run and update commands. If the pipeline already exists, the agent image version will be updated if needed and a new execution of the run command will be started. For AWS, CodePipeline is used; for GCloud, Cloud Run Jobs; for Oracle, DevOps build pipelines (one plan/apply pipeline per step) with a DevOps deployment pipeline for manual approval; for Azure, Container Apps Jobs.",
	Action:      action(common.BootstrapCommand),
	Flags:       cliFlags(common.BootstrapCommand),
}

var destroyCommand = cli.Command{
	Name:        string(common.DestroyCommand),
	Aliases:     []string{"des"},
	Usage:       "execute destroy pipelines",
	Description: "Executes the destroy pipelines in reverse config order.\n**Warning!** This will remove the resources provisioned by the step pipelines.\nAgent automatically approves the changes.",
	Action:      action(common.DestroyCommand),
	Flags:       cliFlags(common.DestroyCommand),
}

var deleteCommand = cli.Command{
	Name:        string(common.DeleteCommand),
	Aliases:     []string{"del"},
	Usage:       "delete agent resources",
	Description: "Processes config steps, removes resources used by the agent, including buckets, pipelines, and roles/service accounts.\n**Warning!** Execute destroy pipelines in reverse config order before running this command. This command will remove all pipelines and resources created by OpenTofu will otherwise remain.",
	Action:      action(common.DeleteCommand),
	Flags:       cliFlags(common.DeleteCommand),
}

var SACommand = cli.Command{
	Name:        string(common.SACommand),
	Aliases:     []string{"sa"},
	Usage:       "create a service account",
	Description: "Creates a service account and a key for the account. Key will be outputted to the stdout.\nThis account can be used for running the agent in a CI/CD pipeline.",
	Action:      action(common.SACommand),
	Flags:       cliFlags(common.SACommand),
}

var pullCommand = cli.Command{
	Name:        string(common.PullCommand),
	Aliases:     []string{"pl"},
	Usage:       "pull agent config yaml and included files",
	Description: "Pulls agent config yaml and the config folders from the S3, Cloud Storage, Oracle Object Storage or Azure Blob Storage bucket. Use the `force` flag to overwrite existing local files.",
	Action:      action(common.PullCommand),
	Flags:       cliFlags(common.PullCommand),
}

var addCustomCommand = cli.Command{
	Name:        string(common.AddCustomCommand),
	Aliases:     []string{"ac"},
	Usage:       "add custom parameter",
	Description: "Adds or updates a custom parameter that can be used in the config file with the `{{ .output-custom.key }}` replacement tag.",
	Action:      action(common.AddCustomCommand),
	Flags:       cliFlags(common.AddCustomCommand),
}

var deleteCustomCommand = cli.Command{
	Name:        string(common.DeleteCustomCommand),
	Aliases:     []string{"dc"},
	Usage:       "delete custom parameter",
	Description: "Deletes a custom parameter.",
	Action:      action(common.DeleteCustomCommand),
	Flags:       cliFlags(common.DeleteCustomCommand),
}

var getCustomCommand = cli.Command{
	Name:        string(common.GetCustomCommand),
	Aliases:     []string{"gc"},
	Usage:       "get custom parameter",
	Description: "Prints the value of a custom parameter.",
	Action:      action(common.GetCustomCommand),
	Flags:       cliFlags(common.GetCustomCommand),
}

var listCustomCommand = cli.Command{
	Name:        string(common.ListCustomCommand),
	Aliases:     []string{"lc"},
	Usage:       "list custom parameters",
	Description: "Lists all custom parameters created by the agent.",
	Action:      action(common.ListCustomCommand),
	Flags:       cliFlags(common.ListCustomCommand),
}

var migrateConfigCommand = cli.Command{
	Name:        string(common.MigrateConfigCommand),
	Aliases:     []string{"mc"},
	Usage:       "Outputs a list of resources with instance indexes that are not matched by the current import file",
	Description: "Outputs a list of resources with instance indexes based on the state file that are not matched by the provided import file.",
	Action:      action(common.MigrateConfigCommand),
	Flags:       cliFlags(common.MigrateConfigCommand),
}

var migratePlanCommand = cli.Command{
	Name:        string(common.MigratePlanCommand),
	Aliases:     []string{"mp"},
	Usage:       "compile a migration plan for OpenTofu",
	Description: "Generates import and rm OpenTofu commands based on the input files. **Warning!** Always check the import and rm commands before executing them.",
	Action:      action(common.MigratePlanCommand),
	Flags:       cliFlags(common.MigratePlanCommand),
}

var migrateValidateCommand = cli.Command{
	Name:        string(common.MigrateValidateCommand),
	Aliases:     []string{"mv"},
	Usage:       "validate a OpenTofu plan file based on the import config",
	Description: "Validate an OpenTofu plan file based on the import config and infralib OpenTofu state. Outputs 3 types of warnings:\n1. If plan wants to create or remove a resource that should be in the infralib state file.\n2. If plan wants to create or remove a resource that has the same type as the type in the import file.\n3. If plan wants to change a value of a resource.",
	Action:      action(common.MigrateValidateCommand),
	Flags:       cliFlags(common.MigrateValidateCommand),
}

var provisionCommand = cli.Command{
	Name:        string(common.ProvisionCommand),
	Aliases:     []string{"pr"},
	Usage:       "execute the Infralib Tool entrypoint, optionally forwarding logs to the portal backend",
	Description: "Used by Infralib wrapper layer. `provision` is executed by a step pipeline. It wraps the Infralib output and, when a `wrapper` block is configured in the agent config, forwards raw stdout log lines and a compact plan summary to the backend over gRPC. Without a wrapper config the invocation is fully transparent. Infralib output goes only to the pipeline's normal stdout. All the options are optional and any missing values fallback to running transparently.",
	Action:      action(common.ProvisionCommand),
	Flags:       cliFlags(common.ProvisionCommand),
}

var stateCommand = cli.Command{
	Name:        string(common.StateCommand),
	Aliases:     []string{"st"},
	Usage:       "show applied module versions grouped by source, or pull/push the agent state file",
	Description: "Without `pull` or `push`, reads `state.yaml` from the agent bucket and prints the applied module versions as YAML grouped by source, version and step. Modules whose last attempted version differs from the applied version are listed under `planned`. Custom modules and modules that have never been applied are listed under `custom` and `not_applied`.\n\nWith `pull`, downloads the state file from the bucket into the local `file`. Use the `force` flag to overwrite an existing local file.\n\nWith `push`, validates the local `file`, prints its applied versions and asks for confirmation before uploading it to the bucket. **Warning!** A misconfigured state file can break agent `run` and `update` executions.",
	Action:      action(common.StateCommand),
	Flags:       cliFlags(common.StateCommand),
}
