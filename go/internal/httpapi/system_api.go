package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/core"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/provenance"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/sshkit"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/store"
)

func parseLogFilterSet(raw string) map[string]bool {
	s := strings.ToUpper(strings.TrimSpace(raw))
	if s == "" || s == "ALL" {
		return nil
	}
	set := make(map[string]bool)
	for _, part := range strings.Split(s, ",") {
		p := strings.TrimSpace(part)
		if p == "" {
			continue
		}
		if p == "ALL" {
			return nil
		}
		set[p] = true
	}
	if len(set) == 0 {
		return nil
	}
	return set
}

// readTailMatchingLogs scans path backwards from EOF in 16KB chunks so tailing large logs
// is O(limit) rather than O(file_size), returning entries in chronological order.
func readTailMatchingLogs(path string, limit int, levelFilter, srcFilter string) ([]map[string]any, error) {
	if limit <= 0 {
		return []map[string]any{}, nil
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return nil, err
	}
	size := fi.Size()
	if size == 0 {
		return []map[string]any{}, nil
	}

	levels := parseLogFilterSet(levelFilter)
	srcs := parseLogFilterSet(srcFilter)
	const chunkSize = 16 * 1024
	pos := size
	var carry []byte
	matched := make([]map[string]any, 0, limit)

	parseLine := func(rawLine []byte) {
		ln := strings.TrimSpace(string(rawLine))
		if ln == "" {
			return
		}
		entry := map[string]any{"raw": ln, "level": "INFO", "src": "SYSTEM", "msg": ln}
		if strings.HasPrefix(ln, "{") {
			var parsed map[string]any
			if json.Unmarshal([]byte(ln), &parsed) == nil {
				entry = parsed
			}
		}
		lvl := strings.ToUpper(stringField(entry, "level"))
		src := strings.ToUpper(stringField(entry, "src"))
		if levels != nil && !levels[lvl] {
			return
		}
		if srcs != nil && !srcs[src] {
			return
		}
		matched = append(matched, entry)
	}

	for pos > 0 && len(matched) < limit {
		readLen := int64(chunkSize)
		if pos < readLen {
			readLen = pos
		}
		pos -= readLen
		buf := make([]byte, readLen)
		if _, err := f.ReadAt(buf, pos); err != nil && err != io.EOF {
			return nil, err
		}
		if len(carry) > 0 {
			buf = append(buf, carry...)
			carry = nil
		}
		for len(matched) < limit {
			idx := bytes.LastIndexByte(buf, '\n')
			if idx < 0 {
				carry = buf
				break
			}
			parseLine(buf[idx+1:])
			buf = buf[:idx]
		}
	}
	if len(matched) < limit && len(carry) > 0 {
		parseLine(carry)
	}
	// Reverse to chronological order.
	for i, j := 0, len(matched)-1; i < j; i, j = i+1, j-1 {
		matched[i], matched[j] = matched[j], matched[i]
	}
	return matched, nil
}

func (s *Server) handleGetLogs(w http.ResponseWriter, r *http.Request) {
	limit := 100
	if raw := r.URL.Query().Get("limit"); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 && n <= 1000 {
			limit = n
		}
	}
	levelFilter := strings.ToUpper(strings.TrimSpace(r.URL.Query().Get("level")))
	srcFilter := strings.ToUpper(strings.TrimSpace(r.URL.Query().Get("src")))
	if levelFilter == "" {
		levelFilter = "ALL"
	}
	if srcFilter == "" {
		srcFilter = "ALL"
	}
	activePath := filepath.Join(s.dataDir, "events.log")
	var (
		logs []map[string]any
		err  error
	)
	_ = store.WithFileLock(activePath, func(abs string) error {
		logs, err = readTailMatchingLogs(abs, limit, levelFilter, srcFilter)
		if err != nil && !os.IsNotExist(err) {
			return err
		}
		if logs == nil {
			logs = []map[string]any{}
		}
		if len(logs) < limit {
			if older, oerr := readTailMatchingLogs(abs+".1", limit-len(logs), levelFilter, srcFilter); oerr == nil && len(older) > 0 {
				logs = append(older, logs...)
			}
		}
		return nil
	})
	if err != nil && !os.IsNotExist(err) {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "logs": []any{}})
		return
	}
	if logs == nil {
		logs = []map[string]any{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "logs": logs})
}

