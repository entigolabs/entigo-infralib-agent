package aws

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/codebuild"
	"github.com/aws/aws-sdk-go-v2/service/codebuild/types"
	"github.com/entigolabs/entigo-infralib-agent/common"
	"github.com/entigolabs/entigo-infralib-agent/model"
	"github.com/entigolabs/entigo-infralib-agent/util"
	"gopkg.in/yaml.v3"
)

const projectService = "CodeBuild project"

type BuildSpec struct {
	Version   string
	Phases    Phases
	Artifacts Artifacts
}

type Phases struct {
	Install Install
	Build   Build
}

type Install struct {
	Commands []string
}

type Build struct {
	Commands []string
}

type Artifacts struct {
	Files []string
}

type builder struct {
	ctx            context.Context
	codeBuild      *codebuild.Client
	region         *string
	buildRoleArn   string
	logGroup       string
	logStream      string
	bucketArn      string
	buildSpec      *string
	terraformCache bool
}

func NewBuilder(ctx context.Context, awsConfig aws.Config, buildRoleArn string, logGroup string, logStream string, bucketArn string, terraformCache bool) (model.Builder, error) {
	spec, err := buildSpec()
	if err != nil {
		return nil, err
	}
	return &builder{
		ctx:            ctx,
		codeBuild:      codebuild.NewFromConfig(awsConfig),
		region:         &awsConfig.Region,
		buildRoleArn:   buildRoleArn,
		logGroup:       logGroup,
		logStream:      logStream,
		bucketArn:      bucketArn,
		buildSpec:      spec,
		terraformCache: terraformCache,
	}, nil
}

func (b *builder) CreateProject(projectName string, bucket string, stepName string, step model.Step, imageVersion, imageSource string, vpcConfig *model.VpcConfig, authSources map[string]model.SourceAuth) error {
	_, err := b.codeBuild.CreateProject(b.ctx, &codebuild.CreateProjectInput{
		Name:             aws.String(projectName),
		TimeoutInMinutes: aws.Int32(480),
		ServiceRole:      aws.String(b.buildRoleArn),
		Artifacts:        &types.ProjectArtifacts{Type: types.ArtifactsTypeNoArtifacts},
		Environment: &types.ProjectEnvironment{
			ComputeType:              types.ComputeTypeBuildGeneral1Medium,
			Image:                    getImage(imageVersion, imageSource),
			Type:                     types.EnvironmentTypeLinuxContainer,
			ImagePullCredentialsType: types.ImagePullCredentialsTypeCodebuild,
			EnvironmentVariables:     b.getEnvironmentVariables(projectName, stepName, bucket),
		},
		LogsConfig: &types.LogsConfig{
			CloudWatchLogs: &types.CloudWatchLogsConfig{
				Status:     types.LogsConfigStatusTypeEnabled,
				GroupName:  aws.String(b.logGroup),
				StreamName: aws.String(b.logStream),
			},
			S3Logs: &types.S3LogsConfig{
				Status:   types.LogsConfigStatusTypeEnabled,
				Location: aws.String(fmt.Sprintf("%s/build-log-%s", b.bucketArn, projectName)),
			},
		},
		Source: &types.ProjectSource{
			Type:      types.SourceTypeNoSource,
			Buildspec: b.buildSpec,
		},
		VpcConfig: getAwsVpcConfig(vpcConfig),
		Tags: []types.Tag{{
			Key:   aws.String(model.ResourceTagKey),
			Value: aws.String(model.ResourceTagValue),
		}},
	})
	var awsError *types.ResourceAlreadyExistsException
	if err != nil && errors.As(err, &awsError) {
		return b.UpdateProject(projectName, "", "", step, imageVersion, imageSource, vpcConfig, authSources)
	}
	log.Printf("Created CodeBuild project %s\n", projectName)
	return err
}

func getImage(imageVersion, imageSource string) *string {
	if imageSource == "" {
		if util.IsVersionOlder(imageVersion, "v1.16") {
			imageSource = model.ProjectImage
		} else {
			imageSource = model.ProjectImageAWS
		}
	}
	return aws.String(util.ImageReference(imageSource, imageVersion))
}

func (b *builder) getEnvironmentVariables(projectName, stepName, bucket string) []types.EnvironmentVariable {
	return []types.EnvironmentVariable{{
		Name:  aws.String("PROJECT_NAME"),
		Value: aws.String(projectName),
	}, {
		Name:  aws.String(model.AWSRegion),
		Value: b.region,
	}, {
		Name:  aws.String("COMMAND"),
		Value: aws.String("plan"),
	}, {
		Name:  aws.String("TF_VAR_prefix"),
		Value: aws.String(stepName),
	}, {
		Name:  aws.String("INFRALIB_BUCKET"),
		Value: aws.String(bucket),
	}}
}

