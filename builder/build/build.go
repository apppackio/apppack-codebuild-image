package build

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"

	"github.com/apppackio/codebuild-image/builder/containers"
	"github.com/apppackio/codebuild-image/builder/filesystem"
	"github.com/google/go-containerregistry/pkg/crane"
	"github.com/moby/moby/api/types/container"
	cp "github.com/otiai10/copy"
	"github.com/rs/zerolog"
)

const (
	CacheDirectory = "/tmp/apppack-cache"
)

func stripParamPrefix(params map[string]string, prefix string, final *map[string]string) {
	for k, v := range params {
		// strip prefix from k and add to final
		(*final)[strings.TrimPrefix(k, prefix)] = v
	}
}

func (b *Build) LoadBuildEnv(ctx context.Context) (map[string]string, error) {
	paths := b.ConfigParameterPaths()
	env := map[string]string{
		"CI": "true",
	}
	// pass ALLOW_EOL_SHIMMED_BUILDER to pack if it is in the environment
	// this facilitates testing of the eol shimmed builder
	if val, ok := os.LookupEnv("ALLOW_EOL_SHIMMED_BUILDER"); ok {
		env["ALLOW_EOL_SHIMMED_BUILDER"] = val
	}
	// map CodeBuild-specific vars to neutral CI vars and pass into Docker builds as build args
	// and into buildpack builds as env vars
	for k, v := range map[string]string{
		"CI_COMMIT_REF":       GetenvFallback([]string{"CODEBUILD_WEBHOOK_HEAD_REF", "CODEBUILD_SOURCE_VERSION"}),
		"CI_COMMIT_SHA":       os.Getenv("CODEBUILD_RESOLVED_SOURCE_VERSION"),
		"CI_BUILD_STARTED_AT": os.Getenv("CODEBUILD_START_TIME"),
		"CI_REPOSITORY_URL":   os.Getenv("CODEBUILD_SOURCE_REPO_URL"),
	} {
		if v != "" {
			env[k] = v
		}
	}
	params, err := b.aws.GetParametersByPath(ctx, paths[0])
	stripParamPrefix(params, paths[0], &env)
	if err != nil {
		return nil, err
	}
	if len(paths) > 1 {
		// overlay vars from additional paths (for review apps)
		for _, path := range paths[1:] {
			params, err := b.aws.GetParametersByPath(ctx, path)
			if err != nil {
				return nil, err
			}
			stripParamPrefix(params, path, &env)
		}
	}
	envOverride, err := b.state.ReadEnvFile()
	if err != nil {
		b.Log().Debug().Err(err).Msg("cannot read env file")
	} else {
		for k, v := range *envOverride {
			env[k] = v
		}
	}
	return env, nil
}

func (b *Build) BuildpackBuilders() []string {
	if b.AppPackToml.Build.Builder != "" {
		return []string{b.AppPackToml.Build.Builder}
	}
	return b.AppJSON.GetBuilders()
}

func (b *Build) RunBuild(ctx context.Context) error {
	skipBuild, _ := b.state.ShouldSkipBuild(b.CodebuildBuildId)
	if skipBuild {
		b.Log().Info().Msg("skipping build")
		return nil
	}
	logFileName := "build.log"
	logFile, err := os.CreateTemp("", logFileName)
	if err != nil {
		return err
	}
	defer func() { _ = b.state.EndLogging(logFile, logFileName) }()

	b.Log().Debug().Msg("loading build environment variables")
	appEnv, err := b.LoadBuildEnv(ctx)
	if err != nil {
		return err
	}
	imageName, err := b.ImageName()
	if err != nil {
		return err
	}
	buildConfig := containers.NewBuildConfig(imageName, b.CodebuildBuildNumber, appEnv, logFile, CacheDirectory)
	PrintStartMarker("build")
	defer PrintEndMarker("build")
	if b.System() == DockerBuildSystemKeyword {
		err = b.buildWithDocker(ctx, buildConfig)
	} else {
		err = b.buildWithPack(ctx, buildConfig)
	}
	if err != nil {
		return err
	}
	fmt.Println("===> PUBLISHING")
	var wg sync.WaitGroup
	wg.Add(1)
	var cacheArchiveError error
	go func() {
		defer wg.Done()
		cacheArchiveError = b.archiveCache(ctx)
	}()
	if err = b.pushImages(ctx, buildConfig); err != nil {
		return err
	}
	wg.Wait()
	if cacheArchiveError != nil {
		return cacheArchiveError
	}
	if err = cp.Copy(logFile.Name(), "build.log"); err != nil {
		return err
	}
	// Copy the apppack.toml file to the default location if it was read from a custom location
	if err = filesystem.CopyAppPackTomlToDefault(); err != nil {
		b.Log().Warn().Err(err).Msg("Failed to copy apppack.toml to default location for artifact archival")
		// Don't fail the build if we can't copy the file, just warn
	}
	return b.state.WriteCommitTxt()
}

func (b *Build) buildWithDocker(ctx context.Context, config *containers.BuildConfig) error {
	defer func() { _ = b.containers.Close() }()
	defer func() { _ = config.LogFile.Close() }()
	dockerfile := b.AppPackToml.Build.Dockerfile
	if dockerfile == "" {
		dockerfile = "Dockerfile"
	}
	config.Secrets = b.AppPackToml.Build.Secrets

	return b.containers.BuildImage(ctx, dockerfile, config)
}