func (s *Server) handleGetSyslogs(w http.ResponseWriter, r *http.Request) {
	svc := strings.TrimSpace(r.URL.Query().Get("service"))
	if svc == "" {
		svc = "sing-box"
	}
	if !allowedSyslog[svc] {
		writeErr(w, http.StatusBadRequest, "unsupported service")
		return
	}
	lines := 50
	if raw := r.URL.Query().Get("lines"); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 && n <= 500 {
			lines = n
		}
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	out, err := exec.CommandContext(ctx, "journalctl", "-u", svc, "-n", strconv.Itoa(lines), "--no-pager").CombinedOutput()
	cancel()
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "service": svc, "lines": []string{}, "detail": strings.TrimSpace(string(out))})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"service": svc,
		"lines":   strings.Split(strings.TrimRight(string(out), "\n"), "\n"),
	})
}

func (s *Server) handleGetFeedbackAnalysis(w http.ResponseWriter) {
	fb := readBoundedJSONL(filepath.Join(s.dataDir, "feedback.jsonl"), 200)
	eps := readBoundedJSONL(filepath.Join(s.dataDir, "ux_episodes.jsonl"), 200)
	nodes, _ := s.nodes.List()
	byType := map[string]int{}
	for _, item := range fb {
		t := stringField(item, "type")
		if t == "" {
			t = "general"
		}
		byType[t]++
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":             true,
		"feedback_count": len(fb),
		"episode_count":  len(eps),
		"node_count":     len(nodes),
		"by_type":        byType,
		"prescriptions":  []any{},
	})
}

func (s *Server) handleGetReconcileStatus(w http.ResponseWriter, r *http.Request) {
	targetName := strings.TrimSpace(r.URL.Query().Get("name"))
	nodes, _ := s.nodes.List()
	items := make([]map[string]any, 0, len(nodes))
	inSync, drifted, unmanaged := 0, 0, 0
	for _, n := range nodes {
		if targetName != "" && n.Name != targetName {
			continue
		}
		st := "in_sync"
		if n.Source == "external" {
			st = "unmanaged"
			unmanaged++
		} else if n.Health != "" && n.Health != "ok" && n.Health != "unknown" {
			st = "drifted"
			drifted++
		} else {
			inSync++
		}
		items = append(items, map[string]any{
			"name":   n.Name,
			"host":   n.Host,
			"role":   n.Role,
			"status": st,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":    true,
		"nodes": items,
		"summary": map[string]any{
			"total":     len(items),
			"in_sync":   inSync,
			"drifted":   drifted,
			"unmanaged": unmanaged,
		},
	})
}

func (s *Server) handleGetUpgradeStatus(w http.ResponseWriter, r *http.Request) {
	jid := strings.TrimSpace(r.URL.Query().Get("id"))
	if !upgradeJobIDRe.MatchString(jid) {
		writeErr(w, http.StatusNotFound, "upgrade job not found")
		return
	}
	p := filepath.Join(s.dataDir, ".upgrade-jobs", jid+".json")
	if _, err := os.Stat(p); err != nil {
		writeErr(w, http.StatusNotFound, "upgrade job not found")
		return
	}
	data, err := store.LoadJSON(p, map[string]any{})
	if err != nil {
		writeErr(w, http.StatusNotFound, "upgrade job unreadable")
		return
	}
	writeJSON(w, http.StatusOK, data)
}

func (s *Server) handleGetCheckUpdate(w http.ResponseWriter, r *http.Request) {
	force := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("force")))
	isForce := force == "1" || force == "true" || force == "yes"

	for {
		s.updateCacheMu.Lock()
		if !isForce && s.updateCache != nil && time.Since(s.updateCacheAt) < 15*time.Minute {
			cached := s.updateCache
			s.updateCacheMu.Unlock()
			writeJSON(w, http.StatusOK, cached)
			return
		}
		if s.updateInFlight != nil {
			waitCh := s.updateInFlight
			s.updateCacheMu.Unlock()
			select {
			case <-waitCh:
				isForce = false
				continue
			case <-r.Context().Done():
				writeErr(w, http.StatusRequestTimeout, "request cancelled")
				return
			}
		}
		done := make(chan struct{})
		s.updateInFlight = done
		s.updateCacheMu.Unlock()
		defer func() {
			s.updateCacheMu.Lock()
			s.updateInFlight = nil
			s.updateCacheMu.Unlock()
			close(done)
		}()
		break
	}

	res := map[string]any{
		"ok":              true,
		"current_version": CurrentVersion,
		"latest_version":  CurrentVersion,
		"has_update":      false,
		"release_notes":   "",
	}
	client := &http.Client{Timeout: 6 * time.Second}
	req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, "https://api.github.com/repos/AdgaiWalker/VPN-OwnLine/releases/latest", nil)
	if err == nil {
		req.Header.Set("User-Agent", "OwnLine-Updater")
		req.Header.Set("Accept", "application/vnd.github+json")
		if resp, derr := client.Do(req); derr == nil {
			defer resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				var rel struct {
					TagName string `json:"tag_name"`
					Body    string `json:"body"`
					HTMLURL string `json:"html_url"`
				}
				if json.NewDecoder(resp.Body).Decode(&rel) == nil && rel.TagName != "" {
					res["latest_version"] = rel.TagName
					res["has_update"] = rel.TagName != CurrentVersion
					res["release_notes"] = rel.Body
					res["release_url"] = rel.HTMLURL
				}
			}
		}
	}
	s.updateCacheMu.Lock()
	s.updateCache = res
	s.updateCacheAt = time.Now()
	s.updateCacheMu.Unlock()
	writeJSON(w, http.StatusOK, res)
}

