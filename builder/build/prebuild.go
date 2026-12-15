package build

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"

	"github.com/apppackio/codebuild-image/builder/aws"
	"github.com/apppackio/codebuild-image/builder/containers"
	"github.com/apppackio/codebuild-image/builder/filesystem"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/moby/moby/api/types/container"
	"github.com/rs/zerolog"
)

var buildkitdConfig = map[string]map[string]map[string][]string{
	"registry": {
		"docker.io": {
			"mirrors": []string{"registry.apppackcdn.net"},
		},
	},
}

const (
	ClosedPRStatus  = "closed"
	MergedPRStatus  = "merged"
	OpenPRStatus    = "open"
	CreatedPRStatus = "created"
)

// define a struct named Build
type Build struct {
	Appname                string
	ArtifactBucket         string
	Branch                 string
	CodebuildBuildId       string
	CodebuildWebhookEvent  string
	CodebuildBuildNumber   string
	CodebuildSourceVersion string
	DockerHubUsername      string
	DockerHubAccessToken   string
	ECRRepo                string
	Pipeline               bool
	CreateReviewApp        bool
	AppJSON                *AppJSON
	AppPackToml            *AppPackToml
	logger                 *zerolog.Logger
	aws                    aws.AWSInterface
	state                  filesystem.State
	containers             containers.ContainersI
}

type PRStatus struct {
	PullRequest string `json:"pull_request"`
	Status      string `json:"status"`
}

func GetenvFallback(envVars []string) string {
	for _, envVar := range envVars {
		if os.Getenv(envVar) != "" {
			return os.Getenv(envVar)
		}
	}
	return ""
}

func (b *Build) FinishBuild() error {
	err := b.state.WriteCommitTxt()
	if err != nil {
		return err
	}
	return b.state.CreateIfNotExists()
}

func (b *Build) SkipBuild() error {
	err := b.FinishBuild()
	if err != nil {
		return err
	}
	return b.state.WriteSkipBuild(b.CodebuildBuildId)
}

func New(ctx context.Context, logger *zerolog.Logger) (*Build, error) {
	build := Build{
		Appname:                os.Getenv("APPNAME"),
		ArtifactBucket:         os.Getenv("ARTIFACT_BUCKET"),
		Branch:                 GetenvFallback([]string{"BRANCH", "CODEBUILD_WEBHOOK_HEAD_REF", "CODEBUILD_SOURCE_VERSION"}),
		CodebuildBuildId:       os.Getenv("CODEBUILD_BUILD_ID"),
		CodebuildBuildNumber:   os.Getenv("CODEBUILD_BUILD_NUMBER"),
		CodebuildWebhookEvent:  GetenvFallback([]string{"CODEBUILD_WEBHOOK_EVENT", "PULL_REQUEST_UPDATED"}),
		CodebuildSourceVersion: os.Getenv("CODEBUILD_SOURCE_VERSION"),
		DockerHubUsername:      os.Getenv("DOCKERHUB_USERNAME"),
		DockerHubAccessToken:   os.Getenv("DOCKERHUB_ACCESS_TOKEN"),
		ECRRepo:                os.Getenv("DOCKER_REPO"),
		Pipeline:               os.Getenv("PIPELINE") == "1",
		// REVIEW_APP_STATUS is set by the CLI when a review app is created
		CreateReviewApp: os.Getenv("REVIEW_APP_STATUS") == "created",
		logger:          logger,
		state:           filesystem.New(logger),
	}
	// the errors below return the build object so that the caller
	// can run the SkipBuild method
	awsCfg, err := config.LoadDefaultConfig(ctx)
	if err != nil {
		return &build, err
	}
	build.aws = aws.New(&awsCfg)
	ctainers, err := containers.New(logger)
	if err != nil {
		return &build, err
	}
	build.containers = ctainers
	appJSON, err := ParseAppJson(logger)
	if err != nil {
		return &build, err
	}
	build.AppJSON = appJSON
	apppackToml, err := ParseAppPackToml(logger)
	if err != nil {
		return &build, err
	}
	build.AppPackToml = apppackToml
	return &build, nil
}

func (b *Build) Log() *zerolog.Logger {
	return b.logger
}

func (b *Build) System() string {
	if b.AppPackToml.UseDockerfile() {
		return DockerBuildSystemKeyword
	}
	return BuildpackBuildSystemKeyword
}

