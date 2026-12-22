package sshkit

import (
	"context"
	"testing"
	"time"
)

func TestVerifyDeliveryWithRetrySucceedsAfterTransientTLS(t *testing.T) {
	calls := 0
	ev := verifyDeliveryWithRetry(context.Background(), func(context.Context) PanelEvidence {
		calls++
		if calls < 3 {
			return PanelEvidence{}
		}
		return PanelEvidence{HTTPS: true, Login: true, Subscription: true, RequiresChange: true}
	}, 2*time.Second, 10*time.Millisecond)
	if calls != 3 || !ev.Verified() || !ev.RequiresChange {
		t.Fatalf("expected success on attempt 3, got calls=%d ev=%+v", calls, ev)
	}
}

func TestVerifyDeliveryWithRetryPreservesPartialAndCancels(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	calls := 0
	ev := verifyDeliveryWithRetry(ctx, func(context.Context) PanelEvidence {
		calls++
		cancel()
		return PanelEvidence{HTTPS: true, Login: true}
	}, 5*time.Second, time.Second)
	if calls != 1 || !ev.HTTPS || !ev.Login || ev.Subscription {
		t.Fatalf("expected single cancelled attempt preserving partial evidence, got calls=%d ev=%+v", calls, ev)
	}
}
