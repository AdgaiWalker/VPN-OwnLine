package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/core"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/provenance"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/sshkit"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/store"
)

var hexSubTokenRe = regexp.MustCompile(`^[0-9a-fA-F]{8,64}$`)

func (s *Server) handlePostPasswordChange(w http.ResponseWriter, r *http.Request, body map[string]any) {
	oldPass, _ := body["current"].(string)
	newPass, _ := body["new"].(string)
	confirmPass, _ := body["confirm"].(string)
	reqUser := stringField(body, "username")
	if reqUser != "" && !validUsernameRe.MatchString(reqUser) {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "invalid username format"})
		return
	}
	changingPW := newPass != "" || confirmPass != ""
	if changingPW {
		if oldPass == "" || newPass != confirmPass || (newPass == oldPass && reqUser == "") || len(newPass) < sshkit.MinPasswordLength || len([]byte(newPass)) > 72 || strings.ContainsAny(newPass, "\r\n\x00") {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "new password must be 6..72 bytes, match confirmation, and differ from current"})
			return
		}
	} else if oldPass == "" || reqUser == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "current password and username required"})
		return
	}
	if !s.passwordRL.Allow("password-change") {
		writeJSON(w, http.StatusTooManyRequests, map[string]any{"ok": false, "error": "too many password attempts"})
		return
	}
	if !s.passwordMu.TryLock() {
		writeJSON(w, http.StatusConflict, map[string]any{"ok": false, "error": "password change already in progress"})
		return
	}
	defer s.passwordMu.Unlock()

	targetUser, err := updateCaddyCredentials(r.Context(), s.dataDir, s.caddyfilePath(), oldPass, newPass, reqUser)
	if err != nil {
		if strings.Contains(err.Error(), "invalid current") || strings.Contains(err.Error(), "unmanaged") {
			writeJSON(w, http.StatusForbidden, map[string]any{"ok": false, "error": "current password invalid or caddyfile unsupported"})
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": "failed to update credentials"})
		return
	}
	_ = os.Remove(filepath.Join(s.dataDir, ".initial-password-required"))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "username": targetUser, "message": "credentials updated"})
}

func (s *Server) handlePostDomainChange(w http.ResponseWriter, r *http.Request, body map[string]any) {
	dom := strings.ToLower(stringField(body, "domain"))
	dom = strings.TrimPrefix(dom, "https://")
	dom = strings.TrimPrefix(dom, "http://")
	if idx := strings.IndexAny(dom, "/?#"); idx >= 0 {
		dom = dom[:idx]
	}
	if idx := strings.IndexByte(dom, ':'); idx >= 0 && !strings.HasPrefix(dom, "[") {
		dom = dom[:idx]
	}
	dom = strings.TrimRight(strings.TrimSpace(dom), ".")
	isIPLiteral := net.ParseIP(dom) != nil
	if !isIPLiteral && !validDomainRe.MatchString(dom) {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "invalid domain name"})
		return
	}
	wantTLSInternal := isIPLiteral
	if v, ok := body["tls_internal"].(bool); ok {
		wantTLSInternal = v
	}
	caddyPath := s.caddyfilePath()
	if _, statErr := os.Stat(caddyPath); statErr == nil {
		if err := store.WithFileLock(caddyPath, func(lockedPath string) error {
			raw, rerr := os.ReadFile(lockedPath)
			if rerr != nil {
				return rerr
			}
			updated := rewriteCaddyDomain(string(raw), dom, wantTLSInternal)
			return validateAndReloadCaddy(r.Context(), s.dataDir, lockedPath, []byte(updated))
		}); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": "domain switch failed"})
			return
		}
	}
	if _, err := s.settings.SetDomain(dom); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": "failed to save domain"})
		return
	}
	s.invalidateSubCache()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "domain": dom})
}

func (s *Server) handlePostRotate(w http.ResponseWriter, r *http.Request, body map[string]any) {
	msg := "subscription URL rotated; existing connected devices are unaffected"
	if dry, _ := body["dry_run"].(bool); dry {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "dry_run": true, "message": msg, "would": "revoke old subscription URL and generate a new token"})
		return
	}
	newTok := randomHexID(32)
	if _, err := s.settings.SetSubToken(newTok); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	s.invalidateSubCache()
	_, _, newURL := s.buildSubURL(r.Host)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "url": newURL, "message": msg})
}