func (b *Build) prParameterName() string {
	return fmt.Sprintf("/apppack/pipelines/%s/review-apps/%s", b.Appname, b.CodebuildSourceVersion)
}

// ConvertAppJson checks if an app.json file exists, but an apppack.toml file does not.
// If so, it converts the app.json file to an apppack.toml file.
func (b *Build) ConvertAppJson() error {
	// check if app.json file exists
	appJsonExists, err := b.state.FileExists("app.json")
	if err != nil {
		return err
	}
	// check if apppack.toml file exists
	filename := filesystem.GetAppPackTomlFilename()
	apppackTomlExists, err := b.state.FileExists(filename)
	if err != nil {
		return err
	}
	if appJsonExists && !apppackTomlExists {
		// convert app.json to apppack.toml
		b.Log().Info().Msg("Converting app.json to " + filename)
		t := b.AppJSON.ToApppackToml()
		return b.state.WriteTomlToFile(filename, t)
	}
	return nil
}

func (b *Build) ConfigParameterPaths() []string {
	if b.Pipeline {
		return []string{
			fmt.Sprintf("/apppack/pipelines/%s/config/", b.Appname),
			fmt.Sprintf("/apppack/pipelines/%s/review-apps/%s/config/", b.Appname, b.CodebuildSourceVersion),
		}
	}
	return []string{fmt.Sprintf("/apppack/apps/%s/config/", b.Appname)}
}

func (b *Build) SetPRStatus(ctx context.Context, status string) (*PRStatus, error) {
	parameterName := b.prParameterName()
	prStatus := PRStatus{
		PullRequest: b.CodebuildSourceVersion,
		Status:      status,
	}
	// convert the PRStatus struct to JSON
	prStatusJSON, err := json.Marshal(prStatus)
	if err != nil {
		return nil, err
	}
	err = b.aws.SetParameter(ctx, parameterName, string(prStatusJSON))
	if err != nil {
		return nil, err
	}
	return &prStatus, nil
}

func (b *Build) GetPRStatus(ctx context.Context) (*PRStatus, error) {
	parameterName := b.prParameterName()
	b.Log().Debug().Str("pr", b.CodebuildSourceVersion).Msg("getting PR status")
	prStatusJSON, err := b.aws.GetParameter(ctx, parameterName)
	if err != nil {
		return nil, err
	}
	var prStatus PRStatus
	err = json.Unmarshal([]byte(prStatusJSON), &prStatus)
	if err != nil {
		return nil, err
	}
	return &prStatus, nil
}

func (b *Build) reviewAppStackName() string {
	prNumber := strings.TrimPrefix(b.CodebuildSourceVersion, "pr/")
	return fmt.Sprintf("apppack-reviewapp-%s%s", b.Appname, prNumber)
}

func (b *Build) ReviewAppStackExists(ctx context.Context) (bool, error) {
	_, err := b.aws.DescribeStack(ctx, b.reviewAppStackName())
	if err != nil {
		// TODO check for specific error that means stack doesn't exist
		return false, err
	}
	return true, nil
}

func (b *Build) DestroyReviewAppStack(ctx context.Context) error {
	return b.aws.DestroyStack(ctx, b.reviewAppStackName())
}

func (b *Build) DockerLogin() error {
	// These are pulled from the Parameter Store into the environment
	// Since you can't have a blank value in the Parameter Store, we use "~" as a placeholder
	noUsername := b.DockerHubUsername == "" || b.DockerHubUsername == "~"
	noAccessToken := b.DockerHubAccessToken == "" || b.DockerHubAccessToken == "~"
	if noUsername || noAccessToken {
		b.Log().Debug().Msg("no Docker Hub credentials provided, skipping login")
		return nil
	}
	b.Log().Debug().Str("username", b.DockerHubUsername).Msg("logging in to Docker Hub")
	return containers.Login("", b.DockerHubUsername, b.DockerHubAccessToken)
}

func (b *Build) ECRLogin(ctx context.Context) error {
	b.Log().Debug().Str("repo", b.ECRRepo).Msg("logging in to ECR")
	username, password, err := b.aws.GetECRLogin(ctx)
	if err != nil {
		return err
	}
	return containers.Login("https://"+b.ECRRepo, username, password)
}

func (b *Build) ImageName() (string, error) {
	gitsha, err := b.state.GitSha()
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%s:%s", b.ECRRepo, gitsha), nil
}

