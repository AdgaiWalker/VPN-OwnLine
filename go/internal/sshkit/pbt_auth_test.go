package sshkit

import (
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/pem"
	"errors"
	"fmt"
	"math"
	mrand "math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"
)

func generateTestOpenSSHPEMs(t *testing.T) (edPEM, ecPEM, encEDPEM string, encPass string) {
	t.Helper()
	_, edPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	edBlock, err := ssh.MarshalPrivateKey(edPriv, "pbt-ed")
	if err != nil {
		t.Fatal(err)
	}
	edPEM = string(pem.EncodeToMemory(edBlock))

	ecPriv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	ecBlock, err := ssh.MarshalPrivateKey(ecPriv, "pbt-ec")
	if err != nil {
		t.Fatal(err)
	}
	ecPEM = string(pem.EncodeToMemory(ecBlock))

	encPass = "PbtEncPass#2026"
	if keygenBin, kerr := exec.LookPath("ssh-keygen"); kerr == nil {
		kf := filepath.Join(t.TempDir(), "id_ed25519_enc")
		if out, err := exec.Command(keygenBin, "-q", "-t", "ed25519", "-a", "1", "-N", encPass, "-C", "pbt-enc-ed", "-f", kf).CombinedOutput(); err == nil {
			if raw, rerr := os.ReadFile(kf); rerr == nil {
				encEDPEM = string(raw)
			}
		} else {
			t.Logf("ssh-keygen fallback: %v (%s)", err, strings.TrimSpace(string(out)))
		}
	}
	if encEDPEM == "" {
		encBlock, err := ssh.MarshalPrivateKeyWithPassphrase(edPriv, "pbt-enc-ed", []byte(encPass))
		if err != nil {
			t.Fatal(err)
		}
		encEDPEM = string(pem.EncodeToMemory(encBlock))
	}
	return edPEM, ecPEM, encEDPEM, encPass
}

func randomControlChar(rng *mrand.Rand) byte {
	choices := []byte{0x00, 0x01, 0x07, 0x08, 0x09, 0x0a, 0x0b, 0x0c, 0x0d, 0x1b, 0x1f, 0x7f}
	return choices[rng.IntN(len(choices))]
}

func hasControlByte(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] == 0x7f {
			return true
		}
	}
	return false
}

