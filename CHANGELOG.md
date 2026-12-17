# Changelog

All notable changes to this project will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

## [2.10.1] - 2026-12-16

### Fixed

* Added `bash` to the image. ARM CodeBuild needs it to start the build (`fork/exec /bin/bash: no such file or directory`).

## [2.10.0] - 2026-12-15

### Added

* The image is published for both `linux/amd64` and `linux/arm64`.
* Buildpack builds on arm64 stop early with a clear message when the builder has no arm64 image (e.g. `heroku/builder:22`; use `heroku-24`).
* The SOCI index generator is told which platform was built.

### Changed

* Releases publish to `:builder-canary`. `:builder` is moved separately by the Promote workflow, after testing.

## [2.9.0] - 2026-11-24

### Changed

* Updated the `pack` CLI to 0.40.11

### Added

* Config vars listed under `[build] secrets` in `apppack.toml` are passed to
  Dockerfile builds as BuildKit secrets instead of build args, keeping them out
  of the image history and provenance attestations:

  ```toml
  [build]
  system = "dockerfile"
  secrets = ["NPM_TOKEN"]
  ```

  Read them in the Dockerfile with
  `RUN --mount=type=secret,id=NPM_TOKEN,env=NPM_TOKEN`. Buildpack builds reject
  `secrets`.

### Fixed

* Buildpack builds no longer download the builder and stack images twice.
* A `[build] builder` hosted outside Docker Hub now works, such as one on
  `gcr.io`, `ghcr.io` or `public.ecr.aws`.

## [2.8.0] - 2026-11-13

### Added

* After pushing the commit, `build-NNN` and `latest` tags, the builder invokes
  the app's SOCI index generator asynchronously when
  `SOCI_GENERATOR_FUNCTION_ARN` is set. It sends only the tag to convert; the
  generator reads the repository and registry from its environment. An empty
  variable is a no-op, so existing stacks are unchanged.

### Changed

* Updated the `pack` CLI to 0.40.10

### Fixed

* The deploy job constructs the GHCR image reference from the run id. It
  previously read an empty `build-image` job output and could not publish.

## [2.7.0] - 2026-07-23

### Added

* CodeBuild environment variables are now mapped to neutral, industry-standard CI
  variable names and made available to builds — as `--build-arg` values for Docker
  builds and as environment variables for buildpack builds:
    * `CI_COMMIT_REF` — source ref (from `CODEBUILD_WEBHOOK_HEAD_REF`, falling back to
      `CODEBUILD_SOURCE_VERSION` for manual builds)
    * `CI_COMMIT_SHA` — resolved commit SHA (from `CODEBUILD_RESOLVED_SOURCE_VERSION`)
    * `CI_BUILD_STARTED_AT` — build start time (from `CODEBUILD_START_TIME`)
    * `CI_REPOSITORY_URL` — repository clone URL (from `CODEBUILD_SOURCE_REPO_URL`)

  Each variable is only set when its source value is present, so Dockerfile `ARG`
  defaults are preserved on non-CodeBuild or manual runs.

## [2.6.0] - 2026-07-21

### Changed

* Removed support for EOL `heroku-20` builds 

### Fixed

* Builds that use an in-dyno test database or Redis add-on (`heroku-postgresql:in-dyno`,
  `heroku-redis:in-dyno`) could intermittently fail during the pre-build phase with an
  error like `The container name "/db" is already in use`. These add-on containers now
  start with unique names, so a build no longer collides with a leftover container from
  a previous run.

## [2.5.0] - 2025-10-21

### Added

* Tear down review apps when a PULL_REQUEST_CLOSED event is received.

## [2.4.0] - 2025-09-22

### Fixed

* Enable Codebuild to archive `apppack.toml` from non-standard locations

### Security

* Updated Go version and underlying dependencies

## [2.3.0] - 2025-09-19

### Added

* apppack.toml file is now accessible by APPPACK_TOML environment variable, allowing different services in different environments. 

## [2.2.0] - 2025-06-16

### Changed

* Updated embedded version of `pack` for all but `heroku/buildpacks:20` builders

### Fixed

* `heroku/builder:24` can now be used as a builder

## [2.1.0] - 2025-02-10

### Fixed

* Release tasks work with latest metadata from Heroku Buildpacks
