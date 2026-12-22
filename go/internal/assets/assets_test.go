package assets

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"io"
	"strings"
	"testing"
)

func TestEmbeddedAssetsAndPayload(t *testing.T) {
	setupHTML := LocalSetupHTML()
	if len(setupHTML) < 100 || !strings.Contains(string(setupHTML), `id="no-server-guide"`) {
		t.Fatalf("embedded local-setup.html missing expected marker (len=%d)", len(setupHTML))
	}
	vaultHTML := LocalVaultHTML()
	if len(vaultHTML) < 100 {
		t.Fatalf("embedded local-vault.html unexpectedly small (len=%d)", len(vaultHTML))
	}
	skillMD := OwnLineSkillMD()
	if len(skillMD) < 100 || !strings.Contains(string(skillMD), "name: ownline-local") {
		t.Fatalf("embedded ownline-local-skill.txt missing expected marker (len=%d)", len(skillMD))
	}
	gzBytes := DeployPayloadTarGz()
	if len(gzBytes) < 1024 {
		t.Fatalf("embedded payload.tar.gz unexpectedly small (len=%d)", len(gzBytes))
	}
	gr, err := gzip.NewReader(bytes.NewReader(gzBytes))
	if err != nil {
		t.Fatalf("gzip open failed: %v", err)
	}
	defer gr.Close()

	tr := tar.NewReader(gr)
	seen := map[string]bool{}
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("tar read failed: %v", err)
		}
		seen[hdr.Name] = true
	}
	for _, want := range []string{"deploy/install.sh", "deploy/systemd/admin.service", "web/index.html", "contracts/dependencies.json"} {
		if !seen[want] {
			t.Fatalf("embedded payload.tar.gz missing required entry %q", want)
		}
	}
	for _, forbid := range []string{"server/admin.py", "deploy/release.py", "requirements.lock", "deploy/windows_sni.ps1", "web/assets/icons/preview.html"} {
		if seen[forbid] {
			t.Fatalf("embedded payload.tar.gz must not contain retired Python entry %q", forbid)
		}
	}
}
