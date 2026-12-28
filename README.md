<h1 align="center"> Entigo Infralib Agent</h1>

<p align="center">
  <strong>Provision and continuously update a complete Kubernetes platform on AWS, Google Cloud or Oracle Cloud Infrastructure from a single YAML file.</strong>
</p>

<p align="center">
  <a href="https://github.com/entigolabs/entigo-infralib-agent/releases"><img src="https://img.shields.io/github/v/release/entigolabs/entigo-infralib-agent" alt="Latest release"></a>
  <a href="LICENSE"><img src="https://img.shields.io/github/license/entigolabs/entigo-infralib-agent" alt="License"></a>
  <a href="https://goreportcard.com/report/github.com/entigolabs/entigo-infralib-agent"><img src="https://goreportcard.com/badge/github.com/entigolabs/entigo-infralib-agent" alt="Go report card"></a>
  <a href="https://www.entigo.com/infralib"><img src="https://img.shields.io/badge/website-entigo.com%2Finfralib-blue" alt="Website"></a>
</p>

<p align="center">
  <a href="https://docs.entigo.com">Documentation</a> ·
  <a href="https://www.entigo.com/infralib">Website</a> ·
  <a href="https://github.com/entigolabs/entigo-infralib">Modules</a> ·
  <a href="#commands">Command reference</a>
</p>

---

> **In production since 2023.** Tested nightly against live AWS and Google Cloud accounts. Used by Estonia's Information System Authority (RIA), the Health and Welfare Information Systems Centre (TEHIK).

## What it does

You describe the platform you want in one YAML file — Kubernetes, ArgoCD, observability, DNS and TLS, SSO. This tool creates the cloud resources it needs, resolves module versions, and runs the pipelines that apply them. On every subsequent run it updates everything to the latest tested release and applies your config changes.

It is a Go CLI, not an LLM agent.

## Install

```bash
go install github.com/entigolabs/entigo-infralib-agent@latest
```

```bash
docker pull entigolabs/entigo-infralib-agent                  # Docker Hub
docker pull public.ecr.aws/entigolabs/entigo-infralib-agent   # ECR Public
```

