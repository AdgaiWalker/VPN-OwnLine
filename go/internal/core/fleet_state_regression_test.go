package core

import (
	"path/filepath"
	"testing"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/store"
)

func TestFleetStateMigrationDuplicateCaseKeysDeterministic(t *testing.T) {
	for attempt := 0; attempt < 20; attempt++ {
		dir := t.TempDir()
		if err := store.DumpJSON(filepath.Join(dir, "billing.json"), BillingDoc{
			Version: 1,
			Hosts: map[string]HostBillingRule{
				"  HostA.Example.COM ": {
					Mode:           BillingModePackage,
					Direction:      DirectionTxOnly,
					PackageLimitGB: 500,
					UpdatedAt:      "2026-12-27T10:00:00Z",
				},
				"hosta.example.com": {
					Mode:           BillingModePackage,
					Direction:      DirectionTxOnly,
					PackageLimitGB: 100,
					UpdatedAt:      "2026-12-20T10:00:00Z",
				},
			},
		}); err != nil {
			t.Fatal(err)
		}
		if err := store.DumpJSON(filepath.Join(dir, "telemetry.json"), TelemetryDoc{
			Version: 1,
			Hosts: map[string]HostTelemetry{
				"HostA.Example.COM": {
					Host:         "HostA.Example.COM",
					Source:       "agent",
					LastSeq:      42,
					CycleTxBytes: 42 * BytesPerGiB,
					LastSeenAt:   "2026-12-27T10:00:00Z",
				},
				" hosta.example.com ": {
					Host:         "hosta.example.com",
					Source:       "agent",
					LastSeq:      1,
					CycleTxBytes: 1 * BytesPerGiB,
					LastSeenAt:   "2026-12-20T10:00:00Z",
				},
			},
		}); err != nil {
			t.Fatal(err)
		}
		fs := NewFleetStateStore(dir)
		doc, err := fs.LoadAll()
		if err != nil {
			t.Fatalf("attempt %d LoadAll failed: %v", attempt, err)
		}
		entry := doc.Hosts["hosta.example.com"]
		if entry.Billing == nil || entry.Billing.PackageLimitGB != 500 {
			t.Fatalf("attempt %d: random map order clobbered newer billing rule: got %+v", attempt, entry.Billing)
		}
		if entry.Telemetry == nil || entry.Telemetry.LastSeq != 42 {
			t.Fatalf("attempt %d: random map order clobbered higher-seq telemetry: got %+v", attempt, entry.Telemetry)
		}
	}
}
