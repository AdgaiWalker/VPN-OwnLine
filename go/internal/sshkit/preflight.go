package sshkit

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// PosixPreflightScript inspects a Linux target using only POSIX sh (zero Python dependency).
const PosixPreflightScript = `
set -u
OS_ID=""; OS_VER=""
if [ -r /etc/os-release ]; then
  OS_ID=$(awk -F= '/^ID=/{gsub(/"/,"",$2); print $2; exit}' /etc/os-release 2>/dev/null || true)
  OS_VER=$(awk -F= '/^VERSION_ID=/{gsub(/"/,"",$2); print $2; exit}' /etc/os-release 2>/dev/null || true)
fi
ARCH=$(uname -m 2>/dev/null || true)
UID_NUM=$(id -u 2>/dev/null || echo 1)
IS_ROOT=0; [ "$UID_NUM" = "0" ] && IS_ROOT=1
SUDO_OK=0
if [ "$IS_ROOT" = "0" ]; then
  sudo -n true >/dev/null 2>&1 && SUDO_OK=1 || true
fi
MID=$(cat /etc/machine-id 2>/dev/null | tr -d ' \r\n' || true)
SYSTEMD=0; [ -d /run/systemd/system ] && SYSTEMD=1
FREE_KB=$(df -Pk / 2>/dev/null | awk 'NR==2{print $4}' || echo 0)
EXIST_SB=0
EXIST_SB_ETC=0
EXIST_SB_PROV=0
for p in /opt/sing-box /opt/sing-box/sing-box /opt/sing-box/config.json /etc/sing-box /etc/sing-box/config.json /etc/sing-box/.evergreen-provenance.json /etc/systemd/system/sing-box.service /lib/systemd/system/sing-box.service /usr/lib/systemd/system/sing-box.service; do
  if [ -e "$p" ] || [ -L "$p" ]; then
    EXIST_SB=1
    case "$p" in
      /etc/sing-box/.evergreen-provenance.json) EXIST_SB_PROV=1 ;;
      /etc/sing-box|/etc/sing-box/*) EXIST_SB_ETC=1 ;;
    esac
  fi
done
EXIST_CTL=0
for p in /opt/web /opt/web-data /etc/caddy/Caddyfile /etc/systemd/system/admin.service /var/lib/ownline-installer /etc/systemd/system/caddy.service /lib/systemd/system/caddy.service /usr/lib/systemd/system/caddy.service; do
  [ -e "$p" ] || [ -L "$p" ] && EXIST_CTL=1
done
svc_state() {
  st=$(systemctl is-active "$1" 2>/dev/null || true)
  case "$st" in active|inactive|failed|activating|deactivating|unknown) printf '%s' "$st" ;; *) printf 'unknown' ;; esac
}
SB_SVC=$(svc_state sing-box)
CD_SVC=$(svc_state caddy)
AD_SVC=$(svc_state admin)
printf 'OS_ID=%s\nOS_VER=%s\nARCH=%s\nIS_ROOT=%s\nSUDO_OK=%s\nMID=%s\nSYSTEMD=%s\nFREE_KB=%s\nEXIST_SB=%s\nEXIST_SB_ETC=%s\nEXIST_SB_PROV=%s\nEXIST_CTL=%s\nSB_SVC=%s\nCD_SVC=%s\nAD_SVC=%s\n' \
  "$OS_ID" "$OS_VER" "$ARCH" "$IS_ROOT" "$SUDO_OK" "$MID" "$SYSTEMD" "$FREE_KB" "$EXIST_SB" "$EXIST_SB_ETC" "$EXIST_SB_PROV" "$EXIST_CTL" "$SB_SVC" "$CD_SVC" "$AD_SVC"
`

