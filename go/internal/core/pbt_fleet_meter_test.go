package core

import (
	"fmt"
	"math"
	"math/rand"
	"testing"
	"time"
)

func TestFleetMeterProductionGoodloopScenario(t *testing.T) {
	now := time.Date(2026, 12, 27, 3, 0, 0, 0, time.UTC)
	ts := now.Format(time.RFC3339)
	svHost := "198.51.100.10"
	orHost := "203.0.113.20"

	snap := BuildFleetMeterSnapshot(FleetMeterInput{
		Now: now,
		Nodes: []Node{
			{Name: "sv", Host: svHost, Port: 443, Role: "exit", Type: "vless", Local: true, Enabled: true},
			{Name: "sv-HY2", Host: svHost, Port: 443, Role: "exit", Type: "hysteria2", Local: true, Enabled: false},
			{Name: "or", Host: orHost, Port: 443, Role: "exit", Type: "vless", Enabled: true},
			{Name: "or-HY2", Host: orHost, Port: 443, Role: "exit", Type: "hysteria2", Enabled: true},
		},
		BillingDoc: BillingDoc{Version: 1, Hosts: map[string]HostBillingRule{}},
		TelDoc: TelemetryDoc{Version: 1, Hosts: map[string]HostTelemetry{
			svHost: {
				Host:         svHost,
				Source:       "local_nic",
				LastSeenAt:   ts,
				CycleRxBytes: 4 * 1024 * 1024,
				CycleTxBytes: 6 * 1024 * 1024,
			},
		}},
		Usage: map[string]any{
			"_ts": ts,
			svHost: map[string]any{
				"used": 2.96, "total": 512.0, "source": "tencent_api", "_ts": ts,
			},
		},
		Status: map[string]any{
			"_ts":    ts,
			"sv":     map[string]any{"ok": true, "ms": 1},
			"or":     map[string]any{"ok": true, "ms": 18},
			"or-HY2": map[string]any{"ok": true, "ms": 400},
		},
		Threshold: 85,
	})

	sv := snap.Hosts[svHost]
	if sv.MeterKind != MeterKindProvider {
		t.Fatalf("expected sv to be provider_meter, got %q", sv.MeterKind)
	}
	if sv.HasDirectional || sv.Status.HasDirectional || sv.Status.DirectionalRxGB != nil || sv.Status.DirectionalTxGB != nil {
		t.Fatalf("provider_meter must not expose directional bytes: %+v", sv.Status)
	}
	if sv.Status.EffectiveRxBytes != 0 || sv.Status.EffectiveTxBytes != 0 {
		t.Fatalf("provider_meter must not mix local_nic RX/TX: rx=%d tx=%d", sv.Status.EffectiveRxBytes, sv.Status.EffectiveTxBytes)
	}
	if math.Abs(sv.Status.BilledGB-2.96) > 0.01 || math.Abs(sv.Status.LimitGB-512.0) > 0.01 {
		t.Fatalf("expected sv billed=2.96/512, got %v/%v", sv.Status.BilledGB, sv.Status.LimitGB)
	}
	if !sv.MeterOnline || sv.Stale || !sv.ProxyOnline {
		t.Fatalf("expected sv fresh & online, got meterOnline=%v stale=%v proxyOnline=%v", sv.MeterOnline, sv.Stale, sv.ProxyOnline)
	}

	or := snap.Hosts[orHost]
	if or.MeterKind != MeterKindUnmetered {
		t.Fatalf("expected or to be unmetered, got %q", or.MeterKind)
	}
	if or.Stale || !or.ProxyOnline || !or.CanAttachAgent || or.GuardStatus != "unmetered" {
		t.Fatalf("unexpected unmetered state for or: %+v", or)
	}

	sum := snap.Summary
	if sum.HostCount != 2 || sum.ProxyOnlineHosts != 2 || sum.MeteredHosts != 1 || sum.MeteredOnlineHosts != 1 || sum.UnmeteredHosts != 1 {
		t.Fatalf("unexpected summary counts: %+v", sum)
	}
	if sum.HasDirectional || sum.DirectionalRxGB != nil || sum.DirectionalTxGB != nil {
		t.Fatalf("expected nil fleet directional totals when no nic_meter exists: %+v", sum)
	}
	if sum.MeterStale || !snap.UsageFresh || snap.Partial {
		t.Fatalf("unmetered host must not trigger stale/partial: stale=%v fresh=%v partial=%v", sum.MeterStale, snap.UsageFresh, snap.Partial)
	}
}

