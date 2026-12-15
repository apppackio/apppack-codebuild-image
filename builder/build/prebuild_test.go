package build

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/apppackio/codebuild-image/builder/containers"
	"github.com/aws/aws-sdk-go-v2/service/cloudformation/types"
	"github.com/moby/moby/api/types/container"
	"github.com/stretchr/testify/mock"
)

const CodebuildBuildId = "codebuild-build-id"

type MockAWS struct {
	mock.Mock
}

// SSM Parameter Store

func (m *MockAWS) SetParameter(_ context.Context, name string, value string) error {
	args := m.Called(name, value)
	return args.Error(0)
}

func (m *MockAWS) GetParameter(_ context.Context, name string) (string, error) {
	args := m.Called(name)
	return args.String(0), args.Error(1)
}

func (m *MockAWS) GetParametersByPath(_ context.Context, path string) (map[string]string, error) {
	args := m.Called(path)
	v, _ := args.Get(0).(map[string]string)
	return v, args.Error(1)
}

func (m *MockAWS) DescribeStack(_ context.Context, stackName string) (*types.Stack, error) {
	args := m.Called(stackName)
	v, _ := args.Get(0).(*types.Stack)
	return v, args.Error(1)
}

func (m *MockAWS) DestroyStack(_ context.Context, stackName string) error {
	args := m.Called(stackName)
	return args.Error(0)
}

func (m *MockAWS) GetECRLogin(_ context.Context) (string, string, error) {
	args := m.Called()
	return args.String(0), args.String(1), args.Error(2)
}

func (m *MockAWS) CopyFromS3(_ context.Context, bucket, prefix, dest string) error {
	args := m.Called(bucket, dest)
	return args.Error(0)
}

func (m *MockAWS) SyncToS3(_ context.Context, src, bucket, prefix string, quiet bool) error {
	args := m.Called(src, bucket, prefix, quiet)
	return args.Error(0)
}

func (m *MockAWS) InvokeAsync(_ context.Context, functionARN string, payload []byte) error {
	args := m.Called(functionARN, payload)
	return args.Error(0)
}

type MockFilesystem struct {
	mock.Mock
}

func (m *MockFilesystem) CreateIfNotExists() error {
	args := m.Called()
	return args.Error(0)
}

func (m *MockFilesystem) WriteSkipBuild(s string) error {
	args := m.Called(s)
	return args.Error(0)
}

func (m *MockFilesystem) ShouldSkipBuild(s string) (bool, error) {
	args := m.Called(s)
	return args.Bool(0), args.Error(1)
}

func (m *MockFilesystem) UnpackTarArchive(r io.ReadCloser) error {
	args := m.Called(r)
	return args.Error(0)
}

func (m *MockFilesystem) WriteEnvFile(e *map[string]string) error {
	args := m.Called(e)
	return args.Error(0)
}

func (m *MockFilesystem) ReadEnvFile() (*map[string]string, error) {
	args := m.Called()
	v, _ := args.Get(0).(*map[string]string)
	return v, args.Error(1)
}

func (m *MockFilesystem) WriteCommitTxt() error {
	args := m.Called()
	return args.Error(0)
}

func (m *MockFilesystem) MvGitDir() error {
	args := m.Called()
	return args.Error(0)
}

func (m *MockFilesystem) GitSha() (string, error) {
	args := m.Called()
	return args.String(0), args.Error(1)
}

func (m *MockFilesystem) EndLogging(f *os.File, s string) error {
	args := m.Called(f, s)
	return args.Error(0)
}

func (m *MockFilesystem) FileExists(s string) (bool, error) {
	args := m.Called(s)
	return args.Bool(0), args.Error(1)
}

func (m *MockFilesystem) WriteTomlToFile(s string, v interface{}) error {
	args := m.Called(s, v)
	return args.Error(0)
}

func (m *MockFilesystem) WriteJsonToFile(s string, v interface{}) error {
	args := m.Called(s, v)
	return args.Error(0)
}

type MockContainers struct {
	mock.Mock
}

func (c *MockContainers) Close() error {
	args := c.Called()
	return args.Error(0)
}

func (c *MockContainers) CreateNetwork(_ context.Context, s string) error {
	args := c.Called(s)
	return args.Error(0)
}

func (c *MockContainers) PullImage(_ context.Context, s string) error {
	args := c.Called(s)
	return args.Error(0)
}

func (c *MockContainers) PushImage(_ context.Context, s string) error {
	args := c.Called(s)
	return args.Error(0)
}

func (c *MockContainers) BuildImage(_ context.Context, s string, b *containers.BuildConfig) error {
	args := c.Called(s, b)
	return args.Error(0)
}