func (b *builder) CreateAgentProject(projectName string, awsPrefix string, imageVersion string, cmd common.Command, vpcConfig *model.VpcConfig) error {
	spec, err := agentBuildSpec(cmd)
	if err != nil {
		return err
	}
	_, err = b.codeBuild.CreateProject(b.ctx, &codebuild.CreateProjectInput{
		Name:             aws.String(projectName),
		TimeoutInMinutes: aws.Int32(480),
		ServiceRole:      aws.String(b.buildRoleArn),
		Artifacts:        &types.ProjectArtifacts{Type: types.ArtifactsTypeNoArtifacts},
		VpcConfig:        getAwsVpcConfig(vpcConfig),
		Environment: &types.ProjectEnvironment{
			ComputeType:              types.ComputeTypeBuildGeneral1Small,
			Image:                    aws.String(model.AgentImage + ":" + imageVersion),
			Type:                     types.EnvironmentTypeLinuxContainer,
			ImagePullCredentialsType: types.ImagePullCredentialsTypeCodebuild,
			EnvironmentVariables:     getAgentEnvVars(awsPrefix, b.terraformCache),
		},
		LogsConfig: &types.LogsConfig{
			CloudWatchLogs: &types.CloudWatchLogsConfig{
				Status:     types.LogsConfigStatusTypeEnabled,
				GroupName:  aws.String(b.logGroup),
				StreamName: aws.String(b.logStream),
			},
			S3Logs: &types.S3LogsConfig{
				Status:   types.LogsConfigStatusTypeEnabled,
				Location: aws.String(fmt.Sprintf("%s/build-log-%s", b.bucketArn, projectName)),
			},
		},
		Source: &types.ProjectSource{
			Type:      types.SourceTypeNoSource,
			Buildspec: spec,
		},
		Tags: []types.Tag{{
			Key:   aws.String(model.ResourceTagKey),
			Value: aws.String(model.ResourceTagValue),
		}},
	})
	if err == nil {
		log.Printf("Created CodeBuild project %s\n", projectName)
	}
	return err
}

func getAgentEnvVars(awsPrefix string, terraformCache bool) []types.EnvironmentVariable {
	return []types.EnvironmentVariable{
		{
			Name:  aws.String(common.AwsPrefixEnv),
			Value: aws.String(awsPrefix),
		},
		{
			Name:  aws.String("TERRAFORM_CACHE"),
			Value: aws.String(fmt.Sprintf("%t", terraformCache)),
		},
	}
}

func (b *builder) GetProject(projectName string) (*model.Project, error) {
	project, err := b.getProject(projectName)
	if err != nil {
		return nil, err
	}
	if project == nil {
		return nil, nil
	}
	var terraformCache string
	for _, env := range project.Environment.EnvironmentVariables {
		if *env.Name == "TERRAFORM_CACHE" {
			terraformCache = *env.Value
			break
		}
	}
	return &model.Project{
		Name:           *project.Name,
		Image:          *project.Environment.Image,
		TerraformCache: terraformCache,
	}, nil
}

func (b *builder) getProject(projectName string) (*types.Project, error) {
	projects, err := b.codeBuild.BatchGetProjects(b.ctx, &codebuild.BatchGetProjectsInput{
		Names: []string{projectName},
	})
	if err != nil {
		return nil, err
	}
	if len(projects.Projects) != 1 {
		return nil, nil
	}
	return &projects.Projects[0], nil
}

func (b *builder) UpdateAgentProject(projectName string, version string, awsPrefix string, vpcConfig *model.VpcConfig) error {
	project, err := b.getProject(projectName)
	if err != nil {
		return err
	}
	if project == nil {
		return fmt.Errorf("project %s not found", projectName)
	}
	image := fmt.Sprintf("%s:%s", model.AgentImage, version)
	envVars := getAgentEnvVars(awsPrefix, b.terraformCache)
	awsVpcConfig := getAwsVpcConfig(vpcConfig)
	vpcChanged := awsVpcChanged(project.VpcConfig, awsVpcConfig)
	if !vpcChanged && aws.ToString(project.Environment.Image) == image &&
		sameEnvVars(project.Environment.EnvironmentVariables, envVars) {
		return nil
	}
	if !vpcChanged {
		awsVpcConfig = project.VpcConfig
	} else if awsVpcConfig == nil {
		awsVpcConfig = &types.VpcConfig{}
	}
	project.Environment.Image = aws.String(image)
	project.Environment.EnvironmentVariables = envVars
	_, err = b.codeBuild.UpdateProject(b.ctx, &codebuild.UpdateProjectInput{
		Name:        aws.String(projectName),
		VpcConfig:   awsVpcConfig,
		Environment: project.Environment,
	})
	if err != nil {
		return fmt.Errorf("failed to update CodeBuild project %s: %w", projectName, err)
	}
	if vpcChanged {
		logProjectChanges(projectName, false, true, awsVpcConfig, nil)
	}
	return nil
}

