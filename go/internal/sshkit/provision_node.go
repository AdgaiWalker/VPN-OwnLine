package sshkit

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"time"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/assets"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/contracts"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/core"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/provenance"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/render"
)

// ProvisionNodeRequest configures pure-Go remote managed-node installation over SSH.
type ProvisionNodeRequest struct {
	Target          Target
	Creds           Credentials
	Name            string
	Port            int
	Role            string // "exit" | "relay" | "auto" | "standalone"
	SNI             string
	UUID            string
	RealityPrivKey  string
	RealityPubKey   string
	ShortID         string
	HY2Password     string
	HY2ObfsPassword string
	MasterSecret    []byte
	Landing         *core.LandingTarget
	ISP             *core.ISPConfig
	DryRun          bool
	DownloadOptions DownloadOptions
	// PrepareAgentAttach is an optional best-effort hook invoked on the same SSH
	// connection right after sing-box is active. On failure, rollback is called
	// and provisioning still succeeds with AgentAttached=false.
	PrepareAgentAttach func(host string) (script string, rollback func(), err error)
}

// ProvisionNodeResult returns the newly created managed node records.
type ProvisionNodeResult struct {
	OK               bool        `json:"ok"`
	DryRun           bool        `json:"dry_run,omitempty"`
	Architecture     string      `json:"arch"`
	Role             string      `json:"role"`
	Nodes            []core.Node `json:"nodes"`
	AgentAttached    bool        `json:"agent_attached"`
	AgentAttachError string      `json:"agent_attach_error,omitempty"`
}