var (
	machineIDRe      = regexp.MustCompile(`^[a-f0-9]{32}$`)
	safeTokenRe      = regexp.MustCompile(`^[A-Za-z0-9._-]{0,64}$`)
	redactANSISeqRe  = regexp.MustCompile(`\x1b\[[0-9;]*[a-zA-Z]`)
	redactControlRe  = regexp.MustCompile(`[\x00-\x08\x0b\x0c\x0e-\x1f\x7f]+`)
	redactPEMRe      = regexp.MustCompile(`(?is)-----BEGIN [^-]+-----.*?(?:-----END [^-]+-----|$)`)
	redactKeyLineRe  = regexp.MustCompile(`(?i)(?:ssh-(?:rsa|ed25519|dss)|ecdsa-sha2-nistp(?:256|384|521))\s+[A-Za-z0-9+/=]{16,}`)
	redactSubURLRe   = regexp.MustCompile(`https?://\S+/s/\S+`)
	redactJoinURLRe  = regexp.MustCompile(`https?://\S+/join/\S+`)
	redactBearerRe   = regexp.MustCompile(`(?i)\bbearer\s+[A-Za-z0-9._~+/=-]+`)
	redactSecretKVRe = regexp.MustCompile(`(?i)(password|passwd|passphrase|secret(?:[_-]?key|[_-]?id)?|token|api[_-]?key)\s*[:=]\s*\S+`)
	redactHandleRe   = regexp.MustCompile(`\b(?:vh|chk)_[A-Za-z0-9_-]+`)
	redactLongTokRe  = regexp.MustCompile(`[A-Za-z0-9+/_=-]{40,}`)
	redactSpacesRe   = regexp.MustCompile(`\s+`)
	loginAsUserRe    = regexp.MustCompile(`(?i)please login as the user ["']([a-zA-Z_][a-zA-Z0-9_-]{0,31})["']`)
)

// SanitizeRemoteError strips keys, tokens, secret values, subscription URLs,
// ANSI escapes, and control characters from remote command output, then caps length.
func SanitizeRemoteError(raw string) string {
	s := redactPEMRe.ReplaceAllString(raw, "[redacted-key]")
	s = redactANSISeqRe.ReplaceAllString(s, "")
	s = redactControlRe.ReplaceAllString(s, " ")
	s = redactSubURLRe.ReplaceAllString(s, "[redacted-url]")
	s = redactJoinURLRe.ReplaceAllString(s, "[redacted-url]")
	s = redactBearerRe.ReplaceAllString(s, "Bearer [redacted]")
	s = redactSecretKVRe.ReplaceAllString(s, "$1=[redacted]")
	s = redactKeyLineRe.ReplaceAllString(s, "[redacted-key]")
	s = redactHandleRe.ReplaceAllString(s, "[redacted]")
	s = redactLongTokRe.ReplaceAllString(s, "[redacted]")
	s = strings.TrimSpace(redactSpacesRe.ReplaceAllString(s, " "))
	const maxRunes = 200
	runes := []rune(s)
	if len(runes) > maxRunes {
		s = string(runes[:maxRunes]) + "..."
	}
	return s
}

type PreflightInfo struct {
	OS                 string
	Version            string
	Architecture       string
	Root               bool
	SudoNoPasswd       bool
	MachineID          string
	Systemd            bool
	FreeKB             int64
	ExistingSingBox    bool
	ExistingSingBoxEtc bool
	ExistingProvenance bool
	ExistingController bool
	ConflictReason     string
	SingBoxService     string
	CaddyService       string
	AdminService       string
}

// PreflightResult aliases PreflightInfo for node-add callers.
type PreflightResult = PreflightInfo

func ParsePosixPreflight(stdout string) (PreflightInfo, error) {
	kv := make(map[string]string, 16)
	for _, line := range strings.Split(stdout, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if ok {
			kv[strings.TrimSpace(k)] = strings.TrimSpace(v)
		}
	}
	for _, req := range []string{"OS_ID", "OS_VER", "ARCH", "IS_ROOT", "SYSTEMD", "FREE_KB", "EXIST_SB", "EXIST_CTL"} {
		if _, ok := kv[req]; !ok {
			return PreflightInfo{}, &Problem{Code: "REMOTE_RESPONSE_INVALID", Message: "服务器返回的预检结果不完整。", Status: 502}
		}
	}
	for _, tok := range []string{kv["OS_ID"], kv["OS_VER"], kv["ARCH"], kv["MID"], kv["SB_SVC"], kv["CD_SVC"], kv["AD_SVC"]} {
		if !safeTokenRe.MatchString(tok) {
			return PreflightInfo{}, &Problem{Code: "REMOTE_RESPONSE_INVALID", Message: "服务器返回的预检字段格式无效。", Status: 502}
		}
	}
	freeKB, _ := strconv.ParseInt(kv["FREE_KB"], 10, 64)
	existEtc := kv["EXIST_SB_ETC"] == "1"
	existProv := kv["EXIST_SB_PROV"] == "1"
	info := PreflightInfo{
		OS:                 strings.ToLower(kv["OS_ID"]),
		Version:            kv["OS_VER"],
		Architecture:       kv["ARCH"],
		Root:               kv["IS_ROOT"] == "1",
		SudoNoPasswd:       kv["SUDO_OK"] == "1",
		MachineID:          kv["MID"],
		Systemd:            kv["SYSTEMD"] == "1",
		FreeKB:             freeKB,
		ExistingSingBox:    kv["EXIST_SB"] == "1" || existEtc || existProv || isBusyService(kv["SB_SVC"]),
		ExistingSingBoxEtc: existEtc,
		ExistingProvenance: existProv,
		ExistingController: kv["EXIST_CTL"] == "1" || isBusyService(kv["CD_SVC"]) || isBusyService(kv["AD_SVC"]),
		SingBoxService:     defaultSvc(kv["SB_SVC"]),
		CaddyService:       defaultSvc(kv["CD_SVC"]),
		AdminService:       defaultSvc(kv["AD_SVC"]),
	}
	info.ConflictReason = detectNodeAddConflictReason(&info)
	return info, nil
}

