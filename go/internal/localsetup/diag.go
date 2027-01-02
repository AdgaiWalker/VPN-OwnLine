package localsetup

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/contracts"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/redact"
)

func redactDiagValue(v any) any {
	switch val := v.(type) {
	case string:
		return redact.RedactText(val)
	case map[string]any:
		return RedactDiagDetail(val)
	case map[string]string:
		keys := make([]string, 0, len(val))
		for k := range val {
			keys = append(keys, k)
		}
		return redact.RedactMapKeys(keys, func(k string) (string, any, bool) {
			rk := redact.RedactText(k)
			if redact.IsDiagSensitiveKey(k) {
				return rk, "[REDACTED]", true
			}
			return rk, redact.RedactText(val[k]), true
		})
	case []any:
		out := make([]any, len(val))
		for i, item := range val {
			out[i] = redactDiagValue(item)
		}
		return out
	case []string:
		out := make([]string, len(val))
		for i, item := range val {
			out[i] = redact.RedactText(item)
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
	keys := make([]string, 0, len(detail))
	for k := range detail {
		keys = append(keys, k)
	}
	return redact.RedactMapKeys(keys, func(k string) (string, any, bool) {
		rk := redact.RedactText(k)
		if redact.IsDiagSensitiveKey(k) {
			return rk, "[REDACTED]", true
		}
		return rk, redactDiagValue(detail[k]), true
	})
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
		"event":    redact.RedactText(event),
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

func initLocalUXSchemaSets() (map[string]bool, map[string]bool, map[string]bool, map[string]bool, map[string]bool) {
	schema, err := contracts.LoadUXSchema()
	if err != nil {
		panic(fmt.Sprintf("load embedded ux-schema.json: %v", err))
	}
	toSet := func(items []string) map[string]bool {
		m := make(map[string]bool, len(items))
		for _, item := range items {
			m[item] = true
		}
		return m
	}
	return toSet(schema.Episodes), toSet(schema.Outcomes), toSet(schema.Triggers), toSet(schema.Surfaces), toSet(schema.Platforms)
}

var validUXEpisodes, validUXOutcomes, validUXTriggers, validUXSurfaces, validUXPlatforms = initLocalUXSchemaSets()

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
	if !validUXSurfaces[surface] {
		return nil, fmt.Errorf("invalid ux episode surface")
	}
	platform, _ := body["platform"].(string)
	if platform == "" {
		platform = "unknown"
	}
	if !validUXPlatforms[platform] {
		return nil, fmt.Errorf("invalid ux episode platform")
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