// pack is deliberately left without a registry-mirror of its own. Configuring
// one made pack rewrite every Docker Hub reference to
// registry.apppackcdn.net/..., which is a different local image name than the
// one BuildpackPrebuild fetches, so --pull-policy if-not-present never matched
// and pack re-resolved the builder on every build. The mirror still applies:
// dockerd gets --registry-mirror from the buildspec, so a canonical pull is
// served by the CDN anyway, and the local image keeps the name pack asks for.
func (b *Build) buildWithPack(ctx context.Context, config *containers.BuildConfig) error {
	builder := b.BuildpackBuilders()[0]
	buildpacks := strings.Join(b.AppJSON.GetBuildpacks(), ",")
	packArgs := []string{
		"build",
		"--builder", builder,
		"--buildpack", buildpacks,
		"--cache", "type=build;format=bind;source=" + CacheDirectory,
		"--pull-policy", "if-not-present",
	}
	for k, v := range config.Env {
		packArgs = append(packArgs, "--env", fmt.Sprintf("%s=%s", k, v))
	}
	if b.Log().GetLevel() <= zerolog.DebugLevel {
		packArgs = append(packArgs, "--verbose", "--timestamps")
	}
	packArgs = append(packArgs, config.Image)
	b.Log().Debug().Str("builder", builder).Str("buildpacks", buildpacks).Msg("building image")
	cmd := exec.CommandContext(ctx, "pack", packArgs...) //nolint:gosec // G204: the args are the app's own build config; running pack over it is what a build is.
	out := io.MultiWriter(os.Stdout, config.LogFile)
	cmd.Stdout = out
	cmd.Stderr = out
	if err := cmd.Run(); err != nil {
		return err
	}
	fmt.Println("Extracting buildpack metadata")
	defer func() { _ = b.containers.Close() }()
	containerID := fmt.Sprintf("%s-%s", b.Appname, strings.ReplaceAll(b.CodebuildBuildId, ":", "-"))
	cid, err := b.containers.CreateContainer(ctx, containerID, &container.Config{Image: config.Image})
	if err != nil {
		return err
	}
	defer func() { _ = b.containers.DeleteContainer(ctx, *cid) }()
	reader, err := b.containers.GetContainerFile(ctx, *cid, "/layers/config/metadata.toml")
	if err != nil {
		return err
	}
	defer func() { _ = reader.Close() }()
	if err := b.state.UnpackTarArchive(reader); err != nil {
		return err
	}
	b.Log().Debug().Err(err).Msg("converting metadata.toml processes to apppack.toml services")
	metadataToml, err := ParseBuildpackMetadataToml(b.logger)
	if err != nil {
		return err
	}
	if b.AppPackToml == nil {
		b.AppPackToml = &AppPackToml{}
	}
	metadataToml.UpdateAppPackToml(b.AppPackToml)
	return b.AppPackToml.Write(b.logger)
}

func (b *Build) pushImages(ctx context.Context, config *containers.BuildConfig) error {
	fmt.Println("Pushing image tag", strings.Split(config.Image, ":")[1])
	err := b.containers.PushImage(ctx, config.Image)
	if err != nil {
		return err
	}
	// once the first image is pushed, tag the other images
	for _, tag := range []string{config.BuildTag, config.LatestTag} {
		if err = crane.Tag(config.Image, tag); err != nil {
			return err
		}
	}
	// All tags are on the digest now, so the generator can move every one of
	// them. This is best effort and must never fail the build.
	b.notifySociGenerator(ctx, config)
	return nil
}

const sociGeneratorARNEnv = "SOCI_GENERATOR_FUNCTION_ARN"

// notifySociGenerator invokes the app's SOCI index generator once, after every
// tag for this build is pushed. The generator resolves the tag to a digest and
// moves all tags on it, so one invoke per build is enough (including each
// review app environment, which is its own build). An empty ARN means the app
// stack has no generator, which keeps the builder backwards compatible.
func (b *Build) notifySociGenerator(ctx context.Context, config *containers.BuildConfig) {
	functionARN := os.Getenv(sociGeneratorARNEnv)
	if functionARN == "" {
		return
	}
	tag := imageTag(config.Image)
	if tag == "" {
		b.logger.Warn().Str("image", config.Image).Msg("image reference has no tag; skipping SOCI trigger")
		return
	}
	payload, err := sociPayload(tag)
	if err != nil {
		b.logger.Warn().Err(err).Msg("could not build SOCI trigger payload")
		return
	}
	if err := b.aws.InvokeAsync(ctx, functionARN, payload); err != nil {
		b.logger.Warn().Err(err).Str("function", functionARN).Msg("could not trigger SOCI index generator")
	}
}

// sociPayload is the request the generator accepts: the tag to convert and the
// platform it was built for (older generators ignore it). The
// repository and registry are configured on the function itself.
func sociPayload(tag string) ([]byte, error) {
	return json.Marshal(map[string]string{"tag": tag, "platform": sociPlatform()})
}

// imageTag returns the tag portion of an image reference.
func imageTag(imageRef string) string {
	idx := strings.LastIndex(imageRef, ":")
	if idx < 0 {
		return ""
	}
	return imageRef[idx+1:]
}

func (b *Build) archiveCache(ctx context.Context) error {
	fmt.Println("Archiving build cache to S3 ...")
	quiet := b.Log().GetLevel() > zerolog.DebugLevel
	return b.aws.SyncToS3(ctx, CacheDirectory, b.ArtifactBucket, "cache", quiet)
}
