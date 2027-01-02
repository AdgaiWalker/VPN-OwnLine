package core

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func readEventLogRecords(t *testing.T, path string) []EventRecord {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s failed: %v", path, err)
	}
	var out []EventRecord
	for _, ln := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		if strings.TrimSpace(ln) == "" {
			continue
		}
		var rec EventRecord
		if err := json.Unmarshal([]byte(ln), &rec); err != nil {
			t.Fatalf("invalid jsonl line %q: %v", ln, err)
		}
		out = append(out, rec)
	}
	return out
}

func TestEventLoggerSchemaRedactionAndPerms(t *testing.T) {
	dir := t.TempDir()
	logger := NewEventLogger(dir)
	fixed := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	logger.setNowFunc(func() time.Time { return fixed })

	secretMsg := strings.Join([]string{
		"Bearer abcdef0123456789",
		"vless://uuid-secret@198.51.100.9:443?pbk=xyz",
		"AKIDABCDEFGHIJKLMNOP",
		"https://v.example.com/s/secretSubToken12345",
		"https://v.example.com/join/attach/0123456789abcdef0123456789abcdef",
		"agent_token=superSecretAgentTok123",
		"password=myPass123",
		"line1\nline2\rline3",
		"-----BEGIN OPENSSH PRIVATE KEY-----\nabc\n-----END OPENSSH PRIVATE KEY-----",
	}, " ")
	logger.Log(EventLevelWarn, EventSrcAgent, "heartbeat_auth_failed", "198.51.100.9", secretMsg)

	logPath := filepath.Join(dir, "events.log")
	if runtime.GOOS != "windows" {
		fi, err := os.Stat(logPath)
		if err != nil {
			t.Fatal(err)
		}
		if fi.Mode().Perm() != 0o600 {
			t.Fatalf("expected events.log mode 0600, got %o", fi.Mode().Perm())
		}
	}

	raw, _ := os.ReadFile(logPath)
	rawStr := string(raw)
	for _, forbidden := range []string{
		"abcdef0123456789",
		"uuid-secret",
		"AKIDABCDEFGHIJKLMNOP",
		"secretSubToken12345",
		"0123456789abcdef0123456789abcdef",
		"superSecretAgentTok123",
		"myPass123",
		"BEGIN OPENSSH PRIVATE KEY",
	} {
		if strings.Contains(rawStr, forbidden) {
			t.Fatalf("secret %q leaked into events.log: %s", forbidden, rawStr)
		}
	}

	recs := readEventLogRecords(t, logPath)
	if len(recs) != 1 {
		t.Fatalf("expected exactly 1 single-line JSONL record, got %d", len(recs))
	}
	r := recs[0]
	if r.TS != "2026-12-28T12:00:00Z" || r.Level != "WARN" || r.Src != "AGENT" || r.Event != "heartbeat_auth_failed" || r.Host != "198.51.100.9" {
		t.Fatalf("unexpected record metadata: %+v", r)
	}
	if strings.ContainsAny(r.Msg, "\r\n") {
		t.Fatalf("expected single-line msg without CR/LF, got %q", r.Msg)
	}
}

func TestEventLoggerRotationAndCap(t *testing.T) {
	dir := t.TempDir()
	logger := NewEventLogger(dir)
	logger.SetMaxBytes(512)

	for i := 0; i < 20; i++ {
		logger.Log(EventLevelInfo, EventSrcControl, "test_event", "198.51.100.1", strings.Repeat("x", 120))
	}

	active, err := os.Stat(filepath.Join(dir, "events.log"))
	if err != nil {
		t.Fatalf("expected active events.log: %v", err)
	}
	archive, err := os.Stat(filepath.Join(dir, "events.log.1"))
	if err != nil {
		t.Fatalf("expected rotated events.log.1: %v", err)
	}
	if active.Size() > 512 || archive.Size() > 512 {
		t.Fatalf("expected bounded files <=512B, got active=%d archive=%d", active.Size(), archive.Size())
	}
}

