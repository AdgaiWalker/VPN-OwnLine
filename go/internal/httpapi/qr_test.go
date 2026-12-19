package httpapi

import (
	"bytes"
	"image/png"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestQRPayloadCapacityAndVersionSelection(t *testing.T) {
	cases := []struct {
		length  int
		version int
	}{
		{1, 1},
		{14, 1},
		{15, 2},
		{42, 3},
		{62, 4},
		{84, 5},
		{106, 6},
		{122, 7},
		{2331, 40},
	}
	for _, tc := range cases {
		v, err := qrChooseVersion(tc.length)
		if err != nil {
			t.Fatalf("length %d unexpectedly rejected: %v", tc.length, err)
		}
		if v != tc.version {
			t.Fatalf("length %d chose version %d, want %d", tc.length, v, tc.version)
		}
		if qrPayloadCapacity(v) < tc.length {
			t.Fatalf("version %d capacity %d < %d", v, qrPayloadCapacity(v), tc.length)
		}
	}
	if _, err := qrChooseVersion(2332); err == nil {
		t.Fatal("length beyond version 40 M capacity must be rejected")
	}
}

func TestQREncodeFunctionPatterns(t *testing.T) {
	payload := "https://v.goodloop.si/s/abc123"
	mat, err := qrEncodeMatrix([]byte(payload))
	if err != nil {
		t.Fatal(err)
	}
	wantVersion, err := qrChooseVersion(len(payload))
	if err != nil {
		t.Fatal(err)
	}
	size := len(mat)
	if size != 17+4*wantVersion {
		t.Fatalf("unexpected module size %d for version %d", size, wantVersion)
	}
	// Finder pattern corners are always dark; separator rings are light.
	for _, origin := range [][2]int{{0, 0}, {size - 7, 0}, {0, size - 7}} {
		ox, oy := origin[0], origin[1]
		for _, p := range [][2]int{{0, 0}, {0, 6}, {6, 0}, {6, 6}, {3, 3}} {
			if !mat[oy+p[1]][ox+p[0]] {
				t.Fatalf("finder corner/center light at (%d,%d)", ox+p[0], oy+p[1])
			}
		}
		for _, p := range [][2]int{{1, 1}, {1, 5}, {5, 1}, {5, 5}} {
			if mat[oy+p[1]][ox+p[0]] {
				t.Fatalf("finder inner ring dark at (%d,%d)", ox+p[0], oy+p[1])
			}
		}
	}
	// Timing patterns alternate between column/row 6.
	for i := 8; i < size-8; i++ {
		if mat[6][i] != (i%2 == 0) {
			t.Fatalf("horizontal timing mismatch at %d", i)
		}
		if mat[i][6] != (i%2 == 0) {
			t.Fatalf("vertical timing mismatch at %d", i)
		}
	}
	// Fixed dark module.
	if !mat[size-8][8] {
		t.Fatal("fixed dark module missing")
	}
}

func TestRenderQRPNGIsValidDeterministicPNG(t *testing.T) {
	payload := "https://v.goodloop.si/s/abcdef0123456789"
	a, err := renderQRPNG(payload)
	if err != nil {
		t.Fatal(err)
	}
	b, err := renderQRPNG(payload)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(a, b) {
		t.Fatal("QR rendering must be deterministic")
	}
	img, err := png.Decode(bytes.NewReader(a))
	if err != nil {
		t.Fatalf("invalid PNG: %v", err)
	}
	bounds := img.Bounds()
	if bounds.Dx() != bounds.Dy() || bounds.Dx() < 200 {
		t.Fatalf("unexpected QR image bounds %v", bounds)
	}
	if _, err := renderQRPNG(strings.Repeat("x", 2332)); err == nil {
		t.Fatal("oversized payload must fail instead of emitting a placeholder")
	}
}

func TestQRHandlerAcceptsURLAndDataParams(t *testing.T) {
	s := &Server{}
	target := "https://v.goodloop.si/s/token123"
	for _, key := range []string{"url", "data"} {
		req := httptest.NewRequest(http.MethodGet, "/api/qr?"+key+"="+url.QueryEscape(target), nil)
		rec := httptest.NewRecorder()
		s.handleGetQR(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s param: status %d body %s", key, rec.Code, rec.Body.String())
		}
		if ct := rec.Header().Get("Content-Type"); ct != "image/png" {
			t.Fatalf("%s param: content-type %q", key, ct)
		}
		if !bytes.HasPrefix(rec.Body.Bytes(), []byte("\x89PNG\r\n\x1a\n")) {
			t.Fatalf("%s param: response is not a PNG", key)
		}
	}
}