func (c *MockContainers) CreateContainer(_ context.Context, s1 string, cfg *container.Config) (*string, error) {
	args := c.Called(s1, cfg)
	v, _ := args.Get(0).(*string)
	return v, args.Error(1)
}

func (c *MockContainers) RunContainer(_ context.Context, s1 string, s2 string, aliases []string, cfg *container.Config) error {
	args := c.Called(s1, s2, aliases, cfg)
	return args.Error(0)
}

func (c *MockContainers) GetContainerFile(_ context.Context, s1 string, s2 string) (io.ReadCloser, error) {
	args := c.Called(s1, s2)
	v, _ := args.Get(0).(io.ReadCloser)
	return v, args.Error(1)
}

func (c *MockContainers) WaitForExit(_ context.Context, s string) (int, error) {
	args := c.Called(s)
	return args.Int(0), args.Error(1)
}

func (c *MockContainers) AttachLogs(_ context.Context, s string, w1, w2 io.Writer) error {
	args := c.Called(s, w1, w2)
	return args.Error(0)
}

func (c *MockContainers) DeleteContainer(_ context.Context, s string) error {
	args := c.Called(s)
	return args.Error(0)
}

func TestHandlePRSkip(t *testing.T) {
	b := Build{
		Pipeline: false,
	}
	skip, err := b.HandlePR(testContext)
	if err != nil {
		t.Error("HandlePR should return nil when Pipeline is false")
	}
	if skip {
		t.Error("HandlePR should not skip the build when Pipeline is false")
	}
	b = Build{
		Pipeline:               true,
		CodebuildSourceVersion: "refs/head/main",
		logger:                 &testLogger,
	}
	_, err = b.HandlePR(testContext)
	if err == nil {
		t.Error("HandlePR should return an error when CodebuildSourceVersion does not start with `pr/`")
	}
}

func TestHandlePRReviewAppCreated(t *testing.T) {
	pr := "pr/123"
	appName := "test-app"
	mockedAWS := new(MockAWS)
	mockedAWS.On(
		"GetParameter",
		fmt.Sprintf("/apppack/pipelines/%s/review-apps/%s", appName, pr),
	).Return(
		"",
		errors.New("parameter does not exist"),
	)
	mockedAWS.On(
		"SetParameter",
		fmt.Sprintf("/apppack/pipelines/%s/review-apps/%s", appName, pr),
		fmt.Sprintf("{\"pull_request\":\"%s\",\"status\":\"created\"}", pr),
	).Return(nil)

	b := Build{
		Appname:                appName,
		Pipeline:               true,
		CodebuildSourceVersion: pr,
		CreateReviewApp:        true,
		aws:                    mockedAWS,
		logger:                 &testLogger,
	}
	skip, err := b.HandlePR(testContext)
	if err != nil {
		t.Error("HandlePR should return nil when setting the PR status")
	}
	if skip {
		t.Error("HandlePR should not skip the build when setting the PR status")
	}
	mockedAWS.AssertExpectations(t)
}

func TestHandlePRAWSFailed(t *testing.T) {
	pr := "pr/123"
	appName := "test-app"
	mockedAWS := new(MockAWS)
	mockedAWS.On(
		"GetParameter",
		fmt.Sprintf("/apppack/pipelines/%s/review-apps/%s", appName, pr),
	).Return(
		"",
		errors.New("parameter does not exist"),
	)
	mockedAWS.On(
		"SetParameter",
		mock.AnythingOfType("string"),
		mock.AnythingOfType("string"),
	).Return(errors.New("failed to set parameter"))

	b := Build{
		Appname:                appName,
		Pipeline:               true,
		CodebuildSourceVersion: pr,
		CreateReviewApp:        true,
		aws:                    mockedAWS,
		logger:                 &testLogger,
	}
	_, err := b.HandlePR(testContext)
	if err == nil {
		t.Error("HandlePR should return error when AWS fails")
	}
	mockedAWS.AssertExpectations(t)
}

func emptyState() *MockFilesystem {
	mockedState := new(MockFilesystem)
	mockedState.On("CreateIfNotExists").Return(nil)
	mockedState.On("WriteCommitTxt").Return(nil)
	mockedState.On("WriteSkipBuild", CodebuildBuildId).Return(nil)
	return mockedState
}

func reviewAppStatus(appName string, pr string, status string) *MockAWS {
	mockedAWS := new(MockAWS)
	mockedAWS.On(
		"GetParameter",
		fmt.Sprintf("/apppack/pipelines/%s/review-apps/%s", appName, pr),
	).Return(
		fmt.Sprintf("{\"pull_request\":\"%s\",\"status\":\"%s\"}", pr, status),
		nil,
	)
	return mockedAWS
}

