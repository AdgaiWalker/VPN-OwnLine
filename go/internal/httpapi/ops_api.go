package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/core"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/store"
)

func (s *Server) handlePostRemoveNode(w http.ResponseWriter, r *http.Request, body map[string]any, tx *core.NodeManager) {
	name := strings.TrimSpace(stringField(body, "name"))
	confirmed, _ := body["cleanup_confirmed"].(bool)
	if !confirmed {
		writeCodeErr(w, http.StatusConflict, "CONFIRMATION_REQUIRED", "removing a node requires cleanup_confirmed=true")
		return
	}
	if name == "" {
		writeCodeErr(w, http.StatusBadRequest, "REMOVE_FAILED", "missing node name")
		return
	}
	prevNodes, err := tx.List()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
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
		writeCodeErr(w, code, errCode, err.Error())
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
			writeErr(w, http.StatusInternalServerError, "failed to verify remaining nodes")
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
				writeErr(w, http.StatusInternalServerError, "sing-box apply failed (nodes.json rolled back): "+aerr.Error())
				return
			}
			configSync = "applied_local"
		} else {
			if serr := stopSingBoxFn(r.Context(), s.dataDir); serr != nil {
				_ = tx.SaveAll(prevNodes)
				writeErr(w, http.StatusInternalServerError, "sing-box stop failed (nodes.json rolled back): "+serr.Error())
				return
			}
			configSync = "stopped_local"
		}
	}
	s.invalidateSubCache()
	remainingHosts := map[string]bool{}
	remaining, listErr := tx.List()
	if listErr == nil {
		for _, n := range remaining {
			if h := strings.ToLower(strings.TrimSpace(n.Host)); h != "" {
				remainingHosts[h] = true
			}
		}
	}
	cleanedHosts := map[string]bool{}
	for _, removedName := range removed {
		for _, old := range prevNodes {
			if old.Name != removedName {
				continue
			}
			host := strings.TrimSpace(old.Host)
			hk := strings.ToLower(host)
			if hk == "" || cleanedHosts[hk] {
				break
			}
			cleanedHosts[hk] = true
			if listErr == nil && !remainingHosts[hk] {
				s.forgetRemoteSSHCred(host)
				_ = s.agentTokens.Revoke(host)
				_ = s.fleetState.DeleteHost(host)
				s.invalidateSubCache()
			}
			break
		}
	}
	primaryHost := ""
	for host := range cleanedHosts {
		for _, old := range prevNodes {
			if strings.EqualFold(strings.TrimSpace(old.Host), host) {
				primaryHost = strings.TrimSpace(old.Host)
				break
			}
		}
		if primaryHost != "" {
			break
		}
	}
	s.events.Log(core.EventLevelInfo, core.EventSrcControl, "node_removed", primaryHost,
		fmt.Sprintf("removed=%s config_sync=%s", strings.Join(removed, ","), configSync))
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":          true,
		"removed":     removed,
		"config_sync": configSync,
	})
}

