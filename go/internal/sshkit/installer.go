package sshkit

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"net/http"
	"path"
	"strings"
	"time"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/assets"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/contracts"
	"golang.org/x/crypto/bcrypt"
)

const installGuardShell = `set -eu
for p in /opt/web /opt/web-data /opt/sing-box /etc/caddy/Caddyfile /var/lib/ownline-installer; do [ ! -e "$p" ] && [ ! -L "$p" ] || exit 3; done
for s in caddy sing-box admin; do for d in /etc/systemd/system /lib/systemd/system /usr/lib/systemd/system; do [ ! -e "$d/$s.service" ] && [ ! -L "$d/$s.service" ] || exit 3; done; systemctl is-active --quiet "$s" && exit 3; done
`

type InstallRequest struct {
	Target          Target
	Creds           Credentials
	MachineID       string
	Architecture    string
	PayloadTarGz    []byte // defaults to embedded assets.DeployPayloadTarGz()
	DownloadOptions DownloadOptions
	SkipDelivery    bool // for offline unit tests with mock SSH server
}

type InstallResult struct {
	Verified bool           `json:"verified"`
	Delivery map[string]any `json:"delivery"`
}

func randomHex(nBytes int) string {
	b := make([]byte, nBytes)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func randomURLSafe(nBytes int) string {
	b := make([]byte, nBytes)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

func wrapSudo(cmd string, useSudo bool) string {
	if !useSudo {
		return cmd
	}
	return "sudo -n bash -c " + ShellQuote(cmd)
}

func normalizeGoArch(arch string) string {
	switch strings.ToLower(strings.TrimSpace(arch)) {
	case "aarch64", "arm64":
		return "arm64"
	default:
		return "amd64"
	}
}

func pushFallbackPackage(ctx context.Context, cli *Client, remoteDir, compName, goArch string, opts DownloadOptions) error {
	deps, err := contracts.LoadDependencies()
	if err != nil {
		return err
	}
	spec, ok := deps.Components[compName]
	if !ok {
		return fmt.Errorf("unknown dependency %s", compName)
	}
	expected := spec.Checksums[goArch]
	dlURL := strings.ReplaceAll(strings.ReplaceAll(spec.URLTemplate, "{version}", spec.Version), "{arch}", goArch)
	data, err := OfficialDownload(ctx, dlURL, expected, spec.HashAlgorithm, opts)
	if err != nil {
		return fmt.Errorf("local fallback download for %s failed: %w", compName, err)
	}
	pkgName := path.Base(dlURL)
	if _, err := cli.Run(ctx, "mkdir -p "+ShellQuote(remoteDir+"/packages"), nil, nil); err != nil {
		return err
	}
	if _, err := cli.UploadVerified(ctx, remoteDir+"/packages/"+pkgName, data); err != nil {
		return fmt.Errorf("ssh pipe upload for %s failed: %w", compName, err)
	}
	return nil
}

func verifyDeliveryHTTPS(ctx context.Context, domain, ip, initCode, subToken string) map[string]any {
	dashURL := fmt.Sprintf("https://%s:8443/", domain)
	subURL := fmt.Sprintf("https://%s:8443/s/%s", domain, subToken)
	cli := &http.Client{
		Timeout: 8 * time.Second,
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, // self-signed / newly issued cert probe
		},
	}
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, dashURL+"api/ping", nil)
	httpsOK := false
	if resp, err := cli.Do(req); err == nil {
		_ = resp.Body.Close()
		httpsOK = resp.StatusCode == http.StatusNoContent || resp.StatusCode == http.StatusOK
	}
	return map[string]any{
		"dashboard_url": dashURL,
		"domain":        domain,
		"ip":            ip,
		"username":      "admin",
		"password":      initCode,
		"sub_url":       subURL,
		"https_ok":      httpsOK,
	}
}