func detectNodeAddConflictReason(pf *PreflightResult) string {
	if pf == nil {
		return "missing preflight result"
	}
	var parts []string
	if pf.ExistingController || isBusyService(pf.AdminService) || isBusyService(pf.CaddyService) {
		parts = append(parts, "existing OwnLine panel, caddy, or admin.service detected")
	}
	if pf.ExistingProvenance {
		parts = append(parts, "/etc/sing-box/.evergreen-provenance.json already exists")
	}
	if pf.ExistingSingBoxEtc {
		parts = append(parts, "/etc/sing-box already exists")
	}
	if isBusyService(pf.SingBoxService) {
		parts = append(parts, "sing-box.service is "+pf.SingBoxService)
	}
	if pf.ExistingSingBox && !pf.ExistingSingBoxEtc && !pf.ExistingProvenance && !isBusyService(pf.SingBoxService) {
		parts = append(parts, "existing sing-box installation detected")
	}
	return strings.Join(parts, "; ")
}

// CheckNodeAddConflict rejects adding a secondary node when an existing sing-box
// installation, provenance manifest, admin.service, or OwnLine panel is detected.
func CheckNodeAddConflict(pf *PreflightResult) error {
	reason := detectNodeAddConflictReason(pf)
	if reason == "" {
		return nil
	}
	return &Problem{
		Code:    "NODE_CONFLICT",
		Message: "NODE_CONFLICT: " + reason,
		Status:  409,
	}
}

func isBusyService(s string) bool {
	return s == "active" || s == "failed" || s == "activating" || s == "deactivating"
}

func defaultSvc(s string) string {
	switch s {
	case "active", "inactive", "failed", "activating", "deactivating", "unknown":
		return s
	default:
		return "unknown"
	}
}

func isSupportedOS(osID, verStr string) bool {
	parts := strings.Split(verStr, ".")
	if len(parts) == 0 {
		return false
	}
	major, err := strconv.Atoi(parts[0])
	if err != nil {
		return false
	}
	minor := 0
	if len(parts) > 1 {
		minor, _ = strconv.Atoi(parts[1])
	}
	if osID == "ubuntu" {
		return major > 22 || (major == 22 && minor >= 4)
	}
	if osID == "debian" {
		return major >= 12
	}
	return false
}