var hexSubTokenRe = regexp.MustCompile(`^[0-9a-fA-F]{8,64}$`)

func (s *Server) handlePostPasswordChange(w http.ResponseWriter, r *http.Request, body map[string]any) {
	oldPass, _ := body["current"].(string)
	newPass, _ := body["new"].(string)
	confirmPass, _ := body["confirm"].(string)
	reqUser := stringField(body, "username")
	if reqUser != "" && !validUsernameRe.MatchString(reqUser) {
		writeErr(w, http.StatusBadRequest, "invalid username format")
		return
	}
	changingPW := newPass != "" || confirmPass != ""
	if changingPW {
		if oldPass == "" || newPass != confirmPass || (newPass == oldPass && reqUser == "") || len(newPass) < sshkit.MinPasswordLength || len([]byte(newPass)) > 72 || strings.ContainsAny(newPass, "\r\n\x00") {
			writeErr(w, http.StatusBadRequest, "new password must be 6..72 bytes, match confirmation, and differ from current")
			return
		}
	} else if oldPass == "" || reqUser == "" {
		writeErr(w, http.StatusBadRequest, "current password and username required")
		return
	}
	if !s.passwordRL.Allow("password-change") {
		writeErr(w, http.StatusTooManyRequests, "too many password attempts")
		return
	}
	if !s.passwordMu.TryLock() {
		writeErr(w, http.StatusConflict, "password change already in progress")
		return
	}
	defer s.passwordMu.Unlock()

	targetUser, err := updateCaddyCredentials(r.Context(), s.dataDir, s.caddyfilePath(), oldPass, newPass, reqUser)
	if err != nil {
		if errors.Is(err, errStateReconcileRequired) {
			writeCodeErr(w, http.StatusInternalServerError, "state_reconcile_required", "credentials update failed; manual reconciliation required: "+err.Error())
			return
		}
		if strings.Contains(err.Error(), "invalid current") || strings.Contains(err.Error(), "unmanaged") {
			writeErr(w, http.StatusForbidden, "current password invalid or caddyfile unsupported")
			return
		}
		writeErr(w, http.StatusInternalServerError, "failed to update credentials")
		return
	}
	_ = os.Remove(filepath.Join(s.dataDir, ".initial-password-required"))
	s.events.Log(core.EventLevelInfo, core.EventSrcControl, "credentials_changed", "", fmt.Sprintf("user=%s", targetUser))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "username": targetUser, "message": "credentials updated"})
}

