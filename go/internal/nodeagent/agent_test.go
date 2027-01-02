package nodeagent

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/contracts"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/core"
)

type fakeSampler struct {
	mu       sync.Mutex
	bootID   string
	uptime   int64
	counters map[string]core.NetCounter
}

func (f *fakeSampler) Sample() (string, int64, map[string]core.NetCounter) {
	f.mu.Lock()
	defer f.mu.Unlock()
	cp := make(map[string]core.NetCounter, len(f.counters))
	for k, v := range f.counters {
		cp[k] = v
	}
	return f.bootID, f.uptime, cp
}

type fakeService struct {
	mu     sync.Mutex
	active bool
	paused bool
	reason string
}

func (f *fakeService) IsActive(context.Context) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.active
}

func (f *fakeService) IsPaused() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.paused
}

func (f *fakeService) SetPaused(_ context.Context, paused bool, reason string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.paused = paused
	f.active = !paused
	f.reason = reason
	return nil
}

func (f *fakeService) ConfigSHA256() string { return "abc123" }

func TestAgentTickHeartbeatPauseAndOfflineFallback(t *testing.T) {
	var (
		mu             sync.Mutex
		masterOnline   = true
		desiredService = ServiceStateRunning
		allowBytes     int64 = 1000
		received       []HeartbeatRequest
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		online := masterOnline
		desired := desiredService
		allow := allowBytes
		mu.Unlock()
		if !online {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		if r.Header.Get("Authorization") != "Bearer 0123456789abcdef0123456789abcdef" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		var req HeartbeatRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		mu.Lock()
		received = append(received, req)
		mu.Unlock()
		_ = json.NewEncoder(w).Encode(HeartbeatResponse{
			OK:             true,
			AckedSeq:       req.Seq,
			HeartbeatSec:   60,
			DesiredService: desired,
			PauseReason:    "low_balance",
			LocalGuard: &LocalGuardPolicy{
				Enabled:                 true,
				Direction:               core.DirectionTxOnly,
				RemainingAllowanceBytes: allow,
			},
		})
	}))
	defer srv.Close()

	statePath := filepath.Join(t.TempDir(), "agent-state.json")
	sampler := &fakeSampler{
		bootID:   "boot-1",
		uptime:   120,
		counters: map[string]core.NetCounter{"eth0": {RxBytes: 5000, TxBytes: 10000}},
	}
	svc := &fakeService{active: true}
	ag := &Agent{
		Config: Config{
			MasterURL:            srv.URL,
			Host:                 "198.51.100.20",
			AgentToken:           "0123456789abcdef0123456789abcdef",
			StatePath:            statePath,
			HeartbeatIntervalSec: 60,
		},
		Version:    "v1.3.15",
		Sampler:    sampler,
		Service:    svc,
		HTTPClient: srv.Client(),
	}

	// Tick 1: baseline establishes counters (0 delta), receives local guard allowance = 1000 bytes.
	r1 := ag.TickOnce(context.Background())
	if !r1.OK || r1.AckedSeq != 1 || svc.IsPaused() {
		t.Fatalf("unexpected tick 1: %+v paused=%v", r1, svc.IsPaused())
	}

	// Master goes offline and node transfers +1200 TX bytes (> 1000 allowance): offline guard must trip!
	mu.Lock()
	masterOnline = false
	mu.Unlock()
	sampler.mu.Lock()
	sampler.counters["eth0"] = core.NetCounter{RxBytes: 5100, TxBytes: 11200}
	sampler.mu.Unlock()

	r2 := ag.TickOnce(context.Background())
	if r2.OK || !r2.OfflineGuardTrip || !svc.IsPaused() || r2.PendingTxBytes != 1200 {
		t.Fatalf("offline local guard must trip and keep pending spool: %+v paused=%v", r2, svc.IsPaused())
	}

	// Master comes back online after topup (desired=running): pending 1200 bytes flush cleanly and service resumes.
	mu.Lock()
	masterOnline = true
	desiredService = ServiceStateRunning
	allowBytes = 50000
	mu.Unlock()
	r3 := ag.TickOnce(context.Background())
	if !r3.OK || r3.PendingTxBytes != 0 || svc.IsPaused() {
		t.Fatalf("expected recovery flush and service resume: %+v paused=%v", r3, svc.IsPaused())
	}
	mu.Lock()
	defer mu.Unlock()
	if len(received) != 2 || received[1].TxDeltaBytes != 1200 || received[1].Seq != 2 {
		t.Fatalf("expected spooled 1200 bytes delivered on seq 2, got %+v", received)
	}
}