Release images are signed, see [Verifying the image](#verifying-the-image).

Installing with `go install` places the binary in `$(go env GOPATH)/bin` as `entigo-infralib-agent`. Examples below use `ei-agent`, the name used when building from source.

## Documentation

Full configuration reference, command flags, and operational guides: **[docs.entigo.com](https://docs.entigo.com)**. The modules this tool applies live in [entigo-infralib](https://github.com/entigolabs/entigo-infralib).


## License

Entigo Infralib Agent is licensed under the **GNU Affero General Public
License v3.0**. The full text is in [LICENSE](LICENSE). The
[Infralib modules](https://github.com/entigolabs/entigo-infralib) and the
[module releases](https://github.com/entigolabs/entigo-infralib/releases) are
under the same license.

What this means in practice:

- **Running the agent to manage your own infrastructure carries no source
  obligation.** The AGPL covers this program, not the infrastructure it
  provisions or the applications you deploy on the resulting platform. Your
  config files, OpenTofu inputs and workloads are yours.
- **If you modify the agent and let others interact with it over a network,
  the AGPL requires you to offer them the modified source.** This is the
  clause that distinguishes the AGPL from the GPL, and it is the one to read
  carefully if you plan to build a hosted service around a fork.
- **Redistribution of modified versions** — including modified images —
  requires that recipients get the source under the same license.

This summary is for orientation only; the LICENSE file governs, and if the
network clause is material to your plans, take your own legal advice.

Infralib is developed by [Entigo](https://www.entigo.com) and is currently
maintained by the Entigo team rather than an external contributor community.
[Entigo Platform](https://www.entigo.com/platform) is a separate commercial
product that builds on Infralib; Infralib itself does not depend on it and
continues to work without it.


---

## Reference

* [Requirements](#requirements)
* [Compiling Source](#compiling-source)
* [Installation](#installation)
* [Docker](#docker)
    * [Building a local Docker image](#building-a-local-docker-image)
    * [Running the Docker image](#running-the-docker-image)
    * [Using with AWS Profile](#using-with-aws-profile)
    * [Using with Oracle Cloud](#using-with-oracle-cloud)
* [Commands](#commands)
    * [Bootstrap](#bootstrap)
    * [Run](#run)
    * [Update](#update)
    * [Destroy](#destroy)
    * [Delete](#delete)
    * [Service Account](#service-account)
      * [AWS service account](#aws-service-account)
      * [Google Cloud service account](#google-cloud-service-account)
      * [Azure service account](#azure-service-account)
      * [Oracle service account](#oracle-service-account)
    * [Pull](#pull)
    * [State](#state)
    * [Custom Parameters](#custom-parameters)
* [Config](#config)
  * [Including and excluding modules in sources](#including-and-excluding-modules-in-sources)
  * [Auto approval logic](#auto-approval-logic)
  * [Overriding config values](#overriding-config-values)
    * [List indexes](#list-indexes)
    * [Escaping replacement tags](#escaping-replacement-tags)
    * [Optional replacement tags](#optional-replacement-tags)
  * [Including files in steps](#including-files-in-steps)
  * [Including CA certificates](#including-ca-certificates)
  * [Notifications](#notifications)
  * [Encryption](#encryption)
  * [Scheduling](#scheduling)
* [State](#state-1)
  * [Rollback](#rollback)
* [Migration Helper](#migration-helper)
  * [Commands](#migration-commands)
      * [Migrate Config](#migrate-config)
      * [Migrate Plan](#migrate-plan)
      * [Migrate Validate](#migrate-validate)
  * [Import File](#import-file)
  * [Type Identifications File](#type-identifications-file)

## Requirements

AWS Service Account with administrator access, credentials provided by AWS or environment variables.

or

Google Cloud Service Account with owner access, credentials provided by GCP or gcloud cli tool.

or

Oracle Cloud user with policy management access to one compartment, granted by a tenancy administrator:

```
Allow group <your-group> to manage policies in compartment id <compartment-ocid>
```

On the first run the agent writes a `<prefix>-infralib-agent` policy into the same compartment granting itself the rest of the required permissions and waits for it to take effect. The policy is reconciled on every run, and by default it names the executing user by OCID. Use `ORACLE_AGENT_GROUP` to set an existing group instead when different users execute in the same compartment.

Customer secret key for Infralib and auth token for DevOps code repository are generated on the first executing user, and stored in the Vault for later runs. Users in a non-default identity domain, and federated users, need to set `ORACLE_GIT_USERNAME` to `<tenancy-name>/<domain>/<login>` or `<tenancy-name>/Federation/<login>`. It is resolved once, at seeding time, and stored in the Vault alongside the token. Subsequent in-container runs (resource principal) reuse the stored credentials and need only read access to the Vault.

If a stored credential ever stops working it is not replaced automatically: delete the `oracle-customer-secret-key` or `oracle-devops-auth-token` (plus `oracle-git-username`) secret from the agent's Vault and the next local run reseeds it.

## Compiling Source

```go build -o bin/ei-agent main.go```

### Generated documentation

The command descriptions and options in [Commands](#commands) and the config reference in [Config](#config) are generated from code, between `<!-- BEGIN GENERATED: ... -->` and `<!-- END GENERATED: ... -->` markers. Don't edit those blocks by hand, change the source instead:
* command descriptions and flag usages in `cli/commands.go` and `cli/flags.go`
* config field descriptions in the doc comments of the config structs in `model/config.go`, defaults, type hints and required fields in their `default`, `hint` and `required` struct tags and possible values in the `AllowedValues` method of the field type. A field of a struct that is used in several places, like `VPC`, describes only what is common, the parent field describes what differs

Then update README.md with `go generate ./docs`. `go test ./docs` fails when README.md is out of date or a config field has no doc comment. Text outside the markers, such as examples and links, is edited by hand.

After each release the `Docs PR` workflow generates `config.schema.json` and `cli.json` with `go run ./docs/docgen -out dist` and opens a pull request in [entigo-web](https://github.com/entigolabs/entigo-web) when they changed.

## Installation

```go install github.com/entigolabs/entigo-infralib-agent@latest```

This will build and install the binary to $(go env GOPATH)/bin directory. Make sure that the directory is in your PATH.
When using this method, replace `ei-agent` with `entigo-infralib-agent` in the example commands.

## Docker

Prebuilt Docker image is available from

[Docker Hub](https://hub.docker.com/r/entigolabs/entigo-infralib-agent) `entigolabs/entigo-infralib-agent`

or

[Amazon ECR Gallery](https://gallery.ecr.aws/entigolabs/entigo-infralib-agent) `public.ecr.aws/entigolabs/entigo-infralib-agent`

### Verifying the image

Every release pushes one multi-arch image (linux/amd64, linux/arm64) to all registries, so a version has the same sha256 digest everywhere. The [release notes](https://github.com/entigolabs/entigo-infralib-agent/releases) of a version list the registries, the tags and that digest. Images released after v1.15.2 are signed with [cosign](https://docs.sigstore.dev/cosign/system_config/installation/) keyless signing: the signature is made by this repository's release workflow and logged in the public Rekor transparency log, there is no key to distribute.

A tag can be moved, `latest` and the major tag `v1` move with every release, a digest cannot. To check that a tag points to the digest in the release notes:

```bash
docker buildx imagetools inspect public.ecr.aws/entigolabs/entigo-infralib-agent:v1.15.3 --format '{{.Manifest.Digest}}'
```

To verify that the digest was built and signed by this repository's GitHub workflow (replace the digest with the one from the release notes):

```bash
cosign verify --certificate-oidc-issuer https://token.actions.githubusercontent.com \
  --certificate-identity-regexp '^https://github\.com/entigolabs/entigo-infralib-agent/' \
  public.ecr.aws/entigolabs/entigo-infralib-agent@sha256:<digest>
```

The command exits non-zero when there is no valid signature. It works the same with a tag in place of the digest, and prints the digest the tag resolved to (`docker-manifest-digest`). The signature is on the multi-arch image, the digest that a pull by tag resolves; the per-platform digests that `docker images --digests` may show after a pull are not signed separately.

To run exactly the verified image, use the digest instead of a tag. The `version` command prints the version, build date and commit the binary was built from, which should match the release:

```bash
docker run --rm public.ecr.aws/entigolabs/entigo-infralib-agent@sha256:<digest> ei-agent version
```

### Building a local Docker image

```docker build -t entigolabs/entigo-infralib-agent .```

### Running the Docker image

By default, the docker image executes the [Run](#run) command. Config.yaml needs to be mounted into the container. This is required only for the first run or when overriding an existing config.

```docker run --pull always -it --rm -v "$(pwd)/config.yaml":"/etc/ei-agent/config.yaml" -e AWS_ACCESS_KEY_ID=$AWS_ACCESS_KEY_ID -e AWS_SECRET_ACCESS_KEY=$AWS_SECRET_ACCESS_KEY -e AWS_REGION=$AWS_REGION -e AWS_SESSION_TOKEN=$AWS_SESSION_TOKEN -e CONFIG=/etc/ei-agent/config.yaml entigolabs/entigo-infralib-agent```

To execute the [bootstrap](#bootstrap), override the default command.

```docker run --pull always -it --rm -v "$(pwd)/config.yaml":"/etc/ei-agent/config.yaml" -e AWS_ACCESS_KEY_ID=$AWS_ACCESS_KEY_ID -e AWS_SECRET_ACCESS_KEY=$AWS_SECRET_ACCESS_KEY -e AWS_REGION=$AWS_REGION -e AWS_SESSION_TOKEN=$AWS_SESSION_TOKEN -e CONFIG=/etc/ei-agent/config.yaml entigolabs/entigo-infralib-agent ei-agent bootstrap```

### Using with AWS Profile

Example shell script that checks if the AWS SSO login is valid and runs the agent with the specified profile. Make sure to replace the value of `AWS_PROFILE` with your chosen AWS profile name. Initialize the AWS profile with `aws configure sso --profile profile-name` if it doesn't exist. Alternatively to SSO, you can manually edit the `~/.aws/credentials` file to add the profile with access key and secret key with token if using temporary credentials. In that case, you can remove the SSO login check from the script.

```shell
#!/bin/bash

AWS_REGION="eu-north-1"
AWS_PROFILE="profile-name"

echo "Checking SSO login..."
aws sts get-caller-identity --profile "${AWS_PROFILE}" || {
    echo "SSO login required. Running: aws sso login --profile ${AWS_PROFILE}"
    aws sso login --profile "${AWS_PROFILE}"
}

docker run --pull always -it --rm \
    -v "$(pwd)/config":"/etc/ei-agent/config" \
    -v "$(pwd)/config.yaml":"/etc/ei-agent/config.yaml" \
    -v "$HOME/.aws:/root/.aws:ro" \
    -e AWS_REGION="${AWS_REGION}" \
    -e AWS_PROFILE="${AWS_PROFILE}" \
    -e CONFIG=/etc/ei-agent/config.yaml \
    entigolabs/entigo-infralib-agent ei-agent run
```

### Using with Oracle Cloud

The agent resolves Oracle credentials the same way as the `oci` CLI. For local use, create an API key config with `oci setup config`, which writes `~/.oci/config` and a private key PEM. Mount `~/.oci` at the same path inside the container and point `--oci-config-file`/`OCI_CONFIG_FILE` at it — the agent then uses the config as-is, with no edits.

```shell
#!/bin/bash

OCI_REGION="eu-frankfurt-1"
OCI_COMPARTMENT_ID="ocid1.compartment.oc1..aaaa..."

docker run --pull always -it --rm \
    -v "$(pwd)/config":"/etc/ei-agent/config" \
    -v "$(pwd)/config.yaml":"/etc/ei-agent/config.yaml" \
    -v "$HOME/.oci:$HOME/.oci:ro" \
    -e OCI_CONFIG_FILE="$HOME/.oci/config" \
    -e OCI_REGION="${OCI_REGION}" \
    -e OCI_COMPARTMENT_ID="${OCI_COMPARTMENT_ID}" \
    -e CONFIG=/etc/ei-agent/config.yaml \
    entigolabs/entigo-infralib-agent ei-agent run
```

`OCI_COMPARTMENT_ID` selects the Oracle provider and `OCI_REGION` sets the region (equivalent to the `--oci-compartment-id` and `--oci-region` flags). Credentials come from the `DEFAULT` profile of the mounted `~/.oci/config`; use `--oci-profile`/`OCI_PROFILE` to pick another profile, which still falls back to `DEFAULT` for any values it omits.

Mounting `~/.oci` at the host's own path (rather than a fixed `/root/.oci`) is what avoids editing the config: `oci setup config` records an **absolute host path** for `key_file` (e.g. `/Users/you/.oci/oci_api_key.pem`), so the key only resolves inside the container when `~/.oci` is mounted at that same path. If you prefer a fixed `-v "$HOME/.oci:/root/.oci:ro"` mount, edit `key_file` in `~/.oci/config` to the in-container path `/root/.oci/oci_api_key.pem` instead.

## Commands

For bootstrap, run and update commands you must either provide a config file or a prefix value. This is required for creating and finding cloud resources. Bootstrap adds that value as an environment variable for the agent pipeline.

The cloud provider is selected by the credentials/flags supplied: AWS by default, Google Cloud when `--project-id` is set, Oracle Cloud when `--oci-compartment-id` is set and Azure when `--azure-subscription-id` is set. Oracle also requires `--oci-region` and Azure `--azure-location`. Azure credentials are resolved by the Azure SDK default chain (environment, managed identity or the `az login` session). Step executions get the agent's resource group as `AZURE_RESOURCE_GROUP`, the base image looks up the AKS cluster and container registry from it. Azure Container Apps job names are limited to 32 characters and each step gets `<prefix>-<step>-apply-destroy`, so with a 10 character prefix step names can be at most 7 characters, the agent fails before creating resources otherwise.

### bootstrap

<!-- BEGIN GENERATED: cli bootstrap -->
Creates the required cloud resources and pipelines for executing the agent run and update commands. If the pipeline already exists, the agent image version will be updated if needed and a new execution of the run command will be started. For AWS, CodePipeline is used; for GCloud, Cloud Run Jobs; for Oracle, DevOps build pipelines (one plan/apply pipeline per step) with a DevOps deployment pipeline for manual approval; for Azure, Container Apps Jobs.

OPTIONS:
* logging - logging level (debug | info | warn | error) (default: **info**) [$LOGGING]
* config - config file path and name, only needed for first run or when overriding an existing config [$CONFIG]
* prefix - prefix used when creating cloud resources, defaults to the config prefix [$AWS_PREFIX, $PREFIX]
* project-id - project id used when creating gcloud resources [$PROJECT_ID]
* location - location used when creating gcloud resources [$LOCATION]
* zone - zone used in gcloud run jobs [$ZONE]
* google-application-credentials-json - gcloud service account credentials JSON string [$GOOGLE_APPLICATION_CREDENTIALS_JSON]
* role-arn - role arn for assume role, used when creating aws resources in external account [$ROLE_ARN]
* oci-region - oracle cloud region used when creating oracle resources [$OCI_REGION]
* oci-compartment-id - oracle cloud compartment ocid where resources are created, selects the oracle provider when set [$OCI_COMPARTMENT_ID]
* oci-profile - oracle cloud config file profile used for credentials, empty uses the default profile [$OCI_PROFILE]
* oci-config-file - path to the oracle cloud config file used for credentials, empty uses ~/.oci/config [$OCI_CONFIG_FILE]
* azure-subscription-id - azure subscription id where resources are created, selects the azure provider when set [$AZURE_SUBSCRIPTION_ID]
* azure-location - azure location used when creating resources, required with azure-subscription-id [$AZURE_LOCATION]
* azure-resource-group - existing azure resource group for the agent resources, defaults to <prefix>-<location> which the agent creates and deletes when empty; a provided group must not be shared by the same prefix in another location [$AZURE_RESOURCE_GROUP]
* azure-managed-identity-id - resource id of an existing user-assigned managed identity the jobs run as, instead of the agent-created <prefix>-agent; the agent assigns it the same roles and removes them on delete, but doesn't delete the identity [$AZURE_MANAGED_IDENTITY_ID]
* terraform-cache - use OpenTofu caching, pipeline-type local overrides the default to false (default: **true**) [$TERRAFORM_CACHE]
* start - start pipeline execution after creating (default: **true**) [$START]
<!-- END GENERATED: cli bootstrap -->

Example
```bash
bin/ei-agent bootstrap --config=config.yaml --prefix=infralib
```

### run

<!-- BEGIN GENERATED: cli run -->
Processes config steps, creates and executes the step pipelines which apply Entigo Infralib OpenTofu modules.
Run command only executes a single cycle of the pipeline. Can be used to apply config changes.

OPTIONS:
* logging - logging level (debug | info | warn | error) (default: **info**) [$LOGGING]
* config - config file path and name, only needed for first run or when overriding an existing config [$CONFIG]
* prefix - prefix used when creating cloud resources, defaults to the config prefix [$AWS_PREFIX, $PREFIX]
* project-id - project id used when creating gcloud resources [$PROJECT_ID]
* location - location used when creating gcloud resources [$LOCATION]
* zone - zone used in gcloud run jobs [$ZONE]
* google-application-credentials-json - gcloud service account credentials JSON string [$GOOGLE_APPLICATION_CREDENTIALS_JSON]
* role-arn - role arn for assume role, used when creating aws resources in external account [$ROLE_ARN]
* oci-region - oracle cloud region used when creating oracle resources [$OCI_REGION]
* oci-compartment-id - oracle cloud compartment ocid where resources are created, selects the oracle provider when set [$OCI_COMPARTMENT_ID]
* oci-profile - oracle cloud config file profile used for credentials, empty uses the default profile [$OCI_PROFILE]
* oci-config-file - path to the oracle cloud config file used for credentials, empty uses ~/.oci/config [$OCI_CONFIG_FILE]
* azure-subscription-id - azure subscription id where resources are created, selects the azure provider when set [$AZURE_SUBSCRIPTION_ID]
* azure-location - azure location used when creating resources, required with azure-subscription-id [$AZURE_LOCATION]
* azure-resource-group - existing azure resource group for the agent resources, defaults to <prefix>-<location> which the agent creates and deletes when empty; a provided group must not be shared by the same prefix in another location [$AZURE_RESOURCE_GROUP]
* azure-managed-identity-id - resource id of an existing user-assigned managed identity the jobs run as, instead of the agent-created <prefix>-agent; the agent assigns it the same roles and removes them on delete, but doesn't delete the identity [$AZURE_MANAGED_IDENTITY_ID]
* allow-parallel - allow running steps in parallel on first execution cycle (default: **true**) [$ALLOW_PARALLEL]
* steps - comma separated list of steps to run [$STEPS]
* pipeline-type - pipeline execution type (local | cloud), local is meant to be run inside the infralib image (default: **cloud**) [$PIPELINE_TYPE]
* logs-path - path for storing OpenTofu/helm logs when running local pipelines [$LOGS_PATH]
* print-logs - print OpenTofu/helm logs to stdout when using local execution (default: **true**) [$PRINT_LOGS]
* terraform-cache - use OpenTofu caching, pipeline-type local overrides the default to false (default: **true**) [$TERRAFORM_CACHE]
* skip-bucket-creation-delay - skip bucket creation delay (default: **false**) [$SKIP_BUCKET_CREATION_DELAY]
* offline-trust-bundle - path to a sigstore trusted root JSON for offline OCI signature verification; empty fetches it via TUF [$OFFLINE_TRUST_BUNDLE]
<!-- END GENERATED: cli run -->

Example
```bash
bin/ei-agent run --config=config.yaml --prefix=infralib
```

### update

<!-- BEGIN GENERATED: cli update -->
Processes config steps, creates and executes the step pipelines which apply Entigo Infralib OpenTofu modules.
Update command updates all modules to the latest or specified versions. Returns if there are no updates available.

OPTIONS:
* logging - logging level (debug | info | warn | error) (default: **info**) [$LOGGING]
* config - config file path and name, only needed for first run or when overriding an existing config [$CONFIG]
* prefix - prefix used when creating cloud resources, defaults to the config prefix [$AWS_PREFIX, $PREFIX]
* project-id - project id used when creating gcloud resources [$PROJECT_ID]
* location - location used when creating gcloud resources [$LOCATION]
* zone - zone used in gcloud run jobs [$ZONE]
* google-application-credentials-json - gcloud service account credentials JSON string [$GOOGLE_APPLICATION_CREDENTIALS_JSON]
* role-arn - role arn for assume role, used when creating aws resources in external account [$ROLE_ARN]
* oci-region - oracle cloud region used when creating oracle resources [$OCI_REGION]
* oci-compartment-id - oracle cloud compartment ocid where resources are created, selects the oracle provider when set [$OCI_COMPARTMENT_ID]
* oci-profile - oracle cloud config file profile used for credentials, empty uses the default profile [$OCI_PROFILE]
* oci-config-file - path to the oracle cloud config file used for credentials, empty uses ~/.oci/config [$OCI_CONFIG_FILE]
* azure-subscription-id - azure subscription id where resources are created, selects the azure provider when set [$AZURE_SUBSCRIPTION_ID]
* azure-location - azure location used when creating resources, required with azure-subscription-id [$AZURE_LOCATION]
* azure-resource-group - existing azure resource group for the agent resources, defaults to <prefix>-<location> which the agent creates and deletes when empty; a provided group must not be shared by the same prefix in another location [$AZURE_RESOURCE_GROUP]
* azure-managed-identity-id - resource id of an existing user-assigned managed identity the jobs run as, instead of the agent-created <prefix>-agent; the agent assigns it the same roles and removes them on delete, but doesn't delete the identity [$AZURE_MANAGED_IDENTITY_ID]
* steps - comma separated list of steps to run [$STEPS]
* pipeline-type - pipeline execution type (local | cloud), local is meant to be run inside the infralib image (default: **cloud**) [$PIPELINE_TYPE]
* logs-path - path for storing OpenTofu/helm logs when running local pipelines [$LOGS_PATH]
* print-logs - print OpenTofu/helm logs to stdout when using local execution (default: **true**) [$PRINT_LOGS]
* terraform-cache - use OpenTofu caching, pipeline-type local overrides the default to false (default: **true**) [$TERRAFORM_CACHE]
* skip-bucket-creation-delay - skip bucket creation delay (default: **false**) [$SKIP_BUCKET_CREATION_DELAY]
* offline-trust-bundle - path to a sigstore trusted root JSON for offline OCI signature verification; empty fetches it via TUF [$OFFLINE_TRUST_BUNDLE]
<!-- END GENERATED: cli update -->

Example
```bash
bin/ei-agent update --config=config.yaml --prefix=infralib
```

### destroy

<!-- BEGIN GENERATED: cli destroy -->
Executes the destroy pipelines in reverse config order.
**Warning!** This will remove the resources provisioned by the step pipelines.
Agent automatically approves the changes.

OPTIONS:
* logging - logging level (debug | info | warn | error) (default: **info**) [$LOGGING]
* config - config file path and name, only needed when overriding an existing config [$CONFIG]
* prefix - prefix used when creating cloud resources, defaults to the config prefix [$AWS_PREFIX, $PREFIX]
* project-id - project id used when creating gcloud resources [$PROJECT_ID]
* location - location used when creating gcloud resources [$LOCATION]
* zone - zone used in gcloud run jobs [$ZONE]
* google-application-credentials-json - gcloud service account credentials JSON string [$GOOGLE_APPLICATION_CREDENTIALS_JSON]
* role-arn - role arn for assume role, used when creating aws resources in external account [$ROLE_ARN]
* oci-region - oracle cloud region used when creating oracle resources [$OCI_REGION]
* oci-compartment-id - oracle cloud compartment ocid where resources are created, selects the oracle provider when set [$OCI_COMPARTMENT_ID]
* oci-profile - oracle cloud config file profile used for credentials, empty uses the default profile [$OCI_PROFILE]
* oci-config-file - path to the oracle cloud config file used for credentials, empty uses ~/.oci/config [$OCI_CONFIG_FILE]
* azure-subscription-id - azure subscription id where resources are created, selects the azure provider when set [$AZURE_SUBSCRIPTION_ID]
* azure-location - azure location used when creating resources, required with azure-subscription-id [$AZURE_LOCATION]
* azure-resource-group - existing azure resource group for the agent resources, defaults to <prefix>-<location> which the agent creates and deletes when empty; a provided group must not be shared by the same prefix in another location [$AZURE_RESOURCE_GROUP]
* azure-managed-identity-id - resource id of an existing user-assigned managed identity the jobs run as, instead of the agent-created <prefix>-agent; the agent assigns it the same roles and removes them on delete, but doesn't delete the identity [$AZURE_MANAGED_IDENTITY_ID]
* yes - skip confirmation prompt (default: **false**) [$YES]
* steps - comma separated list of steps to destroy [$STEPS]
* pipeline-type - pipeline execution type (local | cloud), local is meant to be run inside the infralib image (default: **cloud**) [$PIPELINE_TYPE]
* logs-path - path for storing OpenTofu/helm logs when running local pipelines [$LOGS_PATH]
* print-logs - print OpenTofu/helm logs to stdout when using local execution (default: **true**) [$PRINT_LOGS]
* delete-pipelines - delete the step pipelines after the step is destroyed successfully. Needed when a later destroyed step removes resources used by the pipelines of earlier destroyed steps, e.g. the Azure container apps environment for the VPN (default: **false**) [$DELETE_PIPELINES]
<!-- END GENERATED: cli destroy -->

Example
```bash
bin/ei-agent destroy --config=config.yaml --prefix=infralib
```

### delete

<!-- BEGIN GENERATED: cli delete -->
Processes config steps, removes resources used by the agent, including buckets, pipelines, and roles/service accounts.
**Warning!** Execute destroy pipelines in reverse config order before running this command. This command will remove all pipelines and resources created by OpenTofu will otherwise remain.

OPTIONS:
* logging - logging level (debug | info | warn | error) (default: **info**) [$LOGGING]
* config - config file path and name, only needed when overriding an existing config [$CONFIG]
* prefix - prefix used when creating cloud resources, defaults to the config prefix [$AWS_PREFIX, $PREFIX]
* project-id - project id used when creating gcloud resources [$PROJECT_ID]
* location - location used when creating gcloud resources [$LOCATION]
* zone - zone used in gcloud run jobs [$ZONE]
* google-application-credentials-json - gcloud service account credentials JSON string [$GOOGLE_APPLICATION_CREDENTIALS_JSON]
* role-arn - role arn for assume role, used when creating aws resources in external account [$ROLE_ARN]
* oci-region - oracle cloud region used when creating oracle resources [$OCI_REGION]
* oci-compartment-id - oracle cloud compartment ocid where resources are created, selects the oracle provider when set [$OCI_COMPARTMENT_ID]
* oci-profile - oracle cloud config file profile used for credentials, empty uses the default profile [$OCI_PROFILE]
* oci-config-file - path to the oracle cloud config file used for credentials, empty uses ~/.oci/config [$OCI_CONFIG_FILE]
* azure-subscription-id - azure subscription id where resources are created, selects the azure provider when set [$AZURE_SUBSCRIPTION_ID]
* azure-location - azure location used when creating resources, required with azure-subscription-id [$AZURE_LOCATION]
* azure-resource-group - existing azure resource group for the agent resources, defaults to <prefix>-<location> which the agent creates and deletes when empty; a provided group must not be shared by the same prefix in another location [$AZURE_RESOURCE_GROUP]
* azure-managed-identity-id - resource id of an existing user-assigned managed identity the jobs run as, instead of the agent-created <prefix>-agent; the agent assigns it the same roles and removes them on delete, but doesn't delete the identity [$AZURE_MANAGED_IDENTITY_ID]
* yes - skip confirmation prompt (default: **false**) [$YES]
* delete-bucket - delete the bucket used by OpenTofu state. For Oracle, the agent-owned KMS vault and key that encrypt the bucket are scheduled for deletion (revertible in the console for ~7 days) only when the bucket is deleted (default: **false**) [$DELETE_BUCKET]
* delete-service-account - delete the service account created by service-account command. On Azure the app registration is also purged from deleted items, which needs the Application Administrator or Cloud Application Administrator role, otherwise it stays restorable for 30 days (default: **false**) [$DELETE_SERVICE_ACCOUNT]
<!-- END GENERATED: cli delete -->

Example
```bash
bin/ei-agent delete --config=config.yaml --prefix=infralib
```

### service-account

<!-- BEGIN GENERATED: cli service-account -->
Creates a service account and a key for the account. Key will be outputted to the stdout.
This account can be used for running the agent in a CI/CD pipeline.

OPTIONS:
* logging - logging level (debug | info | warn | error) (default: **info**) [$LOGGING]
* config - config file path and name, only needed when overriding an existing config [$CONFIG]
* prefix - prefix used when creating cloud resources, defaults to the config prefix [$AWS_PREFIX, $PREFIX]
* project-id - project id used when creating gcloud resources [$PROJECT_ID]
* location - location used when creating gcloud resources [$LOCATION]
* zone - zone used in gcloud run jobs [$ZONE]
* google-application-credentials-json - gcloud service account credentials JSON string [$GOOGLE_APPLICATION_CREDENTIALS_JSON]
* role-arn - role arn for assume role, used when creating aws resources in external account [$ROLE_ARN]
* oci-region - oracle cloud region used when creating oracle resources [$OCI_REGION]
* oci-compartment-id - oracle cloud compartment ocid where resources are created, selects the oracle provider when set [$OCI_COMPARTMENT_ID]
* oci-profile - oracle cloud config file profile used for credentials, empty uses the default profile [$OCI_PROFILE]
* oci-config-file - path to the oracle cloud config file used for credentials, empty uses ~/.oci/config [$OCI_CONFIG_FILE]
* azure-subscription-id - azure subscription id where resources are created, selects the azure provider when set [$AZURE_SUBSCRIPTION_ID]
* azure-location - azure location used when creating resources, required with azure-subscription-id [$AZURE_LOCATION]
* azure-resource-group - existing azure resource group for the agent resources, defaults to <prefix>-<location> which the agent creates and deletes when empty; a provided group must not be shared by the same prefix in another location [$AZURE_RESOURCE_GROUP]
* azure-managed-identity-id - resource id of an existing user-assigned managed identity the jobs run as, instead of the agent-created <prefix>-agent; the agent assigns it the same roles and removes them on delete, but doesn't delete the identity [$AZURE_MANAGED_IDENTITY_ID]
* rotate-credentials - generate new credentials for an existing service account. **Warning!** This will delete any previous keys (default: **false**) [$ROTATE_CREDENTIALS]
* remove-user - used with trust-role, removes an existing service account user in AWS, credentials in GCloud or the app registration in Azure (default: **false**) [$REMOVE_USER]
* trust-role - instead of generating keys adds a trust relationship in AWS role or allows impersonation of the service account in GCloud. Value needs to be arn for AWS and full principal for GCloud, e.g. serviceAccount:email or user:email. Not supported on Oracle Cloud (no impersonation), where the command always outputs an API signing key and a ready-to-paste ~/.oci/config profile. On Azure creates a managed identity instead, which has no secrets, so the CI/CD system signs in with its own OIDC token: the value is "<oidc issuer url>|<subject>", e.g. "https://token.actions.githubusercontent.com|repo:org/repo:ref:refs/heads/main", and the command outputs the client, tenant and subscription ids for the CI/CD system's Azure login [$TRUST_ROLE]
<!-- END GENERATED: cli service-account -->

Example
```bash
bin/ei-agent service-account --prefix=infralib
```

#### AWS service account

On AWS the account is an IAM user `<prefix>-service-account-<region>` with access keys, or with trust-role an IAM role of the same name. Both get the policy `<prefix>-service-account-<region>`. It can't create IAM roles, so it can't bootstrap. OpenTofu runs in CodeBuild as the build role, not as this account.

| Permissions | Resources | Why |
|-------------|-----------|-----|
| `s3:GetObject*`, `PutObject`, `DeleteObject*`, `ListBucket*` | agent bucket | Config, generated code, plans and state |
| `s3:Get/PutBucketPolicy`, `Get/PutEncryptionConfiguration`, `Get/PutBucketVersioning`, `Get/PutLifecycleConfiguration`, `PutBucketTagging` | agent bucket | Keep the bucket settings and [encryption](#encryption) current |
| `codebuild:CreateProject`, `UpdateProject`, `BatchGetProjects` | `<prefix>-*` | A plan and apply project per step |
| `codepipeline:Create/Update/GetPipeline`, `GetPipelineState`, `Start/Stop/GetPipelineExecution`, `ListPipelineExecutions`, `ListActionExecutions`, `TagResource` | `<prefix>-*` | A pipeline per step: create, run, follow |
| `codepipeline:PutApprovalResult`, `DisableStageTransition` | `<prefix>-*` | Auto-approve when the step allows it, block a new pipeline's plan stage and the destroy stages until the agent runs them |
| `iam:GetRole`, `PassRole` | build, pipeline and schedule roles | Assign the roles to projects, pipelines and schedules |
| `iam:CreateServiceLinkedRole` | `AWSServiceRoleForAutoScaling` | Needed by EKS node groups |
| `dynamodb:DescribeTable` | lock table | Check the OpenTofu lock table |
| `logs:DescribeLogGroups`, `DescribeLogStreams`, `GetLogEvents`, `AssociateKmsKey`, `PutRetentionPolicy` | `<prefix>-log` | Show build logs, set encryption and retention |
| `ssm:GetParameter` | all parameters | `{{ .output-custom.key }}` can name any parameter |
| `secretsmanager:GetSecretValue`, `CreateSecret`, `PutSecretValue`, `DescribeSecret`, `DeleteSecret`, `RestoreSecret`, `TagResource` | `entigo-infralib-*` | Source credentials and notification config |
| `kms:Decrypt`, `GenerateDataKey` | account keys | Customer-encrypted bucket, parameters and secrets |
| `scheduler:Get/Create/Update/DeleteSchedule` | run and update schedules | Schedules from the config |
| `ecr:GetAuthorizationToken` and pull actions | private ECR sources | Pull modules without a username |
| `sts:GetCallerIdentity`, `organizations:DescribeOrganization` | `*` | `{{ .agent.accountId }}`, `{{ .agent.organizationId }}` |

On AWS the config sources are used to grant pull access to private Amazon ECR sources without a username, scoped to the repositories under the source path. When only prefix is given and the bucket or its config doesn't exist, no ECR access is granted. Rerun the command after adding such a source.

The other roles are created by bootstrap:

| Role | Trusted by | Permissions | Why |
|------|------------|-------------|-----|
| `<prefix>-build-<region>` | CodeBuild | `AdministratorAccess`, `<prefix>-build-<region>` | Runs OpenTofu, which also creates IAM roles |
| `<prefix>-pipeline-<region>` | CodePipeline | `<prefix>-pipeline-<region>` | Read the bucket, start builds |
| `<prefix>-agent-schedule-<region>` | EventBridge Scheduler | `codepipeline:StartPipelineExecution` | Scheduled run and update |

#### Google Cloud service account

On Google Cloud the account is a service account `<prefix>-sa-<location>` with a key, or with trust-role the given principal gets `roles/iam.serviceAccountTokenCreator` to impersonate it. OpenTofu runs in Cloud Run jobs as the agent service account, not as this account.

| Role | Scope | Why |
|------|-------|-----|
| `roles/editor` | project, the account itself | Cloud Run jobs, Cloud Deploy pipelines, schedules and the bucket |
| `roles/iam.securityAdmin` | project, the account itself | Keep the agent service account's IAM bindings current |
| `roles/secretmanager.admin` | project | Source credentials and notification config |

The other service account is created by bootstrap:

| Service account | Used by | Roles | Why |
|-----------------|---------|-------|-----|
| `<prefix>-agent-<location>`, max 30 characters | Cloud Run, Cloud Deploy, Cloud Scheduler | Project: `editor`, `iam.securityAdmin`, `iam.serviceAccountAdmin`, `container.admin`, `secretmanager.secretAccessor`, `iam.roleAdmin`, `servicenetworking.networksAdmin`<br>Itself: `editor`, `iam.securityAdmin`, `iam.serviceAccountAdmin` | Runs OpenTofu: GKE, service accounts, roles, IAM bindings, service networking |

#### Azure service account

On Azure the account is an Entra ID app registration `<prefix>-sa` with a certificate, or with trust-role a managed identity `<prefix>-sa`. It can't bootstrap, since that creates role assignments. The certificate is self-signed and valid for 100 years, or as long as an app management policy allows, which needs the Global Reader role to read. Only its public part is uploaded. The command outputs the client, tenant and subscription IDs and a PEM file with the certificate and private key: save it and set `AZURE_CLIENT_ID`, `AZURE_TENANT_ID`, `AZURE_SUBSCRIPTION_ID` and `AZURE_CLIENT_CERTIFICATE_PATH`. Rerun with rotate-credentials to replace all previous certificates. Registering the app needs the tenant default user rights, the Application Developer role, or `Application.ReadWrite.OwnedBy` when run as a service principal.

| Role | Scope | Why |
|------|-------|-----|
| Contributor | agent resource group | Manage and start the Container Apps jobs |
| Key Vault Administrator | agent resource group | Secrets and the key in the agent vault |
| Storage Blob Data Contributor | agent resource group | Config, generated code, plans and state |

The other identities are created by bootstrap:

| Identity | Used by | Roles | Why |
|----------|---------|-------|-----|
| `<prefix>-agent`, or `azure-managed-identity-id` | Container Apps jobs | Owner on the subscription (Contributor if Owner can't be assigned), Key Vault Administrator on the agent vault, Storage Blob Data Contributor on the storage account | Runs OpenTofu, which also creates role assignments |
| `<prefix>-storage` | storage account | Key Vault Crypto Service Encryption User | Storage encryption with the agent key |

#### Oracle service account

On Oracle Cloud the account is a user `<prefix>-sa` in the group `<prefix>-sa-group`, with the compartment policy `<prefix>-sa`. It can't manage policies, keys or buckets, so it can't bootstrap or widen its own access. The command needs a tenancy administrator, since OCI creates users and groups only in the tenancy root.

| Permissions | Resources | Why |
|-------------|-----------|-----|
| `manage devops-family` | compartment | Build and deployment pipelines: create, update, push the build spec, run |
| `manage secret-family` | compartment | Read the bootstrap credentials, store source, wrapper and custom secrets |
| `read vaults`, `use keys` | compartment | Encrypt and decrypt with the agent key, without managing it |
| `read buckets`, `manage objects` | agent bucket | Config, generated code and OpenTofu outputs |
| `read log-groups`, `read log-content` | compartment | Read the plan changes from the DevOps log |
| `use ons-topics` | compartment | Manual approval notifications |

The other policies are created by bootstrap:

| Policy | Granted to | Permissions | Why |
|--------|------------|-------------|-----|
| `<prefix>-infralib` | build pipelines in the compartment | `manage all-resources` in the compartment | Runs OpenTofu |
| `<prefix>-infralib-kms` | Object Storage service | `use keys` on the agent key | Bucket encryption |
| `<prefix>-infralib-agent` | the user running the agent, or `ORACLE_AGENT_GROUP` | the agent's own calls | Bootstrap with only `manage policies`, see [Requirements](#requirements) |

### pull

<!-- BEGIN GENERATED: cli pull -->
Pulls agent config yaml and the config folders from the S3, Cloud Storage, Oracle Object Storage or Azure Blob Storage bucket. Use the `force` flag to overwrite existing local files.

OPTIONS:
* logging - logging level (debug | info | warn | error) (default: **info**) [$LOGGING]
* config - config file path and name, only needed when overriding an existing config [$CONFIG]
* prefix - prefix used when creating cloud resources, defaults to the config prefix [$AWS_PREFIX, $PREFIX]
* project-id - project id used when creating gcloud resources [$PROJECT_ID]
* location - location used when creating gcloud resources [$LOCATION]
* zone - zone used in gcloud run jobs [$ZONE]
* google-application-credentials-json - gcloud service account credentials JSON string [$GOOGLE_APPLICATION_CREDENTIALS_JSON]
* role-arn - role arn for assume role, used when creating aws resources in external account [$ROLE_ARN]
* oci-region - oracle cloud region used when creating oracle resources [$OCI_REGION]
* oci-compartment-id - oracle cloud compartment ocid where resources are created, selects the oracle provider when set [$OCI_COMPARTMENT_ID]
* oci-profile - oracle cloud config file profile used for credentials, empty uses the default profile [$OCI_PROFILE]
* oci-config-file - path to the oracle cloud config file used for credentials, empty uses ~/.oci/config [$OCI_CONFIG_FILE]
* azure-subscription-id - azure subscription id where resources are created, selects the azure provider when set [$AZURE_SUBSCRIPTION_ID]
* azure-location - azure location used when creating resources, required with azure-subscription-id [$AZURE_LOCATION]
* azure-resource-group - existing azure resource group for the agent resources, defaults to <prefix>-<location> which the agent creates and deletes when empty; a provided group must not be shared by the same prefix in another location [$AZURE_RESOURCE_GROUP]
* azure-managed-identity-id - resource id of an existing user-assigned managed identity the jobs run as, instead of the agent-created <prefix>-agent; the agent assigns it the same roles and removes them on delete, but doesn't delete the identity [$AZURE_MANAGED_IDENTITY_ID]
* force - overwrite existing local files. **Warning!** Force deletes the /config subfolder before writing (default: **false**) [$FORCE]
<!-- END GENERATED: cli pull -->

Example
```bash
bin/ei-agent pull --prefix=infralib
```

### state

<!-- BEGIN GENERATED: cli state -->
Without `pull` or `push`, reads `state.yaml` from the agent bucket and prints the applied module versions as YAML grouped by source, version and step. Modules whose last attempted version differs from the applied version are listed under `planned`. Custom modules and modules that have never been applied are listed under `custom` and `not_applied`.

With `pull`, downloads the state file from the bucket into the local `file`. Use the `force` flag to overwrite an existing local file.

With `push`, validates the local `file`, prints its applied versions and asks for confirmation before uploading it to the bucket. **Warning!** A misconfigured state file can break agent `run` and `update` executions.

OPTIONS:
* logging - logging level (debug | info | warn | error) (default: **info**) [$LOGGING]
* config - config file path and name, used to read the prefix [$CONFIG]
* prefix - prefix used when creating cloud resources, defaults to the config prefix [$AWS_PREFIX, $PREFIX]
* project-id - project id used when creating gcloud resources [$PROJECT_ID]
* location - location used when creating gcloud resources [$LOCATION]
* zone - zone used in gcloud run jobs [$ZONE]
* google-application-credentials-json - gcloud service account credentials JSON string [$GOOGLE_APPLICATION_CREDENTIALS_JSON]
* role-arn - role arn for assume role, used when creating aws resources in external account [$ROLE_ARN]
* oci-region - oracle cloud region used when creating oracle resources [$OCI_REGION]
* oci-compartment-id - oracle cloud compartment ocid where resources are created, selects the oracle provider when set [$OCI_COMPARTMENT_ID]
* oci-profile - oracle cloud config file profile used for credentials, empty uses the default profile [$OCI_PROFILE]
* oci-config-file - path to the oracle cloud config file used for credentials, empty uses ~/.oci/config [$OCI_CONFIG_FILE]
* azure-subscription-id - azure subscription id where resources are created, selects the azure provider when set [$AZURE_SUBSCRIPTION_ID]
* azure-location - azure location used when creating resources, required with azure-subscription-id [$AZURE_LOCATION]
* azure-resource-group - existing azure resource group for the agent resources, defaults to <prefix>-<location> which the agent creates and deletes when empty; a provided group must not be shared by the same prefix in another location [$AZURE_RESOURCE_GROUP]
* azure-managed-identity-id - resource id of an existing user-assigned managed identity the jobs run as, instead of the agent-created <prefix>-agent; the agent assigns it the same roles and removes them on delete, but doesn't delete the identity [$AZURE_MANAGED_IDENTITY_ID]
* pull - download the agent state file (default: **false**)
* push - upload the agent state file (default: **false**)
* file - local agent state file path for pull and push (default: **state.yaml**) [$AGENT_STATE_FILE]
* force - overwrite an existing local file on pull (default: **false**) [$FORCE]
* yes - skip the push confirmation prompt (default: **false**) [$YES]
<!-- END GENERATED: cli state -->

More info in [State](#state-1).

Example
```bash
bin/ei-agent state --prefix=infralib
bin/ei-agent state --prefix=infralib --pull
bin/ei-agent state --prefix=infralib --push --file=state.yaml
```

### provision

<!-- BEGIN GENERATED: cli provision -->
Used by Infralib wrapper layer. `provision` is executed by a step pipeline. It wraps the Infralib output and, when a `wrapper` block is configured in the agent config, forwards raw stdout log lines and a compact plan summary to the backend over gRPC. Without a wrapper config the invocation is fully transparent. Infralib output goes only to the pipeline's normal stdout. All the options are optional and any missing values fallback to running transparently.

OPTIONS:
* logging - logging level (debug | info | warn | error) (default: **info**) [$LOGGING]
* wrapper-config - wrapper api config yaml, resolved from secret manager by the pipeline [$WRAPPER_CONFIG]
* step - step name for the current pipeline execution [$INFRALIB_STEP]
* command - infralib command to execute (plan | apply | plan-destroy | apply-destroy | argocd-plan | argocd-apply | argocd-plan-destroy | argocd-apply-destroy) [$COMMAND]
* entrypoint - path to the infralib-tool entrypoint script (default: **entrypoint-core.sh**) [$INFRALIB_ENTRYPOINT]
* prefix-step - step name with cloud prefix [$TF_VAR_prefix]
* campaign-id - campaign id for the current agent-orchestrated execution, forwarded to the backend handshake; empty runs the wrapper in transparent mode [$CAMPAIGN_ID]
* pipeline-index - release iteration index for the current pipeline execution, forwarded in the backend handshake [$PIPELINE_INDEX]
* insecure - allow insecure connections for the wrapper grpc connection (default: **false**) [$INSECURE]
<!-- END GENERATED: cli provision -->

### Custom Parameters

Agent has helpful commands for managing custom parameters that can be used in the config file with the `{{ .output-custom.key }}` replacement tag. These commands are:
* `add-custom` - for adding or updating a custom parameter
* `delete-custom` - for deleting a custom parameter
* `get-custom` - for getting a custom parameter value
* `list-custom` - for listing all custom parameters created by the agent

Optionally, prefix will be used to pull the config and config is used to check for an encryption module. If present, the created key will be encrypted with customer encryption. More info in [Encryption](#encryption).

#### add-custom

<!-- BEGIN GENERATED: cli add-custom -->
Adds or updates a custom parameter that can be used in the config file with the `{{ .output-custom.key }}` replacement tag.

OPTIONS:
* logging - logging level (debug | info | warn | error) (default: **info**) [$LOGGING]
* config - config file path and name, only needed when overriding an existing config [$CONFIG]
* prefix - prefix used when creating cloud resources, defaults to the config prefix [$AWS_PREFIX, $PREFIX]
* project-id - project id used when creating gcloud resources [$PROJECT_ID]
* location - location used when creating gcloud resources [$LOCATION]
* zone - zone used in gcloud run jobs [$ZONE]
* google-application-credentials-json - gcloud service account credentials JSON string [$GOOGLE_APPLICATION_CREDENTIALS_JSON]
* role-arn - role arn for assume role, used when creating aws resources in external account [$ROLE_ARN]
* oci-region - oracle cloud region used when creating oracle resources [$OCI_REGION]
* oci-compartment-id - oracle cloud compartment ocid where resources are created, selects the oracle provider when set [$OCI_COMPARTMENT_ID]
* oci-profile - oracle cloud config file profile used for credentials, empty uses the default profile [$OCI_PROFILE]
* oci-config-file - path to the oracle cloud config file used for credentials, empty uses ~/.oci/config [$OCI_CONFIG_FILE]
* azure-subscription-id - azure subscription id where resources are created, selects the azure provider when set [$AZURE_SUBSCRIPTION_ID]
* azure-location - azure location used when creating resources, required with azure-subscription-id [$AZURE_LOCATION]
* azure-resource-group - existing azure resource group for the agent resources, defaults to <prefix>-<location> which the agent creates and deletes when empty; a provided group must not be shared by the same prefix in another location [$AZURE_RESOURCE_GROUP]
* azure-managed-identity-id - resource id of an existing user-assigned managed identity the jobs run as, instead of the agent-created <prefix>-agent; the agent assigns it the same roles and removes them on delete, but doesn't delete the identity [$AZURE_MANAGED_IDENTITY_ID]
* key - **required**, key for the custom parameter [$KEY]
* value - **required**, value for the custom parameter [$VALUE]
* overwrite - overwrite existing custom parameter value (default: **false**) [$OVERWRITE]
<!-- END GENERATED: cli add-custom -->

Example
```bash
bin/ei-agent add-custom --key=custom-key --value=custom-value
```

#### delete-custom

<!-- BEGIN GENERATED: cli delete-custom -->
Deletes a custom parameter.

OPTIONS:
* logging - logging level (debug | info | warn | error) (default: **info**) [$LOGGING]
* config - config file path and name, only needed when overriding an existing config [$CONFIG]
* prefix - prefix used when creating cloud resources, defaults to the config prefix [$AWS_PREFIX, $PREFIX]
* project-id - project id used when creating gcloud resources [$PROJECT_ID]
* location - location used when creating gcloud resources [$LOCATION]
* zone - zone used in gcloud run jobs [$ZONE]
* google-application-credentials-json - gcloud service account credentials JSON string [$GOOGLE_APPLICATION_CREDENTIALS_JSON]
* role-arn - role arn for assume role, used when creating aws resources in external account [$ROLE_ARN]
* oci-region - oracle cloud region used when creating oracle resources [$OCI_REGION]
* oci-compartment-id - oracle cloud compartment ocid where resources are created, selects the oracle provider when set [$OCI_COMPARTMENT_ID]
* oci-profile - oracle cloud config file profile used for credentials, empty uses the default profile [$OCI_PROFILE]
* oci-config-file - path to the oracle cloud config file used for credentials, empty uses ~/.oci/config [$OCI_CONFIG_FILE]
* azure-subscription-id - azure subscription id where resources are created, selects the azure provider when set [$AZURE_SUBSCRIPTION_ID]
* azure-location - azure location used when creating resources, required with azure-subscription-id [$AZURE_LOCATION]
* azure-resource-group - existing azure resource group for the agent resources, defaults to <prefix>-<location> which the agent creates and deletes when empty; a provided group must not be shared by the same prefix in another location [$AZURE_RESOURCE_GROUP]
* azure-managed-identity-id - resource id of an existing user-assigned managed identity the jobs run as, instead of the agent-created <prefix>-agent; the agent assigns it the same roles and removes them on delete, but doesn't delete the identity [$AZURE_MANAGED_IDENTITY_ID]
* key - **required**, key for the custom parameter [$KEY]
<!-- END GENERATED: cli delete-custom -->

#### get-custom

<!-- BEGIN GENERATED: cli get-custom -->
Prints the value of a custom parameter.

OPTIONS:
* logging - logging level (debug | info | warn | error) (default: **info**) [$LOGGING]
* config - config file path and name, only needed when overriding an existing config [$CONFIG]
* prefix - prefix used when creating cloud resources, defaults to the config prefix [$AWS_PREFIX, $PREFIX]
* project-id - project id used when creating gcloud resources [$PROJECT_ID]
* location - location used when creating gcloud resources [$LOCATION]
* zone - zone used in gcloud run jobs [$ZONE]
* google-application-credentials-json - gcloud service account credentials JSON string [$GOOGLE_APPLICATION_CREDENTIALS_JSON]
* role-arn - role arn for assume role, used when creating aws resources in external account [$ROLE_ARN]
* oci-region - oracle cloud region used when creating oracle resources [$OCI_REGION]
* oci-compartment-id - oracle cloud compartment ocid where resources are created, selects the oracle provider when set [$OCI_COMPARTMENT_ID]
* oci-profile - oracle cloud config file profile used for credentials, empty uses the default profile [$OCI_PROFILE]
* oci-config-file - path to the oracle cloud config file used for credentials, empty uses ~/.oci/config [$OCI_CONFIG_FILE]
* azure-subscription-id - azure subscription id where resources are created, selects the azure provider when set [$AZURE_SUBSCRIPTION_ID]
* azure-location - azure location used when creating resources, required with azure-subscription-id [$AZURE_LOCATION]
* azure-resource-group - existing azure resource group for the agent resources, defaults to <prefix>-<location> which the agent creates and deletes when empty; a provided group must not be shared by the same prefix in another location [$AZURE_RESOURCE_GROUP]
* azure-managed-identity-id - resource id of an existing user-assigned managed identity the jobs run as, instead of the agent-created <prefix>-agent; the agent assigns it the same roles and removes them on delete, but doesn't delete the identity [$AZURE_MANAGED_IDENTITY_ID]
* key - **required**, key for the custom parameter [$KEY]
<!-- END GENERATED: cli get-custom -->

#### list-custom

<!-- BEGIN GENERATED: cli list-custom -->
Lists all custom parameters created by the agent.

OPTIONS:
* logging - logging level (debug | info | warn | error) (default: **info**) [$LOGGING]
* config - config file path and name, only needed when overriding an existing config [$CONFIG]
* prefix - prefix used when creating cloud resources, defaults to the config prefix [$AWS_PREFIX, $PREFIX]
* project-id - project id used when creating gcloud resources [$PROJECT_ID]
* location - location used when creating gcloud resources [$LOCATION]
* zone - zone used in gcloud run jobs [$ZONE]
* google-application-credentials-json - gcloud service account credentials JSON string [$GOOGLE_APPLICATION_CREDENTIALS_JSON]
* role-arn - role arn for assume role, used when creating aws resources in external account [$ROLE_ARN]
* oci-region - oracle cloud region used when creating oracle resources [$OCI_REGION]
* oci-compartment-id - oracle cloud compartment ocid where resources are created, selects the oracle provider when set [$OCI_COMPARTMENT_ID]
* oci-profile - oracle cloud config file profile used for credentials, empty uses the default profile [$OCI_PROFILE]
* oci-config-file - path to the oracle cloud config file used for credentials, empty uses ~/.oci/config [$OCI_CONFIG_FILE]
* azure-subscription-id - azure subscription id where resources are created, selects the azure provider when set [$AZURE_SUBSCRIPTION_ID]
* azure-location - azure location used when creating resources, required with azure-subscription-id [$AZURE_LOCATION]
* azure-resource-group - existing azure resource group for the agent resources, defaults to <prefix>-<location> which the agent creates and deletes when empty; a provided group must not be shared by the same prefix in another location [$AZURE_RESOURCE_GROUP]
* azure-managed-identity-id - resource id of an existing user-assigned managed identity the jobs run as, instead of the agent-created <prefix>-agent; the agent assigns it the same roles and removes them on delete, but doesn't delete the identity [$AZURE_MANAGED_IDENTITY_ID]
<!-- END GENERATED: cli list-custom -->

### Version

<!-- BEGIN GENERATED: cli version -->
Prints the agent version, build date and commit hash.

OPTIONS:
* logging - logging level (debug | info | warn | error) (default: **info**) [$LOGGING]
<!-- END GENERATED: cli version -->

Example
```bash
bin/ei-agent version
```

## Config

Config is provided with a YAML file:

<!-- BEGIN GENERATED: config yaml -->
```yaml
prefix: string
sources:
  - url: oci://public.ecr.aws/entigolabs/entigo-infralib-release | path
    version: stable | semver | branch
    force_version: bool
    include: []string
    exclude: []string
    username: string
    password: string
    insecure: bool
    repo_path: string
    ca_file: string
    use_oci_digests: bool
    verify_signature: bool
agent_version: latest | semver
base_image_source: string
base_image_version: stable | semver
enable_opentofu: deprecated - bool
use_oci_proxy: bool
destinations:
  - name: string
    git:
      url: string
      key: string
      key_password: string
      insecure_host_key: bool
      username: string
      password: string
      author_name: string
      author_email: string
      insecure: bool
      ca_file: string
notifications:
  - name: string
    context: string
    message_types: []string
    slack:
      token: string
      channel_id: string
    teams:
      webhook_url: string
    api:
      url: string
      wrapper_url: string
      headers: map[string]string
      oauth:
        client_id: string
        client_secret: string
        token_url: string
        scopes: []string
      insecure: bool
      ca_file: string
schedule:
  update_cron: string
provider:
  inputs: map[string]any
  aws:
    ignore_tags:
      key_prefixes: []string
      keys: []string
    default_tags:
      tags: map[string]string
    endpoints: map[string]string
  kubernetes:
    ignore_annotations: []string
    ignore_labels: []string
vpc:
  attach: bool
  id: string
  subnet_ids: multiline string
  security_group_ids: multiline string
steps:
  - name: string
    type: terraform | argocd-apps
    approve: deprecated - minor | major | never | always | force | reject
    manual_approve_run: always | changes | removes | never | reject
    manual_approve_update: always | changes | removes | never | reject
    base_image_source: string
    base_image_version: stable | semver
    vpc:
      attach: bool
      id: string
      subnet_ids: multiline string
      security_group_ids: multiline string
    kubernetes_cluster_name: string
    argocd_namespace: string
    provider:
      inputs: map[string]any
      aws:
        ignore_tags:
          key_prefixes: []string
          keys: []string
        default_tags:
          tags: map[string]string
        endpoints: map[string]string
      kubernetes:
        ignore_annotations: []string
        ignore_labels: []string
    modules:
      - name: string
        source: string
        http_username: string
        http_password: string
        version: stable | semver
        default_module: bool
        inputs: map[string]any
```
<!-- END GENERATED: config yaml -->
Complex values need to be as multiline strings with | symbol.

<!-- BEGIN GENERATED: config fields -->
* prefix - prefix used for AWS/GCloud/Oracle resources, bucket folders/files and OpenTofu resources, limit 10 characters, overwritten by the prefix flag/env var.
* sources - list of source repositories for Entigo Infralib modules.
  * url - **required**, url of the source repository or path to the local directory. Path must start with `./` or `../`. Path will set force_version to true and use `local` as the version. Path only works with the local pipeline execution type.
  * version - highest version of Entigo Infralib modules to use, semver, branch or `stable` which means the latest release of the source repository. Overwritten by module version. Default: **stable**.
  * force_version - sets the specified version to all modules that use this source, useful for specifying a branch or tag instead of semver or digest for OCI. Modules with forced version always allow running in parallel during executions. **Warning!** Before changing from true to false, force a version that follows semver. Default: **false**.
  * include - list of module sources to exclusively include from the source repository.
  * exclude - list of module sources to exclude from the source repository.
  * username - username for git or OCI registry authentication. Not needed for private Amazon ECR registries, the agent uses an authorization token from its AWS credentials. Cross-account registries require repository policies that allow the agent's principal to pull. The token is valid for 12 hours, manually started pipelines fail after that until the agent runs again.
  * password - password for git or OCI registry authentication, it's recommended to use custom replacement tags, e.g. `"{{ .output-custom.git-password }}"`.
  * insecure - skip certificate verification for the git or OCI registry connection. Default: **false**.
  * repo_path - path to the git repository root directory, default uses Go's TempDir to create a directory named after the repository url. Use debug logging to see the path. **Warning!** Agent prunes the repo to match the remote.
  * ca_file - name of the CA certificate file in the `./ca-certificates` folder to use for git authentication.
  * use_oci_digests - use OCI digests for module sources instead of version tags when using OCI source with version tag. For the Entigo Infralib release source this also pins the step base images to the digests from the release manifest starting from release v1.25.7, unless base_image_version is set. Default: **false**.
  * verify_signature - verify the OCI index signature of an OCI source, true value forces use_oci_digests to true as well. The index must be signed by the Release workflow of the GitHub repository the source is released from, found by naming convention: a source `<registry>/<org>/<name>-release` must be signed by `github.com/<org>/<name>` or `github.com/<org>/<name>-source`, any other source `<registry>/<org>/<name>` by `github.com/<org>/<name>`. Non-OCI sources and sources without an `<org>/<name>` path are skipped with a warning. Default: **false**.
* agent_version - image version of Entigo Infralib Agent to use.
* base_image_source - source of Entigo Infralib Base Image to use.
* base_image_version - image version of Entigo Infralib Base Image to use, default uses the version from step.
* enable_opentofu - **deprecated**, make Infralib use OpenTofu instead of Terraform. OpenTofu is always used, remove the field. Default: **true**.
* use_oci_proxy - replace OCI source url host with proxy if registry proxy module has been applied, excluding modules that are part of the same step as the proxy module. Default: **false**.
* destinations - list of destinations where the agent will push the generated step files, in addition to the default bucket.
  * name - name of the destination.
  * git - git repository must be accessible by the agent. For authentication, use either key or username/password. For the key and password, it's recommended to use custom replacement tags, e.g. `"{{ .output-custom.git-key }}"`.
    * url - url of the git repository.
    * key - PEM encoded private key for authentication.
    * key_password - password for the private key.
    * insecure_host_key - accept any host key when using private key. Default: **false**.
    * username - username for authentication.
    * password - password for authentication.
    * author_name - author name for commits. Default: **Entigo Infralib Agent**.
    * author_email - author email for commits. Default: **no-reply@localhost**.
    * insecure - allow insecure connection. Default: **false**.
    * ca_file - name of the CA certificate file in the `./ca-certificates` folder to use for git authentication.
* notifications - send notifications with selected types, each notifier can only use one subtype.
  * name - name of the notifier.
  * context - extra context added to the notification.
  * message_types - list of types of messages to send. Possible values: `started | approvals | modules | sources | progress | schedule | success | failure`. Default: **`[approvals, failure]`**. More info in [Message types](#message-types).
  * slack - send notifications to slack.
    * token - slack access token, it's recommended to use custom replacement tags, e.g. `"{{ .output-custom.slack-token }}"`.
    * channel_id - slack channel id.
  * teams - send notifications to teams.
    * webhook_url - webhook url for the teams channel, possible options include Teams Workflow or Power Automate, more info in [go-teams-notify GitHub](https://github.com/atc0005/go-teams-notify?tab=readme-ov-file#using-teams-client-workflows-context-option).
  * api - send notifications to a custom API.
    * url - url for the api.
    * wrapper_url - enables gRPC connection while provisioning for sending logs and plan summaries. Full URL of the backend endpoint (`https://host[:port][/path]`). The path segment is preserved and prepended to gRPC method names. When omitted, provision runs the entrypoint transparently. When set, the config is stored in Secret Manager and injected into each pipeline execution as the `WRAPPER_CONFIG` env var. More info in [provision](#provision).
    * headers - key-value pair of headers to add to the request.
    * oauth - oauth2 configuration for the api.
      * client_id - **required**, oauth2 client id.
      * client_secret - **required**, oauth2 client secret, it's recommended to use custom replacement tags.
      * token_url - **required**, oauth2 token endpoint url.
      * scopes - oauth2 scopes to request.
    * insecure - skip certificate verification for the api and oauth token url, use plaintext for the wrapper gRPC connection. Default: **false**.
    * ca_file - name of the CA certificate file in the `./ca-certificates` folder to trust for the api, wrapper and oauth token url connections.
* schedule - allows scheduling CodePipeline/Cloud Run Job executions. More info in [Scheduling](#scheduling).
  * update_cron - cron expression in UTC for scheduling agent update executions.
* provider - provider values to add for all OpenTofu steps.
  * inputs - variables for provider tf file.
  * aws - aws provider default tags, ignore tags and endpoints to add.
    * ignore_tags - tags the aws provider ignores.
      * key_prefixes - tag key prefixes to ignore.
      * keys - tag keys to ignore.
    * default_tags - tags the aws provider adds to all resources.
      * tags - tags to add.
    * endpoints - custom aws service endpoints, keyed by service name.
  * kubernetes - kubernetes provider ignore annotations and labels to add.
    * ignore_annotations - annotations the kubernetes provider ignores.
    * ignore_labels - labels the kubernetes provider ignores.
* vpc - default vpc for the agent run and update jobs and for the steps. Steps attach to it unless `attach` is set to `false`, step vpc fields override the matching root fields and the module output based step defaults are only used without a root vpc. Only config and custom output replacement tags are supported, because the agent jobs are created before any module outputs exist. Removing it also removes the vpc from the agent jobs. Oracle agent pipelines only pick up changes on bootstrap. Azure agent jobs move to the Container Apps environment of the subnet, which must already exist; a job with a running execution isn't moved, run bootstrap after it finishes. The root vpc doesn't use `attach`.
  * attach - attach vpc to code build/cloud run job, default **nil**. When nil, the value is `true` for `argocd-apps` steps and for all steps when the root vpc is set.
  * id - vpc id, gcloud network name.
  * subnet_ids - subnet ids, only the first one is used for gcloud, oracle and azure.
  * security_group_ids - security group ids, oracle uses them as NSG ids, not used by gcloud and azure.
* steps - list of steps to execute.
  * name - **required**, name of the step.
  * type - **required**, type of the step. Possible values: `terraform | argocd-apps`.
  * approve - **deprecated**, approval type for the step. Replaced by manual_approve_run and manual_approve_update. Possible values: `minor | major | never | always | force | reject`. Default: **always**. More info in [Auto approval logic](#auto-approval-logic).
  * manual_approve_run - approval type for the step when using the run command. Possible values: `always | changes | removes | never | reject`. Default: **changes**. More info in [Auto approval logic](#auto-approval-logic).
  * manual_approve_update - approval type for the step when using the update command. Possible values: `always | changes | removes | never | reject`. Default: **removes**. More info in [Auto approval logic](#auto-approval-logic).
  * base_image_source - source of Entigo Infralib Base Image to use.
  * base_image_version - image version of Entigo Infralib Base Image to use, default uses the newest module version.
  * vpc - vpc values to add for code build/cloud run job/container instance. Empty fields are filled from the root vpc or, without a root vpc, from the typed output of a vpc module: id gcloud default `{{ .toutput.vpc.vpc_name }}`, aws, oracle and azure default `{{ .toutput.vpc.vpc_id }}`; subnet_ids gcloud default `[{{ .toutput.vpc.private_subnets[0] }}]`, aws default `[{{ .toptout.vpc.control_subnets | .toutput.vpc.private_subnets }}]`, oracle default `[{{ .toutput.vpc.private_subnets[0] }}]`, azure default `[{{ .toutput.vpc.container_apps_subnets[0] }}]` (the step runs in the Container Apps environment that already uses the first subnet, the agent doesn't create one); security_group_ids aws default `[{{ .toutput.vpc.pipeline_security_group }}]`, others no default.
    * attach - attach vpc to code build/cloud run job, default **nil**. When nil, the value is `true` for `argocd-apps` steps and for all steps when the root vpc is set.
    * id - vpc id, gcloud network name.
    * subnet_ids - subnet ids, only the first one is used for gcloud, oracle and azure.
    * security_group_ids - security group ids, oracle uses them as NSG ids, not used by gcloud and azure.
  * kubernetes_cluster_name - kubernetes cluster name for argocd-apps steps, gcloud default `{{ .toutput.gke.cluster_name }}`, aws default `{{ .toutput.eks.cluster_name }}`.
  * argocd_namespace - kubernetes namespace for argocd-apps steps. Default: **argocd**.
  * provider - provider values to add.
    * inputs - variables for provider tf file.
    * aws - aws provider default tags, ignore tags and endpoints to add.
      * ignore_tags - tags the aws provider ignores.
        * key_prefixes - tag key prefixes to ignore.
        * keys - tag keys to ignore.
      * default_tags - tags the aws provider adds to all resources.
        * tags - tags to add.
      * endpoints - custom aws service endpoints, keyed by service name.
    * kubernetes - kubernetes provider ignore annotations and labels to add.
      * ignore_annotations - annotations the kubernetes provider ignores.
      * ignore_labels - labels the kubernetes provider ignores.
  * modules - list of modules to apply.
    * name - **required**, name of the module.
    * source - source of the OpenTofu module, can be an external git repository beginning with git:: or git@.
    * http_username - username for external repository authentication.
    * http_password - password for external repository authentication.
    * version - highest version of the module to use.
    * default_module - when using `tmodule` replacement, default module will be used if multiple modules of the same type exist. Default: **false**.
    * inputs - map of inputs for the module, string values need to be quoted. If missing, inputs are optionally read from a yaml file that must be located in the `./config/<stepName>` directory with a name `<moduleName>.yaml`.
<!-- END GENERATED: config fields -->

### Including and excluding modules in sources

Agent associates modules with sources for requesting module files.
Module association is done by checking if a source includes a module.
This is done by checking the source list from top to bottom.
Source includes a module if:
* source config `include` property contains the module source
* source config `exclude` property does not contain the module source
* module source path is a subdirectory in source `modules` folder

For modules in steps with type `argocd-apps`, agent currently prefixes the `k8s` part of the path in the module source automatically.

Example
```yaml
sources:
  - url: oci://public.ecr.aws/entigolabs/entigo-infralib-release
    exclude: ["argocd"]
    include:
      - aws/eks
  - url: https://github.com/entigolabs/entigo-infralib
```

### Auto approval logic

Each step can be configured how it automatically approves infrastructure changes for the agent's `run` and `update` commands. To decide when to auto approve changes. If the planning stage of a step finds no changes, then the pipeline apply stage will be skipped. If only one of the `manual_approve_*` properties is set for a step, then the other property uses the default value. Possible values for the `manual_approve_run` and `manual_approve_update` are:
* `always` - will ask for user manual approval when resources are added, changed or removed.
* `changes` - will ask for user manual approval when resources are changed or removed. (default for `manual_approve_run`).
* `removes` - will ask for user manual approval when resources are removed (default for `manual_approve_update`).
* `never` - will never ask for manual approval. (**DANGEROUS!**)
* `reject` - stop the pipeline instead of approving, marks the step as failed. This can be used to generate plan files without applying them.

Step property `approve` has been deprecated and replaced by `manual_approve_run` and `manual_approve_update`. If none of those fields is set then `approve` will be used with default `always` value for backwards compatibility.

When using the `approve` property, auto approve type is only considered when resources will be changed. Adding resources doesn't require manual approval. Destroying resources always requires manual approval, except when using type `force`. Approve `always` means that manual approval is required, `never` means that agent approves automatically. Types `major` and `minor` require manual approval only when any of the step modules has a major or minor semver version change. Modules with external source require manual approval.

### Overriding config values

Step, module and input field values can be overwritten by using replacement tags `{{ .type.key }}`. Possible replacement tags are:

| Type            | Key / Format                | Example                               | Description                                                                                                                                                               |
|-----------------|-----------------------------|---------------------------------------|---------------------------------------------------------------------------------------------------------------------------------------------------------------------------|
| `agent`         | version.stepName.moduleName | `.agent.version.infra.eks`            | Configured version of the specified module.                                                                                                                               |
|                 | accountId                   | `.agent.accountId`                    | Configured AWS account ID.                                                                                                                                                |
|                 | organizationId              | `.agent.organizationId`               | AWS organization ID, Google Cloud organization ID or Oracle tenancy OCID. Empty if not in an organization.                                                                |
|                 | region                      | `.agent.region`                       | Configured cloud provider region.                                                                                                                                         |
|                 | resourceGroup               | `.agent.resourceGroup`                | Resource group of the agent's resources, only supported for Azure provider.                                                                                               |
|                 | uniqueSuffix                | `.agent.uniqueSuffix`                 | 8 lowercase letters and digits hashed from prefix, account (AWS account, Google project, Oracle compartment or Azure subscription) and region, for globally unique names. |
|                 | vaultId                     | `.agent.vaultId`                      | Managed Oracle Vault OCID, only supported for Oracle provider.                                                                                                            |
|                 | providerDomain              | `.agent.providerDomain`               | Cloud provider domain of the region, e.g. `amazonaws.com`, `googleapis.com` or `oraclecloud.com`.                                                                         |
| `config`        | fieldName                   | `.config.prefix`                      | Value from the provided config field. Config replacement does not support indexed paths.                                                                                  |
| `module`        | name                        | `.module.name`                        | Name of the module itself (for module inputs and input files only).                                                                                                       |
|                 | source                      | `.module.source`                      | Source of the module itself (for module inputs and input files only).                                                                                                     |
| `optout`        | stepName.moduleName.key     | `.optout.infra.eks.cluster_arn`       | Optional value from OpenTofu output from specific step/module. Defaults to empty string.                                                                                  |
| `output`        | stepName.moduleName.key     | `.output.infra.eks.cluster_arn`       | Value from OpenTofu output from specific step/module.                                                                                                                     |
| `output-custom` | key                         | `.output-custom.param-key`            | Value from AWS SSM parameter, GCloud SM or OCI Vault.                                                                                                                     |
| `step`          | name                        | `.step.name`                          | Name of the step containing the module.                                                                                                                                   |
| `tinput`        | type.Key                    | `.tinput.argocd.argocd.global.domain` | Value from a module inputs in the current step. Falls back to values files for argocd-apps steps                                                                          |
| `tmodule`       | type                        | `.tmodule.eks`                        | Name of the module with a specified type.                                                                                                                                 |
| `toptmodule`    | type                        | `.toptmodule.eks`                     | Optional name of the module with a specified type.                                                                                                                        |
| `toptout`       | type.key                    | `.toptout.eks.cluster_arn`            | Optional value from OpenTofu output based on module type. Defaults to empty string.                                                                                       |
| `toptin`        | type.key                    | `.toptin.argocd.argocd.global.domain` | Optional value from a module inputs in the current step, fallback same as `tinput`. Defaults to empty string.                                                             |
| `toutput`       | type.key                    | `.toutput.eks.cluster_arn`            | Value from OpenTofu output based on module type.                                                                                                                          |
| `tsmodule`      | type                        | `.tsmodule.eks`                       | Name of the typed module in the current step.                                                                                                                             |

For output types, if the value is not found from OpenTofu output, then the value is requested from AWS SSM Parameter Store, Google Cloud Secret Manager, or OCI Vault.

For example, `{{ .output.stepName.moduleName.key-1 }}` will be overwritten with the value from OpenTofu output `moduleName__key-1`. As a fallback, uses SSM Parameter Store parameter `/entigo-infralib/config.prefix-stepName-moduleName-parentStep/key-1`.

It's possible to build a custom array by using yaml multiline string, even mixing replaced values with inputted values. For example creating a list of strings for OpenTofu:
```yaml
inputs:
  key-1: |
    ["{{ .output.stepName.moduleName.key-1 }}", "value-1", "value-2"]
```

#### List indexes

If the parameter type is StringList then it's possible to use an index to get a specific value, e.g. `{{ .output.stepName.moduleName.key-1[0] }}` or a slice by using a range, e.g. `[0-1]`. In case of OpenTofu output, it's also possible to use a map key as the index, e.g. `{{ .output.stepName.moduleName.key-1[key-2] }}`.

#### Escaping replacement tags

Replacement tags support escaping with inner ``{{`{{ }}`}}`` tags. For example, ``{{`{{ .dbupdate }}`}}`` will be replaced with `{{ .dbupdate }}`. This can be used to pass helm template values through the agent.

#### Optional replacement tags

If the output value is optional then use `optout` or `toptout`, it will replace the value with an empty string if the module or output is not found. This also applies to `toptin`. Optional tag can be combined with the `|` operation to add (multiple) fallback values. Quotation marks can be used to provide a default value. For example `{{ .optout.stepName.ModuleName.key-1 | "default" }}`.

#### Required replacement tags

A chain of optional values can be marked as required as a whole by ending it with `required`. If every value in the chain resolves to an empty string then the agent fails with an error naming the whole tag, instead of replacing the tag with an empty string. This allows every value in the chain to be optional, which makes cross cloud chains both safe and order independent.

```yaml
inputs:
  name: '{{ .toptin.aws-alb.global.internalGateway | .toptin.google-gateway-global.internalGateway | required }}'
  host: '{{ .toptout.route53.int_domain | .toptout.dns.int_domain | required }}'
```

`required` is a reserved word, it never provides a value itself. It must be the last value in the chain and must be preceded by at least one value. It can't be combined with a default value or with an `agent` value, both of which always resolve.

### Including files in steps

It's possible to include files in steps by adding the files into a `./config/<stepName>/include` subdirectory. File names can't include `main.tf`, `provider.tf` or `backend.conf` as they are reserved for the agent. For ArgoCD, reserved name is `argocd.yaml` and named files for every module `module-name.yaml`. Files will be copied into the step directory which is used by OpenTofu and ArgoCD as step context.

### Including CA certificates

It's possible to include CA certificates by adding the files into a `./ca-certificates` subdirectory. Files will be copied into the bucket root and each step directory for Infralib.

### Notifications

The agent emits lifecycle events at three nested levels of granularity so external systems can observe progress and outcomes:

* **Agent execution** — the entire agent invocation. Emits a start event and a terminal success or failure event.
* **Pipeline** — each release iteration applied by the agent. A `run` command applies a single release (one pipeline). An `update` command can apply multiple releases sequentially, each emitting its own start, success, or failure events.
* **Step** — each configuration step within a pipeline. Emits start, success, failure, or skipped events.

**Failure cascade.** The levels nest: a step failure surfaces as a pipeline failure, which surfaces as an agent failure.

**Subscriptions.** Lifecycle events are grouped into *message types*. Each notifier configured under `notifications` subscribes to specific message types via `message_types`, so the same event stream can be routed to different channels at different levels of detail (e.g. `failure` to a low-noise human channel, `progress` to an API integration). When `message_types` is omitted, the default is `[approvals, failure]`.

**Delivery.** Notifier delivery is asynchronous and best-effort within the agent. A notifier returning an error is logged but does not abort the agent or block other notifiers.

**Pre-initialization failures.** Failures that occur before the notification manager is constructed (cloud provider client setup, reading the root config from the bucket, parsing the notifications block itself) cannot be delivered through this system. Those are the responsibility of whatever runs the agent (Kubernetes Job, AWS CodeBuild, Cloud Run Job, etc.) via process exit code and container logs.

#### Message types

* `started` — the agent execution has started. Fires once at the beginning of the execution, after the notification manager is constructed. Includes the command and the agent's cloud identifier.
* `success` — the agent execution finished successfully. Fires once at the end of a successful execution.
* `failure` — an agent-level failure. Fires once on any error reachable after the notification manager has been constructed (resource setup, encryption setup, updater construction, or a propagated pipeline failure). Includes the error message.
* `progress` — pipeline and step lifecycle. Carries:
  * Pipeline `starting` / `success` / `failure` for each release iteration, with the source versions being applied.
  * Step `starting` / `success` / `failure` / `skipped` for each configuration step. A step is `skipped` when no changed modules are found.
* `approvals` — the pipeline is waiting for manual approval. Includes the planned changes and a link to the pipeline. Also fires when an approval is granted.
* `modules` — list of modules that will be applied across all steps. Fires once near the start of the agent execution.
* `sources` — list of sources and their resolved releases. Fires once at the start of the release loop.
* `schedule` — emitted when the agent's update schedule is added, modified, or removed during bootstrap.

#### API

When configuring API notifications, the agent will send requests to the specified URL. The OpenAPI specification for the endpoints is in the [openapi/notification-api.yaml](./openapi/notification-api.yaml).

### Encryption

Agent uses default cloud provider encryption settings if no encryption module is present in config.

Currently, infralib only supports customer provided encryption in AWS with KMS. When KMS module is present in the config file, agent will use the KMS arn from the module OpenTofu output to configure the S3 bucket and CloudWatch log groups to use KMS by default. Agent will also use the KMS when creating Parameter Store parameters and Secret Manager secrets. Agent applies those changes only when a previous execution has successfully applied the KMS module. Meaning, only objects that have been put in S3 after the KMS module was applied will be encrypted with it.

Oracle Cloud manages encryption differently: the agent provisions and owns its own KMS vault and key automatically and uses it to encrypt the state bucket and every Vault-stored parameter and secret. It does not consume a KMS module from the config (the encryption module and customer-provided key apply to AWS only), so no encryption configuration is required.

### Scheduling

Agent supports scheduling agent CodePipeline/Cloud Run Job executions by configuring the `schedule` section in the config file.
[bootstrap](#bootstrap) command must be executed initially to create the required agent jobs.

Cron expressions must be in UTC timezone and valid according to the selected cloud provider. Removing the expression will also remove the scheduled execution.

#### AWS

Uses EventBridge Scheduler. [Cron expression format](https://docs.aws.amazon.com/eventbridge/latest/userguide/eb-scheduled-rule-pattern.html) is `Minutes Hours Day-of-month Month Day-of-week Year`.

Initial creation of schedule requires admin privileges to create the required role that can start the CodePipeline execution.
Subsequent updates can be also be done with a generated [service account](#service-account).

#### GCloud

Uses Google Cloud Scheduler. [Uses unix-cron format](https://cloud.google.com/scheduler/docs/configuring/cron-job-schedules) `Minutes Hours Day-of-month Month Day-of-week`.

Scheduler doesn't support all Cloud locations. Agent will try to use the configured location. If not supported, agent will use a fallback location based on the region:

| Region Prefix | Fallback Location       |
|---------------|-------------------------|
| africa        | europe-west1            |
| asia          | asia-east1              |
| australia     | australia-southeast1    |
| europe        | europe-west1            |
| me            | me-central2             |
| northamerica  | northamerica-northeast1 |
| southamerica  | southamerica-east1      |
| us            | us-central1             |

Supported locations can change in the future. If configured location starts supporting scheduler then agent will create a new schedule in that location. Older schedule must be manually removed, otherwise both schedules will start Job executions.

#### Oracle

Scheduling is not yet supported for Oracle Cloud. A configured `update_cron` is ignored with a warning; run the agent's update command on an external schedule (e.g. a cron job or CI pipeline) instead.

#### Azure

Uses the schedule trigger of the agent update Container Apps job. [Cron expression format](https://learn.microsoft.com/en-us/azure/container-apps/jobs#scheduled-jobs) is `Minutes Hours Day-of-month Month Day-of-week`.

## State

Agent stores the current state of the applied modules in a cloud provider bucket as a `state.yaml` file:

```yaml
steps:
  - name: name of the step
    applied_at: timestamp when the step was successfully applied
    modules:
      - name: name of the module
        applied_version: semver, last successfully applied or skipped version
        version: semver, last version that was attempted to be applied
        source: source of the module, matching the source url of the source which includes the module
```

Agent updates the state file after each successful execution or skipping of a step. If a step fails, then the state file is not updated and the last successfully applied version is kept. This means that if `update` command fails then the next `run` command will re-apply the last successfully applied version of the module, while the next `update` command will attempt to re-apply the last attempted version of the module.

When the source of a module changes, agent will treat it as a new provisioning and will use the latest or configured version of the new source. Source can change if a different source includes the module than previously.

### Rollback

**Warning!** Rolling back versions can only be done if the module changes are backwards compatible. For example, kubernetes version upgrades can't be downgraded.
Carefully verify the planned changes before approving the pipeline when rolling back versions.

**Warning! Use at your own risk.** This can also be used to perform a roll forward to skip versions when there are no breaking changes between versions.

Rolling back module versions can be done in 2 ways:
1. **Recommended** Set the config source `force_version` value to `true` and `version` to the desired version.
2. **Advanced** Download the state file and modify the versions in the state file to the desired version. Upload the modified state file back to the bucket. Run the agent with `run` command and it will apply the specified versions.


## Migration Helper

Agent includes 3 commands to help migrate from existing OpenTofu state to Entigo Infralib modules: [migrate-config](#migrate-config), [migrate-plan](#migrate-plan) and [migrate-validate](#migrate-validate).

Config command requires a OpenTofu v4 state file. Plan and validate commands require the state file and an OpenTofu plan file. Infralib state and plan files can be obtained from the bucket used by agent. It's possible to combine the approval type `reject` with `run` command argument `steps` to generate plan files without applying them for the chosen steps. Plan files need to be manually converted into JSON format by using OpenTofu.

First generate an import configuration with `migrate-config`. Modify the generated lines to remove any resources that don't need migrating. If needed, split any config items into source and destination blocks. That's only necessary if source and destination don't have any matching fields from name, module and indexes.

Using the import config, generate OpenTofu import commands with the `migrate-plan` command. After executing the commands, run the pipelines with the approval type `reject` to generate a new plan. Optionally, use the `migrate-validate` command to validate the new plan along with the new state.

### Migration Commands

#### migrate-config

<!-- BEGIN GENERATED: cli migrate-config -->
Outputs a list of resources with instance indexes based on the state file that are not matched by the provided import file.

OPTIONS:
* logging - logging level (debug | info | warn | error) (default: **info**) [$LOGGING]
* state-file - **required**, path to the previous OpenTofu state file [$STATE_FILE]
* import-file - path to the import file [$IMPORT_FILE]
<!-- END GENERATED: cli migrate-config -->

More info in [Migration Helper](#migration-helper).

Example
```bash
bin/ei-agent migrate-config --state-file=state-file.json
```

#### migrate-plan

<!-- BEGIN GENERATED: cli migrate-plan -->
Generates import and rm OpenTofu commands based on the input files. **Warning!** Always check the import and rm commands before executing them.

OPTIONS:
* logging - logging level (debug | info | warn | error) (default: **info**) [$LOGGING]
* state-file - **required**, path to the previous OpenTofu state file [$STATE_FILE]
* import-file - **required**, path to the import file [$IMPORT_FILE]
* plan-file - **required**, path to the OpenTofu plan file [$PLAN_FILE]
* types-file - path for type identifications file [$TYPES_FILE]
<!-- END GENERATED: cli migrate-plan -->

More info in [Migration Helper](#migration-helper).

Example
```bash
bin/ei-agent migrate-plan --state-file=state-file.json --plan-file=plan.json --import-file=import-file.yaml
```

#### migrate-validate

<!-- BEGIN GENERATED: cli migrate-validate -->
Validate an OpenTofu plan file based on the import config and infralib OpenTofu state. Outputs 3 types of warnings:
1. If plan wants to create or remove a resource that should be in the infralib state file.
2. If plan wants to create or remove a resource that has the same type as the type in the import file.
3. If plan wants to change a value of a resource.

OPTIONS:
* logging - logging level (debug | info | warn | error) (default: **info**) [$LOGGING]
* state-file - **required**, path to the new OpenTofu state file [$STATE_FILE]
* import-file - **required**, path to the import file [$IMPORT_FILE]
* plan-file - **required**, path to the OpenTofu plan file [$PLAN_FILE]
<!-- END GENERATED: cli migrate-validate -->

More info in [Migration Helper](#migration-helper).

Example
```bash
bin/ei-agent migrate-validate --state-file=state-file.json --import-file=import-file.yaml
```

### Import File

Import configuration file is used to tell the migration commands which type of resources should be migrated.

```yaml
import:
  - type: string
    name: string
    module: string
    index_keys: []int | []string
    source:
      module: string
      name: string
      index_key: int | string
      index_keys: []int | []string
    destination:
      module: string
      name: string
      index_key: int | string
      index_keys: []int | []string
```

* type - type of the resource to import
* name - optional, overwrites source and destination names
* module - optional, overwrites source and destination modules
* index_keys - optional, overwrites source and destination index_keys
* source - source is a resource from the previous state file
* destination - destination is a resource from the plan file
    * module - optional, module name of the resource
    * name - optional, name of the resource
    * index_key - optional, index key of the resource instance
    * index_keys - optional, index keys of the resource instance

If module and name are empty then agent will try to find the resource from the state/plan file based on the type. If there are more than 1 resource with that type then a warning is printed. Agent will generate import commands for all resources of that type.

Index key and index keys are mutually exclusive. Index keys can be used to map instances in different order to the new state. If index hasn't been set, then agent will use keys from state resource instances.

Plan command generates import commands for the destination resources and rm commands for the source resources.

### Type Identifications File

Type identifications file is used to map a resource type to an identification used by OpenTofu for the import command. Agent will replace any placeholder `{}` values with values from the resource instance attributes. Default file is located in `migrate/types.yaml`.

```yaml
typeIdentifications:
  - identification: string
    listSeparator: string
    types: []string
```

* identification - identification used by OpenTofu for the import command, e.g `"{id}"`
* listSeparator - optional, separator for identification values that are lists, default `/`
* types - list of resource types that use the identification
