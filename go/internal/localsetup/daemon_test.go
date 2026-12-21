package localsetup

import (
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func TestProbeRequiresExactLoopbackAndRejectsRedirect(t *testing.T) {
	var leak, probes atomic.Int32
	sink := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { leak.Add(1) }))
	defer sink.Close()
	var redirect atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		probes.Add(1)
		if r.URL.Path != "/api/status" {
			t.Error("unexpected path")
		}
		if redirect.Load() {
			http.Redirect(w, r, sink.URL, http.StatusFound)
			return
		}
		w.WriteHeader(200)
	}))
	defer srv.Close()
	state := StateInfo{Origin: srv.URL, Port: srv.Listener.Addr().(*net.TCPAddr).Port, Token: "fixture"}
	path := filepath.Join(t.TempDir(), "state.json")
	probe := func(st StateInfo) *StateInfo {
		t.Helper()
		data, _ := json.Marshal(st)
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
		return ProbeRunningDaemon(path)
	}
	if probe(state) == nil {
		t.Fatal("healthy local origin not recognized")
	}
	redirect.Store(true)
	if probe(state) != nil || leak.Load() != 0 {
		t.Fatal("followed unsafe redirect")
	}
	for _, v := range []string{strings.Replace(state.Origin, "://", "://user@", 1), state.Origin + "/", state.Origin + "/fake", state.Origin + "?x", state.Origin + "#x", state.Origin + "?", strings.Replace(state.Origin, "127.0.0.1", "localhost", 1)} {
		bad := state
		bad.Origin = v
		if probe(bad) != nil {
			t.Fatal("accepted noncanonical origin")
		}
	}
	state.Port++
	if probe(state) != nil || probes.Load() != 2 || leak.Load() != 0 {
		t.Fatal("malformed origin made a request")
	}
}
