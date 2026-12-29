package httpapi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"sync"
	"testing"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/core"
)

func TestPBT_P11_ConcurrentRotationNoDuplicatesOrOutOfOrder(t *testing.T) {
	dir := t.TempDir()
	srv := NewServer(dir)
	// Use a tiny maxBytes to force frequent rotation while readers poll /api/logs.
	logger := core.NewEventLogger(dir)
	logger.SetMaxBytes(400)

	stop := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < 60; i++ {
			logger.Log(core.EventLevelInfo, core.EventSrcAgent, "seq_event", "203.0.113.9", fmt.Sprintf("seq=%04d payload=padding_for_rotation_test_0123456789", i))
		}
		close(stop)
	}()

	for {
		select {
		case <-stop:
			wg.Wait()
			return
		default:
			rec := doJSONReq(t, srv, http.MethodGet, "/api/logs?limit=200", nil, nil)
			if rec.Code != http.StatusOK {
				t.Fatalf("GET /api/logs failed: %d", rec.Code)
			}
			var resp struct {
				OK   bool             `json:"ok"`
				Logs []map[string]any `json:"logs"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
				t.Fatal(err)
			}
			seen := map[string]bool{}
			prevMsg := ""
			for _, row := range resp.Logs {
				msg, _ := row["msg"].(string)
				if seen[msg] {
					t.Fatalf("duplicate log entry returned across rotation boundary: %q", msg)
				}
				seen[msg] = true
				if prevMsg != "" && msg < prevMsg {
					t.Fatalf("logs out of chronological order: %q before %q", prevMsg, msg)
				}
				prevMsg = msg
			}
		}
	}
}
