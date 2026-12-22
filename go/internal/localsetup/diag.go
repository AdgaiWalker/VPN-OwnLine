package localsetup

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

var (
	diagSecretKeys = map[string]bool{
		"password": true, "passwd": true, "passphrase": true, "private_key": true,
		"secret": true, "secret_id": true, "secret_key": true, "token": true,
		"join_token": true, "join-token": true, "sub_token": true, "sub_url": true,
		"command": true, "authorization": true, "cookie": true, "vault_handle": true,
		"check_token": true, "approval_id": true, "proof": true,
		"credential": true, "credentials": true,
	}
	diagPEMRe      = regexp.MustCompile(`(?is)-----BEGIN [^-]+-----.*?(?:-----END [^-]+-----|$)`)
	diagJoinURLRe  = regexp.MustCompile(`https?://\S+/join/\S+`)
	diagJoinPathRe = regexp.MustCompile(`/join/[A-Za-z0-9._~-]{6,}`)
	diagSubURLRe   = regexp.MustCompile(`https?://\S+/s/\S+`)
	diagSubPathRe  = regexp.MustCompile(`/s/[A-Za-z0-9._~-]{6,}`)
	diagBearerRe   = regexp.MustCompile(`(?i)\bbearer\s+[A-Za-z0-9._~+/=-]+`)
	diagHandleRe   = regexp.MustCompile(`\b(?:vh|chk)_[A-Za-z0-9_-]+`)
	diagKVRe       = regexp.MustCompile(`(?i)(password|passwd|passphrase|secret(?:[_-]?key|[_-]?id)?|join[_-]?token|sub[_-]?token|token|api[_-]?key)\s*[:=]\s*\S+`)
	diagCurlJoinRe = regexp.MustCompile(`(?i)curl\s+[^\r\n]*?/join/\S+[^\r\n]*`)
)

func redactDiagString(raw string) string {
	s := diagPEMRe.ReplaceAllString(raw, "[redacted-key]")
	s = diagCurlJoinRe.ReplaceAllString(s, "[redacted-command]")
	s = diagJoinURLRe.ReplaceAllString(s, "[redacted-url]")
	s = diagJoinPathRe.ReplaceAllString(s, "/join/[redacted]")
	s = diagSubURLRe.ReplaceAllString(s, "[redacted-url]")
	s = diagSubPathRe.ReplaceAllString(s, "/s/[redacted]")
	s = diagBearerRe.ReplaceAllString(s, "Bearer [redacted]")
	s = diagKVRe.ReplaceAllString(s, "$1=[redacted]")
	s = diagHandleRe.ReplaceAllString(s, "[redacted]")
	return s
}

func redactDiagValue(v any) any {
	switch val := v.(type) {
	case string:
		return redactDiagString(val)
	case map[string]any:
		return RedactDiagDetail(val)
	case map[string]string:
		out := make(map[string]any, len(val))
		for k, sv := range val {
			if diagSecretKeys[strings.ToLower(strings.TrimSpace(k))] {
				out[k] = "[redacted]"
				continue
			}
			out[k] = redactDiagString(sv)
		}
		return out
	case []any:
		out := make([]any, len(val))
		for i, item := range val {
			out[i] = redactDiagValue(item)
		}
		return out
	case []string:
		out := make([]string, len(val))
		for i, item := range val {
			out[i] = redactDiagString(item)
		}
		return out
	default:
		return v
	}
}

// RedactDiagDetail strips secrets, join tokens, commands, and subscription URLs
// before any diagnostic record is persisted to local_diag.jsonl.
func RedactDiagDetail(detail map[string]any) map[string]any {
	if detail == nil {
		return map[string]any{}
	}
	out := make(map[string]any, len(detail))
	for k, v := range detail {
		if diagSecretKeys[strings.ToLower(strings.TrimSpace(k))] {
			out[k] = "[redacted]"
			continue
		}
		out[k] = redactDiagValue(v)
	}
	return out
}

type DiagLogger struct {
	mu   sync.Mutex
	path string
}

func NewDiagLogger(path string) *DiagLogger {
	return &DiagLogger{path: strings.TrimSpace(path)}
}

func (d *DiagLogger) Path() string { return d.path }

