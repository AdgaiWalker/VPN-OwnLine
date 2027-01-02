package core

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/store"
)

const (
	EventLevelInfo  = "INFO"
	EventLevelWarn  = "WARN"
	EventLevelError = "ERROR"

	EventSrcControl = "CONTROL"
	EventSrcMeter   = "METER"
	EventSrcGuard   = "GUARD"
	EventSrcAgent   = "AGENT"

	defaultEventLogMaxBytes int64 = 2 * 1024 * 1024 // 2 MiB active + .1 archive = 4 MiB hard cap
	DefaultEventDedupWindow       = 10 * time.Minute
	meterRollupInterval           = 1 * time.Hour
	meterRollupDeltaBytes   int64 = 100 * 1024 * 1024

	maxEventMsgRunes = 512
	maxDedupBuckets  = 512
)

// EventRecord is a single-line JSONL structured diagnostic event in events.log.
type EventRecord struct {
	TS         string `json:"ts"`
	Level      string `json:"level"`
	Src        string `json:"src"`
	Event      string `json:"event"`
	Host       string `json:"host,omitempty"`
	Msg        string `json:"msg"`
	Suppressed int    `json:"suppressed,omitempty"`
}

type eventDedupBucket struct {
	lastEmit   time.Time
	suppressed int
}

type meterRollupState struct {
	lastAt     time.Time
	lastRx     int64
	lastTx     int64
	lastBilled int64
}

// EventLogger writes size-bounded, lock-safe, write-time-redacted JSONL events to events.log.
// All write operations are strictly fail-safe so logging never breaks control-plane flows.
type EventLogger struct {
	path     string
	mu       sync.Mutex
	maxBytes int64
	nowFn    func() time.Time
	dedup    map[string]*eventDedupBucket
	rollups  map[string]meterRollupState
}

func NewEventLogger(dataDir string) *EventLogger {
	var p string
	if strings.TrimSpace(dataDir) != "" {
		p = filepath.Join(dataDir, "events.log")
	}
	return &EventLogger{
		path:     p,
		maxBytes: defaultEventLogMaxBytes,
		nowFn:    func() time.Time { return time.Now().UTC() },
		dedup:    make(map[string]*eventDedupBucket),
		rollups:  make(map[string]meterRollupState),
	}
}

func (l *EventLogger) Path() string {
	if l == nil {
		return ""
	}
	return l.path
}

func (l *EventLogger) SetMaxBytes(n int64) {
	if l == nil || n <= 0 {
		return
	}
	l.mu.Lock()
	l.maxBytes = n
	l.mu.Unlock()
}

func (l *EventLogger) setNowFunc(fn func() time.Time) {
	if l == nil || fn == nil {
		return
	}
	l.mu.Lock()
	l.nowFn = fn
	l.mu.Unlock()
}

func (l *EventLogger) now() time.Time {
	l.mu.Lock()
	fn := l.nowFn
	l.mu.Unlock()
	if fn != nil {
		return fn().UTC()
	}
	return time.Now().UTC()
}

func normalizeEventLine(raw string, maxRunes int) string {
	redacted := RedactText(raw)
	redacted = strings.ReplaceAll(redacted, "\r", " ")
	redacted = strings.ReplaceAll(redacted, "\n", " ")
	redacted = strings.TrimSpace(redacted)
	if maxRunes > 0 && utf8.RuneCountInString(redacted) > maxRunes {
		runes := []rune(redacted)
		if maxRunes > 3 {
			return string(runes[:maxRunes-3]) + "..."
		}
		return string(runes[:maxRunes])
	}
	return redacted
}

func eventDedupKey(src, event, host string) string {
	return strings.ToUpper(strings.TrimSpace(src)) + "|" +
		strings.TrimSpace(event) + "|" +
		strings.ToLower(strings.TrimSpace(host))
}

// Log writes one redacted structured event to events.log.
func (l *EventLogger) Log(level, src, event, host, msg string) {
	if l == nil || l.path == "" {
		return
	}
	l.writeRecord(l.now(), level, src, event, host, msg, 0)
}

// LogDedup suppresses repeated (src, event, host) emissions inside window and attaches
// the suppressed count on the next emitted event after the window expires.
func (l *EventLogger) LogDedup(window time.Duration, level, src, event, host, msg string) {
	if l == nil || l.path == "" {
		return
	}
	if window <= 0 {
		window = DefaultEventDedupWindow
	}
	now := l.now()
	key := eventDedupKey(src, event, host)

	l.mu.Lock()
	b, exists := l.dedup[key]
	if exists && now.Sub(b.lastEmit) < window {
		b.suppressed++
		l.mu.Unlock()
		return
	}
	suppressed := 0
	if exists {
		suppressed = b.suppressed
		b.lastEmit = now
		b.suppressed = 0
	} else {
		if len(l.dedup) >= maxDedupBuckets {
			var oldestKey string
			var oldestTime time.Time
			first := true
			for k, v := range l.dedup {
				if now.Sub(v.lastEmit) >= window {
					delete(l.dedup, k)
					continue
				}
				if first || v.lastEmit.Before(oldestTime) {
					oldestKey = k
					oldestTime = v.lastEmit
					first = false
				}
			}
			if len(l.dedup) >= maxDedupBuckets && oldestKey != "" {
				delete(l.dedup, oldestKey)
			}
		}
		l.dedup[key] = &eventDedupBucket{lastEmit: now}
	}
	l.mu.Unlock()

	l.writeRecord(now, level, src, event, host, msg, suppressed)
}

