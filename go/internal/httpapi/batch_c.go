package httpapi

import (
	"context"
	"fmt"
	"net/http"
	"path/filepath"
	"regexp"

	"strings"
	"time"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/core"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/providers"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/scheduler"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/sshkit"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/store"
)

var jobID12Re = regexp.MustCompile(`^[a-f0-9]{12}$`)

type checkedTicket struct {
	Target    sshkit.Target
	Creds     sshkit.Credentials
	ExpiresAt time.Time
}

type nodeJob struct {
	State    string         `json:"state"`
	Step     int            `json:"step"`
	StepName string         `json:"stepname"`
	Log      []string       `json:"log"`
	Error    string         `json:"error,omitempty"`
	ErrCode  string         `json:"error_code,omitempty"`
	Delivery map[string]any `json:"delivery,omitempty"`
}

func (s *Server) handlePostNodeCheck(w http.ResponseWriter, r *http.Request, body map[string]any) {
	ct := strings.ToLower(strings.TrimSpace(strings.Split(r.Header.Get("Content-Type"), ";")[0]))
	if ct != "application/json" {
		writeJSON(w, http.StatusUnsupportedMediaType, map[string]any{"ok": false, "code": "INVALID_TYPE", "message": "application/json required"})
		return
	}
	port, _ := intFromAny(body["ssh_port"], 22)
	target := sshkit.Target{
		Host:        stringField(body, "host"),
		Port:        port,
		Username:    stringField(body, "username"),
		Fingerprint: stringField(body, "fingerprint"),
	}
	creds := sshkit.Credentials{
		Password:   stringField(body, "password"),
		PrivateKey: stringField(body, "private_key"),
		Passphrase: stringField(body, "passphrase"),
	}
	res, err := sshkit.CheckController(r.Context(), target, creds, false)
	if err != nil {
		status := http.StatusBadRequest
		code := "CHECK_FAILED"
		fp := ""
		if p, ok := err.(*sshkit.Problem); ok {
			if p.Status > 0 {
				status = p.Status
			}
			code = p.Code
			fp = p.Fingerprint
		}
		writeJSON(w, status, map[string]any{"ok": false, "code": code, "message": err.Error(), "fingerprint": fp})
		return
	}
	payload := map[string]any{"ok": true, "result": res}
	if ready, _ := res["ready_for_install"].(bool); ready {
		ticket := randomHexID(16)
		s.ticketsMu.Lock()
		now := time.Now()
		for k, v := range s.tickets {
			if v.ExpiresAt.Before(now) {
				delete(s.tickets, k)
			}
		}
		if fp, ok := res["fingerprint"].(string); ok {
			target.Fingerprint = fp
		}
		s.tickets[ticket] = checkedTicket{Target: target, Creds: creds, ExpiresAt: now.Add(10 * time.Minute)}
		s.ticketsMu.Unlock()
		payload["check_ticket"] = ticket
		payload["expires_in"] = 600
	}
	writeJSON(w, http.StatusOK, payload)
}

func (s *Server) handlePostTencentInstances(w http.ResponseWriter, r *http.Request, body map[string]any) {
	sid := stringField(body, "secret_id")
	skey := stringField(body, "secret_key")
	if sid == "" || skey == "" {
		tc, _ := store.LoadJSON(filepath.Join(s.dataDir, "tc.json"), map[string]any{})
		if sid == "" {
			sid = stringField(tc, "secret_id")
		}
		if skey == "" {
			skey = stringField(tc, "secret_key")
		}
	}
	if sid == "" || skey == "" {
		writeErr(w, http.StatusBadRequest, "tencent credentials required")
		return
	}
	tc, err := providers.NewTencentClient(sid, skey, providers.TencentOptions{})
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	defer tc.Close()
	instances, err := tc.ListInstances(r.Context())
	if err != nil {
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "instances": instances, "incomplete_regions": []string{}})
}

