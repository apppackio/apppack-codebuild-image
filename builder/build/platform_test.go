package build

import (
	"errors"
	"strings"
	"testing"
)

const (
	idx24 = `{"mediaType":"application/vnd.oci.image.index.v1+json","manifests":[{"platform":{"os":"linux","architecture":"amd64"}},{"platform":{"os":"linux","architecture":"arm64"}}]}`
	idx22 = `{"mediaType":"application/vnd.oci.image.index.v1+json","manifests":[{"platform":{"os":"linux","architecture":"amd64"}}]}`
	img   = `{"mediaType":"application/vnd.oci.image.manifest.v1+json"}`
)

func TestCheckBuilderPlatform(t *testing.T) {
	tests := []struct {
		name     string
		arch     string
		manifest string
		config   string
		fetchErr error
		wantErr  string
	}{
		{name: "amd64 skips lookup", arch: "amd64", fetchErr: errors.New("must not be called")},
		{name: "arm64 index with arm64", arch: "arm64", manifest: idx24},
		{name: "arm64 index amd64 only", arch: "arm64", manifest: idx22, wantErr: "heroku-24"},
		{name: "arm64 single image ok", arch: "arm64", manifest: img, config: `{"os":"linux","architecture":"arm64"}`},
		{name: "arm64 single image wrong arch", arch: "arm64", manifest: img, config: `{"os":"linux","architecture":"amd64"}`, wantErr: "no linux/arm64"},
		{name: "registry error", arch: "arm64", fetchErr: errors.New("boom"), wantErr: "boom"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			oldArch, oldM, oldC := builderArch, fetchManifest, fetchConfig
			t.Cleanup(func() { builderArch, fetchManifest, fetchConfig = oldArch, oldM, oldC })
			builderArch = tt.arch
			fetchManifest = func(string) ([]byte, error) { return []byte(tt.manifest), tt.fetchErr }
			fetchConfig = func(string) ([]byte, error) { return []byte(tt.config), nil }
			err := checkBuilderPlatform("heroku/builder:22")
			if tt.wantErr == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("err = %v, want containing %q", err, tt.wantErr)
			}
		})
	}
}