// InstallController executes the full pinned SSH first-installation flow with
// bcrypt hashing, atomic remote lock, defer cleanup, and local-download SSH-pipe fallback.
func InstallController(ctx context.Context, req InstallRequest, onProgress func(string)) (InstallResult, error) {
	report := onProgress
	if report == nil {
		report = func(string) {}
	}
	norm, err := NormalizeTarget(req.Target)
	if err != nil {
		return InstallResult{}, err
	}
	useSudo := norm.Username != "root"
	report("connect")
	cli, err := DialSSH(ctx, norm, req.Creds)
	if err != nil {
		return InstallResult{}, err
	}
	defer cli.Close()

	jid := randomHex(16)
	initToken := randomHex(32)
	initCode := randomURLSafe(24)
	remoteDir := "/tmp/ownline-local-" + jid
	domain := strings.ReplaceAll(norm.Address, ".", "-") + ".sslip.io"

	lockCmd := fmt.Sprintf("set -eu\ntest \"$(cat /etc/machine-id)\" = %s\nmkdir /run/ownline-local-install.lock\n", ShellQuote(req.MachineID))
	res, err := cli.Run(ctx, wrapSudo(lockCmd, useSudo), nil, nil)
	if err != nil || res.ExitCode != 0 {
		return InstallResult{}, &Problem{Code: "TARGET_CHANGED", Message: "目标身份变化或已有安装任务，未安装。", Status: 409}
	}

	cleanupDone := false
	cleanup := func() error {
		if cleanupDone {
			return nil
		}
		cleanupDone = true
		pfx := ""
		if useSudo {
			pfx = "sudo -n "
		}
		cRes, cErr := cli.Run(context.Background(), fmt.Sprintf("%srm -rf %s; %srmdir /run/ownline-local-install.lock", pfx, ShellQuote(remoteDir), pfx), nil, nil)
		if cErr != nil || cRes.ExitCode != 0 {
			return fmt.Errorf("temporary install cleanup failed")
		}
		return nil
	}
	defer func() { _ = cleanup() }()

	report("upload")
	payload := req.PayloadTarGz
	if len(payload) == 0 {
		payload = assets.DeployPayloadTarGz()
	}
	upRes, err := cli.Run(ctx, fmt.Sprintf("umask 077; mkdir %s && tar xzf - -C %s", ShellQuote(remoteDir), ShellQuote(remoteDir)), payload, nil)
	if err != nil || upRes.ExitCode != 0 {
		return InstallResult{}, &Problem{Code: "UPLOAD_FAILED", Message: "源码传输未完成。", Status: 500}
	}

	hashed, err := bcrypt.GenerateFromPassword([]byte(initCode), bcrypt.DefaultCost)
	if err != nil {
		return InstallResult{}, err
	}
	stdinPayload := []byte(strings.Join([]string{jid, initToken, string(hashed), domain, norm.Address}, "\n") + "\n")
	stageReader := NewStageReader(report)
	installCmd := wrapSudo(fmt.Sprintf("%sbash %s --setup-stdin", installGuardShell, ShellQuote(remoteDir+"/deploy/install.sh")), useSudo)

	report("preflight")
	instRes, err := cli.Run(ctx, installCmd, stdinPayload, stageReader.Feed)
	if err == nil && (instRes.ExitCode == 82 || instRes.ExitCode == 83) {
		// VPS direct GitHub download timed out; fall back to local verified download pushed over SSH.
		comp := "caddy"
		if instRes.ExitCode == 83 {
			comp = "sing-box"
		}
		if fbErr := pushFallbackPackage(ctx, cli, remoteDir, comp, normalizeGoArch(req.Architecture), req.DownloadOptions); fbErr == nil {
			instRes, err = cli.Run(ctx, installCmd, stdinPayload, stageReader.Feed)
		}
	}
	if err != nil || instRes.ExitCode != 0 {
		return InstallResult{}, &Problem{Code: "INSTALL_FAILED", Message: "目标安装未完成，请检查原服务器状态。", Status: 500}
	}

	report("server_verify")
	vRes, err := cli.Run(ctx, wrapSudo("systemctl is-active --quiet admin && systemctl is-active --quiet caddy && systemctl is-active --quiet sing-box", useSudo), nil, nil)
	if err != nil || vRes.ExitCode != 0 {
		return InstallResult{}, &Problem{Code: "SERVER_VERIFY_FAILED", Message: "服务端核心服务未全部就绪。", Status: 500}
	}

	report("delivery_verify")
	var delivery map[string]any
	if req.SkipDelivery {
		delivery = map[string]any{"domain": domain, "ip": norm.Address, "username": "admin", "https_ok": true}
	} else {
		delivery = verifyDeliveryHTTPS(ctx, domain, norm.Address, initCode, initToken)
		// Post-HY2 real UDP 443 verification once sing-box is live.
		udpProbe := ProbePorts(ctx, norm.Address, []PortSpec{{Port: 443, Proto: "udp"}}, 1500*time.Millisecond)
		if len(udpProbe) > 0 {
			delivery["hy2_udp_443"] = udpProbe[0].Status
		}
	}

	report("cleanup")
	if err := cleanup(); err != nil {
		return InstallResult{}, &Problem{Code: "CLEANUP_FAILED", Message: "临时安装文件清理未完成。", Status: 500}
	}
	return InstallResult{Verified: true, Delivery: delivery}, nil
}