func TestHandlePROpened(t *testing.T) {
	pr := "pr/123"
	appName := "test-app"
	mockedAWS := new(MockAWS)
	mockedState := emptyState()
	mockedAWS.On(
		"GetParameter",
		fmt.Sprintf("/apppack/pipelines/%s/review-apps/%s", appName, pr),
	).Return(
		"",
		errors.New("parameter does not exist"),
	)
	mockedAWS.On(
		"SetParameter",
		fmt.Sprintf("/apppack/pipelines/%s/review-apps/%s", appName, pr),
		fmt.Sprintf("{\"pull_request\":\"%s\",\"status\":\"open\"}", pr),
	).Return(nil)
	b := Build{
		Appname:                appName,
		Pipeline:               true,
		CodebuildSourceVersion: pr,
		CodebuildWebhookEvent:  "PULL_REQUEST_CREATED",
		CodebuildBuildId:       CodebuildBuildId,
		aws:                    mockedAWS,
		state:                  mockedState,
		logger:                 &testLogger,
	}
	skip, err := b.HandlePR(testContext)
	if err != nil {
		t.Error("HandlePR should return nil")
	}
	if !skip {
		t.Error("HandlePR should skip the build when the PR is opened")
	}
	mockedAWS.AssertExpectations(t)
	mockedState.AssertExpectations(t)
}

func TestHandlePRUpdatedNotExists(t *testing.T) {
	pr := "pr/123"
	appName := "test-app"
	mockedAWS := new(MockAWS)
	mockedAWS.On(
		"GetParameter",
		mock.AnythingOfType("string"),
	).Return(
		"",
		errors.New("parameter does not exist"),
	)
	mockedAWS.On(
		"SetParameter",
		fmt.Sprintf("/apppack/pipelines/%s/review-apps/%s", appName, pr),
		fmt.Sprintf("{\"pull_request\":\"%s\",\"status\":\"open\"}", pr),
	).Return(nil)
	mockedState := emptyState()
	b := Build{
		Appname:                appName,
		Pipeline:               true,
		CodebuildSourceVersion: pr,
		CodebuildWebhookEvent:  "PULL_REQUEST_UPDATED",
		CodebuildBuildId:       CodebuildBuildId,
		aws:                    mockedAWS,
		state:                  mockedState,
		logger:                 &testLogger,
	}
	skip, err := b.HandlePR(testContext)
	if err != nil {
		t.Error("HandlePR should return nil")
	}
	if !skip {
		t.Error("HandlePR should skip the build when the PR is opened")
	}
	mockedAWS.AssertExpectations(t)
	mockedState.AssertExpectations(t)
}

func TestHandlePRUpdatedReviewAppCreated(t *testing.T) {
	// no action needed for review apps that are created
	pr := "pr/123"
	appName := "test-app"
	mockedAWS := reviewAppStatus(appName, pr, "created")
	b := Build{
		Appname:                appName,
		Pipeline:               true,
		CodebuildSourceVersion: pr,
		CodebuildWebhookEvent:  "PULL_REQUEST_UPDATED",
		aws:                    mockedAWS,
		logger:                 &testLogger,
	}
	skip, err := b.HandlePR(testContext)
	if err != nil {
		t.Error("HandlePR should return nil")
	}
	if skip {
		t.Error("HandlePR should not skip the build when the PR is created")
	}
	mockedAWS.AssertExpectations(t)
}

func TestHandlePRUpdatedClosed(t *testing.T) {
	pr := "pr/123"
	appName := "test-app"
	mockedAWS := reviewAppStatus(appName, pr, "closed")
	mockedState := emptyState()
	b := Build{
		Appname:                appName,
		Pipeline:               true,
		CodebuildSourceVersion: pr,
		CodebuildWebhookEvent:  "PULL_REQUEST_UPDATED",
		CodebuildBuildId:       CodebuildBuildId,
		aws:                    mockedAWS,
		state:                  mockedState,
		logger:                 &testLogger,
	}
	skip, err := b.HandlePR(testContext)
	if err != nil {
		t.Error("HandlePR should return nil")
	}
	if !skip {
		t.Error("HandlePR should skip the build when the PR is closed")
	}
	mockedAWS.AssertExpectations(t)
	mockedState.AssertExpectations(t)
}

