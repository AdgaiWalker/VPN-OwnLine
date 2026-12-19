package upgrader

import (
	"bytes"
	"context"
	"crypto/sha512"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/provenance"
)

type kernelFixtureTransport []byte

func (b kernelFixtureTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	return &http.Response{Request: r, StatusCode: 200, ContentLength: int64(len(b)), Body: io.NopCloser(bytes.NewReader(b)), Header: make(http.Header)}, nil
}

func TestRegressionUpgradeNeedsManifest(t *testing.T) {
	d := t.TempDir()
	archive := makeTarGz(t, "caddy", []byte("MOCK-NEW"))
	bin := filepath.Join(d, "caddy")
	cfg := filepath.Join(d, "Caddyfile")
	if err := os.WriteFile(bin, []byte("MOCK-OLD"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfg, []byte(":8443 {}"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := provenance.LoadMasterSecret(d, true); err != nil {
		t.Fatal(err)
	}
	restarts := 0
	res, err := UpgradeKernel(context.Background(), KernelOptions{
		manifestPath: filepath.Join(d, "missing.json"), Component: "caddy", Arch: "amd64", DataDir: d, CaddyBin: bin, Caddyfile: cfg,
		OverrideURL: "https://mock.invalid/archive", OverrideVersion: "2.10.2", OverrideMember: "caddy",
		OverrideDigest: fmt.Sprintf("%x", sha512.Sum512(archive)), OverrideAlg: "sha512",
		AllowCustomHost: true, HTTPClient: &http.Client{Transport: kernelFixtureTransport(archive)},
		Runner: func(_ context.Context, name string, args ...string) ([]byte, error) {
			if name == "systemctl" && len(args) > 0 && args[0] == "restart" {
				restarts++
			}
			return []byte("v2.10.2"), nil
		},
	})
	raw, readErr := os.ReadFile(bin)
	if readErr != nil {
		t.Fatal(readErr)
	}
	if err == nil || restarts != 0 || string(raw) != "MOCK-OLD" {
		t.Errorf("manifest absent: accepted=%v, mock restarts=%d, binary changed=%v", res.OK, restarts, string(raw) != "MOCK-OLD")
	}
}