func randomHexBytes(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// ProvisionRemoteNode installs sing-box on a remote Linux node using pure-Go SSH,
// strict TOFU, zero-Python POSIX preflight, official SHA256 verification, and HMAC provenance.
func ProvisionRemoteNode(ctx context.Context, req ProvisionNodeRequest) (ProvisionNodeResult, error) {
	norm, err := NormalizeTarget(req.Target)
	if err != nil {
		return ProvisionNodeResult{}, err
	}
	if strings.TrimSpace(req.Name) == "" {
		return ProvisionNodeResult{}, &Problem{Code: "INVALID_NODE", Message: "node name is required", Status: 400}
	}
	port := req.Port
	if port <= 0 {
		port = 443
	}
	sni := strings.TrimSpace(req.SNI)
	if sni == "" {
		sni = "www.apple.com"
	}
	role := strings.ToLower(strings.TrimSpace(req.Role))
	if role == "" || role == "auto" {
		role = "exit"
	}
	if role != "exit" && role != "relay" && role != "standalone" {
		return ProvisionNodeResult{}, &Problem{Code: "INVALID_ROLE", Message: "role must be exit, relay, standalone, or auto", Status: 400}
	}

	useSudo := norm.Username != "root"
	cli, err := DialSSH(ctx, norm, req.Creds)
	if err != nil {
		return ProvisionNodeResult{}, err
	}
	defer cli.Close()

	pfRes, err := cli.Run(ctx, wrapSudo(PosixPreflightScript, useSudo), nil, nil)
	if err != nil || pfRes.ExitCode != 0 {
		return ProvisionNodeResult{}, &Problem{Code: "PREFLIGHT_FAILED", Message: "remote preflight failed", Status: 500}
	}
	pfInfo, err := ParsePosixPreflight(pfRes.Stdout)
	if err != nil {
		return ProvisionNodeResult{}, &Problem{Code: "PREFLIGHT_PARSE_FAILED", Message: err.Error(), Status: 500}
	}
	check := BuildCheckResult(norm, cli.Fingerprint, cli.HostKeyType, cli.HostKeyB64, pfInfo)
	if check["ready_for_install"] != true {
		return ProvisionNodeResult{}, &Problem{Code: "PREFLIGHT_REJECTED", Message: fmt.Sprint(check["message"]), Status: 409}
	}
	goArch := normalizeGoArch(pfInfo.Architecture)

	if req.DryRun {
		return ProvisionNodeResult{OK: true, DryRun: true, Architecture: goArch, Role: role}, nil
	}

	if len(req.MasterSecret) == 0 {
		return ProvisionNodeResult{}, fmt.Errorf("missing controller provenance key")
	}
	unit, err := singBoxUnit()
	if err != nil {
		return ProvisionNodeResult{}, err
	}
	if req.RealityPrivKey == "" && req.RealityPubKey == "" {
		key, err := ecdh.X25519().GenerateKey(rand.Reader)
		if err != nil {
			return ProvisionNodeResult{}, err
		}
		req.RealityPrivKey = base64.RawURLEncoding.EncodeToString(key.Bytes())
		req.RealityPubKey = base64.RawURLEncoding.EncodeToString(key.PublicKey().Bytes())
	} else if req.RealityPrivKey == "" || req.RealityPubKey == "" {
		return ProvisionNodeResult{}, fmt.Errorf("incomplete REALITY keypair")
	}
	lockRes, err := cli.Run(ctx, wrapSudo("mkdir /run/ownline-node-install.lock", useSudo), nil, nil)
	if err != nil || lockRes.ExitCode != 0 {
		return ProvisionNodeResult{}, &Problem{Code: "LOCK_BUSY", Message: "another node install is already running on target", Status: 409}
	}
	defer func() {
		_, _ = cli.Run(context.Background(), wrapSudo("rmdir /run/ownline-node-install.lock 2>/dev/null || true", useSudo), nil, nil)
	}()

	deps, err := contracts.LoadDependencies()
	if err != nil {
		return ProvisionNodeResult{}, err
	}
	sbSpec, ok := deps.Components["sing-box"]
	if !ok {
		return ProvisionNodeResult{}, fmt.Errorf("sing-box missing from dependencies contract")
	}
	expectedSHA := sbSpec.Checksums[goArch]
	dlURL := strings.ReplaceAll(strings.ReplaceAll(sbSpec.URLTemplate, "{version}", sbSpec.Version), "{arch}", goArch)
	remoteArchive := fmt.Sprintf("/tmp/ownline-sb-%s.tar.gz", randomHexBytes(6))

	// Pull verified sing-box on target (or push via host fallback if direct GitHub fails).
	pullCmd := fmt.Sprintf("curl -fsSL --connect-timeout 8 --max-time 60 -o %s %s && [ \"$(sha256sum %s | awk '{print $1}')\" = %s ]",
		ShellQuote(remoteArchive), ShellQuote(dlURL), ShellQuote(remoteArchive), ShellQuote(expectedSHA))
	if r, rerr := cli.Run(ctx, wrapSudo(pullCmd, useSudo), nil, nil); rerr != nil || r.ExitCode != 0 {
		if req.DownloadOptions.AllowCustomHost || dlURL != "" {
			pkgBytes, derr := OfficialDownload(ctx, dlURL, expectedSHA, sbSpec.HashAlgorithm, req.DownloadOptions)
			if derr != nil {
				return ProvisionNodeResult{}, &Problem{Code: "DOWNLOAD_FAILED", Message: "unable to fetch verified sing-box", Status: 502}
			}
			if _, uerr := cli.UploadVerified(ctx, remoteArchive, pkgBytes); uerr != nil {
				return ProvisionNodeResult{}, &Problem{Code: "UPLOAD_FAILED", Message: "unable to upload sing-box archive", Status: 500}
			}
		}
	}

	uuidVal := strings.TrimSpace(req.UUID)
	if uuidVal == "" {
		uuidVal = fmt.Sprintf("%s-%s-4%s-8%s-%s", randomHexBytes(4), randomHexBytes(2), randomHexBytes(2)[:3], randomHexBytes(2)[:3], randomHexBytes(6))
	}
	sid := strings.TrimSpace(req.ShortID)
	if sid == "" {
		sid = randomHexBytes(4)
	}
	hy2Pass := strings.TrimSpace(req.HY2Password)
	if hy2Pass == "" {
		hy2Pass = randomHexBytes(16)
	}
	hy2Obfs := strings.TrimSpace(req.HY2ObfsPassword)
	if hy2Obfs == "" {
		hy2Obfs = randomHexBytes(16)
	}

	vlessNode := core.Node{
		Name:       req.Name,
		Host:       norm.Address,
		Port:       port,
		SSHPort:    norm.Port,
		SSHUser:    norm.Username,
		Role:       role,
		Type:       "vless",
		Source:     "builtin",
		Enabled:    true,
		UUID:       uuidVal,
		PrivateKey: req.RealityPrivKey,
		PublicKey:  req.RealityPubKey,
		ShortID:    sid,
		SNI:        sni,
		Landing:    req.Landing,
		ISP:        req.ISP,
	}
	nodesToRender := []core.Node{vlessNode}
	var certB64, keyB64 string
	if role == "exit" {
		certPEM, keyPEM, cerr := core.GenerateSelfSignedCertPEM(sni)
		if cerr != nil {
			return ProvisionNodeResult{}, cerr
		}
		certB64 = base64.StdEncoding.EncodeToString(certPEM)
		keyB64 = base64.StdEncoding.EncodeToString(keyPEM)
		hy2Node := core.Node{
			Name:         req.Name + "-HY2",
			Host:         norm.Address,
			Port:         port,
			SSHPort:      norm.Port,
			SSHUser:      norm.Username,
			Role:         "exit",
			Type:         "hysteria2",
			Source:       "builtin",
			Enabled:      true,
			Password:     hy2Pass,
			ObfsPassword: hy2Obfs,
			SNI:          sni,
			CertPath:     "/opt/sing-box/hy2.crt",
			KeyPath:      "/opt/sing-box/hy2.key",
		}
		nodesToRender = append(nodesToRender, hy2Node)
	}

	cfgBytes, err := render.RenderSingBoxConfig(nodesToRender, render.SingBoxOptions{ISP: req.ISP})
	if err != nil {
		return ProvisionNodeResult{}, fmt.Errorf("render sing-box config: %w", err)
	}
	cfgB64 := base64.StdEncoding.EncodeToString(cfgBytes)

	man := provenance.SignProvenance(norm.Address, provenance.ComputeConfigSHA256(cfgBytes), req.MasterSecret, time.Now().Unix(), "ownlined")
	manBytes, err := json.Marshal(man)
	if err != nil {
		return ProvisionNodeResult{}, err
	}
	provB64 := base64.StdEncoding.EncodeToString(manBytes)

	installScript := installGuardShell + fmt.Sprintf(`umask 077
[ ! -e /etc/sing-box/.evergreen-provenance.json ] && [ ! -L /etc/sing-box/.evergreen-provenance.json ] || exit 3
[ "$(sha256sum %s | awk '{print $1}')" = %s ] || exit 4
mkdir -p /opt/sing-box /etc/sing-box
tar xzf %s -C /opt/sing-box --strip-components=1 --no-same-owner
rm -f %s
getent group sing-box >/dev/null || groupadd --system sing-box
getent passwd sing-box >/dev/null || useradd --system --gid sing-box --home-dir /nonexistent --no-create-home --shell /usr/sbin/nologin sing-box
chown root:sing-box /opt/sing-box/sing-box
chmod 755 /opt/sing-box /opt/sing-box/sing-box
if [ -f /opt/sing-box/libcronet.so ]; then chown root:sing-box /opt/sing-box/libcronet.so; chmod 644 /opt/sing-box/libcronet.so; fi
printf '%%s' %s | base64 -d > /opt/sing-box/config.json
chown root:sing-box /opt/sing-box/config.json && chmod 640 /opt/sing-box/config.json
`, ShellQuote(remoteArchive), ShellQuote(expectedSHA), ShellQuote(remoteArchive), ShellQuote(remoteArchive), ShellQuote(cfgB64))
	if certB64 != "" && keyB64 != "" {
		installScript += fmt.Sprintf(`printf '%%s' %s | base64 -d > /opt/sing-box/hy2.crt
printf '%%s' %s | base64 -d > /opt/sing-box/hy2.key
chown root:sing-box /opt/sing-box/hy2.key /opt/sing-box/hy2.crt && chmod 640 /opt/sing-box/hy2.key && chmod 644 /opt/sing-box/hy2.crt
`, ShellQuote(certB64), ShellQuote(keyB64))
	}
	installScript += fmt.Sprintf("printf '%%s' %s | base64 -d > /etc/sing-box/.evergreen-provenance.json && chmod 600 /etc/sing-box/.evergreen-provenance.json\n", ShellQuote(provB64))
	installScript += fmt.Sprintf(`printf '%%s' %s | base64 -d > /etc/systemd/system/sing-box.service
chmod 644 /etc/systemd/system/sing-box.service
touch /var/log/sing-box.log
chown sing-box:sing-box /var/log/sing-box.log
chmod 640 /var/log/sing-box.log
/opt/sing-box/sing-box check -c /opt/sing-box/config.json
systemctl daemon-reload
systemctl enable --now sing-box
systemctl is-active --quiet sing-box
`, ShellQuote(base64.StdEncoding.EncodeToString(unit)))
	installScript += remoteNetworkTuningScript
	installScript += "echo PROVISION_OK\n"

	outRes, err := cli.Run(ctx, wrapSudo("sh -s", useSudo), []byte(installScript), nil)
	if err != nil || outRes.ExitCode != 0 || !strings.Contains(outRes.Stdout, "PROVISION_OK") {
		return ProvisionNodeResult{}, &Problem{Code: "PROVISION_FAILED", Message: "remote sing-box provisioning failed", Status: 500}
	}

	// Never return private key in stored nodes.json records.
	for i := range nodesToRender {
		nodesToRender[i].PrivateKey = ""
		nodesToRender[i].ProvenanceID = norm.Address
		nodesToRender[i].Health = "unknown"
	}
	result := ProvisionNodeResult{OK: true, Architecture: goArch, Role: role, Nodes: nodesToRender}
	if req.PrepareAgentAttach != nil {
		script, rollback, aerr := req.PrepareAgentAttach(norm.Address)
		if aerr != nil {
			if rollback != nil {
				rollback()
			}
			result.AgentAttachError = "failed preparing ownline-agent attach script"
		} else if strings.TrimSpace(script) != "" {
			agentCtx, agentCancel := context.WithTimeout(ctx, 90*time.Second)
			aRes, runErr := cli.Run(agentCtx, wrapSudo("bash -s", useSudo), []byte(script), nil)
			agentCancel()
			if runErr == nil && aRes.ExitCode == 0 && strings.Contains(aRes.Stdout, "ownline-agent attached") {
				result.AgentAttached = true
			} else {
				if rollback != nil {
					rollback()
				}
				result.AgentAttachError = "remote ownline-agent attach failed; node stays unmetered and can be attached from dashboard"
			}
		}
	}
	return result, nil
}

func injectNodeHostStdin(host, script string) string {
	h := strings.TrimSpace(host)
	if h == "" {
		return script
	}
	ip := net.ParseIP(strings.Trim(h, "[]"))
	if ip == nil || (!ip.IsLoopback() && !ip.IsPrivate() && !ip.IsLinkLocalUnicast()) {
		return "export OWNLINE_NODE_HOST=" + ShellQuote(h) + "\n" + script
	}
	return script
}

// ExecuteJoinScriptViaSSH runs a reverse-join script over SSH strictly via stdin
// after enforcing TOFU host-key pinning and preflight conflict checks.
func ExecuteJoinScriptViaSSH(ctx context.Context, target Target, creds Credentials, script string) error {
	if strings.TrimSpace(script) == "" {
		return &Problem{Code: "INVALID_SCRIPT", Message: "join script is required", Status: 400}
	}
	pinned := strings.TrimSpace(target.PinnedFingerprint)
	if pinned == "" {
		pinned = strings.TrimSpace(target.Fingerprint)
	}
	if pinned == "" {
		return &Problem{Code: "HOST_KEY_CONFIRMATION", Message: "pinned SSH host key fingerprint is required", Status: 409}
	}
	norm, err := NormalizeTarget(target)
	if err != nil {
		return err
	}
	norm.Fingerprint = pinned
	norm.PinnedFingerprint = pinned

	cli, err := DialSSH(ctx, norm, creds)
	if err != nil {
		var p *Problem
		if errors.As(err, &p) && p.Code == "HOST_KEY_CHANGED" {
			return &Problem{
				Code:        "TARGET_CHANGED",
				Message:     "SSH host key fingerprint changed; aborted before execution",
				Status:      409,
				Fingerprint: p.Fingerprint,
				HostKeyType: p.HostKeyType,
			}
		}
		return err
	}
	defer cli.Close()

	useSudo := norm.Username != "root"
	pfRes, err := cli.Run(ctx, wrapSudo("sh -c "+ShellQuote(PosixPreflightScript), useSudo), nil, nil)
	if err != nil || pfRes.ExitCode != 0 {
		return &Problem{Code: "PREFLIGHT_FAILED", Message: "remote preflight failed", Status: 502}
	}
	pfInfo, err := ParsePosixPreflight(pfRes.Stdout)
	if err != nil {
		return err
	}
	if err := CheckNodeAddConflict(&pfInfo); err != nil {
		return err
	}

	stdinScript := injectNodeHostStdin(norm.Host, script)
	cmd := wrapSudo("DEBIAN_FRONTEND=noninteractive bash -s", useSudo)
	res, err := cli.Run(ctx, cmd, []byte(stdinScript), nil)
	if err != nil {
		return &Problem{Code: "NODE_JOIN_FAILED", Message: "remote join script execution failed", Status: 502}
	}
	if res.ExitCode != 0 {
		if strings.Contains(res.Stderr, "NODE_CONFLICT") || strings.Contains(res.Stdout, "NODE_CONFLICT") {
			return &Problem{Code: "NODE_CONFLICT", Message: "NODE_CONFLICT: existing sing-box detected on target", Status: 409}
		}
		if strings.Contains(res.Stderr, "JOIN_TOKEN_EXPIRED") || strings.Contains(res.Stdout, "JOIN_TOKEN_EXPIRED") {
			return &Problem{Code: "JOIN_TOKEN_EXPIRED", Message: "JOIN_TOKEN_EXPIRED: join token is invalid or expired", Status: 404}
		}
		return &Problem{Code: "NODE_JOIN_FAILED", Message: fmt.Sprintf("remote join script failed (exit=%d)", res.ExitCode), Status: 502}
	}
	return nil
}

// Use the same versioned service definition as the blank-host installer.
func singBoxUnit() ([]byte, error) {
	gz, err := gzip.NewReader(bytes.NewReader(assets.DeployPayloadTarGz()))
	if err != nil {
		return nil, err
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if err != nil {
			return nil, fmt.Errorf("read embedded sing-box unit: %w", err)
		}
		if h.Name == "deploy/systemd/sing-box.service" && h.Typeflag == tar.TypeReg && h.Size > 0 && h.Size < 65536 {
			return io.ReadAll(tr)
		}
	}
}