func TestEventLoggerDedupAndReset(t *testing.T) {
	dir := t.TempDir()
	logger := NewEventLogger(dir)
	now := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	logger.setNowFunc(func() time.Time { return now })

	logger.LogDedup(10*time.Minute, EventLevelWarn, EventSrcAgent, "heartbeat_auth_failed", "1.2.3.4", "bad token")
	now = now.Add(2 * time.Minute)
	logger.LogDedup(10*time.Minute, EventLevelWarn, EventSrcAgent, "heartbeat_auth_failed", "1.2.3.4", "bad token")
	now = now.Add(3 * time.Minute)
	logger.LogDedup(10*time.Minute, EventLevelWarn, EventSrcAgent, "heartbeat_auth_failed", "1.2.3.4", "bad token")

	recs := readEventLogRecords(t, filepath.Join(dir, "events.log"))
	if len(recs) != 1 {
		t.Fatalf("expected 1 emitted record within dedup window, got %d", len(recs))
	}

	now = now.Add(6 * time.Minute) // 11m after first emit
	logger.LogDedup(10*time.Minute, EventLevelWarn, EventSrcAgent, "heartbeat_auth_failed", "1.2.3.4", "bad token")
	recs = readEventLogRecords(t, filepath.Join(dir, "events.log"))
	if len(recs) != 2 || recs[1].Suppressed != 2 {
		t.Fatalf("expected 2nd record with suppressed=2, got %+v", recs)
	}

	// ResetDedup allows immediate emission inside the window.
	logger.ResetDedup(EventSrcAgent, "heartbeat_auth_failed", "1.2.3.4")
	now = now.Add(1 * time.Minute)
	logger.LogDedup(10*time.Minute, EventLevelWarn, EventSrcAgent, "heartbeat_auth_failed", "1.2.3.4", "bad token again")
	recs = readEventLogRecords(t, filepath.Join(dir, "events.log"))
	if len(recs) != 3 || recs[2].Suppressed != 0 {
		t.Fatalf("expected immediate 3rd record after reset with suppressed=0, got %+v", recs)
	}
}

func TestEventLoggerShouldEmitMeterRollup(t *testing.T) {
	dir := t.TempDir()
	logger := NewEventLogger(dir)
	t0 := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	const mib = int64(1024 * 1024)

	// Sub-threshold initial observation sets baseline without spamming.
	if logger.ShouldEmitMeterRollup("agent:h1", 10*mib, 10*mib, 10*mib, t0) {
		t.Fatal("sub-threshold initial rollup must not emit")
	}
	// Small 60s increment must not emit.
	if logger.ShouldEmitMeterRollup("agent:h1", 15*mib, 15*mib, 15*mib, t0.Add(time.Minute)) {
		t.Fatal("small 60s increment must not emit")
	}
	// >= 100 MiB delta emits immediately.
	if !logger.ShouldEmitMeterRollup("agent:h1", 65*mib, 65*mib, 65*mib, t0.Add(2*time.Minute)) {
		t.Fatal("expected >=100 MiB delta to emit")
	}
	// Idle 1h with zero delta must not emit.
	if logger.ShouldEmitMeterRollup("agent:h1", 65*mib, 65*mib, 65*mib, t0.Add(65*time.Minute)) {
		t.Fatal("idle hourly tick with zero delta must not emit")
	}
	// 1h elapsed with small positive delta emits.
	if !logger.ShouldEmitMeterRollup("agent:h1", 66*mib, 65*mib, 65*mib, t0.Add(66*time.Minute)) {
		t.Fatal("expected hourly rollup with positive delta to emit")
	}
	// Cycle rollover (cur < prev on rx/tx/billed) treats current values as deltas and emits when >= 100 MiB.
	if !logger.ShouldEmitMeterRollup("agent:h1", 60*mib, 50*mib, 60*mib, t0.Add(67*time.Minute)) {
		t.Fatal("expected cycle rollover big delta to emit")
	}
}