func TestPBT_I21_FleetMeterClassificationInvariants(t *testing.T) {
	t.Parallel()
	rng := rand.New(rand.NewSource(2121))
	now := time.Date(2026, 12, 27, 4, 0, 0, 0, time.UTC)

	for iter := 0; iter < 200; iter++ {
		nHosts := 1 + rng.Intn(8)
		nodes := make([]Node, 0, nHosts)
		bHosts := map[string]HostBillingRule{}
		tHosts := map[string]HostTelemetry{}
		tokHosts := map[string]agentTokenRecord{}
		usage := map[string]any{"_ts": now.Format(time.RFC3339)}
		status := map[string]any{"_ts": now.Format(time.RFC3339)}

		for i := 0; i < nHosts; i++ {
			host := fmt.Sprintf("198.51.100.%d", i+1)
			name := fmt.Sprintf("node-%d", i+1)
			isLocal := i == 0 && rng.Intn(2) == 0
			role := "exit"
			if rng.Intn(4) == 0 {
				role = "relay"
			}
			nodes = append(nodes, Node{Name: name, Host: host, Port: 443, Role: role, Type: "vless", Local: isLocal, Enabled: true})
			status[name] = map[string]any{"ok": rng.Intn(5) != 0, "ms": 20}

			hasRule := rng.Intn(3) == 0
			hasCloud := rng.Intn(2) == 0
			cloudFresh := hasCloud && rng.Intn(3) != 0
			hasTel := rng.Intn(2) == 0
			telFresh := hasTel && rng.Intn(3) != 0
			agentReg := !isLocal && rng.Intn(3) == 0

			if hasRule {
				bHosts[host] = HostBillingRule{
					Mode:           BillingModePackage,
					Direction:      DirectionTxOnly,
					Currency:       "USD",
					Cycle:          DefaultCycleConfig(),
					PackageLimitGB: 500,
					AutoPause:      true,
				}
			}
			if hasCloud {
				ts := now.Add(-2 * time.Hour)
				if cloudFresh {
					ts = now
				}
				usage[host] = map[string]any{
					"used": 1.0 + rng.Float64()*200.0, "total": 512.0, "source": "tencent_api", "_ts": ts.Format(time.RFC3339),
				}
			}
			if hasTel {
				ts := now.Add(-20 * time.Minute)
				if telFresh {
					ts = now
				}
				tHosts[host] = HostTelemetry{
					Host:         host,
					Source:       map[bool]string{true: "local_nic", false: "agent"}[isLocal],
					LastSeenAt:   ts.Format(time.RFC3339),
					CycleRxBytes: int64(rng.Intn(50)) * BytesPerGiB,
					CycleTxBytes: int64(rng.Intn(50)) * BytesPerGiB,
				}
			}
			if agentReg {
				tokHosts[host] = agentTokenRecord{Host: host, TokenSHA256: "deadbeef"}
			}
		}

		snap := BuildFleetMeterSnapshot(FleetMeterInput{
			Now:            now,
			Nodes:          nodes,
			BillingDoc:     BillingDoc{Version: 1, Hosts: bHosts},
			TelDoc:         TelemetryDoc{Version: 1, Hosts: tHosts},
			Usage:          usage,
			Status:         status,
			AgentTokensDoc: AgentTokenDoc{Version: 1, Hosts: tokHosts},
			Threshold:      85,
		})

		sum := snap.Summary
		if sum.ProviderMeterHosts+sum.NICMeterHosts+sum.UnmeteredHosts != sum.HostCount {
			t.Fatalf("iter %d: partition mismatch: %+v", iter, sum)
		}
		if sum.MeteredHosts != sum.ProviderMeterHosts+sum.NICMeterHosts {
			t.Fatalf("iter %d: metered mismatch: %+v", iter, sum)
		}

		var expectStale bool
		var expectRxBytes, expectTxBytes int64
		for _, k := range snap.Order {
			h := snap.Hosts[k]
			switch h.MeterKind {
			case MeterKindProvider:
				if h.HasDirectional || h.Status.HasDirectional || h.Status.EffectiveRxBytes != 0 || h.Status.EffectiveTxBytes != 0 || h.Status.DirectionalRxGB != nil || h.Status.DirectionalTxGB != nil {
					t.Fatalf("iter %d host %s: provider_meter leaked directional bytes: %+v", iter, k, h.Status)
				}
				if h.Stale {
					expectStale = true
				}
			case MeterKindNIC:
				if !h.HasDirectional || !h.Status.HasDirectional {
					t.Fatalf("iter %d host %s: nic_meter missing directional flag", iter, k)
				}
				expectRxBytes = SaturatingAdd(expectRxBytes, h.Status.EffectiveRxBytes)
				expectTxBytes = SaturatingAdd(expectTxBytes, h.Status.EffectiveTxBytes)
				if h.Stale {
					expectStale = true
				}
			case MeterKindUnmetered:
				if h.Stale || h.Status.BilledBytes != 0 || h.HasDirectional {
					t.Fatalf("iter %d host %s: unmetered violated invariants: %+v", iter, k, h)
				}
			default:
				t.Fatalf("iter %d host %s: invalid meter_kind %q", iter, k, h.MeterKind)
			}
		}

		if sum.MeterStale != expectStale || snap.Partial != expectStale {
			t.Fatalf("iter %d: stale mismatch got=%v/%v want=%v", iter, sum.MeterStale, snap.Partial, expectStale)
		}
		if sum.ThisCycleRxBytes != expectRxBytes || sum.ThisCycleTxBytes != expectTxBytes {
			t.Fatalf("iter %d: directional byte sum mismatch got=(%d,%d) want=(%d,%d)", iter, sum.ThisCycleRxBytes, sum.ThisCycleTxBytes, expectRxBytes, expectTxBytes)
		}
		if (sum.NICMeterHosts > 0) != sum.HasDirectional {
			t.Fatalf("iter %d: has_directional mismatch: %+v", iter, sum)
		}
		if sum.HasDirectional != (sum.DirectionalRxGB != nil && sum.DirectionalTxGB != nil) {
			t.Fatalf("iter %d: directional pointer mismatch: %+v", iter, sum)
		}
	}
}