func (b *Build) NewPRStatus(ctx context.Context) string {
	if b.CreateReviewApp {
		return CreatedPRStatus
	}
	if b.CodebuildWebhookEvent == "PULL_REQUEST_CREATED" || b.CodebuildWebhookEvent == "PULL_REQUEST_REOPENED" {
		return OpenPRStatus
	}
	if b.CodebuildWebhookEvent == "PULL_REQUEST_MERGED" {
		return MergedPRStatus
	}
	if b.CodebuildWebhookEvent == "PULL_REQUEST_CLOSED" {
		return ClosedPRStatus
	}
	_, err := b.GetPRStatus(ctx)
	if err != nil {
		b.Log().Debug().Err(err).Msg("failed to get PR status")
		return OpenPRStatus
	}
	return ""
}

func (b *Build) HandlePR(ctx context.Context) (bool, error) {
	if !b.Pipeline {
		return false, nil
	}
	if !strings.HasPrefix(b.CodebuildSourceVersion, "pr/") {
		return false, fmt.Errorf("not a pull request: CODEBUILD_SOURCE_VERSION=%s", b.CodebuildSourceVersion)
	}
	newStatus := b.NewPRStatus(ctx)
	b.Log().Debug().Str("status", newStatus).Msg("PR status")
	if newStatus == MergedPRStatus || newStatus == ClosedPRStatus {
		hasReviewApp, err := b.ReviewAppStackExists(ctx)
		// TODO err is ignored because it usually means the stack doesn't exist
		if err != nil {
			b.Log().Debug().Err(err).Msg("unable to access review app stack")
		}
		if hasReviewApp {
			b.Log().Info().Str("pr", b.CodebuildSourceVersion).Msg("deleting review app")
			if err := b.DestroyReviewAppStack(ctx); err != nil {
				return false, err
			}
		}
		err = b.SkipBuild()
		return true, err
	}
	status, err := b.GetPRStatus(ctx)
	// if the status needs to change, update it
	noStatus := err != nil
	keepStatus := newStatus == ""
	// if no status exists and no status to set, set it to "open"
	if noStatus {
		status = &PRStatus{Status: ""}
	}
	statusChanged := status.Status != newStatus
	if noStatus || (statusChanged && !keepStatus) {
		status, err = b.SetPRStatus(ctx, newStatus)
		if err != nil {
			return false, err
		}
	}
	if status.Status != CreatedPRStatus {
		err = b.SkipBuild()
		return true, err
	}
	return false, nil
}

func removeDuplicateStr(strSlice []string) []string {
	allKeys := make(map[string]bool)
	list := []string{}
	for _, item := range strSlice {
		if _, value := allKeys[item]; !value {
			allKeys[item] = true
			list = append(list, item)
		}
	}
	return list
}

func (b *Build) StartAddons(ctx context.Context) (map[string]string, error) {
	// if "heroku-redis:in-dyno" in addons start redis:apline
	// if "heroku-postgresql:in-dyno" in addons start postgres:alpine
	envOverides := map[string]string{}
	var err error
	// dedupe addons
	addons := removeDuplicateStr(b.AppJSON.GetTestAddons())
	redisImage := "redis:alpine"
	postgresImage := "postgres:alpine"
	// Container names must be unique on the CodeBuild Docker daemon (which is
	// reused across builds), so prefix them with the build ID. The friendly
	// name ("redis"/"db") is kept as a network alias so other containers can
	// still reach the addon by that hostname.
	namePrefix := strings.ReplaceAll(b.CodebuildBuildId, ":", "-")
	// use a switch statement to iterate over addons
	for _, addon := range addons {
		switch addon {
		case "heroku-redis:in-dyno":
			if err = b.containers.PullImage(ctx, redisImage); err != nil {
				return nil, err
			}
			if err = b.containers.RunContainer(ctx, namePrefix+"-redis", b.CodebuildBuildId, []string{"redis"}, &container.Config{Image: redisImage}); err != nil {
				return nil, err
			}
			envOverides["REDIS_URL"] = "redis://redis:6379"
		case "heroku-postgresql:in-dyno":
			if err = b.containers.PullImage(ctx, postgresImage); err != nil {
				return nil, err
			}
			if err = b.containers.RunContainer(ctx, namePrefix+"-db", b.CodebuildBuildId, []string{"db"}, &container.Config{Image: postgresImage}); err != nil {
				return nil, err
			}
			envOverides["DATABASE_URL"] = "postgres://postgres:postgres@db:5432/postgres"
		}
	}
	return envOverides, nil
}