func (s *Server) handlePostRestore(w http.ResponseWriter, r *http.Request, body map[string]any, tx *core.NodeManager) {
	rawNodes, ok := body["nodes"].([]any)
	if !ok || len(rawNodes) == 0 {
		writeErr(w, http.StatusBadRequest, "backup must contain a non-empty nodes array")
		return
	}
	restored := make([]core.Node, 0, len(rawNodes))
	for _, item := range rawNodes {
		m, ok := item.(map[string]any)
		if !ok || stringField(m, "host") == "" {
			writeErr(w, http.StatusBadRequest, "invalid node entry in backup")
			return
		}
		if p, pOK := intFromAny(m["port"], 0); !pOK || p < 1 || p > 65535 {
			writeErr(w, http.StatusBadRequest, "invalid node port in backup")
			return
		}
		delete(m, "quota_control_managed")
		b, err := json.Marshal(m)
		if err != nil {
			writeErr(w, http.StatusBadRequest, "invalid node payload")
			return
		}
		var n core.Node
		if err := json.Unmarshal(b, &n); err != nil {
			writeErr(w, http.StatusBadRequest, "invalid node payload")
			return
		}
		if err := n.ValidateExitMode(); err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		restored = append(restored, n)
	}
	if err := core.ValidateNodeSet(restored); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	var restoredToken string
	hasToken := false
	if tokRaw, exists := body["sub_token"]; exists && tokRaw != nil && tokRaw != "" {
		tok, ok := tokRaw.(string)
		if !ok || !hexSubTokenRe.MatchString(tok) {
			writeErr(w, http.StatusBadRequest, "invalid sub_token in backup")
			return
		}
		restoredToken = tok
		hasToken = true
	}
	var (
		hasFleetState bool
		incomingFS    core.FleetStateDoc
	)
	if rawFS, exists := body["fleet_state"]; exists && rawFS != nil {
		if _, ok := rawFS.(map[string]any); !ok {
			writeErr(w, http.StatusBadRequest, "invalid fleet_state in backup")
			return
		}
		fsBytes, merr := json.Marshal(rawFS)
		if merr != nil {
			writeErr(w, http.StatusBadRequest, "invalid fleet_state in backup")
			return
		}
		if uerr := json.Unmarshal(fsBytes, &incomingFS); uerr != nil {
			writeErr(w, http.StatusBadRequest, "invalid fleet_state in backup")
			return
		}
		if verr := core.NormalizeAndValidateFleetState(&incomingFS, time.Now().UTC()); verr != nil {
			writeErr(w, http.StatusBadRequest, "invalid fleet_state in backup: "+verr.Error())
			return
		}
		hasFleetState = true
	}
	prevNodes, err := tx.List()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	var prevToken string
	var hadPrevToken bool
	if hasToken {
		if prevSettings, serr := s.settings.LoadSettings(); serr == nil {
			prevToken, hadPrevToken = prevSettings["sub_token"].(string)
		}
	}
	var (
		hadFleetFile    bool
		hasPrevFleetRaw bool
		prevFleetBytes  []byte
		hadUsageFile    bool
		prevUsageBytes  []byte
	)
	if hasFleetState {
		hadFleetFile = s.fleetState.HasFleetStateFile()
		if hadFleetFile {
			if raw, rerr := os.ReadFile(s.fleetState.Path()); rerr == nil {
				prevFleetBytes = raw
				hasPrevFleetRaw = true
			}
		}
		if raw, rerr := os.ReadFile(s.usagePath); rerr == nil {
			prevUsageBytes = raw
			hadUsageFile = true
		}
	}
	nodesUnchanged := false
	if prevJSON, e1 := json.Marshal(prevNodes); e1 == nil {
		if restoredJSON, e2 := json.Marshal(restored); e2 == nil {
			nodesUnchanged = bytes.Equal(prevJSON, restoredJSON)
		}
	}
	if err := tx.SaveAll(restored); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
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
	prevHasLocalEnabled := false
	for _, n := range prevNodes {
		if n.Local && n.Enabled {
			prevHasLocalEnabled = true
			break
		}
	}
	rollbackNodesAndConfig := func() {
		_ = tx.SaveAll(prevNodes)
		if hasLocalEnabled && !nodesUnchanged {
			if prevHasLocalEnabled {
				_ = s.applyLocalSingBoxConfig(r.Context())
			} else {
				_ = stopSingBoxFn(r.Context(), s.dataDir)
			}
		}
		if hasToken && hadPrevToken {
			_, _ = s.settings.SetSubToken(prevToken)
		}
	}
	if hasLocalEnabled && nodesUnchanged {
		// Identical restore keeps the running data plane untouched instead of
		// restarting sing-box and dropping active client connections.
		configSync = "unchanged_local"
	} else if hasLocalEnabled {
		if aerr := s.applyLocalSingBoxConfig(r.Context()); aerr != nil {
			_ = tx.SaveAll(prevNodes)
			writeErr(w, http.StatusInternalServerError, "sing-box apply failed (nodes.json rolled back): "+aerr.Error())
			return
		}
		configSync = "applied_local"
	}
	if hasToken {
		if _, err := s.settings.SetSubToken(restoredToken); err != nil {
			rollbackNodesAndConfig()
			writeErr(w, http.StatusInternalServerError, "failed to restore sub_token")
			return
		}
	}
	if hasFleetState {
		rollbackFleet := func() {
			if !hadFleetFile {
				_ = store.WithFileLock(s.fleetState.Path(), func(abs string) error {
					return store.RemoveFileLocked(abs)
				})
			} else if hasPrevFleetRaw {
				_ = store.WithFileLock(s.fleetState.Path(), func(abs string) error {
					return store.AtomicWriteFile(abs, prevFleetBytes, 0o600)
				})
			}
			if !hadUsageFile {
				_ = os.Remove(s.usagePath)
			} else {
				_ = store.AtomicWriteFile(s.usagePath, prevUsageBytes, 0o600)
			}
		}
		savedFS, ferr := s.fleetState.ReplaceAll(incomingFS, time.Now().UTC())
		if ferr != nil {
			rollbackFleet()
			rollbackNodesAndConfig()
			writeErr(w, http.StatusInternalServerError, "failed to restore fleet_state (rolled back): "+ferr.Error())
			return
		}
		if len(savedFS.CloudUsage) > 0 {
			if uerr := store.DumpJSON(s.usagePath, savedFS.CloudUsage); uerr != nil {
				rollbackFleet()
				rollbackNodesAndConfig()
				writeErr(w, http.StatusInternalServerError, "failed to sync usage.json mirror (rolled back): "+uerr.Error())
				return
			}
		} else if remErr := os.Remove(s.usagePath); remErr != nil && !os.IsNotExist(remErr) {
			rollbackFleet()
			rollbackNodesAndConfig()
			writeErr(w, http.StatusInternalServerError, "failed to remove stale usage.json mirror (rolled back): "+remErr.Error())
			return
		}
	}
	s.invalidateSubCache()
	s.events.Log(core.EventLevelInfo, core.EventSrcControl, "backup_restored", "",
		fmt.Sprintf("nodes=%d config_sync=%s fleet_state=%t sub_token_restored=%t", len(restored), configSync, hasFleetState, hasToken))
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":                   true,
		"restored_count":       len(restored),
		"config_sync":          configSync,
		"fleet_state_restored": hasFleetState,
		"message":              fmt.Sprintf("restored %d nodes", len(restored)),
	})
}