func (s *Server) handlePostQuotaSettings(w http.ResponseWriter, body map[string]any) {
	raw, exists := body["threshold"]
	if !exists {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "missing threshold"})
		return
	}
	th, ok := intFromAny(raw, -1)
	if !ok || th < 1 || th > 100 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "threshold must be an integer between 1 and 100"})
		return
	}
	if err := s.settings.SaveQuotaThreshold(th); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "threshold": th})
}

func (s *Server) handlePostQuotaReconcile(w http.ResponseWriter, body map[string]any) {
	rawOff, exists := body["official_gb"]
	if !exists || rawOff == nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "missing official_gb"})
		return
	}
	offGB, ok := rawOff.(float64)
	if !ok || math.IsNaN(offGB) || math.IsInf(offGB, 0) || offGB < 0 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "invalid official_gb"})
		return
	}
	var offRDay any
	if rawRDay, has := body["official_reset_day"]; has && rawRDay != nil && rawRDay != "" {
		rd, rdOK := intFromAny(rawRDay, -1)
		if !rdOK || rd < 1 || rd > 31 {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "official_reset_day must be 1..31"})
			return
		}
		offRDay = rd
	}
	stats := s.computeTrafficStats()
	panelGB := 0.0
	hostFilter := stringField(body, "host")
	if hostFilter != "" {
		if nm, ok := stats["nodes"].(map[string]any); ok {
			if row, ok := nm[hostFilter].(map[string]any); ok {
				panelGB, _ = row["used_gb"].(float64)
			}
		}
	} else if tot, ok := stats["total"].(map[string]any); ok {
		panelGB, _ = tot["this_month_gb"].(float64)
	}
	diffGB := math.Round((offGB-panelGB)*100) / 100
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":                 true,
		"panel_gb":           panelGB,
		"official_gb":        offGB,
		"diff_gb":            diffGB,
		"official_reset_day": offRDay,
	})
}

func (s *Server) handlePostReconcileApply(w http.ResponseWriter, r *http.Request, body map[string]any) {
	name := stringField(body, "name")
	if name == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "missing node name"})
		return
	}
	n, found, err := s.nodes.Get(name)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	if !found {
		writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "node not found"})
		return
	}
	if n.Source == "external" {
		writeJSON(w, http.StatusConflict, map[string]any{"ok": false, "status": "unmanaged", "error": "external node cannot be reconciled"})
		return
	}
	dryRun := true
	if v, exists := body["dry_run"].(bool); exists {
		dryRun = v
	}
	if !n.Local {
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":      true,
			"name":    n.Name,
			"dry_run": dryRun,
			"status":  "remote_manual_required",
			"detail":  "remote node reconcile requires interactive SSH session",
		})
		return
	}
	st, diffKeys, derr := s.inspectLocalSingBoxDrift()
	if derr != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "name": n.Name, "status": "error", "error": derr.Error()})
		return
	}
	if dryRun || st == "in_sync" {
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":         true,
			"name":       n.Name,
			"dry_run":    dryRun,
			"status":     st,
			"diff_count": len(diffKeys),
			"diffs":      diffKeys,
		})
		return
	}
	if err := s.applyLocalSingBoxConfig(r.Context()); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "name": n.Name, "status": "rolled_back", "error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":         true,
		"name":       n.Name,
		"dry_run":    false,
		"status":     "converged",
		"diff_count": len(diffKeys),
		"diffs":      diffKeys,
	})
}