func TestPBT_I23_AutoAnchorCalibrationAllDirections(t *testing.T) {
	t.Parallel()
	rng := rand.New(rand.NewSource(2323))
	dirs := []string{DirectionTxOnly, DirectionRxOnly, DirectionRxPlusTx, DirectionMaxRxTx, DirectionMinRxTx}
	now := time.Date(2026, 12, 27, 4, 0, 0, 0, time.UTC)

	for iter := 0; iter < 100; iter++ {
		dir := dirs[iter%len(dirs)]
		rx := int64(rng.Intn(80)) * (BytesPerGiB / 4)
		tx := int64(rng.Intn(80)) * (BytesPerGiB / 4)
		usedGB := 0.25 + rng.Float64()*200.0
		rule := HostBillingRule{
			Mode:           BillingModePackage,
			Direction:      dir,
			Currency:       "USD",
			Cycle:          DefaultCycleConfig(),
			PackageLimitGB: 512,
			AutoPause:      true,
		}
		rule.Calibration = autoAnchorCalibrationFromUsage(rule, rx, tx, usedGB, now)
		ev := EvaluateBilling(rule, rx, tx, false, false)
		if math.Abs(ev.BilledGB-usedGB) > 0.02 {
			t.Fatalf("iter %d dir=%s rx=%d tx=%d usedGB=%.3f: got BilledGB=%.3f (cal=%+v)", iter, dir, rx, tx, usedGB, ev.BilledGB, rule.Calibration)
		}
	}
}

