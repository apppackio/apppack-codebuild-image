package build

import (
	"bytes"
	"encoding/json"
	"fmt"
	"runtime"

	"github.com/google/go-containerregistry/pkg/crane"
	v1 "github.com/google/go-containerregistry/pkg/v1"
	"github.com/google/go-containerregistry/pkg/v1/types"
)

// builderArch is the architecture this binary runs on. A variable so tests
// can pretend to be arm64.
var builderArch = runtime.GOARCH

// fetchManifest and fetchConfig are swapped out in tests.
var (
	fetchManifest = func(ref string) ([]byte, error) { return crane.Manifest(ref) }
	fetchConfig   = func(ref string) ([]byte, error) { return crane.Config(ref) }
)

// manifestSupportsArch reports whether a manifest (index or single image)
// is available for linux/arch. configFn is used for single-image manifests,
// which carry their architecture in the image config.
func manifestSupportsArch(manifest []byte, arch string, configFn func() ([]byte, error)) (bool, error) {
	var head struct {
		MediaType string `json:"mediaType"`
	}
	if err := json.Unmarshal(manifest, &head); err != nil {
		return false, fmt.Errorf("parsing manifest: %w", err)
	}
	if head.MediaType == string(types.OCIImageIndex) || head.MediaType == string(types.DockerManifestList) {
		idx, err := v1.ParseIndexManifest(bytes.NewReader(manifest))
		if err != nil {
			return false, fmt.Errorf("parsing image index: %w", err)
		}
		for _, m := range idx.Manifests {
			if m.Platform != nil && m.Platform.OS == "linux" && m.Platform.Architecture == arch {
				return true, nil
			}
		}
		return false, nil
	}
	raw, err := configFn()
	if err != nil {
		return false, fmt.Errorf("fetching image config: %w", err)
	}
	var cfg struct {
		OS           string `json:"os"`
		Architecture string `json:"architecture"`
	}
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return false, fmt.Errorf("parsing image config: %w", err)
	}
	return cfg.OS == "linux" && cfg.Architecture == arch, nil
}

// checkBuilderPlatform fails early, with an actionable message, when the CNB
// builder image has no variant for the architecture we are running on. It only
// applies off amd64, so x86 builds never make the extra registry call.
func checkBuilderPlatform(builder string) error {
	if builderArch == "amd64" {
		return nil
	}
	manifest, err := fetchManifest(builder)
	if err != nil {
		return fmt.Errorf("inspecting builder %q: %w", builder, err)
	}
	ok, err := manifestSupportsArch(manifest, builderArch, func() ([]byte, error) { return fetchConfig(builder) })
	if err != nil {
		return fmt.Errorf("inspecting builder %q: %w", builder, err)
	}
	if !ok {
		return fmt.Errorf("builder %q has no linux/%s image, which this build needs; switch the stack to heroku-24 (heroku/builder:24) or choose a builder that publishes linux/%s", builder, builderArch, builderArch)
	}
	return nil
}

// sociPlatform is the platform sent to the SOCI generator.
func sociPlatform() string { return "linux/" + builderArch }
