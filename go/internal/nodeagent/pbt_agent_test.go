package nodeagent

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/core"
)

func TestPBT_P10_NewHTTPClientPreservesSystemCAPoolAndTLS(t *testing.T) {
	rng := rand.New(rand.NewSource(2026122910))
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	validPEM := string(pem.EncodeToMemory(&pem.Block{
		Type:  "CERTIFICATE",
		Bytes: srv.Certificate().Raw,
	}))
	garbagePEMs := []string{
		"",
		"   \n",
		"not-a-cert",
		"-----BEGIN CERTIFICATE-----\nAAAA\n-----END CERTIFICATE-----\n",
	}

	for iter := 0; iter < 40; iter++ {
		useValid := rng.Intn(2) == 0
		var inputPEM string
		if useValid {
			noise := garbagePEMs[rng.Intn(len(garbagePEMs))]
			if rng.Intn(2) == 0 {
				inputPEM = validPEM + "\n" + noise
			} else {
				inputPEM = noise + "\n" + validPEM
			}
		} else {
			inputPEM = garbagePEMs[rng.Intn(len(garbagePEMs))]
		}
		cli, cerr := NewHTTPClient(inputPEM, 5*time.Second)
		if useValid {
			if cerr != nil {
				t.Fatalf("iter %d: valid custom CA returned error: %v", iter, cerr)
			}
		} else {
			if strings.TrimSpace(inputPEM) != "" && cerr == nil {
				t.Fatalf("iter %d: invalid non-empty PEM %q must return error", iter, inputPEM)
			}
			continue
		}
		tr, ok := cli.Transport.(*http.Transport)
		if !ok || tr.TLSClientConfig == nil {
			t.Fatalf("iter %d: expected TLS transport", iter)
		}
		if tr.TLSClientConfig.InsecureSkipVerify {
			t.Fatalf("iter %d: InsecureSkipVerify must never be enabled", iter)
		}
		if tr.TLSClientConfig.MinVersion < tls.VersionTLS12 {
			t.Fatalf("iter %d: MinVersion dropped below TLS 1.2", iter)
		}
		if useValid {
			resp, err := cli.Get(srv.URL)
			if err != nil {
				t.Fatalf("iter %d: valid custom CA rejected: %v", iter, err)
			}
			_ = resp.Body.Close()
			if tr.TLSClientConfig.RootCAs == nil {
				t.Fatalf("iter %d: expected non-nil RootCAs", iter)
			}
			pool := tr.TLSClientConfig.RootCAs
			if _, err := srv.Certificate().Verify(x509.VerifyOptions{Roots: pool}); err != nil {
				t.Fatalf("iter %d: cert failed pool verify: %v", iter, err)
			}
		}
	}
}

type faultService struct {
	mu      sync.Mutex
	active  bool
	paused  bool
	failErr error
}

func (f *faultService) IsActive(context.Context) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.active
}

func (f *faultService) IsPaused() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.paused
}

func (f *faultService) SetPaused(_ context.Context, paused bool, _ string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failErr != nil {
		return f.failErr
	}
	f.paused = paused
	f.active = !paused
	return nil
}

func (f *faultService) ConfigSHA256() string { return "pbt-sha" }