func (b *Build) RunPrebuild(ctx context.Context) error {
	b.Log().Debug().Msg("running prebuild")
	defer func() { _ = b.containers.Close() }()
	skip, err := b.HandlePR(ctx)
	if skip {
		return err
	}
	if err != nil {
		return err
	}

	// start downloading cache while we do other work
	var copyError error
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		b.Log().Info().Msg("downloading build cache")
		copyError = b.aws.CopyFromS3(ctx, b.ArtifactBucket, "cache", CacheDirectory)
	}()
	if b.AppPackToml != nil {
		if err = b.AppPackToml.Validate(); err != nil {
			return err
		}
	}
	err = b.state.MvGitDir()
	if err != nil {
		return err
	}
	err = b.DockerLogin()
	if err != nil {
		return err
	}
	err = b.ECRLogin(ctx)
	if err != nil {
		return err
	}
	c, err := containers.New(b.logger)
	if err != nil {
		return err
	}
	if b.System() == DockerBuildSystemKeyword {
		err = b.DockerPrebuild(ctx)
	} else {
		err = b.BuildpackPrebuild(ctx, c)
	}
	if err != nil {
		return err
	}

	err = c.CreateNetwork(ctx, b.CodebuildBuildId)
	if err != nil {
		return err
	}
	envOverrides, err := b.StartAddons(ctx)
	if err != nil {
		return err
	}
	err = b.state.WriteEnvFile(&envOverrides)
	if err != nil {
		return err
	}
	if err = b.ConvertAppJson(); err != nil {
		return err
	}
	// make sure cache has finished downloading
	wg.Wait()
	if copyError != nil {
		b.Log().Warn().Err(copyError).Msg("failed to download build cache")
	}
	return nil
}

func (b *Build) DockerPrebuild(ctx context.Context) error {
	b.Log().Debug().Msg("running docker prebuild")
	ready, err := usingBuildxBuilder(ctx)
	if err != nil {
		return err
	}
	if ready {
		b.Log().Debug().Msg("docker buildx builder is ready")
		return nil
	}
	b.Log().Info().Msg("setting up docker buildx builder")
	buildkitdConfigPath := filepath.Join(os.TempDir(), "buildkitd.toml")
	err = b.state.WriteTomlToFile(buildkitdConfigPath, buildkitdConfig)
	if err != nil {
		return err
	}
	cmd := exec.CommandContext( //nolint:gosec // G204: the builder name derives from CODEBUILD_BUILD_ID, which CodeBuild sets.
		ctx,
		"docker", "buildx", "create",
		"--use",
		"--name", strings.ReplaceAll(b.CodebuildBuildId, ":", "-"),
		"--driver", "docker-container",
		"--config", buildkitdConfigPath,
		"--bootstrap",
	)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	return cmd.Run()
}

func (b *Build) BuildpackPrebuild(ctx context.Context, c containers.ContainersI) error {
	b.Log().Debug().Msg("running buildpack prebuild")
	if err := checkBuilderPlatform(b.BuildpackBuilders()[0]); err != nil {
		return err
	}
	b.Log().Info().Msg("pulling buildpack images")
	// Pull by the image's canonical name, not a mirror-prefixed one. The
	// mirror still applies -- dockerd gets --registry-mirror from the buildspec
	// -- but the local image ends up tagged with the same name pack asks for,
	// so pack's --pull-policy if-not-present finds it. Prefixing the name
	// makes a distinct local image, pack misses it and re-pulls every layer,
	// and a builder hosted outside Docker Hub becomes an unresolvable ref.
	for _, image := range b.BuildpackBuilders() {
		err := c.PullImage(ctx, image)
		if err != nil {
			return err
		}
	}
	return nil
}

func usingBuildxBuilder(ctx context.Context) (bool, error) {
	cmd := exec.CommandContext(ctx, "docker", "buildx", "inspect")
	outputBuffer := &bytes.Buffer{}
	cmd.Stdout = outputBuffer
	cmd.Stderr = outputBuffer
	if err := cmd.Run(); err != nil {
		return false, err
	}
	re := regexp.MustCompile(`Driver:\s+docker-container`)
	if !re.Match(outputBuffer.Bytes()) {
		return false, nil
	}
	re = regexp.MustCompile(`Status:\s+running`)
	if !re.Match(outputBuffer.Bytes()) {
		return false, nil
	}
	return true, nil
}
