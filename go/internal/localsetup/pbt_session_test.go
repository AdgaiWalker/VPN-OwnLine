package localsetup

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/sshkit"
)

type diagRecord struct {
	Event  string         `json:"event"`
	Detail map[string]any `json:"detail"`
}

func readDiagRecords(t *testing.T, path string) ([]byte, []diagRecord) {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("diag file unreadable immediately after terminal status: %v", err)
	}
	var out []diagRecord
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var rec diagRecord
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			t.Fatalf("invalid jsonl record %q: %v", line, err)
		}
		out = append(out, rec)
	}
	return raw, out
}

func assertNoDiagSecrets(t *testing.T, trial int, raw []byte, secrets []string) {
	t.Helper()
	content := string(raw)
	for _, secret := range secrets {
		if secret != "" && strings.Contains(content, secret) {
			t.Fatalf("trial %d: diag.jsonl leaked sensitive marker %q in:\n%s", trial, secret, content)
		}
	}
}

func hasInstallDone(records []diagRecord, wantState, wantCode string, wantReverified bool) bool {
	for _, rec := range records {
		if rec.Event != "install_done" {
			continue
		}
		if rec.Detail["state"] != wantState {
			continue
		}
		if wantCode != "" && rec.Detail["code"] != wantCode {
			continue
		}
		if wantReverified && rec.Detail["reverified"] != true {
			continue
		}
		return true
	}
	return false
}

func checkAndStartPBT(t *testing.T, sess *Session) {
	t.Helper()
	res, err := sess.Check(context.Background(), sshkit.Target{
		Host:        "203.0.113.10",
		Port:        22,
		Username:    "ubuntu",
		Fingerprint: "SHA256:PBT-HOST-FP",
	}, sshkit.Credentials{Password: "ssh-pw-canary"}, false)
	if err != nil {
		t.Fatalf("Check failed: %v", err)
	}
	tok, _ := res["check_token"].(string)
	if tok == "" {
		t.Fatalf("missing check_token in %+v", res)
	}
	if err := sess.Start(tok); err != nil {
		t.Fatalf("Start failed: %v", err)
	}
}

func pollUntilTerminal(sess *Session, diagPath string, allowed map[string]bool) (map[string]any, []byte, []diagRecord) {
	for {
		st := sess.Status()
		state, _ := st["state"].(string)
		if allowed[state] {
			raw, err := os.ReadFile(diagPath)
			if err != nil {
				return st, nil, nil
			}
			var recs []diagRecord
			for _, line := range strings.Split(string(raw), "\n") {
				line = strings.TrimSpace(line)
				if line == "" {
					continue
				}
				var rec diagRecord
				if json.Unmarshal([]byte(line), &rec) == nil {
					recs = append(recs, rec)
				}
			}
			return st, raw, recs
		}
		runtime.Gosched()
	}
}