func (d *DiagLogger) Emit(event string, detail map[string]any) {
	if d == nil || d.path == "" {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	_ = os.MkdirAll(filepath.Dir(d.path), 0o700)
	rec := map[string]any{
		"ts":       time.Now().UTC().Format(time.RFC3339),
		"event":    redactDiagString(event),
		"stage":    "local",
		"severity": "info",
		"detail":   RedactDiagDetail(detail),
	}
	b, err := json.Marshal(rec)
	if err != nil {
		return
	}
	f, err := os.OpenFile(d.path, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	_, _ = f.Write(append(b, '\n'))
}

func (d *DiagLogger) ReadRecent(limit int) []map[string]any {
	if limit < 1 {
		limit = 1
	}
	if limit > 200 {
		limit = 200
	}
	if d == nil || d.path == "" {
		return []map[string]any{}
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	f, err := os.Open(d.path)
	if err != nil {
		return []map[string]any{}
	}
	defer f.Close()
	out := make([]map[string]any, 0, limit)
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 512*1024)
	for sc.Scan() {
		ln := strings.TrimSpace(sc.Text())
		if ln == "" {
			continue
		}
		var item map[string]any
		if err := json.Unmarshal([]byte(ln), &item); err == nil && item != nil {
			out = append(out, item)
		}
	}
	if len(out) > limit {
		out = out[len(out)-limit:]
	}
	return out
}

var (
	validUXEpisodes = map[string]bool{"connect_device": true, "setup_server": true, "ops_workspace": true, "redline_confirm": true}
	validUXOutcomes = map[string]bool{"direct_hit": true, "recovered": true, "escalated": true, "abandoned": true, "blocked_infra": true, "blocked_redline": true, "fallback_used": true, "completed": true, "cancelled": true}
	validUXTriggers = map[string]bool{
		"missing_host_guide": true, "firewall_guide": true, "tc_subaccount_guide": true,
		"scheme_timeout_hub": true, "alt_client_selected": true, "ai_prompt_copied": true,
		"key_login_guide": true, "region_guide": true, "domain_guide": true,
	}
)

func ValidateUXEpisode(body map[string]any) (map[string]any, error) {
	ep, _ := body["episode"].(string)
	outcome, _ := body["outcome"].(string)
	if !validUXEpisodes[ep] || !validUXOutcomes[outcome] {
		return nil, fmt.Errorf("invalid ux episode schema")
	}
	surface, _ := body["surface"].(string)
	if surface == "" {
		surface = "local_setup"
	}
	platform, _ := body["platform"].(string)
	if platform == "" {
		platform = "unknown"
	}
	triggers := []string{}
	if rawTr, ok := body["triggers"].([]any); ok {
		for _, item := range rawTr {
			if s, ok := item.(string); ok && validUXTriggers[s] {
				triggers = append(triggers, s)
			}
		}
	}
	return map[string]any{
		"episode":  ep,
		"outcome":  outcome,
		"surface":  surface,
		"platform": platform,
		"triggers": triggers,
	}, nil
}

func SummarizeUXEpisodes(events []map[string]any) map[string]any {
	outcomes := map[string]int{}
	funnels := map[string]map[string]any{}
	funnelOrder := []string{}
	count := 0
	for _, ev := range events {
		if ev["event"] != "ux_episode_recorded" {
			continue
		}
		det, ok := ev["detail"].(map[string]any)
		if !ok {
			continue
		}
		count++
		oc, _ := det["outcome"].(string)
		if oc != "" {
			outcomes[oc]++
		}
		var trs []string
		switch raw := det["triggers"].(type) {
		case []any:
			for _, item := range raw {
				if s, ok := item.(string); ok {
					trs = append(trs, s)
				}
			}
		case []string:
			trs = raw
		}
		hasAI := false
		for _, t := range trs {
			if t == "ai_prompt_copied" {
				hasAI = true
			}
		}
		for _, t := range trs {
			if t == "ai_prompt_copied" {
				continue
			}
			f, exists := funnels[t]
			if !exists {
				f = map[string]any{"trigger": t, "triggered": 0, "ai_assisted": 0, "recovered": 0, "ui_abandoned": 0, "infra_abandoned": 0}
				funnels[t] = f
				funnelOrder = append(funnelOrder, t)
			}
			f["triggered"] = f["triggered"].(int) + 1
			if hasAI {
				f["ai_assisted"] = f["ai_assisted"].(int) + 1
			}
			if oc == "recovered" {
				f["recovered"] = f["recovered"].(int) + 1
			} else if oc == "abandoned" {
				f["ui_abandoned"] = f["ui_abandoned"].(int) + 1
			}
		}
	}
	funnelList := make([]any, 0, len(funnelOrder))
	for _, t := range funnelOrder {
		funnelList = append(funnelList, funnels[t])
	}
	return map[string]any{
		"ok":                true,
		"episode_count":     count,
		"outcomes":          outcomes,
		"default_decisions": []any{},
		"trigger_funnels":   funnelList,
		"friction_signals":  map[string]int{},
		"redline_gates":     []any{},
		"prescriptions":     []any{},
		"experience_scorecard": map[string]any{
			"headline": fmt.Sprintf("recorded %d ux episodes", count),
		},
	}
}

func RenderUXSummaryHTML(report map[string]any) string {
	cnt, _ := report["episode_count"].(int)
	return fmt.Sprintf(`<!doctype html><html lang="zh-CN"><head><meta charset="utf-8"><title>OwnLine UX Summary</title></head><body><h1>OwnLine Local UX Summary</h1><p>Episodes recorded: %d</p><p><a href="/">Back</a></p></body></html>`, cnt)
}