func TestNewHTTPClientAppendsCustomCAToSystemPool(t *testing.T) {
	if _, err := NewHTTPClient("not-a-valid-pem", time.Second); err == nil || !strings.Contains(err.Error(), "invalid master_ca_cert_pem") {
		t.Fatalf("expected invalid master_ca_cert_pem error, got %v", err)
	}

	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw})
	cli, err := NewHTTPClient(string(certPEM), 5*time.Second)
	if err != nil {
		t.Fatalf("NewHTTPClient failed: %v", err)
	}
	resp, err := cli.Get(srv.URL)
	if err != nil {
		t.Fatalf("GET with appended custom CA failed: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200, got %d", resp.StatusCode)
	}

	if sysPool, serr := x509.SystemCertPool(); serr == nil && sysPool != nil {
		onlyCustom := x509.NewCertPool()
		if !onlyCustom.AppendCertsFromPEM(certPEM) {
			t.Fatal("failed building onlyCustom cert pool")
		}
		tr, ok := cli.Transport.(*http.Transport)
		if !ok || tr.TLSClientConfig == nil || tr.TLSClientConfig.RootCAs == nil {
			t.Fatalf("expected TLSClientConfig.RootCAs on transport, got %#v", cli.Transport)
		}
		var _ *tls.Config = tr.TLSClientConfig
		if tr.TLSClientConfig.RootCAs.Equal(onlyCustom) {
			t.Fatal("NewHTTPClient must preserve system cert pool rather than replacing it with only custom CA")
		}
	}
}

func TestAgentCarriesAndClearsLastErrorAndOfflineGuardTripped(t *testing.T) {
	var (
		mu       sync.Mutex
		failNext = true
		seen     []HeartbeatRequest
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		shouldFail := failNext
		mu.Unlock()
		if shouldFail {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		var req HeartbeatRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		mu.Lock()
		seen = append(seen, req)
		mu.Unlock()
		_ = json.NewEncoder(w).Encode(HeartbeatResponse{
			OK:             true,
			AckedSeq:       req.Seq,
			HeartbeatSec:   60,
			DesiredService: ServiceStateRunning,
		})
	}))
	defer srv.Close()

	statePath := filepath.Join(t.TempDir(), "agent-state.json")
	if err := SaveState(statePath, PersistedState{
		NextSeq: 1,
		LocalGuard: &LocalGuardPolicy{
			Enabled:                 true,
			Direction:               core.DirectionTxOnly,
			RemainingAllowanceBytes: 100,
		},
	}); err != nil {
		t.Fatal(err)
	}
	sampler := &fakeSampler{
		bootID:   "boot-err",
		uptime:   30,
		counters: map[string]core.NetCounter{"eth0": {RxBytes: 1000, TxBytes: 1000}},
	}
	svc := &fakeService{active: true}
	ag := &Agent{
		Config: Config{
			MasterURL:            srv.URL,
			Host:                 "198.51.100.30",
			AgentToken:           "0123456789abcdef0123456789abcdef",
			StatePath:            statePath,
			HeartbeatIntervalSec: 60,
		},
		Version:    contracts.Version,
		Sampler:    sampler,
		Service:    svc,
		HTTPClient: srv.Client(),
	}

	// First tick establishes counter baseline and fails with 502; second tick exceeds allowance -> offline guard trips.
	_ = ag.TickOnce(context.Background())
	sampler.mu.Lock()
	sampler.counters["eth0"] = core.NetCounter{RxBytes: 1000, TxBytes: 1200}
	sampler.mu.Unlock()
	rFail := ag.TickOnce(context.Background())
	if rFail.OK || !rFail.OfflineGuardTrip {
		t.Fatalf("expected failed tick with offline guard trip, got %+v", rFail)
	}
	stAfterFail, err := LoadState(statePath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stAfterFail.LastError, "502") || !stAfterFail.OfflineGuardTripped {
		t.Fatalf("expected persisted last_error & offline_guard_tripped, got %+v", stAfterFail)
	}

	// Master recovers: agent sends persisted last_error & offline_guard_tripped, then clears them on ack.
	mu.Lock()
	failNext = false
	mu.Unlock()
	rOK := ag.TickOnce(context.Background())
	if !rOK.OK {
		t.Fatalf("expected recovered tick ok, got %+v", rOK)
	}
	mu.Lock()
	if len(seen) != 1 || !strings.Contains(seen[0].LastError, "502") || !seen[0].OfflineGuardTripped {
		mu.Unlock()
		t.Fatalf("expected recovered heartbeat to carry last_error and offline_guard_tripped, got %+v", seen)
	}
	mu.Unlock()

	stAfterOK, err := LoadState(statePath)
	if err != nil {
		t.Fatal(err)
	}
	if stAfterOK.LastError != "" || stAfterOK.OfflineGuardTripped {
		t.Fatalf("expected last_error & offline_guard_tripped cleared after ack, got %+v", stAfterOK)
	}
}