func (s *Server) handlePostVerify(w http.ResponseWriter, body map[string]any) {
	name := stringField(body, "name")
	n, found, err := s.nodes.Get(name)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if !found {
		writeErr(w, http.StatusNotFound, "node not found")
		return
	}
	if n.Source == "external" {
		writeErr(w, http.StatusBadRequest, "external node cannot be verified")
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

func (s *Server) launchUpgradeUnit(ctx context.Context, unitPrefix string, statusPayload map[string]any, subArgs ...string) (string, error) {
	jobID := randomHexID(16)
	statusDir := filepath.Join(s.dataDir, ".upgrade-jobs")
	_ = os.MkdirAll(statusDir, 0o700)
	statusPayload["ok"] = true
	statusPayload["status"] = "queued"
	statusPayload["job_id"] = jobID
	statusFile := filepath.Join(statusDir, jobID+".json")
	_ = store.DumpJSON(statusFile, statusPayload)

	ownlinedBin := filepath.Join(s.webDir(), "ownlined")
	if _, err := os.Stat(ownlinedBin); err != nil {
		exe, e := os.Executable()
		if e != nil || exe == "" {
			return "", errors.New("ownlined binary not found")
		}
		ownlinedBin = exe
	}
	args := []string{
		"--unit=" + unitPrefix + jobID,
		"--property=WorkingDirectory=" + s.webDir(),
		"--setenv=LADDER_DATA=" + s.dataDir,
		"--setenv=OWNLINE_UPGRADE_JOB_ID=" + jobID,
		"--setenv=OWNLINE_UPGRADE_STATUS_DIR=" + statusDir,
		ownlinedBin,
	}
	args = append(args, subArgs...)
	args = append(args, "--data-dir", s.dataDir, "--status-file", statusFile)
	if out, err := exec.CommandContext(ctx, "systemd-run", args...).CombinedOutput(); err != nil {
		return "", fmt.Errorf("failed to launch %s: %s", unitPrefix, strings.TrimSpace(string(out)))
	}
	return jobID, nil
}

func (s *Server) handlePostSystemUpgrade(w http.ResponseWriter, r *http.Request, body map[string]any) {
	targetVer := stringField(body, "target_version")
	if targetVer == "" {
		targetVer = "latest"
	}
	jobID, err := s.launchUpgradeUnit(r.Context(), "ownline-upgrade-",
		map[string]any{"target_version": targetVer},
		"upgrade", "--prepare", targetVer, "--web-dir", s.webDir(),
	)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.events.Log(core.EventLevelInfo, core.EventSrcControl, "upgrade_started", "", fmt.Sprintf("target=%s job=%s", targetVer, jobID))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "job_id": jobID, "target_version": targetVer})
}

func (s *Server) handlePostSystemUpgradeKernel(w http.ResponseWriter, r *http.Request, body map[string]any) {
	comp := strings.ToLower(stringField(body, "component"))
	if comp != "sing-box" && comp != "caddy" {
		writeErr(w, http.StatusBadRequest, "component must be sing-box or caddy")
		return
	}
	dryRun, _ := body["dry_run"].(bool)
	if nodeName := stringField(body, "node"); nodeName != "" {
		writeErr(w, http.StatusBadRequest, "remote node kernel upgrade requires host-pinned SSH workflow")
		return
	}
	subArgs := []string{"upgrade-kernel", "--component", comp}
	if dryRun {
		subArgs = append(subArgs, "--dry-run")
	}
	jobID, err := s.launchUpgradeUnit(r.Context(), "ownline-kernel-upgrade-",
		map[string]any{"component": comp, "dry_run": dryRun},
		subArgs...,
	)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.events.Log(core.EventLevelInfo, core.EventSrcControl, "kernel_upgrade_started", "", fmt.Sprintf("component=%s dry_run=%t job=%s", comp, dryRun, jobID))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "job_id": jobID, "component": comp, "dry_run": dryRun})
}

func mapNodeMgrErr(w http.ResponseWriter, err error) {
	code := http.StatusBadRequest
	if errors.Is(err, core.ErrNodeNotFound) {
		code = http.StatusNotFound
	} else if errors.Is(err, core.ErrConfirmationRequired) || errors.Is(err, core.ErrNodeExists) {
		code = http.StatusConflict
	}
	writeErr(w, code, err.Error())
}