func TestPBT_P17_TickOnceFaultInjectionAndStateLossRecovery(t *testing.T) {
	rng := rand.New(rand.NewSource(2026122917))

	var (
		mu             sync.Mutex
		masterOnline   = true
		masterLastSeq  uint64
		totalRx, totalTx int64
		desiredService = ServiceStateRunning
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if !masterOnline {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		var req HeartbeatRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		deduped := false
		if req.Seq > 0 && req.Seq <= masterLastSeq {
			deduped = true
		} else {
			masterLastSeq = req.Seq
			totalRx += req.RxDeltaBytes
			totalTx += req.TxDeltaBytes
		}
		_ = json.NewEncoder(w).Encode(HeartbeatResponse{
			OK:             true,
			AckedSeq:       masterLastSeq,
			Deduped:        deduped,
			HeartbeatSec:   60,
			DesiredService: desiredService,
			PauseReason:    "low_balance",
			LocalGuard: &LocalGuardPolicy{
				Enabled:                 true,
				Direction:               core.DirectionTxOnly,
				RemainingAllowanceBytes: 500,
			},
		})
	}))
	defer srv.Close()

	statePath := filepath.Join(t.TempDir(), "agent-state.json")
	rxCur, txCur := uint64(0), uint64(0)
	sampler := &fakeSampler{
		bootID:   "boot-1",
		uptime:   100,
		counters: map[string]core.NetCounter{"eth0": {RxBytes: rxCur, TxBytes: txCur}},
	}
	svc := &faultService{active: true}
	ag := &Agent{
		Config: Config{
			MasterURL:            srv.URL,
			Host:                 "203.0.113.5",
			AgentToken:           "0123456789abcdef0123456789abcdef",
			StatePath:            statePath,
			HeartbeatIntervalSec: 60,
		},
		Sampler:    sampler,
		Service:    svc,
		HTTPClient: srv.Client(),
		Version:    "v1.5.8",
	}

	// Scenario 1: SetPaused failure must never be swallowed during online pause command.
	mu.Lock()
	desiredService = ServiceStatePaused
	mu.Unlock()
	svc.failErr = errors.New("systemd stop denied")
	res := ag.TickOnce(context.Background())
	if res.OK || !strings.Contains(res.Error, "systemd stop denied") {
		t.Fatalf("expected SetPaused failure propagated, got %+v", res)
	}
	st, _ := LoadState(statePath)
	if !strings.Contains(st.LastError, "systemd stop denied") {
		t.Fatalf("expected LastError recorded after SetPaused failure, got %q", st.LastError)
	}

	// Scenario 2: SetPaused failure during offline local guard must NOT claim OfflineGuardTripped=true.
	mu.Lock()
	masterOnline = false
	mu.Unlock()
	rxCur += 100
	txCur += 1000
	sampler.counters["eth0"] = core.NetCounter{RxBytes: rxCur, TxBytes: txCur}
	res = ag.TickOnce(context.Background())
	if res.OfflineGuardTrip {
		t.Fatalf("offline guard falsely reported tripped when SetPaused failed: %+v", res)
	}
	st, _ = LoadState(statePath)
	if st.OfflineGuardTripped {
		t.Fatalf("persisted OfflineGuardTripped must be false when SetPaused failed")
	}

	// Scenario 3: State-file loss with pending traffic behind master's LastSeq must NOT drop tick-1 bytes.
	svc.failErr = nil
	mu.Lock()
	masterOnline = true
	desiredService = ServiceStateRunning
	masterLastSeq = 10
	prevRx, prevTx := totalRx, totalTx
	mu.Unlock()

	lostDeltaRx := int64(200 + rng.Intn(300))
	lostDeltaTx := int64(400 + rng.Intn(500))
	// Simulate brand-new empty state file while NIC already advanced.
	_ = SaveState(statePath, PersistedState{
		NextSeq:        1,
		PendingRxBytes: lostDeltaRx,
		PendingTxBytes: lostDeltaTx,
	})
	catchupRes := ag.TickOnce(context.Background())
	if !catchupRes.OK || !catchupRes.Deduped {
		t.Fatalf("expected deduped catch-up response, got %+v", catchupRes)
	}
	if catchupRes.PendingRxBytes != lostDeltaRx || catchupRes.PendingTxBytes != lostDeltaTx {
		t.Fatalf("tick-1 bytes dropped on dedup catch-up: got rx=%d tx=%d want rx=%d tx=%d",
			catchupRes.PendingRxBytes, catchupRes.PendingTxBytes, lostDeltaRx, lostDeltaTx)
	}
	flushRes := ag.TickOnce(context.Background())
	if !flushRes.OK || flushRes.Deduped {
		t.Fatalf("expected flush tick to succeed non-deduped, got %+v", flushRes)
	}
	mu.Lock()
	gotRx, gotTx := totalRx-prevRx, totalTx-prevTx
	mu.Unlock()
	if gotRx != lostDeltaRx || gotTx != lostDeltaTx {
		t.Fatalf("master did not receive preserved bytes after catch-up: got rx=%d tx=%d want rx=%d tx=%d",
			gotRx, gotTx, lostDeltaRx, lostDeltaTx)
	}
}