func (s *Server) handleGetJob(w http.ResponseWriter, r *http.Request, sanitized bool) {
	jid := strings.TrimSpace(r.URL.Query().Get("id"))
	if sanitized && !jobID12Re.MatchString(jid) {
		writeErr(w, http.StatusBadRequest, "invalid job id")
		return
	}
	s.jobsMu.Lock()
	j, ok := s.jobs[jid]
	s.jobsMu.Unlock()
	if !ok {
		writeErr(w, http.StatusNotFound, "job not found")
		return
	}
	if sanitized {
		res := map[string]any{"ok": true, "state": j.State, "step": j.Step, "stepname": j.StepName, "health": "unknown"}
		if j.Error != "" {
			res["error"] = j.Error
			res["error_code"] = j.ErrCode
		}
		if j.Delivery != nil {
			res["delivery"] = j.Delivery
		}
		writeJSON(w, http.StatusOK, res)
		return
	}
	tail := j.Log
	if len(tail) > 14 {
		tail = tail[len(tail)-14:]
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "state": j.State, "step": j.Step, "stepname": j.StepName,
		"log": tail, "error": j.Error, "delivery": j.Delivery,
	})
}

func (s *Server) handlePostPing(w http.ResponseWriter) {
	nodes, err := s.nodes.List()
	if err != nil {
		writeErr(w, 500, "cannot read node list")
		return
	}
	status := map[string]any{
		"_ts": time.Now().UTC().Format(time.RFC3339),
	}
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	for _, n := range nodes {
		if n.Name == "" || n.Host == "" || n.Port <= 0 {
			continue
		}
		ok, ms, reason := scheduler.ProbeNode(ctx, n)
		if !ok {
			status[n.Name] = map[string]any{"ok": false, "reason": reason}
		} else {
			status[n.Name] = map[string]any{"ok": true, "ms": ms}
		}
	}
	_ = store.DumpJSON(filepath.Join(s.dataDir, "status.json"), status)

	// Refresh verified egress IP through each distinct residential ISP proxy.
	probeCtx, probeCancel := context.WithTimeout(context.Background(), 7*time.Second)
	defer probeCancel()
	seenISP := map[core.ISPConfig]string{}
	type result struct {
		node core.Node
		ip   string
	}
	pending := map[string]result{}
	var probeDiag []string
	changed := false
	for i := range nodes {
		n := &nodes[i]
		if !n.Local || !n.Enabled || n.ISP == nil || strings.TrimSpace(n.ISP.Server) == "" {
			continue
		}
		key := *n.ISP
		ip, seen := seenISP[key]
		if !seen {
			var diag []string
			ip, diag = exitProbeFn(probeCtx, n.ISP)
			seenISP[key] = ip
			if len(probeDiag) == 0 {
				probeDiag = diag
			}
		}
		if ip != "" && n.ExitIP != ip {
			pending[n.Name] = result{*n, ip}
		}
	}
	if len(pending) > 0 {
		_, err := s.nodes.Update(func(current []core.Node) ([]core.Node, error) {
			for i := range current {
				n := &current[i]
				v, ok := pending[n.Name]
				if !ok || !n.Local || !n.Enabled || n.Host != v.node.Host || n.ExitIP != v.node.ExitIP || n.ISP == nil || *n.ISP != *v.node.ISP {
					continue
				}
				n.ExitIP = v.ip
				changed = true
			}
			return current, nil
		})
		if err != nil {
			writeErr(w, 500, "cannot save probe results")
			return
		}
	}
	resp := map[string]any{"ok": true, "status": status, "exit_ip_updated": changed}
	if len(probeDiag) > 0 {
		resp["exit_probe"] = probeDiag
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handlePostProbeVantage(w http.ResponseWriter, body map[string]any) {
	name := stringField(body, "name")
	if name == "" {
		name = stringField(body, "vantage")
	}
	nodes, _ := s.nodes.List()
	var picked string
	for _, n := range nodes {
		if (n.Name == name || n.Host == name) && (n.Role == "relay" || n.Role == "standalone" || n.RegionType == "cn" || strings.EqualFold(n.Country, "CN")) {
			picked = n.Name
			break
		}
	}
	if picked == "" {
		writeErr(w, http.StatusBadRequest, "vantage node not found")
		return
	}
	if _, err := s.settings.SetProbeVantage(picked); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "vantage": picked})
}