func TestHandlePRPushDoesNotExist(t *testing.T) {
	// this is a weird one
	// it would happen if the backing parameter changed between the two times it is read
	pr := "pr/123"
	appName := "test-app"
	mockedAWS := new(MockAWS)
	mockedAWS.On(
		"GetParameter",
		mock.AnythingOfType("string"),
	).Return(
		"",
		errors.New("parameter does not exist"),
	)
	mockedAWS.On(
		"SetParameter",
		fmt.Sprintf("/apppack/pipelines/%s/review-apps/%s", appName, pr),
		fmt.Sprintf("{\"pull_request\":\"%s\",\"status\":\"open\"}", pr),
	).Return(nil)
	mockedState := emptyState()
	b := Build{
		Appname:                appName,
		Pipeline:               true,
		CodebuildSourceVersion: pr,
		CodebuildBuildId:       CodebuildBuildId,
		aws:                    mockedAWS,
		state:                  mockedState,
		logger:                 &testLogger,
	}
	skip, err := b.HandlePR(testContext)
	if err != nil {
		t.Error("HandlePR should return nil")
	}
	if !skip {
		t.Error("HandlePR should skip the build when the PR is opened")
	}
	mockedAWS.AssertExpectations(t)
	mockedState.AssertExpectations(t)
}

func TestHandlePRMerged(t *testing.T) {
	pr := "pr/123"
	appName := "test-app"
	mockedAWS := new(MockAWS)
	mockedAWS.On(
		"DescribeStack",
		fmt.Sprintf("apppack-reviewapp-%s%s", appName, strings.Split(pr, "/")[1]),
	).Return(&types.Stack{}, errors.New("stack does not exist"))
	mockedState := emptyState()
	b := Build{
		Appname:                appName,
		Pipeline:               true,
		CodebuildSourceVersion: pr,
		CodebuildWebhookEvent:  "PULL_REQUEST_MERGED",
		CodebuildBuildId:       CodebuildBuildId,
		aws:                    mockedAWS,
		state:                  mockedState,
		logger:                 &testLogger,
	}
	skip, err := b.HandlePR(testContext)
	if err != nil {
		t.Error("HandlePR should return nil")
	}
	if !skip {
		t.Error("HandlePR should skip the build when the PR is merged")
	}
	mockedAWS.AssertExpectations(t)
	mockedState.AssertExpectations(t)
}

func TestHandlePRMergedAndDestroy(t *testing.T) {
	pr := "pr/123"
	appName := "test-app"
	mockedAWS := new(MockAWS)
	mockedAWS.On(
		"DescribeStack",
		fmt.Sprintf("apppack-reviewapp-%s%s", appName, strings.Split(pr, "/")[1]),
	).Return(&types.Stack{}, nil)
	mockedAWS.On(
		"DestroyStack",
		fmt.Sprintf("apppack-reviewapp-%s%s", appName, strings.Split(pr, "/")[1]),
	).Return(nil)
	mockedState := emptyState()
	b := Build{
		Appname:                appName,
		Pipeline:               true,
		CodebuildSourceVersion: pr,
		CodebuildWebhookEvent:  "PULL_REQUEST_MERGED",
		CodebuildBuildId:       CodebuildBuildId,
		aws:                    mockedAWS,
		state:                  mockedState,
		logger:                 &testLogger,
	}
	skip, err := b.HandlePR(testContext)
	if err != nil {
		t.Error("HandlePR should return nil")
	}
	if !skip {
		t.Error("HandlePR should skip the build when the PR is merged")
	}
	mockedAWS.AssertExpectations(t)
	mockedState.AssertExpectations(t)
}

func TestHandlePRClosedAndDestroy(t *testing.T) {
	pr := "pr/123"
	appName := "test-app"
	mockedAWS := new(MockAWS)
	mockedAWS.On(
		"DescribeStack",
		fmt.Sprintf("apppack-reviewapp-%s%s", appName, strings.Split(pr, "/")[1]),
	).Return(&types.Stack{}, nil)
	mockedAWS.On(
		"DestroyStack",
		fmt.Sprintf("apppack-reviewapp-%s%s", appName, strings.Split(pr, "/")[1]),
	).Return(nil)
	mockedState := emptyState()
	b := Build{
		Appname:                appName,
		Pipeline:               true,
		CodebuildSourceVersion: pr,
		CodebuildWebhookEvent:  "PULL_REQUEST_CLOSED",
		CodebuildBuildId:       CodebuildBuildId,
		aws:                    mockedAWS,
		state:                  mockedState,
		logger:                 &testLogger,
	}
	skip, err := b.HandlePR(testContext)
	if err != nil {
		t.Error("HandlePR should return nil")
	}
	if !skip {
		t.Error("HandlePR should skip the build when the PR is closed")
	}
	mockedAWS.AssertExpectations(t)
	mockedState.AssertExpectations(t)
}

