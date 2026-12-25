package httpapi

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

// Property F4 (cf6749c8, 5a9dd4bd, fc6d5892, 856f63d4):
//  1. Adversarial shell/control-char inputs are either rejected by validateNodeJoinBody or safely single-quoted.
//  2. Under K-way concurrent race for the same single-use join token, at most 1 request succeeds.
func TestPBT_F4_JoinInputValidationAndLinearTokenConsumption(t *testing.T) {
	rng := rand.New(rand.NewSource(20261225))
	alphabet := []byte("abcXYZ0123.-_'\"$`\\;\n\r\x00|&<>()")

	// Part 1: 300 adversarial strings through joinShellSingleQuote & isValidJoinHost
	for i := 0; i < 300; i++ {
		n := 1 + rng.Intn(40)
		buf := make([]byte, n)
		for j := range buf {
			buf[j] = alphabet[rng.Intn(len(alphabet))]
		}
		raw := string(buf)
		quoted := joinShellSingleQuote(raw)
		if !strings.HasPrefix(quoted, "'") || !strings.HasSuffix(quoted, "'") {
			t.Fatalf("iter %d: joinShellSingleQuote failed to wrap %q -> %q", i, raw, quoted)
		}
		if hasControlChars(raw) && isValidJoinHost(raw) {
			t.Fatalf("iter %d: isValidJoinHost accepted control chars %q", i, raw)
		}
	}

	// Part 2: 20 rounds of 8-way concurrent single-use join token consumption
	for round := 0; round < 20; round++ {
		s := NewServer(t.TempDir())
		rec := s.joinTokens.Create(fmt.Sprintf("pbt-node-%d", round), "exit", 443, nil, 900)
		var wins atomic.Int32
		var wg sync.WaitGroup
		for k := 0; k < 8; k++ {
			wg.Add(1)
			go func(idx int) {
				defer wg.Done()
				body, _ := json.Marshal(map[string]any{
					"token": rec.Token,
					"role":  "exit",
					"host":  fmt.Sprintf("198.51.100.%d", 10+idx),
					"port":  443,
					"uuid":  "11111111-1111-1111-1111-111111111111",
					"pbk":   "abcdefghijklmnopqrstuvwxyz0123456789ABCDEF",
					"sid":   "aabbccdd",
					"sni":   "www.apple.com",
				})
				r := httptest.NewRequest(http.MethodPost, "https://panel.example.invalid/join/register", bytes.NewReader(body))
				r.RemoteAddr = "127.0.0.1:45000"
				r.Header.Set("Content-Type", "application/json")
				w := httptest.NewRecorder()
				s.ServeHTTP(w, r)
				if w.Code == http.StatusOK {
					wins.Add(1)
				}
			}(k)
		}
		wg.Wait()
		if wins.Load() != 1 {
			t.Fatalf("round %d: single-use join token had %d winners (must be exactly 1)", round, wins.Load())
		}
	}
}
