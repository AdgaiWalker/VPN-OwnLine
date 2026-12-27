package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/core"
)

func TestTrafficStatsDailyDeltasIgnoreUnmanagedUsageHosts(t *testing.T) {
	dir := t.TempDir()
	srv := NewServer(dir)
	if err := srv.nodes.Add(core.Node{Name: "sv", Host: "203.0.113.10", Port: 443}); err != nil {
		t.Fatal(err)
	}
	usage := map[string]any{
		"203.0.113.10":  map[string]any{"used": 125.5, "total": 512.0},
		"198.51.100.99": map[string]any{"used": 999.0, "total": 2000.0},
		"_ts":           time.Now().UTC().Format(time.RFC3339),
	}
	rawUsage, _ := json.Marshal(usage)
	if err := os.WriteFile(filepath.Join(dir, "usage.json"), rawUsage, 0o600); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	yesterday := now.AddDate(0, 0, -1).Format("2006-01-02")
	today := now.Format("2006-01-02")
	// Only the sampler writes history. An unrelated cloud host must not enter the delta.
	nodes, err := srv.nodes.List()
	if err != nil {
		t.Fatal(err)
	}
	for _, sample := range []struct {
		off  int
		used float64
	}{
		{-1, 100},
		{0, 125.5},
	} {
		if err := core.RecordHostTraffic(dir, nodes, map[string]map[string]any{"203.0.113.10": {"used": sample.used}, "198.51.100.99": {"used": 999.0}}, now.AddDate(0, 0, sample.off)); err != nil {
			t.Fatal(err)
		}
	}
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/traffic/stats", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("traffic stats status %d: %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Daily []core.TrafficDaily `json:"daily"`
		Total struct {
			ThisMonthGB float64 `json:"this_month_gb"`
		} `json:"total"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.Total.ThisMonthGB != 125.5 {
		t.Fatalf("expected node-aggregated 125.5 GB, got %v", out.Total.ThisMonthGB)
	}
	if len(out.Daily) < 2 {
		t.Fatalf("expected yesterday+today history, got %+v", out.Daily)
	}
	last := out.Daily[len(out.Daily)-1]
	if last.Date != today || last.GB != 25.5 {
		t.Fatalf("expected today delta 25.5 GB for %s, got %+v", today, last)
	}
	if out.Daily[len(out.Daily)-2].Date != yesterday {
		t.Fatalf("unexpected history order: %+v", out.Daily)
	}
}