func (s *Server) handlePostRepair(w http.ResponseWriter, r *http.Request, body map[string]any) {
	name := stringField(body, "name")
	allBad, _ := body["all_bad"].(bool)
	if !allBad && name == "" {
		writeErr(w, http.StatusBadRequest, "specify node name or all_bad=true")
		return
	}
	nodes, _ := s.nodes.List()
	results := make([]map[string]any, 0)
	for _, n := range nodes {
		if allBad {
			if n.Health == "ok" || n.Health == "unknown" || n.Health == "" || n.Source == "external" {
				continue
			}
		} else if n.Name != name {
			continue
		}
		before := n.Health
		if !n.Local || n.Source == "external" {
			results = append(results, map[string]any{
				"name":            n.Name,
				"ok":              false,
				"before":          before,
				"after":           before,
				"requires_manual": true,
				"detail":          "remote or external node repair requires interactive SSH session",
			})
			continue
		}
		cfgPath := filepath.Join(s.singBoxDirPath(), "config.json")
		var repairAfter string
		var repairDetail string
		var repairManual bool
		err := withServiceLockCtx(r.Context(), s.dataDir, func() error {
			if cerr := singBoxCheckFn(r.Context(), s.singBoxDirPath(), cfgPath); cerr != nil {
				repairAfter = "config_error"
				repairManual = true
				repairDetail = cerr.Error()
				return cerr
			}
			if rerr := restartSingBoxFn(r.Context(), s.dataDir); rerr != nil {
				repairAfter = "restart_failed"
				repairManual = true
				repairDetail = rerr.Error()
				return rerr
			}
			return nil
		})
		if err != nil {
			if repairAfter == "" {
				repairAfter = "lock_failed"
				repairManual = true
				repairDetail = err.Error()
			}
			results = append(results, map[string]any{
				"name":            n.Name,
				"ok":              false,
				"before":          before,
				"after":           repairAfter,
				"requires_manual": repairManual,
				"detail":          repairDetail,
			})
			continue
		}
		okNow, _, reason := scheduler.ProbeNode(r.Context(), n)
		after := "ok"
		detail := "restarted sing-box and verified reachable"
		if !okNow {
			after = reason
			if after == "" {
				after = "port"
			}
			detail = "sing-box restarted but probe still unreachable"
		}
		_, _ = s.nodes.Edit(n.Name, func(cur *core.Node) error {
			cur.Health = after
			cur.HealthDetail = detail
			return nil
		})
		results = append(results, map[string]any{
			"name":            n.Name,
			"ok":              okNow,
			"before":          before,
			"after":           after,
			"requires_manual": !okNow,
			"detail":          detail,
		})
	}
	if !allBad && len(results) == 0 {
		writeErr(w, http.StatusNotFound, "node not found")
		return
	}
	allOK := true
	targets := make([]string, 0, len(results))
	for _, res := range results {
		if ok, _ := res["ok"].(bool); !ok {
			allOK = false
		}
		if nm, _ := res["name"].(string); nm != "" {
			targets = append(targets, nm)
		}
	}
	lvl := core.EventLevelInfo
	if !allOK {
		lvl = core.EventLevelWarn
	}
	s.events.Log(lvl, core.EventSrcControl, "repair_executed", "",
		fmt.Sprintf("all_ok=%t targets=%s", allOK, strings.Join(targets, ",")))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "all_ok": allOK, "results": results})
}
