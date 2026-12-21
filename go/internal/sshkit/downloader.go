package sshkit

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/sha512"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"hash"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

var OfficialDownloadHosts = map[string]bool{
	"github.com":                           true,
	"codeload.github.com":                  true,
	"objects.githubusercontent.com":        true,
	"release-assets.githubusercontent.com": true,
}

type DownloadOptions struct {
	Client          *http.Client
	MaxBytes        int64
	MaxAttempts     int
	BaseBackoff     time.Duration
	AllowCustomHost bool // for httptest.NewServer unit tests only
}

func isOfficialURL(raw string, allowCustom bool) bool {
	u, err := url.Parse(raw)
	if err != nil || u.User != nil {
		return false
	}
	if allowCustom {
		return u.Scheme == "http" || u.Scheme == "https"
	}
	if u.Scheme != "https" {
		return false
	}
	if u.Port() != "" && u.Port() != "443" {
		return false
	}
	return OfficialDownloadHosts[strings.ToLower(u.Hostname())]
}

func newDigestHasher(alg, expected string) (hash.Hash, string, error) {
	a := strings.ToLower(strings.TrimSpace(alg))
	exp := strings.ToLower(strings.TrimSpace(expected))
	switch a {
	case "sha256":
		if len(exp) != 64 {
			return nil, "", fmt.Errorf("invalid sha256 digest length")
		}
		return sha256.New(), exp, nil
	case "sha512":
		if len(exp) != 128 {
			return nil, "", fmt.Errorf("invalid sha512 digest length")
		}
		return sha512.New(), exp, nil
	default:
		return nil, "", fmt.Errorf("unsupported hash algorithm: %s", alg)
	}
}

// OfficialDownload downloads an official release asset with HTTP Range resume,
// exponential backoff retries, official-host redirect validation, and mandatory digest verification.
func OfficialDownload(ctx context.Context, rawURL, expectedDigest, alg string, opts DownloadOptions) ([]byte, error) {
	if !isOfficialURL(rawURL, opts.AllowCustomHost) {
		return nil, fmt.Errorf("download URL outside official HTTPS hosts")
	}
	if _, _, err := newDigestHasher(alg, expectedDigest); err != nil {
		return nil, err
	}
	maxBytes := opts.MaxBytes
	if maxBytes <= 0 {
		maxBytes = 150 * 1024 * 1024
	}
	maxAttempts := opts.MaxAttempts
	if maxAttempts <= 0 {
		maxAttempts = 4
	}
	baseBackoff := opts.BaseBackoff
	if baseBackoff <= 0 {
		baseBackoff = 250 * time.Millisecond
	}

	cli := opts.Client
	if cli == nil {
		cli = &http.Client{Timeout: 90 * time.Second}
	}
	cliCopy := *cli
	cliCopy.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= 10 {
			return fmt.Errorf("too many redirects")
		}
		if !isOfficialURL(req.URL.String(), opts.AllowCustomHost) {
			return fmt.Errorf("redirect outside official HTTPS hosts")
		}
		return nil
	}

	var buf bytes.Buffer
	var lastErr error
	for attempt := 0; attempt < maxAttempts; attempt++ {
		if attempt > 0 {
			delay := baseBackoff * time.Duration(1<<(attempt-1))
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(delay):
			}
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("User-Agent", "OwnLine-Downloader")
		if buf.Len() > 0 {
			req.Header.Set("Range", fmt.Sprintf("bytes=%d-", buf.Len()))
		}
		resp, err := cliCopy.Do(req)
		if err != nil {
			lastErr = err
			continue
		}
		if !isOfficialURL(resp.Request.URL.String(), opts.AllowCustomHost) {
			_ = resp.Body.Close()
			return nil, fmt.Errorf("final URL outside official HTTPS hosts")
		}
		if resp.StatusCode == http.StatusOK && buf.Len() > 0 {
			// Server ignored Range and restarted from byte 0.
			buf.Reset()
		} else if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusPartialContent {
			_ = resp.Body.Close()
			lastErr = fmt.Errorf("unexpected HTTP status %d", resp.StatusCode)
			continue
		}

		expectedRemaining := resp.ContentLength
		beforeLen := int64(buf.Len())
		limited := io.LimitReader(resp.Body, maxBytes-beforeLen+1)
		n, copyErr := io.Copy(&buf, limited)
		_ = resp.Body.Close()

		if int64(buf.Len()) > maxBytes {
			return nil, fmt.Errorf("download exceeds max size %d", maxBytes)
		}
		if copyErr != nil {
			lastErr = copyErr
			continue
		}
		if expectedRemaining > 0 && n < expectedRemaining {
			lastErr = io.ErrUnexpectedEOF
			continue
		}
		// Full transfer completed; verify cryptographic digest.
		h, expHex, err := newDigestHasher(alg, expectedDigest)
		if err != nil {
			return nil, err
		}
		_, _ = h.Write(buf.Bytes())
		gotHex := hex.EncodeToString(h.Sum(nil))
		if subtle.ConstantTimeCompare([]byte(gotHex), []byte(expHex)) != 1 {
			return nil, fmt.Errorf("%s digest mismatch", alg)
		}
		return buf.Bytes(), nil
	}
	if lastErr != nil {
		return nil, lastErr
	}
	return nil, fmt.Errorf("download failed after %d attempts", maxAttempts)
}