func BuildCheckResult(target Target, fp, hkType, hkB64 string, info PreflightInfo) map[string]any {
	canElevate := info.Root || info.SudoNoPasswd
	archOK := info.Architecture == "x86_64" || info.Architecture == "aarch64" || info.Architecture == "arm64"
	diskOK := info.FreeKB >= 500*1024
	supported := isSupportedOS(info.OS, info.Version)
	midOK := machineIDRe.MatchString(info.MachineID)

	ready := supported && archOK && canElevate && info.Systemd &&
		!info.ExistingSingBox && !info.ExistingController &&
		info.SingBoxService == "inactive" && midOK && diskOK

	msg := "只读检查完成；尚未安装。"
	switch {
	case !canElevate:
		msg = "当前账号没有 root 或免密 sudo 权限；请改用 root，或使用云商默认带免密权限的账号（如 ubuntu）。"
	case info.ExistingController:
		msg = "检测到已有管理配置，未进行安装。"
	case info.ExistingSingBox:
		msg = "检测到已有 sing-box 服务或配置，未进行安装。"
	case !diskOK:
		msg = "目标服务器可用磁盘空间不足 500 MiB。"
	case !supported:
		msg = "仅支持 Ubuntu 22.04+ 或 Debian 12+ 系统。"
	}

	return map[string]any{
		"target":              target.Host,
		"address":             target.Address,
		"ssh_port":            target.Port,
		"username":            target.Username,
		"fingerprint":         fp,
		"host_key_type":       FormatHostKeyType(hkType),
		"host_key":            hkB64,
		"machine_id":          info.MachineID,
		"os":                  info.OS,
		"version":             info.Version,
		"architecture":        info.Architecture,
		"root":                info.Root,
		"sudo_nopasswd":       info.SudoNoPasswd,
		"privileged":          canElevate,
		"systemd":             info.Systemd,
		"existing_singbox":    info.ExistingSingBox,
		"existing_controller": info.ExistingController,
		"singbox_service":     info.SingBoxService,
		"disk_ok":             diskOK,
		"ready_for_install":   ready,
		"message":             msg,
	}
}

func probeOnceController(ctx context.Context, target Target, creds Credentials) (map[string]any, error) {
	cli, err := DialSSH(ctx, target, creds)
	if err != nil {
		return nil, err
	}
	defer cli.Close()

	res, err := cli.Run(ctx, "sh -c "+ShellQuote(PosixPreflightScript), nil, nil)
	if err != nil || res.ExitCode != 0 {
		detail := SanitizeRemoteError(res.Stderr)
		if detail == "" && res.ExitCode != 0 && !strings.Contains(res.Stdout, "OS_ID=") {
			detail = SanitizeRemoteError(res.Stdout)
		}
		msg := "远程预检命令执行失败。"
		if detail != "" {
			if m := loginAsUserRe.FindStringSubmatch(detail); len(m) == 2 && validUserRe.MatchString(m[1]) {
				msg = fmt.Sprintf("远程预检命令执行失败：%s（请将 SSH 用户名改为 %s 后重试）", detail, m[1])
			} else {
				msg = fmt.Sprintf("远程预检命令执行失败：%s", detail)
			}
		}
		return nil, &Problem{Code: "REMOTE_CHECK_FAILED", Message: msg, Status: 502}
	}
	info, err := ParsePosixPreflight(res.Stdout)
	if err != nil {
		return nil, err
	}
	return BuildCheckResult(cli.Target, cli.Fingerprint, cli.HostKeyType, cli.HostKeyB64, info), nil
}

// CheckController runs zero-Python POSIX sh preflight with optional auto_user fallback.
func CheckController(ctx context.Context, target Target, creds Credentials, autoUser bool) (map[string]any, error) {
	norm, err := NormalizeTarget(target)
	if err != nil {
		return nil, err
	}
	firstRes, firstErr := probeOnceController(ctx, norm, creds)
	if firstErr == nil {
		if !autoUser || norm.Username != "root" || firstRes["privileged"] == true {
			return firstRes, nil
		}
	} else {
		var p *Problem
		if !autoUser || norm.Username != "root" || !errors.As(firstErr, &p) ||
			(p.Code != "SSH_AUTH_FAILED" && p.Code != "REMOTE_CHECK_FAILED" && p.Code != "REMOTE_RESPONSE_INVALID") {
			return nil, firstErr
		}
	}

	pinnedFP := norm.Fingerprint
	if firstRes != nil {
		if fp, ok := firstRes["fingerprint"].(string); ok && fp != "" {
			pinnedFP = fp
		}
	}
	for _, altUser := range []string{"ubuntu", "debian"} {
		altTarget := norm
		altTarget.Username = altUser
		altTarget.Fingerprint = pinnedFP
		altRes, altErr := probeOnceController(ctx, altTarget, creds)
		if altErr == nil && altRes["privileged"] == true {
			return altRes, nil
		}
		var p *Problem
		if errors.As(altErr, &p) && (p.Code == "HOST_KEY_CONFIRMATION" || p.Code == "HOST_KEY_CHANGED") {
			return nil, altErr
		}
	}
	if firstErr != nil {
		return nil, firstErr
	}
	return firstRes, nil
}