func TestPBTSessionInstallDoneHappensBeforeAndNoSecretLeak(t *testing.T) {
	const trials = 60
	rng := rand.New(rand.NewPCG(0x5EED2026, 0x10CA15E7))

	var readyMap sync.Map
	var pwMap sync.Map
	panel := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/password/state":
			u, p, ok := r.BasicAuth()
			if !ok || u != "admin" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			tokAny, _ := pwMap.Load(p)
			tok, _ := tokAny.(string)
			rdy, _ := readyMap.Load(tok)
			if rdy != true {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"ok":true,"required":true}`))
		case r.URL.Path == "/change-password":
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte(`<!doctype html><html><body>change</body></html>`))
		case strings.HasPrefix(r.URL.Path, "/s/") && strings.HasSuffix(r.URL.Path, "/shadowrocket"):
			parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/s/"), "/")
			if len(parts) == 2 {
				if rdy, _ := readyMap.Load(parts[0]); rdy == true {
					_, _ = w.Write([]byte(base64.StdEncoding.EncodeToString([]byte("vless://11111111-1111-1111-1111-111111111111@203.0.113.10:443#pbt\n"))))
					return
				}
			}
			w.WriteHeader(http.StatusServiceUnavailable)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer panel.Close()

	// Build balanced shuffled outcomes covering all 5 scenarios.
	type outcomeKind int
	const (
		outSuccess outcomeKind = iota
		outError
		outCancel
		outUnverified
		outReverifyRecovery
	)
	outcomes := make([]outcomeKind, trials)
	for i := 0; i < trials; i++ {
		outcomes[i] = outcomeKind(i % 5)
	}
	rng.Shuffle(len(outcomes), func(i, j int) {
		outcomes[i], outcomes[j] = outcomes[j], outcomes[i]
	})

	tmpRoot := t.TempDir()
	terminalStates := map[string]bool{"done": true, "attention": true}
	doneOnly := map[string]bool{"done": true}

	for trial, kind := range outcomes {
		diagPath := filepath.Join(tmpRoot, fmt.Sprintf("trial-%03d", trial), "diag.jsonl")
		pw := fmt.Sprintf("PW_CANARY_%03d_%08x", trial, rng.Uint32())
		subTok := fmt.Sprintf("%08x%08x", uint32(trial+1), rng.Uint32())
		joinTok := fmt.Sprintf("JOINTOK%03d%08x", trial, rng.Uint32())
		keyBody := fmt.Sprintf("KEYBODY_%03d_%08x", trial, rng.Uint32())
		privKey := "-----BEGIN OPENSSH PRIVATE KEY-----\n" + keyBody + "\n-----END OPENSSH PRIVATE KEY-----"
		subURL := panel.URL + "/s/" + subTok + "/shadowrocket"
		secrets := []string{pw, subTok, joinTok, keyBody, "BEGIN OPENSSH PRIVATE KEY", subURL, "ssh-pw-canary"}

		pwMap.Store(pw, subTok)
		readyMap.Store(subTok, false)

		started := make(chan struct{})
		stagesToReport := 1 + rng.IntN(len(stageOrder))
		installer := func(ctx context.Context, _ sshkit.InstallRequest, report func(string)) (sshkit.InstallResult, error) {
			for sIdx := 0; sIdx < stagesToReport; sIdx++ {
				report(stageOrder[sIdx])
			}
			delivery := map[string]any{
				"username":        "admin",
				"password":        pw,
				"sub_token":       subTok,
				"sub_url":         subURL,
				"join_token":      joinTok,
				"private_key":     privKey,
				"dashboard_url":   panel.URL + "/",
				"https_ok":        true,
				"login_ok":        true,
				"subscription_ok": true,
			}
			switch kind {
			case outSuccess:
				if rng.IntN(2) == 0 {
					runtime.Gosched()
				}
				return sshkit.InstallResult{Verified: true, Delivery: delivery}, nil
			case outError:
				return sshkit.InstallResult{Verified: false, Delivery: delivery},
					errors.New("install failed password=" + pw + " sub_token=" + subTok + " join_token=" + joinTok + " " + privKey)
			case outCancel:
				close(started)
				<-ctx.Done()
				return sshkit.InstallResult{Verified: false, Delivery: delivery}, ctx.Err()
			case outUnverified, outReverifyRecovery:
				mask := 1 + rng.IntN(7)
				delivery["https_ok"] = mask&1 == 0
				delivery["login_ok"] = mask&2 == 0
				delivery["subscription_ok"] = mask&4 == 0
				return sshkit.InstallResult{Verified: false, Delivery: delivery}, nil
			default:
				return sshkit.InstallResult{}, errors.New("unknown outcome")
			}
		}

		sess := NewSession(func(_ context.Context, target sshkit.Target, _ sshkit.Credentials, _ bool) (map[string]any, error) {
			return map[string]any{
				"ready_for_install": true,
				"fingerprint":       target.Fingerprint,
				"host_key_type":     "ssh-ed25519",
				"machine_id":        "0123456789abcdef0123456789abcdef",
				"address":           target.Host,
				"username":          target.Username,
				"architecture":      "x86_64",
			}, nil
		}, installer)
		sess.SetDiag(NewDiagLogger(diagPath))

		checkAndStartPBT(t, sess)

		type pollOut struct {
			st   map[string]any
			raw  []byte
			recs []diagRecord
		}
		observed := make(chan pollOut, 1)
		go func() {
			st, raw, recs := pollUntilTerminal(sess, diagPath, terminalStates)
			observed <- pollOut{st: st, raw: raw, recs: recs}
		}()

		if kind == outCancel {
			<-started
			sess.mu.Lock()
			cancel := sess.cancel
			sess.mu.Unlock()
			if cancel == nil {
				t.Fatalf("trial %d: expected non-nil cancel func during running cancel trial", trial)
			}
			cancel()
		}

		got := <-observed
		if got.raw == nil {
			t.Fatalf("trial %d (kind=%d): observed terminal state %v before diag.jsonl existed on disk", trial, kind, got.st["state"])
		}
		wantState, _ := got.st["state"].(string)
		wantCode, _ := got.st["error_code"].(string)
		switch kind {
		case outSuccess:
			if wantState != "done" || wantCode != "" {
				t.Fatalf("trial %d: expected done, got state=%q code=%q", trial, wantState, wantCode)
			}
		case outError:
			if wantState != "attention" || wantCode != "INSTALL_FAILED" {
				t.Fatalf("trial %d: expected attention/INSTALL_FAILED, got state=%q code=%q", trial, wantState, wantCode)
			}
		case outCancel:
			if wantState != "attention" || wantCode != "INSTALL_CANCELLED" {
				t.Fatalf("trial %d: expected attention/INSTALL_CANCELLED, got state=%q code=%q", trial, wantState, wantCode)
			}
		case outUnverified, outReverifyRecovery:
			if wantState != "attention" || wantCode != "DELIVERY_UNVERIFIED" {
				t.Fatalf("trial %d: expected attention/DELIVERY_UNVERIFIED, got state=%q code=%q", trial, wantState, wantCode)
			}
		}

		if !hasInstallDone(got.recs, wantState, wantCode, false) {
			t.Fatalf("trial %d (kind=%d): observed terminal state=%q code=%q BEFORE install_done flushed to diag.jsonl: %s",
				trial, kind, wantState, wantCode, got.raw)
		}
		assertNoDiagSecrets(t, trial, got.raw, secrets)

		if kind == outReverifyRecovery {
			// Optional failing reverify before server becomes ready.
			if rng.IntN(2) == 0 {
				stFail, err := sess.ReverifyDelivery(context.Background(), panel.Client().Transport)
				if err != nil {
					t.Fatalf("trial %d: failing ReverifyDelivery returned err: %v", trial, err)
				}
				if stFail["state"] != "attention" || stFail["error_code"] != "DELIVERY_UNVERIFIED" {
					t.Fatalf("trial %d: expected attention/DELIVERY_UNVERIFIED before cert ready, got %+v", trial, stFail)
				}
			}
			readyMap.Store(subTok, true)

			revObserved := make(chan pollOut, 1)
			go func() {
				st, raw, recs := pollUntilTerminal(sess, diagPath, doneOnly)
				revObserved <- pollOut{st: st, raw: raw, recs: recs}
			}()
			stDone, err := sess.ReverifyDelivery(context.Background(), panel.Client().Transport)
			if err != nil {
				t.Fatalf("trial %d: ReverifyDelivery failed: %v", trial, err)
			}
			if stDone["state"] != "done" {
				t.Fatalf("trial %d: expected reverified state done, got %+v", trial, stDone)
			}
			revGot := <-revObserved
			if revGot.raw == nil || !hasInstallDone(revGot.recs, "done", "", true) {
				t.Fatalf("trial %d: observed reverified done BEFORE install_done(reverified=true) flushed to diag.jsonl: %s",
					trial, revGot.raw)
			}
			assertNoDiagSecrets(t, trial, revGot.raw, secrets)
			finalRaw, finalRecs := readDiagRecords(t, diagPath)
			if !hasInstallDone(finalRecs, "done", "", true) {
				t.Fatalf("trial %d: missing reverified install_done in final diag.jsonl: %s", trial, finalRaw)
			}
			assertNoDiagSecrets(t, trial, finalRaw, secrets)
		}

		pwMap.Delete(pw)
		readyMap.Delete(subTok)
	}
}