func (s *Server) handlePostRemoveNode(w http.ResponseWriter, r *http.Request, body map[string]any, tx *core.NodeManager) {
	name := strings.TrimSpace(stringField(body, "name"))
	confirmed, _ := body["cleanup_confirmed"].(bool)
	if !confirmed {
		writeJSON(w, http.StatusConflict, map[string]any{"ok": false, "code": "CONFIRMATION_REQUIRED", "error": "removing a node requires cleanup_confirmed=true"})
		return
	}
	if name == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "code": "REMOVE_FAILED", "error": "missing node name"})
		return
	}
	prevNodes, err := tx.List()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	removed, err := tx.RemoveServer(name, true)
	if err != nil {
		code := http.StatusBadRequest
		errCode := "REMOVE_FAILED"
		if errors.Is(err, core.ErrNodeNotFound) {
			code = http.StatusNotFound
			errCode = "NODE_NOT_FOUND"
		}
		writeJSON(w, code, map[string]any{"ok": false, "code": errCode, "error": err.Error()})
		return
	}
	removedLocalEnabled := false
	for _, rn := range removed {
		for _, n := range prevNodes {
			if n.Name == rn && n.Local && n.Enabled {
				removedLocalEnabled = true
				break
			}
		}
		if removedLocalEnabled {
			break
		}
	}
	configSync := "remote_manual_required"
	if removedLocalEnabled {
		remaining, lerr := tx.List()
		if lerr != nil {
			_ = tx.SaveAll(prevNodes)
			writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": "failed to verify remaining nodes"})
			return
		}
		stillLocal := false
		for _, n := range remaining {
			if n.Local && n.Enabled {
				stillLocal = true
				break
			}
		}
		if stillLocal {
			if aerr := s.applyLocalSingBoxConfig(r.Context()); aerr != nil {
				_ = tx.SaveAll(prevNodes)
				writeJSON(w, http.StatusInternalServerError, map[string]any{
					"ok":    false,
					"error": "sing-box apply failed (nodes.json rolled back): " + aerr.Error(),
				})
				return
			}
			configSync = "applied_local"
		} else {
			if serr := stopSingBoxFn(r.Context(), s.dataDir); serr != nil {
				_ = tx.SaveAll(prevNodes)
				writeJSON(w, http.StatusInternalServerError, map[string]any{
					"ok":    false,
					"error": "sing-box stop failed (nodes.json rolled back): " + serr.Error(),
				})
				return
			}
			configSync = "stopped_local"
		}
	}
	s.invalidateSubCache()
	for _, removedName := range removed {
		for _, old := range prevNodes {
			if old.Name == removedName {
				s.forgetRemoteSSHCred(old.Host)
				break
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":          true,
		"removed":     removed,
		"config_sync": configSync,
	})
}

func (s *Server) handlePostRestore(w http.ResponseWriter, r *http.Request, body map[string]any, tx *core.NodeManager) {
	rawNodes, ok := body["nodes"].([]any)
	if !ok || len(rawNodes) == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "backup must contain a non-empty nodes array"})
		return
	}
	restored := make([]core.Node, 0, len(rawNodes))
	for _, item := range rawNodes {
		m, ok := item.(map[string]any)
		if !ok || stringField(m, "host") == "" {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "invalid node entry in backup"})
			return
		}
		if p, pOK := intFromAny(m["port"], 0); !pOK || p < 1 || p > 65535 {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "invalid node port in backup"})
			return
		}
		delete(m, "quota_control_managed")
		b, err := json.Marshal(m)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "invalid node payload"})
			return
		}
		var n core.Node
		if err := json.Unmarshal(b, &n); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "invalid node payload"})
			return
		}
		if err := n.ValidateExitMode(); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		restored = append(restored, n)
	}
	var restoredToken string
	hasToken := false
	if tokRaw, exists := body["sub_token"]; exists && tokRaw != nil && tokRaw != "" {
		tok, ok := tokRaw.(string)
		if !ok || !hexSubTokenRe.MatchString(tok) {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "invalid sub_token in backup"})
			return
		}
		restoredToken = tok
		hasToken = true
	}
	prevNodes, err := tx.List()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	nodesUnchanged := false
	if prevJSON, e1 := json.Marshal(prevNodes); e1 == nil {
		if restoredJSON, e2 := json.Marshal(restored); e2 == nil {
			nodesUnchanged = bytes.Equal(prevJSON, restoredJSON)
		}
	}
	if err := tx.SaveAll(restored); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	configSync := "remote_manual_required"
	hasLocalEnabled := false
	for _, n := range restored {
		if n.Local && n.Enabled {
			hasLocalEnabled = true
			break
		}
	}
	if hasLocalEnabled && nodesUnchanged {
		// Identical restore keeps the running data plane untouched instead of
		// restarting sing-box and dropping active client connections.
		configSync = "unchanged_local"
	} else if hasLocalEnabled {
		if aerr := s.applyLocalSingBoxConfig(r.Context()); aerr != nil {
			_ = tx.SaveAll(prevNodes)
			writeJSON(w, http.StatusInternalServerError, map[string]any{
				"ok":    false,
				"error": "sing-box apply failed (nodes.json rolled back): " + aerr.Error(),
			})
			return
		}
		configSync = "applied_local"
	}
	if hasToken {
		if _, err := s.settings.SetSubToken(restoredToken); err != nil {
			_ = tx.SaveAll(prevNodes)
			if hasLocalEnabled {
				_ = s.applyLocalSingBoxConfig(r.Context())
			}
			writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": "failed to restore sub_token"})
			return
		}
	}
	s.invalidateSubCache()
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":             true,
		"restored_count": len(restored),
		"config_sync":    configSync,
		"message":        fmt.Sprintf("restored %d nodes", len(restored)),
	})
}