func sameEnvVars(current, desired []types.EnvironmentVariable) bool {
	if len(current) != len(desired) {
		return false
	}
	values := make(map[string]string, len(current))
	for _, env := range current {
		values[aws.ToString(env.Name)] = aws.ToString(env.Value)
	}
	for _, env := range desired {
		value, ok := values[aws.ToString(env.Name)]
		if !ok || value != aws.ToString(env.Value) {
			return false
		}
	}
	return true
}

func (b *builder) UpdateProject(projectName, _, _ string, _ model.Step, imageVersion, imageSource string, vpcConfig *model.VpcConfig, _ map[string]model.SourceAuth) error {
	project, err := b.getProject(projectName)
	if err != nil {
		return err
	}
	if project == nil {
		return fmt.Errorf("project %s not found", projectName)
	}

	awsVpcConfig := getAwsVpcConfig(vpcConfig)
	vpcChanged := awsVpcChanged(project.VpcConfig, awsVpcConfig)

	image := getImage(imageVersion, imageSource)
	imageChanged := project.Environment != nil && project.Environment.Image != nil && *project.Environment.Image != *image

	if !vpcChanged && !imageChanged {
		return nil
	}

	if !vpcChanged {
		awsVpcConfig = project.VpcConfig
	} else if awsVpcConfig == nil {
		awsVpcConfig = &types.VpcConfig{}
	}
	if imageChanged {
		project.Environment.Image = image
	}

	_, err = b.codeBuild.UpdateProject(b.ctx, &codebuild.UpdateProjectInput{
		Name:        aws.String(projectName),
		VpcConfig:   awsVpcConfig,
		Environment: project.Environment,
	})

	if err != nil {
		return fmt.Errorf("failed to update CodeBuild project %s: %w", projectName, err)
	}

	logProjectChanges(projectName, imageChanged, vpcChanged, awsVpcConfig, image)
	return nil
}

func logProjectChanges(projectName string, imageChanged, vpcChanged bool, awsVpcConfig *types.VpcConfig, image *string) {
	var sb strings.Builder
	fmt.Fprintf(&sb, "Updated CodeBuild project %s", projectName)
	if imageChanged {
		fmt.Fprintf(&sb, " image to %s", *image)
	}
	if vpcChanged {
		if awsVpcConfig.VpcId != nil {
			fmt.Fprintf(&sb, " vpc to %s", *awsVpcConfig.VpcId)
		} else {
			sb.WriteString(" removed vpc")
		}
	}
	log.Println(sb.String())
}

func (b *builder) DeleteProject(projectName string, _ model.Step) error {
	_, err := b.codeBuild.DeleteProject(b.ctx, &codebuild.DeleteProjectInput{
		Name: aws.String(projectName),
	})
	if err != nil {
		if _, ok := errors.AsType[*types.ResourceNotFoundException](err); ok {
			return nil
		}
		return err
	}
	log.Printf("Deleted CodeBuild project %s\n", projectName)
	return nil
}

func awsVpcChanged(current, desired *types.VpcConfig) bool {
	if desired == nil {
		return current != nil && current.VpcId != nil
	}
	return current == nil || current.VpcId == nil || *current.VpcId != aws.ToString(desired.VpcId) ||
		!util.EqualLists(current.Subnets, desired.Subnets) ||
		!util.EqualLists(current.SecurityGroupIds, desired.SecurityGroupIds)
}

func getAwsVpcConfig(vpcConfig *model.VpcConfig) *types.VpcConfig {
	if vpcConfig == nil {
		return nil
	}
	return &types.VpcConfig{
		SecurityGroupIds: vpcConfig.SecurityGroupIds,
		Subnets:          vpcConfig.Subnets,
		VpcId:            vpcConfig.VpcId,
	}
}

func buildSpec() (*string, error) {
	spec := BuildSpec{
		Version: "0.2",
		Phases: Phases{
			Build: Build{
				Commands: []string{"/usr/bin/entrypoint.sh"},
			},
		},
		Artifacts: Artifacts{
			Files: []string{"tf.tar.gz"},
		},
	}
	return buildSpecYaml(spec)
}

func agentBuildSpec(cmd common.Command) (*string, error) {
	spec := BuildSpec{
		Version: "0.2",
		Phases: Phases{
			Build: Build{
				Commands: []string{fmt.Sprintf("cd /etc/ei-agent && /usr/bin/ei-agent %s", cmd)},
			},
		},
		Artifacts: Artifacts{
			Files: []string{"**/*"},
		},
	}
	return buildSpecYaml(spec)
}

func buildSpecYaml(spec BuildSpec) (*string, error) {
	buildSpec, err := yaml.Marshal(spec)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal buildspec: %s", err)
	}
	return new(string(buildSpec)), nil
}