func TestRemoveDuplicateStr(t *testing.T) {
	slice := []string{"a", "b", "c", "a", "b"}
	expected := []string{"a", "b", "c"}
	actual := removeDuplicateStr(slice)
	if !reflect.DeepEqual(expected, actual) {
		t.Errorf("expected %s, got %s", expected, actual)
	}
}

func TestStartAddons(t *testing.T) {
	mockedContainers := new(MockContainers)
	mockedContainers.On(
		"PullImage",
		"redis:alpine",
	).Return(nil)
	mockedContainers.On(
		"RunContainer",
		CodebuildBuildId+"-redis", CodebuildBuildId, []string{"redis"}, &container.Config{Image: "redis:alpine"},
	).Return(nil)
	mockedContainers.On(
		"PullImage",
		"postgres:alpine",
	).Return(nil)
	mockedContainers.On(
		"RunContainer",
		CodebuildBuildId+"-db", CodebuildBuildId, []string{"db"}, &container.Config{Image: "postgres:alpine"},
	).Return(nil)
	b := Build{
		CodebuildBuildId: CodebuildBuildId,
		logger:           &testLogger,
		AppJSON: &AppJSON{
			Environments: map[string]Environment{
				"test": {
					Addons: []string{"heroku-redis:in-dyno", "heroku-postgresql:in-dyno"},
				},
			},
		},
		containers: mockedContainers,
	}
	env, err := b.StartAddons(testContext)
	if err != nil {
		t.Error("StartAddons should not return an error")
	}
	if env["REDIS_URL"] != "redis://redis:6379" {
		t.Error("REDIS_URL not set")
	}
	if env["DATABASE_URL"] != "postgres://postgres:postgres@db:5432/postgres" { //nolint:gosec // G101: a fixture URL for a throwaway container, not a credential.
		t.Error("DATABASE_URL not set")
	}
}

func TestImageName(t *testing.T) {
	mockedState := emptyState()
	repo := "123456789012.dkr.ecr.us-east-1.amazonaws.com/test-app"
	sha := "1234567890123456789012345678901234567890"
	b := Build{
		ECRRepo: repo,
		state:   mockedState,
		logger:  &testLogger,
	}
	mockedState.On("GitSha").Return(sha, nil)
	expected := repo + ":" + sha
	actual, err := b.ImageName()
	if err != nil {
		t.Errorf("imageName returned an error: %s", err)
	}
	if actual != expected {
		t.Errorf("expected %s, got %s", expected, actual)
	}
}

func TestBuildpackPrebuildPullsCanonicalImageNames(t *testing.T) {
	// The prefetch must pull the same reference pack will ask for, or pack's
	// --pull-policy if-not-present misses the local image and re-pulls every
	// layer. The Docker Hub mirror is applied by dockerd, not by the name.
	for _, tc := range []struct {
		name     string
		build    AppPackTomlBuild
		appJSON  *AppJSON
		expected []string
	}{
		{
			name:     "default builder from app.json",
			appJSON:  &AppJSON{Stack: DefaultStack},
			expected: []string{"heroku/builder:22", "heroku/heroku:22-cnb"},
		},
		{
			name:     "custom builder from apppack.toml",
			build:    AppPackTomlBuild{Builder: "paketobuildpacks/builder-jammy-base"},
			appJSON:  &AppJSON{Stack: DefaultStack},
			expected: []string{"paketobuildpacks/builder-jammy-base"},
		},
		{
			name:     "builder hosted outside Docker Hub",
			build:    AppPackTomlBuild{Builder: "gcr.io/example/builder:latest"},
			appJSON:  &AppJSON{Stack: DefaultStack},
			expected: []string{"gcr.io/example/builder:latest"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mockedContainers := new(MockContainers)
			for _, image := range tc.expected {
				mockedContainers.On("PullImage", image).Return(nil)
			}
			b := Build{
				logger:      &testLogger,
				AppJSON:     tc.appJSON,
				AppPackToml: &AppPackToml{Build: tc.build},
			}
			builderArch = "amd64" // the platform check has its own tests
			t.Cleanup(func() { builderArch = runtime.GOARCH })
			if err := b.BuildpackPrebuild(testContext, mockedContainers); err != nil {
				t.Errorf("BuildpackPrebuild should not return an error: %s", err)
			}
			mockedContainers.AssertExpectations(t)
			mockedContainers.AssertNumberOfCalls(t, "PullImage", len(tc.expected))
		})
	}
}