func TestFleetMeterProxyOnlineRequiresEnabledNodes(t *testing.T) {
	now := time.Date(2026, 12, 27, 4, 0, 0, 0, time.UTC)
	ts := now.Format(time.RFC3339)

	orphanHost := "198.51.100.40"
	disabledHost := "198.51.100.41"
	healthyHost := "198.51.100.42"

	snap := BuildFleetMeterSnapshot(FleetMeterInput{
		Now: now,
		Nodes: []Node{
			{Name: "disabled-1", Host: disabledHost, Port: 443, Role: "exit", Type: "vless", Enabled: false},
			{Name: "healthy-1", Host: healthyHost, Port: 443, Role: "exit", Type: "vless", Enabled: true},
		},
		BillingDoc: BillingDoc{
			Version: 1,
			Hosts: map[string]HostBillingRule{
				orphanHost: {
					Mode:           BillingModePackage,
					Direction:      DirectionTxOnly,
					Currency:       "USD",
					Cycle:          DefaultCycleConfig(),
					PackageLimitGB: 100,
					AutoPause:      true,
				},
			},
		},
		TelDoc: TelemetryDoc{
			Version: 1,
			Hosts: map[string]HostTelemetry{
				orphanHost:   {Host: orphanHost, Source: "agent", LastSeenAt: ts},
				disabledHost: {Host: disabledHost, Source: "agent", LastSeenAt: ts},
			},
		},
		Status: map[string]any{
			"_ts":       ts,
			"healthy-1": map[string]any{"ok": true, "ms": 15},
		},
		Threshold: 85,
	})

	if snap.Hosts[orphanHost].ProxyOnline {
		t.Fatalf("expected 0-node host %s to have ProxyOnline=false", orphanHost)
	}
	if snap.Hosts[disabledHost].ProxyOnline {
		t.Fatalf("expected all-disabled host %s to have ProxyOnline=false", disabledHost)
	}
	if !snap.Hosts[healthyHost].ProxyOnline {
		t.Fatalf("expected enabled host %s to have ProxyOnline=true", healthyHost)
	}
	if snap.Summary.ProxyOnlineHosts != 1 {
		t.Fatalf("expected ProxyOnlineHosts=1, got %d", snap.Summary.ProxyOnlineHosts)
	}
}

func TestFleetMeterCanAttachAgentWithPresavedRuleAndLegacyPolicy(t *testing.T) {
	now := time.Date(2026, 12, 27, 4, 0, 0, 0, time.UTC)
	ts := now.Format(time.RFC3339)

	localHost := "198.51.100.10"
	ruleNoAgentHost := "203.0.113.21"
	ruleWithAgentHost := "203.0.113.22"
	providerHost := "203.0.113.23"
	legacyUnmeteredHost := "203.0.113.24"

	pkgRule := HostBillingRule{
		Mode:           BillingModePackage,
		Direction:      DirectionTxOnly,
		Currency:       "USD",
		Cycle:          DefaultCycleConfig(),
		PackageLimitGB: 500,
		AutoPause:      true,
	}

	snap := BuildFleetMeterSnapshot(FleetMeterInput{
		Now: now,
		Nodes: []Node{
			{Name: "local", Host: localHost, Port: 443, Role: "exit", Type: "vless", Local: true, Enabled: true},
			{Name: "rule-no-agent", Host: ruleNoAgentHost, Port: 443, Role: "exit", Type: "vless", Enabled: true},
			{Name: "rule-with-agent", Host: ruleWithAgentHost, Port: 443, Role: "exit", Type: "vless", Enabled: true},
			{Name: "provider", Host: providerHost, Port: 443, Role: "exit", Type: "vless", Enabled: true},
			{Name: "legacy", Host: legacyUnmeteredHost, Port: 443, Role: "exit", Type: "vless", Enabled: true},
		},
		BillingDoc: BillingDoc{
			Version: 1,
			Hosts: map[string]HostBillingRule{
				localHost:         pkgRule,
				ruleNoAgentHost:   pkgRule,
				ruleWithAgentHost: pkgRule,
			},
		},
		AgentTokensDoc: AgentTokenDoc{
			Version: 1,
			Hosts: map[string]agentTokenRecord{
				ruleWithAgentHost: {Host: ruleWithAgentHost, TokenSHA256: "deadbeef"},
			},
		},
		Usage: map[string]any{
			"_ts": ts,
			providerHost: map[string]any{
				"used": 12.5, "total": 500.0, "source": "tencent_api", "_ts": ts,
			},
		},
		Threshold: 85,
	})

	if snap.Hosts[localHost].CanAttachAgent {
		t.Fatalf("local host must never set CanAttachAgent=true")
	}
	if !snap.Hosts[ruleNoAgentHost].CanAttachAgent {
		t.Fatalf("remote host with pre-saved rule and no agent token must set CanAttachAgent=true")
	}
	if snap.Hosts[ruleNoAgentHost].MeterKind != MeterKindNIC {
		t.Fatalf("expected nic_meter for ruleNoAgentHost, got %q", snap.Hosts[ruleNoAgentHost].MeterKind)
	}
	if snap.Hosts[ruleWithAgentHost].CanAttachAgent {
		t.Fatalf("remote host with registered agent token must set CanAttachAgent=false")
	}
	if snap.Hosts[providerHost].CanAttachAgent {
		t.Fatalf("provider_meter host without rule must set CanAttachAgent=false")
	}

	legacy := snap.Hosts[legacyUnmeteredHost]
	if legacy.MeterKind != MeterKindUnmetered || !legacy.CanAttachAgent || legacy.Stale || legacy.MeterOnline {
		t.Fatalf("legacy unmetered host invariants broken: %+v", legacy)
	}
}

