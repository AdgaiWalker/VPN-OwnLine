package sshkit

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestOfficialDownloadRangeResumeAndDigestVerification(t *testing.T) {
	payload := []byte(strings.Repeat("ownline-resilient-stream-chunk-", 200))
	sum := sha256.Sum256(payload)
	digest := hex.EncodeToString(sum[:])

	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := calls.Add(1)
		rng := r.Header.Get("Range")
		if n == 1 {
			// Simulate mid-stream drop after first 1024 bytes.
			w.Header().Set("Content-Length", strconv.Itoa(len(payload)))
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(payload[:1024])
			if fl, ok := w.(http.Flusher); ok {
				fl.Flush()
			}
			if hj, ok := w.(http.Hijacker); ok {
				if conn, _, err := hj.Hijack(); err == nil {
					_ = conn.Close()
				}
			}
			return
		}
		if strings.HasPrefix(rng, "bytes=") {
			offStr := strings.TrimSuffix(strings.TrimPrefix(rng, "bytes="), "-")
			off, _ := strconv.Atoi(offStr)
			rest := payload[off:]
			w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", off, len(payload)-1, len(payload)))
			w.Header().Set("Content-Length", strconv.Itoa(len(rest)))
			w.WriteHeader(http.StatusPartialContent)
			_, _ = w.Write(rest)
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(payload)
	}))
	defer srv.Close()

	got, err := OfficialDownload(context.Background(), srv.URL+"/pkg.tar.gz", digest, "sha256", DownloadOptions{
		AllowCustomHost: true,
		BaseBackoff:     5 * time.Millisecond,
		MaxAttempts:     4,
	})
	if err != nil {
		t.Fatalf("OfficialDownload Range resume failed: %v", err)
	}
	if string(got) != string(payload) {
		t.Fatalf("resumed payload mismatch (got %d bytes, want %d)", len(got), len(payload))
	}
	if calls.Load() < 2 {
		t.Fatalf("expected at least 2 requests for Range resume, got %d", calls.Load())
	}

	// Digest mismatch must fail.
	if _, err := OfficialDownload(context.Background(), srv.URL+"/pkg.tar.gz", strings.Repeat("0", 64), "sha256", DownloadOptions{
		AllowCustomHost: true,
		BaseBackoff:     5 * time.Millisecond,
	}); err == nil {
		t.Fatalf("expected digest mismatch error")
	}

	// Non-official host must be rejected when AllowCustomHost is false.
	if _, err := OfficialDownload(context.Background(), "https://evil.example.com/pkg.tar.gz", digest, "sha256", DownloadOptions{}); err == nil {
		t.Fatalf("expected non-official host rejection")
	}
}