func (s *Server) handlePostVerify(w http.ResponseWriter, body map[string]any) {
	name := stringField(body, "name")
	n, found, err := s.nodes.Get(name)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	if !found {
		writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "node not found"})
		return
	}
	if n.Source == "external" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "external node cannot be verified"})
		return
	}
	health := "ok"
	detail := "tcp reachable"
	addr := net.JoinHostPort(n.Host, fmt.Sprintf("%d", n.Port))
	start := time.Now()
	conn, derr := net.DialTimeout("tcp", addr, 4*time.Second)
	ms := time.Since(start).Milliseconds()
	if derr != nil {
		health = "port"
		detail = derr.Error()
	} else {
		_ = conn.Close()
	}
	_, _ = s.nodes.Edit(name, func(cur *core.Node) error {
		cur.Health = health
		cur.HealthDetail = detail
		return nil
	})
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true,
		"result": map[string]any{
			"health": health,
			"detail": detail,
			"ms":     ms,
		},
	})
}

func (s *Server) handlePostSystemUpgrade(w http.ResponseWriter, r *http.Request, body map[string]any) {
	targetVer := stringField(body, "target_version")
	if targetVer == "" {
		targetVer = "latest"
	}
	jobID := randomHexID(16)
	statusDir := filepath.Join(s.dataDir, ".upgrade-jobs")
	_ = os.MkdirAll(statusDir, 0o700)
	_ = store.DumpJSON(filepath.Join(statusDir, jobID+".json"), map[string]any{
		"ok":             true,
		"status":         "queued",
		"target_version": targetVer,
		"job_id":         jobID,
	})

	ownlinedBin := filepath.Join(s.webDir(), "ownlined")
	if _, err := os.Stat(ownlinedBin); err != nil {
		if exe, e := os.Executable(); e == nil && exe != "" {
			ownlinedBin = exe
		} else {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": "ownlined binary not found"})
			return
		}
	}
	unitName := "ownline-upgrade-" + jobID
	cmdArgs := []string{
		"--unit=" + unitName,
		"--property=WorkingDirectory=" + s.webDir(),
		"--setenv=LADDER_DATA=" + s.dataDir,
		"--setenv=OWNLINE_UPGRADE_JOB_ID=" + jobID,
		"--setenv=OWNLINE_UPGRADE_STATUS_DIR=" + statusDir,
		ownlinedBin, "upgrade", "--prepare", targetVer,
		"--web-dir", s.webDir(), "--data-dir", s.dataDir,
		"--status-file", filepath.Join(statusDir, jobID+".json"),
	}
	cmd := exec.CommandContext(r.Context(), "systemd-run", cmdArgs...)
	if out, err := cmd.CombinedOutput(); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": "failed to launch upgrade unit: " + strings.TrimSpace(string(out))})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "job_id": jobID, "target_version": targetVer})
}

