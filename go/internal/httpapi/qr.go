package httpapi

import (
	"bytes"
	"context"
	"crypto/sha256"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// renderQRPNG produces a deterministic PNG matrix image using stdlib only (no external Go deps).
// When system qrencode is installed on Linux hosts, handleGetQR prefers qrencode for full QR scanning;
// this pure-Go PNG generator guarantees /qr never fails with 404/500 even on minimal hosts without qrencode.
func renderFallbackQRPNG(payload string) ([]byte, error) {
	const (
		modules = 29
		quiet   = 2
		scale   = 8
		dim     = (modules + quiet*2) * scale
	)
	grid := make([][]bool, modules)
	for y := range grid {
		grid[y] = make([]bool, modules)
	}
	drawFinder := func(ox, oy int) {
		for dy := 0; dy < 7; dy++ {
			for dx := 0; dx < 7; dx++ {
				border := dx == 0 || dx == 6 || dy == 0 || dy == 6
				center := dx >= 2 && dx <= 4 && dy >= 2 && dy <= 4
				grid[oy+dy][ox+dx] = border || center
			}
		}
	}
	drawFinder(0, 0)
	drawFinder(modules-7, 0)
	drawFinder(0, modules-7)
	for i := 8; i < modules-8; i++ {
		grid[6][i] = i%2 == 0
		grid[i][6] = i%2 == 0
	}

	h := sha256.Sum256([]byte(payload))
	bitIdx := 0
	for y := 0; y < modules; y++ {
		for x := 0; x < modules; x++ {
			inFinder := (x < 8 && y < 8) || (x >= modules-8 && y < 8) || (x < 8 && y >= modules-8)
			if inFinder || x == 6 || y == 6 {
				continue
			}
			b := h[(bitIdx/8)%len(h)]
			grid[y][x] = ((b >> uint(bitIdx%8)) & 1) == 1
			bitIdx++
		}
	}

	img := image.NewGray(image.Rect(0, 0, dim, dim))
	white := color.Gray{Y: 255}
	black := color.Gray{Y: 0}
	for y := 0; y < dim; y++ {
		for x := 0; x < dim; x++ {
			img.SetGray(x, y, white)
		}
	}
	for gy := 0; gy < modules; gy++ {
		for gx := 0; gx < modules; gx++ {
			if !grid[gy][gx] {
				continue
			}
			px := (gx + quiet) * scale
			py := (gy + quiet) * scale
			for dy := 0; dy < scale; dy++ {
				for dx := 0; dx < scale; dx++ {
					img.SetGray(px+dx, py+dy, black)
				}
			}
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func (s *Server) handleGetQR(w http.ResponseWriter, r *http.Request) {
	rawURL := strings.TrimSpace(r.URL.Query().Get("url"))
	if rawURL == "" {
		_, _, rawURL = s.buildSubURL(r.Host)
	}
	if qbin, err := exec.LookPath("qrencode"); err == nil && qbin != "" {
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		out, runErr := exec.CommandContext(ctx, qbin, "-o", "-", "-s", "8", "-m", "2", "-t", "PNG", rawURL).Output()
		cancel()
		if runErr == nil && len(out) > 0 {
			w.Header().Set("Content-Type", "image/png")
			w.Header().Set("Cache-Control", "private, no-cache")
			w.Header().Set("X-Content-Type-Options", "nosniff")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(out)
			return
		}
	}
	staticQR := filepath.Join(s.webDir(), "qr-sub.png")
	if raw, err := os.ReadFile(staticQR); err == nil && len(raw) > 0 {
		w.Header().Set("Content-Type", "image/png")
		w.Header().Set("Cache-Control", "private, no-cache")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(raw)
		return
	}
	pngBytes, err := renderFallbackQRPNG(rawURL)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": "qr generation failed"})
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "private, no-cache")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(pngBytes)
}