func (s *Server) handlePostDomainChange(w http.ResponseWriter, r *http.Request, body map[string]any) {
	dom, isIPLiteral, ok := parseDomainOrIP(stringField(body, "domain"))
	if !ok {
		writeErr(w, http.StatusBadRequest, "invalid domain name")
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
			if errors.Is(err, errStateReconcileRequired) {
				writeCodeErr(w, http.StatusInternalServerError, "state_reconcile_required", "domain switch failed; manual reconciliation required: "+err.Error())
				return
			}
			writeErr(w, http.StatusInternalServerError, "domain switch failed")
			return
		}
	}
	if _, err := s.settings.SetDomain(dom); err != nil {
		writeErr(w, http.StatusInternalServerError, "failed to save domain")
		return
	}
	s.invalidateSubCache()
	s.events.Log(core.EventLevelInfo, core.EventSrcControl, "domain_changed", dom, fmt.Sprintf("tls_internal=%t", wantTLSInternal))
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
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.invalidateSubCache()
	_, _, newURL := s.buildSubURL(r.Host)
	s.events.Log(core.EventLevelInfo, core.EventSrcControl, "sub_rotated", "", "subscription token rotated")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "url": newURL, "message": msg})
}

func (s *Server) handlePostQuotaSettings(w http.ResponseWriter, body map[string]any) {
	raw, exists := body["threshold"]
	if !exists {
		writeErr(w, http.StatusBadRequest, "missing threshold")
		return
	}
	th, ok := intFromAny(raw, -1)
	if !ok || th < 1 || th > 100 {
		writeErr(w, http.StatusBadRequest, "threshold must be an integer between 1 and 100")
		return
	}
	if err := s.settings.SaveQuotaThreshold(th); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.events.Log(core.EventLevelInfo, core.EventSrcControl, "quota_threshold_saved", "", fmt.Sprintf("threshold=%d%%", th))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "threshold": th})
}