func TestPBTNormalizeTarget(t *testing.T) {
	const trials = 300
	rng := mrand.New(mrand.NewPCG(0x554B1707, 0xA0747E57))

	validHosts := []string{
		"203.0.113.10",
		"127.0.0.1",
		"example.com",
		"sub-1.ownline.test",
		"a",
		strings.Repeat("a", 253),
		"2001:db8::1",
		"::1",
		"[2001:db8::1]",
		"[::1]",
		"  [2001:db8::1]  ",
	}
	invalidHosts := []string{
		"",
		"   ",
		"\t\r\n",
		".",
		"..",
		"example.com.",
		"a.b.c.",
		"-bad.example.com",
		"[[::1]]",
		"[2001:db8::1]:22",
		"fe80::1%eth0",
		"host with space",
		strings.Repeat("a", 254),
	}
	edgePorts := []int{
		math.MinInt32, -65535, -1, 0, 1, 22, 443, 2222, 65535, 65536, 100000, math.MaxInt32,
	}

	assertProblem := func(err error, wantCode string, ctx string) {
		t.Helper()
		var p *Problem
		if !errors.As(err, &p) || p.Code != wantCode || p.Status != 400 {
			t.Fatalf("%s: expected Problem{Code:%s Status:400}, got %+v (%v)", ctx, wantCode, p, err)
		}
	}

	// Deterministic sweep over invalid hosts, edge ports, and trailing dots.
	for _, h := range invalidHosts {
		_, err := NormalizeTarget(Target{Host: h, Port: 22, Username: "root"})
		assertProblem(err, "INVALID_HOST", fmt.Sprintf("invalid host %q", h))
	}
	for _, p := range edgePorts {
		norm, err := NormalizeTarget(Target{Host: "203.0.113.10", Port: p, Username: "root"})
		if p < 0 || p > 65535 {
			assertProblem(err, "INVALID_PORT", fmt.Sprintf("port %d", p))
		} else {
			want := p
			if p == 0 {
				want = 22
			}
			if err != nil || norm.Port != want {
				t.Fatalf("port %d: expected port=%d err=nil, got norm=%+v err=%v", p, want, norm, err)
			}
		}
	}

	for i := 0; i < trials; i++ {
		var host string
		expectBadHost := false
		switch rng.IntN(4) {
		case 0:
			host = validHosts[rng.IntN(len(validHosts))]
		case 1:
			host = invalidHosts[rng.IntN(len(invalidHosts))]
			expectBadHost = true
		case 2:
			base := validHosts[rng.IntN(len(validHosts))]
			pos := rng.IntN(len(base) + 1)
			ctrl := randomControlChar(rng)
			host = base[:pos] + string(ctrl) + base[pos:]
			// Only leading/trailing ASCII whitespace is trimmed by TrimSpace.
			trimmed := strings.TrimSpace(host)
			expectBadHost = hasControlByte(trimmed) || trimmed == "" || len(trimmed) > 253
		case 3:
			host = fmt.Sprintf("n%d.example.com.", i)
			expectBadHost = true
		}

		port := edgePorts[rng.IntN(len(edgePorts))]
		if rng.IntN(3) == 0 {
			port = rng.IntN(70000) - 2000
		}
		user := ""
		expectBadUser := false
		switch rng.IntN(5) {
		case 0:
			user = ""
		case 1:
			user = "   "
		case 2:
			user = "ubuntu"
		case 3:
			user = "ops" + string(randomControlChar(rng)) + "1"
			expectBadUser = hasControlByte(strings.TrimSpace(user))
		case 4:
			user = "1baduser"
			expectBadUser = true
		}

		norm, err := NormalizeTarget(Target{
			Host:     host,
			Port:     port,
			Username: user,
		})
		if expectBadHost {
			assertProblem(err, "INVALID_HOST", fmt.Sprintf("trial %d host=%q", i, host))
			continue
		}
		if port < 0 || port > 65535 {
			assertProblem(err, "INVALID_PORT", fmt.Sprintf("trial %d port=%d", i, port))
			continue
		}
		if expectBadUser {
			assertProblem(err, "INVALID_USERNAME", fmt.Sprintf("trial %d user=%q", i, user))
			continue
		}
		if err != nil {
			t.Fatalf("trial %d unexpectedly failed for host=%q port=%d user=%q: %v", i, host, port, user, err)
		}
		if norm.Port < 1 || norm.Port > 65535 {
			t.Fatalf("trial %d out-of-range normalized port: %d", i, norm.Port)
		}
		if strings.TrimSpace(user) == "" && norm.Username != "root" {
			t.Fatalf("trial %d expected default root username, got %q", i, norm.Username)
		}
		if strings.HasPrefix(norm.Host, "[") || strings.HasSuffix(norm.Host, "]") || hasControlByte(norm.Host) {
			t.Fatalf("trial %d leaked brackets or control byte in host %q", i, norm.Host)
		}
	}
}

func TestPBTFormatHostKeyType(t *testing.T) {
	const trials = 250
	rng := mrand.New(mrand.NewPCG(0xF024A74B, 0x1D39F024))

	known := map[string]string{
		"ssh-ed25519":                    "ED25519",
		"sk-ssh-ed25519@openssh.com":     "ED25519",
		"ssh-ed25519-cert-v01@openssh.com": "ED25519",
		"ecdsa-sha2-nistp256":            "ECDSA",
		"ecdsa-sha2-nistp384":            "ECDSA",
		"ecdsa-sha2-nistp521":            "ECDSA",
		"sk-ecdsa-sha2-nistp256@openssh.com": "ECDSA",
		"ssh-rsa":                        "RSA",
		"rsa-sha2-256":                   "RSA",
		"rsa-sha2-512":                   "RSA",
		"":                               "",
		"   \t\r\n  ":                    "",
	}
	for in, want := range known {
		if got := FormatHostKeyType(in); got != want {
			t.Fatalf("FormatHostKeyType(%q) = %q, want %q", in, got, want)
		}
		if got := FormatHostKeyType("  " + strings.ToUpper(in) + "\r\n"); got != want {
			t.Fatalf("FormatHostKeyType(upper %q) = %q, want %q", in, got, want)
		}
	}

	keys := make([]string, 0, len(known))
	for k := range known {
		keys = append(keys, k)
	}
	for i := 0; i < trials; i++ {
		var s string
		if rng.IntN(2) == 0 {
			s = keys[rng.IntN(len(keys))]
			if rng.IntN(2) == 0 {
				s = strings.ToUpper(s)
			}
			s = " \t" + s + "\r\n "
		} else {
			buf := make([]byte, rng.IntN(64))
			for j := range buf {
				if rng.IntN(5) == 0 {
					buf[j] = randomControlChar(rng)
				} else {
					buf[j] = byte(32 + rng.IntN(95))
				}
			}
			s = string(buf)
		}
		out := FormatHostKeyType(s)
		if out != FormatHostKeyType(out) {
			t.Fatalf("trial %d: FormatHostKeyType is not idempotent: %q -> %q -> %q", i, s, out, FormatHostKeyType(out))
		}
		if FormatHostKeyType(strings.ToUpper(s)) != out || FormatHostKeyType("  "+s+"  ") != out {
			t.Fatalf("trial %d: FormatHostKeyType not case/whitespace invariant for %q", i, s)
		}
	}
}