func (s *Server) handlePostSystemUpgradeKernel(w http.ResponseWriter, r *http.Request, body map[string]any) {
	comp := strings.ToLower(stringField(body, "component"))
	if comp != "sing-box" && comp != "caddy" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "component must be sing-box or caddy"})
		return
	}
	dryRun, _ := body["dry_run"].(bool)
	nodeName := stringField(body, "node")
	if nodeName != "" {
		if comp != "sing-box" {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "remote node kernel upgrade supports sing-box only"})
			return
		}
		s.handleRemoteNodeKernelUpgrade(w, r.Context(), nodeName, dryRun)
		return
	}
	jobID := randomHexID(16)
	statusDir := filepath.Join(s.dataDir, ".upgrade-jobs")
	_ = os.MkdirAll(statusDir, 0o700)
	_ = store.DumpJSON(filepath.Join(statusDir, jobID+".json"), map[string]any{
		"ok":        true,
		"status":    "queued",
		"component": comp,
		"dry_run":   dryRun,
		"job_id":    jobID,
	})

	ownlinedBin := filepath.Join(s.webDir(), "ownlined")
	if _, err := os.Stat(ownlinedBin); err != nil {
		if exe, e := os.Executable(); e == nil && exe != "" {
			ownlinedBin = exe
		} else {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": "ownlined binary not found"})
			return
		}
	}
	args := []string{
		"--unit=ownline-kernel-upgrade-" + jobID,
		"--setenv=LADDER_DATA=" + s.dataDir,
		"--setenv=OWNLINE_UPGRADE_JOB_ID=" + jobID,
		"--setenv=OWNLINE_UPGRADE_STATUS_DIR=" + statusDir,
		ownlinedBin, "upgrade-kernel", "--component", comp,
		"--data-dir", s.dataDir,
		"--status-file", filepath.Join(statusDir, jobID+".json"),
	}
	if dryRun {
		args = append(args, "--dry-run")
	}
	if out, err := exec.CommandContext(r.Context(), "systemd-run", args...).CombinedOutput(); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": "failed to launch kernel upgrade: " + strings.TrimSpace(string(out))})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "job_id": jobID, "component": comp, "dry_run": dryRun})
}

func (s *Server) handleRemoteNodeKernelUpgrade(w http.ResponseWriter, ctx context.Context, nodeName string, dryRun bool) {
	n, found, err := s.nodes.Get(nodeName)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	if !found {
		writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "node not found"})
		return
	}
	masterSecret, err := provenance.LoadMasterSecret(s.dataDir, false)
	if err != nil {
		writeJSON(w, http.StatusForbidden, map[string]any{"ok": false, "error": "master secret unavailable for provenance verification"})
		return
	}
	expectedID := n.ProvenanceID
	if expectedID == "" {
		expectedID = strings.ToLower(strings.TrimRight(strings.TrimSpace(n.Host), "."))
	}
	sshPort := n.SSHPort
	if sshPort <= 0 {
		sshPort = 22
	}
	sshUser := n.SSHUser
	if sshUser == "" {
		sshUser = "root"
	}
	keyPath := filepath.Join(os.Getenv("HOME"), ".ssh", "id_ed25519")
	keyBytes, kerr := os.ReadFile(keyPath)
	if kerr != nil {
		writeJSON(w, http.StatusConflict, map[string]any{"ok": false, "error": "managed node SSH key not available on master"})
		return
	}
	client, cerr := sshkit.DialSSH(ctx, sshkit.Target{Host: n.Host, Port: sshPort, Username: sshUser}, sshkit.Credentials{PrivateKey: string(keyBytes)})
	if cerr != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{"ok": false, "error": "failed to connect managed node via SSH"})
		return
	}
	defer client.Close()

	snap, verr := provenance.VerifyTargetPOSIX(expectedID, masterSecret, "/opt/sing-box/config.json", provenance.ProvenancePathLinux, func(cmd string) (string, int, error) {
		rctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		res, rerr := client.Run(rctx, cmd, nil, nil)
		return res.Stdout, res.ExitCode, rerr
	})
	if verr != nil {
		writeJSON(w, http.StatusForbidden, map[string]any{"ok": false, "error": "provenance verification failed: " + verr.Error()})
		return
	}
	script, serr := provenance.RemoteKernelUpgradeScript(snap, dryRun)
	if serr != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": serr.Error()})
		return
	}
	uctx, cancel := context.WithTimeout(ctx, 180*time.Second)
	defer cancel()
	res, rerr := client.Run(uctx, script, nil, nil)
	if res.ExitCode != 0 || rerr != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{"ok": false, "error": "remote kernel upgrade failed", "detail": strings.TrimSpace(res.Stderr)})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "node": n.Name, "dry_run": dryRun, "output": strings.TrimSpace(res.Stdout)})
}

func mapNodeMgrErr(w http.ResponseWriter, err error) {
	code := http.StatusBadRequest
	if errors.Is(err, core.ErrNodeNotFound) {
		code = http.StatusNotFound
	} else if errors.Is(err, core.ErrConfirmationRequired) || errors.Is(err, core.ErrNodeExists) {
		code = http.StatusConflict
	}
	writeJSON(w, code, map[string]any{"ok": false, "error": err.Error()})
}