func (s *Server) handlePostQuotaReconcile(w http.ResponseWriter, body map[string]any) {
	rawOff, exists := body["official_gb"]
	if !exists || rawOff == nil {
		writeErr(w, http.StatusBadRequest, "missing official_gb")
		return
	}
	offGB, ok := rawOff.(float64)
	if !ok || math.IsNaN(offGB) || math.IsInf(offGB, 0) || offGB < 0 {
		writeErr(w, http.StatusBadRequest, "invalid official_gb")
		return
	}
	var offRDay any
	if rawRDay, has := body["official_reset_day"]; has && rawRDay != nil && rawRDay != "" {
		rd, rdOK := intFromAny(rawRDay, -1)
		if !rdOK || rd < 1 || rd > 31 {
			writeErr(w, http.StatusBadRequest, "official_reset_day must be 1..31")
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
		writeErr(w, http.StatusBadRequest, "missing node name")
		return
	}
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
		writeJSON(w, http.StatusConflict, map[string]any{"ok": false, "status": "unmanaged", "error": "external node cannot be reconciled"})
		return
	}
	dryRun := true
	if v, exists := body["dry_run"].(bool); exists {
		dryRun = v
	}
	if !n.Local {
		if s.hostSupportsConfigPull(n.Host) {
			curState, _ := s.loadRemoteApplyState()
			rec := curState[remoteHostKey(n.Host)]
			bundle, _, berr := s.buildDesiredRemoteBundle(s.nodes, n.Host, max(rec.Revision, int64(1)))
			if berr != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "name": n.Name, "status": "error", "error": berr.Error()})
				return
			}
			var tel *core.HostTelemetry
			if s.fleetState != nil {
				if doc, derr := s.fleetState.LoadAll(); derr == nil {
					if entry, ok := doc.Hosts[remoteHostKey(n.Host)]; ok {
						tel = entry.Telemetry
					}
				}
			}
			inSync := !rec.PendingApply && tel != nil && strings.TrimSpace(tel.ConfigSHA256) != "" &&
				strings.EqualFold(strings.TrimSpace(tel.AppliedTemplateSHA256), bundle.TemplateSHA256) &&
				(rec.ConfigSHA256 == "" || strings.EqualFold(strings.TrimSpace(tel.ConfigSHA256), strings.TrimSpace(rec.ConfigSHA256)))
			if inSync {
				writeJSON(w, http.StatusOK, map[string]any{
					"ok":         true,
					"name":       n.Name,
					"dry_run":    dryRun,
					"status":     "in_sync",
					"diff_count": 0,
				})
				return
			}
			if dryRun {
				writeJSON(w, http.StatusOK, map[string]any{
					"ok":         true,
					"name":       n.Name,
					"dry_run":    true,
					"status":     "drifted",
					"diff_count": 1,
				})
				return
			}
			queued, qerr := s.queueRemoteConfigPull(s.nodes, n.Host, remoteApplyModeForISP(n.ISP))
			if qerr != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "name": n.Name, "status": "error", "error": qerr.Error()})
				return
			}
			s.invalidateSubCache()
			writeJSON(w, http.StatusOK, map[string]any{
				"ok":         true,
				"name":       n.Name,
				"dry_run":    false,
				"mode":       "queued_pull",
				"status":     "queued_pull",
				"revision":   queued.Revision,
				"diff_count": 1,
			})
			return
		}
		oneTime := parseOneTimeSSHCred(body, n)
		cred, hasCred := s.resolveRemoteCred(n.Host, oneTime)
		if !hasCred {
			writeJSON(w, http.StatusOK, map[string]any{
				"ok":                 true,
				"name":               n.Name,
				"dry_run":            dryRun,
				"status":             "remote_manual_required",
				"detail":             "remote node reconcile requires SSH credentials",
				"upgrade_agent_hint": "升级远端 ownlined agent 至支持 config_pull_v1 的版本后可免 SSH 自动生效",
			})
			return
		}
		live, rerr := remoteReadSingBoxConfigFn(r.Context(), cred.Target, cred.Creds)
		if rerr != nil {
			var p *sshkit.Problem
			if errors.As(rerr, &p) && (p.Code == "HOST_KEY_CONFIRMATION" || p.Code == "HOST_KEY_CHANGED") {
				writeJSON(w, http.StatusConflict, map[string]any{
					"ok":            false,
					"code":          p.Code,
					"error":         p.Message,
					"fingerprint":   p.Fingerprint,
					"host_key_type": p.HostKeyType,
				})
				return
			}
			writeJSON(w, http.StatusBadGateway, map[string]any{"ok": false, "name": n.Name, "status": "error", "error": rerr.Error()})
			return
		}
		rendered, _, renErr := s.renderRemoteHostConfig(s.nodes, n.Host, live)
		if renErr != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "name": n.Name, "status": "error", "error": renErr.Error()})
			return
		}
		liveSHA := provenance.ComputeConfigSHA256(live)
		wantSHA := provenance.ComputeConfigSHA256(rendered)
		if liveSHA == wantSHA {
			if err := s.recordRemoteApply(n.Host, liveSHA, n.ExitIP, false, remoteApplyModeForISP(n.ISP)); err != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "name": n.Name, "status": "error", "error": err.Error()})
				return
			}
			s.invalidateSubCache()
			writeJSON(w, http.StatusOK, map[string]any{
				"ok":         true,
				"name":       n.Name,
				"dry_run":    dryRun,
				"status":     "in_sync",
				"diff_count": 0,
			})
			return
		}
		if dryRun {
			writeJSON(w, http.StatusOK, map[string]any{
				"ok":         true,
				"name":       n.Name,
				"dry_run":    true,
				"status":     "drifted",
				"diff_count": 1,
			})
			return
		}
		if _, aerr := s.applyRemoteHostConfig(r.Context(), s.nodes, n, oneTime); aerr != nil {
			st := "rolled_back"
			if errors.Is(aerr, errStateReconcileRequired) {
				st = "reconcile_required"
			}
			writeJSON(w, http.StatusBadGateway, map[string]any{"ok": false, "name": n.Name, "status": st, "error": aerr.Error()})
			return
		}
		s.invalidateSubCache()
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":         true,
			"name":       n.Name,
			"dry_run":    false,
			"status":     "converged",
			"diff_count": 1,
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
		errStatus := "rolled_back"
		if errors.Is(err, errStateReconcileRequired) {
			errStatus = "reconcile_required"
		}
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "name": n.Name, "status": errStatus, "error": err.Error()})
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