func TestPBTBuildAuthMethodsAndParsePrivateKey(t *testing.T) {
	const trials = 260
	rng := mrand.New(mrand.NewPCG(0xA074BEEF, 0x20261226))
	edPEM, ecPEM, encEDPEM, encPass := generateTestOpenSSHPEMs(t)
	validPEMs := []string{edPEM, ecPEM}

	// Verify valid LF, CRLF, and whitespace-padded keys parse cleanly.
	for idx, raw := range validPEMs {
		variants := []string{
			raw,
			strings.ReplaceAll(raw, "\n", "\r\n"),
			"\n" + strings.ReplaceAll(raw, "\n", "\r\n") + "\r\n",
		}
		for vIdx, v := range variants {
			methods, err := buildAuthMethods(Credentials{PrivateKey: v})
			if err != nil || len(methods) != 1 {
				t.Fatalf("valid key %d variant %d failed: methods=%d err=%v", idx, vIdx, len(methods), err)
			}
		}
		// Indented PEM header is rejected by encoding/pem and classified stably as SSH_KEY_INVALID.
		if _, err := buildAuthMethods(Credentials{PrivateKey: "  " + raw}); err != nil {
			var p *Problem
			if !errors.As(err, &p) || p.Code != "SSH_KEY_INVALID" || p.Status != 400 {
				t.Fatalf("indented key %d: expected SSH_KEY_INVALID (400), got %+v (%v)", idx, p, err)
			}
		}
	}
	// Encrypted key succeeds with exact passphrase and fails stably with wrong/empty passphrase.
	if methods, err := buildAuthMethods(Credentials{PrivateKey: encEDPEM, Passphrase: encPass}); err != nil || len(methods) != 1 {
		t.Fatalf("encrypted key with valid passphrase failed: methods=%d err=%v", len(methods), err)
	}
	for _, badPass := range []string{"", "wrong-pass", encPass + "\x00"} {
		_, err := buildAuthMethods(Credentials{PrivateKey: encEDPEM, Passphrase: badPass})
		var p *Problem
		if !errors.As(err, &p) || p.Code != "SSH_KEY_INVALID" || p.Status != 400 {
			t.Fatalf("encrypted key with bad pass %q: expected SSH_KEY_INVALID (400), got %+v (%v)", badPass, p, err)
		}
		if strings.Contains(p.Message, "BEGIN OPENSSH") || strings.Contains(p.Message, encPass) {
			t.Fatalf("error message leaked key/passphrase material: %q", p.Message)
		}
	}
	// Both or neither credentials -> CREDENTIALS_REQUIRED (400).
	for _, creds := range []Credentials{
		{},
		{PrivateKey: "   \t\r\n  "},
		{Password: "pw", PrivateKey: edPEM},
	} {
		_, err := buildAuthMethods(creds)
		var p *Problem
		if !errors.As(err, &p) || p.Code != "CREDENTIALS_REQUIRED" || p.Status != 400 {
			t.Fatalf("expected CREDENTIALS_REQUIRED (400) for %+v, got %+v (%v)", creds, p, err)
		}
	}
	// Password-only returns Password + KeyboardInteractive.
	if methods, err := buildAuthMethods(Credentials{Password: "pw"}); err != nil || len(methods) != 2 {
		t.Fatalf("password-only auth methods unexpected: len=%d err=%v", len(methods), err)
	}

	// Randomized malformed/truncated/corrupted/control-byte PEMs must never panic and must
	// classify consistently as SSH_KEY_INVALID without echoing key bytes.
	encTrials := 0
	for i := 0; i < trials; i++ {
		base := validPEMs[rng.IntN(len(validPEMs))]
		var badKey string
		passphrase := ""
		kind := rng.IntN(6)
		// OpenSSH encrypted keys run bcrypt_pbkdf per parse; cap wrong-passphrase
		// iterations so the full 260-trial PBT stays fast under -race.
		if kind == 4 && encTrials >= 3 {
			kind = rng.IntN(4)
		}
		switch kind {
		case 0:
			// Truncate at a random offset inside the PEM.
			cut := 1 + rng.IntN(len(base)-2)
			badKey = base[:cut]
		case 1:
			// Collapse multiline PEM into a single line or CRLF-stripped blob.
			badKey = strings.ReplaceAll(strings.ReplaceAll(base, "\r", ""), "\n", "")
		case 2:
			// Corrupt a byte inside the base64 body.
			b := []byte(base)
			start := strings.Index(base, "-----") + 32
			end := strings.LastIndex(base, "-----") - 10
			if end > start {
				pos := start + rng.IntN(end-start)
				b[pos] ^= 0x5A
				badKey = string(b)
			} else {
				badKey = "-----BEGIN OPENSSH PRIVATE KEY-----corrupt"
			}
		case 3:
			// Inject a control character inside the PEM body.
			pos := 10 + rng.IntN(len(base)-20)
			badKey = base[:pos] + string(randomControlChar(rng)) + base[pos:]
			// Note: whitespace (\t, \n, \r) inside base64 may still be skipped by Go's base64 decoder.
			if _, parseErr := ssh.ParsePrivateKey([]byte(badKey)); parseErr == nil {
				continue
			}
		case 4:
			// Encrypted key with random wrong passphrase.
			encTrials++
			badKey = encEDPEM
			passphrase = fmt.Sprintf("wrong-%08x", rng.Uint32())
		case 5:
			// Pure random ASCII/control bytes.
			buf := make([]byte, 1+rng.IntN(160))
			for j := range buf {
				if rng.IntN(4) == 0 {
					buf[j] = randomControlChar(rng)
				} else {
					buf[j] = byte(33 + rng.IntN(93))
				}
			}
			badKey = string(buf)
			if strings.TrimSpace(badKey) == "" {
				continue
			}
		}

		// Ensure ssh.ParsePrivateKey parity does not panic either.
		// For encrypted passphrase trials (kind == 4), buildAuthMethods invokes
		// ssh.ParsePrivateKeyWithPassphrase directly so avoid running bcrypt_pbkdf twice.
		var parseErr error
		if passphrase == "" {
			_, parseErr = ssh.ParsePrivateKey([]byte(badKey))
		}
		_, err := buildAuthMethods(Credentials{PrivateKey: badKey, Passphrase: passphrase})
		if passphrase == "" && (parseErr != nil) != (err != nil) {
			t.Fatalf("trial %d: buildAuthMethods error parity mismatch: parseErr=%v authErr=%v", i, parseErr, err)
		}
		if passphrase != "" && err == nil {
			t.Fatalf("trial %d: expected wrong passphrase %q to fail", i, passphrase)
		}
		if err != nil {
			var p *Problem
			if !errors.As(err, &p) || p.Code != "SSH_KEY_INVALID" || p.Status != 400 {
				t.Fatalf("trial %d: expected SSH_KEY_INVALID (400), got %+v (%v)", i, p, err)
			}
			if strings.Contains(p.Message, "BEGIN OPENSSH") || (len(badKey) >= 16 && strings.Contains(p.Message, badKey[:16])) {
				t.Fatalf("trial %d: error message leaked key material: %q", i, p.Message)
			}
		}
	}
}