func TestBuildFleetMeterSnapshotMixedFleetDocHydration(t *testing.T) {
	now := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	host := "198.51.100.88"
	fleetDoc := FleetStateDoc{
		Version: 1,
		Hosts: map[string]FleetStateHost{
			host: {
				Billing: &HostBillingRule{
					Mode: BillingModePackage, Direction: DirectionTxOnly, Currency: "USD",
					Cycle: DefaultCycleConfig(), PackageLimitGB: 100, AutoPause: true,
				},
				Telemetry: &HostTelemetry{
					Host: host, Source: "agent", LastSeq: 2, CycleTxBytes: 5 * BytesPerGiB,
					LastSeenAt: now.Format(time.RFC3339), SingBoxActive: true,
				},
			},
		},
	}
	nodes := []Node{{Name: "mix", Host: host, Port: 443, Role: "exit", Type: "vless", Enabled: true}}

	// Case 1: explicit BillingDoc must NOT suppress TelDoc hydration from FleetDoc.
	s1 := BuildFleetMeterSnapshot(FleetMeterInput{
		Now:        now,
		Nodes:      nodes,
		FleetDoc:   &fleetDoc,
		BillingDoc: BillingDoc{Version: 1, Hosts: map[string]HostBillingRule{host: *fleetDoc.Hosts[host].Billing}},
	})
	if !s1.Hosts[host].MeterOnline || s1.Hosts[host].Status.EffectiveTxBytes != 5*BytesPerGiB {
		t.Fatalf("explicit BillingDoc suppressed TelDoc hydration: %+v", s1.Hosts[host])
	}

	// Case 2: explicit TelDoc must NOT suppress BillingDoc hydration from FleetDoc.
	s2 := BuildFleetMeterSnapshot(FleetMeterInput{
		Now:      now,
		Nodes:    nodes,
		FleetDoc: &fleetDoc,
		TelDoc:   TelemetryDoc{Version: 1, Hosts: map[string]HostTelemetry{host: *fleetDoc.Hosts[host].Telemetry}},
	})
	if s2.Hosts[host].Rule.PackageLimitGB != 100 {
		t.Fatalf("explicit TelDoc suppressed BillingDoc hydration: %+v", s2.Hosts[host])
	}

	// Case 3: explicit empty map {} must override FleetDoc (not be replaced).
	s3 := BuildFleetMeterSnapshot(FleetMeterInput{
		Now:        now,
		Nodes:      nodes,
		FleetDoc:   &fleetDoc,
		BillingDoc: BillingDoc{Version: 1, Hosts: map[string]HostBillingRule{}},
	})
	if s3.Hosts[host].RuleConfigured {
		t.Fatalf("explicit empty BillingDoc.Hosts map was overwritten by FleetDoc: %+v", s3.Hosts[host])
	}
}