// ResetDedup clears suppression state for (src, event, host) after recovery.
func (l *EventLogger) ResetDedup(src, event, host string) {
	if l == nil {
		return
	}
	key := eventDedupKey(src, event, host)
	l.mu.Lock()
	delete(l.dedup, key)
	l.mu.Unlock()
}

// ShouldEmitMeterRollup returns true when a per-host meter summary should be logged
// (either >= 100 MiB delta or >= 1h elapsed with non-zero traffic progress).
func (l *EventLogger) ShouldEmitMeterRollup(key string, rxBytes, txBytes, billedBytes int64, now time.Time) bool {
	if l == nil || strings.TrimSpace(key) == "" {
		return false
	}
	if now.IsZero() {
		now = l.now()
	} else {
		now = now.UTC()
	}
	if rxBytes < 0 {
		rxBytes = 0
	}
	if txBytes < 0 {
		txBytes = 0
	}
	if billedBytes < 0 {
		billedBytes = 0
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	prev, exists := l.rollups[key]
	if !exists {
		if len(l.rollups) >= maxDedupBuckets {
			var oldestKey string
			var oldestAt time.Time
			first := true
			for k, v := range l.rollups {
				if first || v.lastAt.Before(oldestAt) {
					oldestKey = k
					oldestAt = v.lastAt
					first = false
				}
			}
			if oldestKey != "" {
				delete(l.rollups, oldestKey)
			}
		}
		l.rollups[key] = meterRollupState{
			lastAt:     now,
			lastRx:     rxBytes,
			lastTx:     txBytes,
			lastBilled: billedBytes,
		}
		return rxBytes+txBytes >= meterRollupDeltaBytes || billedBytes >= meterRollupDeltaBytes
	}

	deltaRx := rxBytes - prev.lastRx
	if rxBytes < prev.lastRx {
		deltaRx = rxBytes
	}
	deltaTx := txBytes - prev.lastTx
	if txBytes < prev.lastTx {
		deltaTx = txBytes
	}
	deltaBilled := billedBytes - prev.lastBilled
	if billedBytes < prev.lastBilled {
		deltaBilled = billedBytes
	}

	bigDelta := deltaRx+deltaTx >= meterRollupDeltaBytes || deltaBilled >= meterRollupDeltaBytes
	hourlyProgress := now.Sub(prev.lastAt) >= meterRollupInterval && (deltaRx > 0 || deltaTx > 0 || deltaBilled > 0)
	if !bigDelta && !hourlyProgress {
		return false
	}
	l.rollups[key] = meterRollupState{
		lastAt:     now,
		lastRx:     rxBytes,
		lastTx:     txBytes,
		lastBilled: billedBytes,
	}
	return true
}

func (l *EventLogger) writeRecord(ts time.Time, level, src, event, host, msg string, suppressed int) {
	lvl := strings.ToUpper(strings.TrimSpace(level))
	if lvl == "" {
		lvl = EventLevelInfo
	}
	srcNorm := strings.ToUpper(strings.TrimSpace(src))
	if srcNorm == "" {
		srcNorm = EventSrcControl
	}
	rec := EventRecord{
		TS:         ts.UTC().Format(time.RFC3339),
		Level:      lvl,
		Src:        srcNorm,
		Event:      normalizeEventLine(event, 96),
		Host:       normalizeEventLine(host, 128),
		Msg:        normalizeEventLine(msg, maxEventMsgRunes),
		Suppressed: suppressed,
	}
	lineBytes, err := json.Marshal(rec)
	if err != nil {
		return
	}
	lineBytes = append(lineBytes, '\n')

	l.mu.Lock()
	maxBytes := l.maxBytes
	l.mu.Unlock()
	if maxBytes <= 0 {
		maxBytes = defaultEventLogMaxBytes
	}

	_ = store.WithFileLock(l.path, func(abs string) error {
		if fi, statErr := os.Stat(abs); statErr == nil && fi.Size()+int64(len(lineBytes)) > maxBytes {
			archive := abs + ".1"
			if runtime.GOOS == "windows" {
				_ = os.Remove(archive)
			}
			_ = os.Rename(abs, archive)
		}
		f, openErr := os.OpenFile(abs, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
		if openErr != nil {
			return openErr
		}
		if runtime.GOOS != "windows" {
			_ = f.Chmod(0o600)
		}
		_, writeErr := f.Write(lineBytes)
		closeErr := f.Close()
		if writeErr != nil {
			return writeErr
		}
		return closeErr
	})
}
