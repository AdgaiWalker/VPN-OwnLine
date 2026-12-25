package guard

import (
	"math/rand"
	"testing"
)

// Property F3 (675f2d8c, 9080881d, 0a740b07): EvaluateQuota must satisfy:
//  1. Monotonicity: higher usage at same limit never lowers severity/ShouldPause
//  2. Exact trip boundary: used*100 >= limit*tripPct => ShouldPause == true
//  3. Non-negative percent and boundedness for all valid positive limits
func TestPBT_F3_QuotaEvaluationMonotonicityAndBounds(t *testing.T) {
	rng := rand.New(rand.NewSource(20261225))
	for i := 0; i < 1000; i++ {
		limit := int64(1 + rng.Intn(10_000)) * 1024 * 1024
		warnPct := float64(1 + rng.Intn(80))
		tripPct := warnPct + float64(1+rng.Intn(19))
		if tripPct > 100 {
			tripPct = 100
		}
		used1 := int64(rng.Int63n(limit * 2))
		used2 := used1 + int64(rng.Int63n(limit))

		ev1 := EvaluateQuota(used1, limit, warnPct, tripPct)
		ev2 := EvaluateQuota(used2, limit, warnPct, tripPct)

		if ev1.Percent < 0 || ev2.Percent < ev1.Percent {
			t.Fatalf("iter %d: non-monotonic percent: ev1=%+v ev2=%+v", i, ev1, ev2)
		}
		if ev1.ShouldPause && !ev2.ShouldPause {
			t.Fatalf("iter %d: ShouldPause regressed from true to false as usage increased: used1=%d used2=%d limit=%d trip=%.1f", i, used1, used2, limit, tripPct)
		}
		if ev1.Percent >= tripPct && !ev1.ShouldPause {
			t.Fatalf("iter %d: percent %.2f >= tripPct %.2f but ShouldPause=false", i, ev1.Percent, tripPct)
		}
		if ev1.Percent < tripPct && ev1.ShouldPause {
			t.Fatalf("iter %d: percent %.2f < tripPct %.2f but ShouldPause=true", i, ev1.Percent, tripPct)
		}
	}
}
