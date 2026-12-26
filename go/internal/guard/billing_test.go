package guard

import (
	"math/rand"
	"testing"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/core"
)

func TestEvaluateBillingModesAndHysteresis(t *testing.T) {
	gib := core.BytesPerGiB

	// 1. Unlimited never trips.
	uRule := core.DefaultBillingRule()
	uEv := EvaluateBilling(uRule, 500*gib, 500*gib, false, false)
	if uEv.State != "ok" || uEv.ShouldPause || uEv.RemainingAllowanceBytes != -1 {
		t.Fatalf("unlimited unexpectedly tripped: %+v", uEv)
	}

	// 2. Prepaid balance with free tier + min_balance_stop.
	pRule := core.HostBillingRule{
		Mode:           core.BillingModePrepaid,
		Direction:      core.DirectionTxOnly,
		Currency:       "USD",
		Cycle:          core.DefaultCycleConfig(),
		BalanceAnchor:  core.BalanceAnchor{Amount: 2.0},
		FreeTierGB:     1.0,
		UnitPricePerGB: 0.10,
		MinBalanceStop: 1.0, // spendable = $1.00 => 10 GB billable + 1 GB free = 11 GB total
		WarnPct:        80,
		TripPct:        95,
		AutoPause:      true,
	}
	// At 6 GiB TX => 5 GiB billable = $0.50 spent, $1.50 left (50% of spendable) => ok, 5 GiB allowance left.
	ev1 := EvaluateBilling(pRule, 0, 6*gib, false, false)
	if ev1.State != "ok" || ev1.ShouldPause || ev1.RemainingAllowanceBytes < 4*gib || ev1.RemainingAllowanceBytes > 6*gib {
		t.Fatalf("unexpected prepaid mid-usage eval: %+v", ev1)
	}
	// At 11 GiB TX => 10 GiB billable = $1.00 spent, $1.00 left <= min_balance_stop => tripped!
	ev2 := EvaluateBilling(pRule, 0, 11*gib, false, false)
	if ev2.State != "tripped" || !ev2.ShouldPause || ev2.Reason != "low_balance" || ev2.RemainingAllowanceBytes != 0 {
		t.Fatalf("expected prepaid low_balance trip: %+v", ev2)
	}
	// Hysteresis: if currentlyPaused and still at 9.5 GiB (85% >= warn 80%), stay tripped.
	evHys := EvaluateBilling(pRule, 0, int64(9.5*float64(gib)), true, false)
	if evHys.State != "tripped" || !evHys.ShouldPause {
		t.Fatalf("expected hysteresis to stay tripped in warning zone: %+v", evHys)
	}

	// 3. Manual pause overrides unlimited.
	mEv := EvaluateBilling(uRule, 0, 0, false, true)
	if mEv.State != "tripped" || !mEv.ShouldPause || mEv.Reason != "manual_pause" {
		t.Fatalf("manual pause must trip immediately: %+v", mEv)
	}
}

func TestPBT_EvaluateBillingMonotonicityAndAllowance(t *testing.T) {
	rng := rand.New(rand.NewSource(20261226))
	dirs := []string{core.DirectionTxOnly, core.DirectionRxOnly, core.DirectionRxPlusTx, core.DirectionMaxRxTx, core.DirectionMinRxTx}
	modes := []string{core.BillingModePackage, core.BillingModePrepaid}

	for i := 0; i < 600; i++ {
		mode := modes[rng.Intn(len(modes))]
		dir := dirs[rng.Intn(len(dirs))]
		rule := core.HostBillingRule{
			Mode:             mode,
			Direction:        dir,
			Currency:         "USD",
			Cycle:            core.DefaultCycleConfig(),
			PackageLimitGB:   float64(10 + rng.Intn(500)),
			BalanceAnchor:    core.BalanceAnchor{Amount: float64(5 + rng.Intn(50))},
			FreeTierGB:       float64(rng.Intn(5)),
			UnitPricePerGB:   0.05 + rng.Float64()*0.30,
			MinBalanceStop:   1.0,
			MonthlyBudgetCap: float64(rng.Intn(30)),
			WarnPct:          75,
			TripPct:          90,
			AutoPause:        true,
		}
		rx1 := rng.Int63n(200 * core.BytesPerGiB)
		tx1 := rng.Int63n(200 * core.BytesPerGiB)
		rx2 := rx1 + rng.Int63n(50*core.BytesPerGiB)
		tx2 := tx1 + rng.Int63n(50*core.BytesPerGiB)

		e1 := EvaluateBilling(rule, rx1, tx1, false, false)
		e2 := EvaluateBilling(rule, rx2, tx2, false, false)
		if mode == core.BillingModePrepaid {
			if want := core.ComputePrepaidCycleCost(rule, rx1, tx1); e1.CycleCost != want {
				t.Fatalf("iter %d: EvaluateBilling CycleCost=%v != ComputePrepaidCycleCost=%v", i, e1.CycleCost, want)
			}
			if want := core.ComputePrepaidCycleCost(rule, rx2, tx2); e2.CycleCost != want {
				t.Fatalf("iter %d: EvaluateBilling CycleCost=%v != ComputePrepaidCycleCost=%v", i, e2.CycleCost, want)
			}
		}
		if e1.ShouldPause && !e2.ShouldPause {
			t.Fatalf("iter %d (%s/%s): ShouldPause regressed as traffic increased: e1=%+v e2=%+v", i, mode, dir, e1, e2)
		}
		if e1.RemainingAllowanceBytes >= 0 && e2.RemainingAllowanceBytes > e1.RemainingAllowanceBytes {
			t.Fatalf("iter %d (%s/%s): RemainingAllowanceBytes grew as traffic increased: %d -> %d", i, mode, dir, e1.RemainingAllowanceBytes, e2.RemainingAllowanceBytes)
		}
	}
}
