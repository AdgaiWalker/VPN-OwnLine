package sshkit

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"
)

type Problem struct {
	Code        string
	Message     string
	Status      int
	Fingerprint string
	HostKeyType string
}

// FormatHostKeyType maps an SSH wire key type (e.g. "ssh-ed25519") to a
// concise display label (e.g. "ED25519", "ECDSA", "RSA").
func FormatHostKeyType(keyType string) string {
	kt := strings.ToLower(strings.TrimSpace(keyType))
	switch {
	case kt == ssh.KeyAlgoED25519 || kt == ssh.KeyAlgoSKED25519 || strings.HasPrefix(kt, "ssh-ed25519"):
		return "ED25519"
	case strings.HasPrefix(kt, "ecdsa-sha2-") || strings.HasPrefix(kt, "sk-ecdsa-sha2-"):
		return "ECDSA"
	case kt == ssh.KeyAlgoRSA || kt == ssh.KeyAlgoRSASHA256 || kt == ssh.KeyAlgoRSASHA512 || strings.HasPrefix(kt, "ssh-rsa"):
		return "RSA"
	case kt == "":
		return ""
	default:
		return strings.ToUpper(kt)
	}
}

func (p *Problem) Error() string {
	return p.Message
}

type Target struct {
	Host              string
	Address           string
	Port              int
	Username          string
	Fingerprint       string
	PinnedFingerprint string
}

type Credentials struct {
	Password   string
	PrivateKey string
	Passphrase string
}

type Client struct {
	conn        *ssh.Client
	Fingerprint string
	HostKeyType string
	HostKeyB64  string
	Target      Target
}

var (
	validUserRe = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_-]{0,31}$`)
	validHostRe = regexp.MustCompile(`^(?:[A-Za-z0-9](?:[A-Za-z0-9._-]*[A-Za-z0-9])?|[0-9a-fA-F:]+)$`)
)

func NormalizeTarget(t Target) (Target, error) {
	host := strings.TrimSpace(t.Host)
	host = strings.TrimPrefix(host, "[")
	host = strings.TrimSuffix(host, "]")
	if host == "" || len(host) > 253 || !validHostRe.MatchString(host) {
		return Target{}, &Problem{Code: "INVALID_HOST", Message: "无效的服务器地址。", Status: 400}
	}
	port := t.Port
	if port == 0 {
		port = 22
	}
	if port < 1 || port > 65535 {
		return Target{}, &Problem{Code: "INVALID_PORT", Message: "无效的 SSH 端口。", Status: 400}
	}
	user := strings.TrimSpace(t.Username)
	if user == "" {
		user = "root"
	}
	if !validUserRe.MatchString(user) {
		return Target{}, &Problem{Code: "INVALID_USERNAME", Message: "无效的 SSH 用户名。", Status: 400}
	}
	addr := strings.TrimSpace(t.Address)
	if addr == "" {
		addr = host
	}
	pinned := strings.TrimSpace(t.PinnedFingerprint)
	if pinned == "" {
		pinned = strings.TrimSpace(t.Fingerprint)
	}
	return Target{
		Host:              host,
		Address:           addr,
		Port:              port,
		Username:          user,
		Fingerprint:       pinned,
		PinnedFingerprint: strings.TrimSpace(t.PinnedFingerprint),
	}, nil
}

func buildAuthMethods(creds Credentials) ([]ssh.AuthMethod, error) {
	hasPass := creds.Password != ""
	hasKey := strings.TrimSpace(creds.PrivateKey) != ""
	if hasPass == hasKey {
		return nil, &Problem{Code: "CREDENTIALS_REQUIRED", Message: "请提供 SSH 密码或私钥之一。", Status: 400}
	}
	if hasKey {
		var signer ssh.Signer
		var err error
		if creds.Passphrase != "" {
			signer, err = ssh.ParsePrivateKeyWithPassphrase([]byte(creds.PrivateKey), []byte(creds.Passphrase))
		} else {
			signer, err = ssh.ParsePrivateKey([]byte(creds.PrivateKey))
		}
		if err != nil {
			return nil, &Problem{Code: "SSH_KEY_INVALID", Message: "SSH 私钥解析失败，请核对私钥格式或口令。", Status: 400}
		}
		return []ssh.AuthMethod{ssh.PublicKeys(signer)}, nil
	}
	return []ssh.AuthMethod{
		ssh.Password(creds.Password),
		ssh.KeyboardInteractive(func(_, _ string, questions []string, _ []bool) ([]string, error) {
			ans := make([]string, len(questions))
			for i := range questions {
				ans[i] = creds.Password
			}
			return ans, nil
		}),
	}, nil
}

func DialSSH(ctx context.Context, rawTarget Target, creds Credentials) (*Client, error) {
	target, err := NormalizeTarget(rawTarget)
	if err != nil {
		return nil, err
	}
	authMethods, err := buildAuthMethods(creds)
	if err != nil {
		return nil, err
	}

	var mu sync.Mutex
	var capturedFP, capturedType, capturedB64 string
	var hostKeyErr *Problem

	cfg := &ssh.ClientConfig{
		User:    target.Username,
		Auth:    authMethods,
		Timeout: 15 * time.Second,
		HostKeyAlgorithms: []string{
			ssh.KeyAlgoED25519,
			ssh.KeyAlgoECDSA256,
			ssh.KeyAlgoECDSA384,
			ssh.KeyAlgoECDSA521,
			ssh.KeyAlgoRSASHA256,
			ssh.KeyAlgoRSASHA512,
		},
		HostKeyCallback: func(_ string, _ net.Addr, key ssh.PublicKey) error {
			fp := ssh.FingerprintSHA256(key)
			hkLabel := FormatHostKeyType(key.Type())
			mu.Lock()
			capturedFP = fp
			capturedType = key.Type()
			capturedB64 = base64.StdEncoding.EncodeToString(key.Marshal())
			mu.Unlock()
			if target.Fingerprint == "" {
				hostKeyErr = &Problem{
					Code:        "HOST_KEY_CONFIRMATION",
					Message:     "首次连接，请核对服务器 SSH 指纹后再继续。",
					Status:      409,
					Fingerprint: fp,
					HostKeyType: hkLabel,
				}
				return hostKeyErr
			}
			if subtle.ConstantTimeCompare([]byte(fp), []byte(target.Fingerprint)) != 1 {
				hostKeyErr = &Problem{
					Code:        "HOST_KEY_CHANGED",
					Message:     "服务器 SSH 指纹发生变化，已中止连接。",
					Status:      409,
					Fingerprint: fp,
					HostKeyType: hkLabel,
				}
				return hostKeyErr
			}
			return nil
		},
	}

	addr := net.JoinHostPort(target.Address, strconv.Itoa(target.Port))
	dialer := net.Dialer{Timeout: 15 * time.Second}
	rawConn, err := dialer.DialContext(ctx, "tcp", addr)
	if err != nil {
		if isTimeoutErr(err) {
			return nil, &Problem{Code: "SSH_TIMEOUT", Message: "SSH 连接超时，请检查服务器 IP 与 22 端口。", Status: 504}
		}
		return nil, &Problem{Code: "SSH_UNAVAILABLE", Message: "无法连接目标服务器 SSH 端口。", Status: 502}
	}

	_ = rawConn.SetDeadline(time.Now().Add(15 * time.Second))
	stop := context.AfterFunc(ctx, func() { _ = rawConn.Close() })
	c, chans, reqs, err := ssh.NewClientConn(rawConn, addr, cfg)
	stop()
	_ = rawConn.SetDeadline(time.Time{})
	if err != nil {
		_ = rawConn.Close()
		if hostKeyErr != nil {
			return nil, hostKeyErr
		}
		msg := strings.ToLower(err.Error())
		if strings.Contains(msg, "unable to authenticate") || strings.Contains(msg, "no supported methods remain") {
			return nil, &Problem{Code: "SSH_AUTH_FAILED", Message: "SSH 认证失败，请检查用户名与密码/私钥。", Status: 401}
		}
		return nil, &Problem{Code: "SSH_UNAVAILABLE", Message: "SSH 握手失败，请检查服务器状态。", Status: 502}
	}

	return &Client{
		conn:        ssh.NewClient(c, chans, reqs),
		Fingerprint: capturedFP,
		HostKeyType: capturedType,
		HostKeyB64:  capturedB64,
		Target:      target,
	}, nil
}

func (c *Client) Close() error {
	if c == nil || c.conn == nil {
		return nil
	}
	return c.conn.Close()
}

type RunResult struct {
	ExitCode int
	Stdout   string
	Stderr   string
}

func (c *Client) Run(ctx context.Context, cmd string, stdin []byte, onStdout func([]byte)) (RunResult, error) {
	if err := ctx.Err(); err != nil {
		return RunResult{ExitCode: -1}, err
	}
	stopSess := context.AfterFunc(ctx, func() { _ = c.conn.Close() })
	sess, err := c.conn.NewSession()
	if !stopSess() {
		if sess != nil {
			_ = sess.Close()
		}
		if cerr := ctx.Err(); cerr != nil {
			return RunResult{ExitCode: -1}, cerr
		}
		return RunResult{ExitCode: -1}, context.Canceled
	}
	if err != nil {
		return RunResult{}, err
	}
	defer sess.Close()

	if len(stdin) > 0 {
		sess.Stdin = bytes.NewReader(stdin)
	}
	var outBuf, errBuf bytes.Buffer
	if onStdout != nil {
		sess.Stdout = &callbackWriter{buf: &outBuf, max: 256 * 1024, fn: onStdout}
	} else {
		sess.Stdout = &boundedWriter{buf: &outBuf, max: 256 * 1024}
	}
	sess.Stderr = &boundedWriter{buf: &errBuf, max: 64 * 1024}

	done := make(chan error, 1)
	go func() {
		done <- sess.Run(cmd)
	}()

	select {
	case <-ctx.Done():
		_ = sess.Signal(ssh.SIGKILL)
		_ = sess.Close()
		// SSH stream copying may still be draining. Avoid racing those buffers.
		return RunResult{ExitCode: -1}, ctx.Err()
	case runErr := <-done:
		exitCode := 0
		if runErr != nil {
			var ee *ssh.ExitError
			if errors.As(runErr, &ee) {
				exitCode = ee.ExitStatus()
				runErr = nil
			}
		}
		return RunResult{ExitCode: exitCode, Stdout: outBuf.String(), Stderr: errBuf.String()}, runErr
	}
}

func (c *Client) UploadVerified(ctx context.Context, remotePath string, data []byte) (string, error) {
	sum := sha256.Sum256(data)
	expected := hex.EncodeToString(sum[:])
	cmd := fmt.Sprintf("umask 077; cat > %s && sha256sum %s | awk '{print $1}'", ShellQuote(remotePath), ShellQuote(remotePath))
	res, err := c.Run(ctx, cmd, data, nil)
	if err != nil || res.ExitCode != 0 {
		return "", fmt.Errorf("remote upload failed (rc=%d)", res.ExitCode)
	}
	got := strings.TrimSpace(res.Stdout)
	if subtle.ConstantTimeCompare([]byte(got), []byte(expected)) != 1 {
		_, _ = c.Run(ctx, "rm -f "+ShellQuote(remotePath), nil, nil)
		return "", fmt.Errorf("remote upload sha256 mismatch")
	}
	return expected, nil
}

func ShellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "'\"'\"'") + "'"
}

type boundedWriter struct {
	buf *bytes.Buffer
	max int
}

func (w *boundedWriter) Write(p []byte) (int, error) {
	if rem := w.max - w.buf.Len(); rem > 0 {
		if len(p) > rem {
			_, _ = w.buf.Write(p[:rem])
		} else {
			_, _ = w.buf.Write(p)
		}
	}
	return len(p), nil
}

type callbackWriter struct {
	buf *bytes.Buffer
	max int
	fn  func([]byte)
}

func (w *callbackWriter) Write(p []byte) (int, error) {
	if rem := w.max - w.buf.Len(); rem > 0 {
		if len(p) > rem {
			_, _ = w.buf.Write(p[:rem])
		} else {
			_, _ = w.buf.Write(p)
		}
	}
	if w.fn != nil && len(p) > 0 {
		cp := make([]byte, len(p))
		copy(cp, p)
		w.fn(cp)
	}
	return len(p), nil
}

var RemoteStages = map[string]bool{
	"preflight": true, "dependencies": true, "core": true, "deploy": true,
	"address": true, "config": true, "tuning": true, "firewall": true,
	"gateway": true, "services": true, "selfcheck": true,
}

type StageReader struct {
	report  func(string)
	pending []byte
	discard bool
}

func NewStageReader(report func(string)) *StageReader {
	return &StageReader{report: report}
}

func (r *StageReader) Feed(chunk []byte) {
	const prefix = "__OWNLINE_STAGE_V1__:"
	parts := bytes.Split(chunk, []byte("\n"))
	for i, part := range parts {
		if !r.discard {
			r.pending = append(r.pending, part...)
			if len(r.pending) > 128 {
				r.pending = nil
				r.discard = true
			}
		}
		if i < len(parts)-1 {
			if !r.discard && bytes.HasPrefix(r.pending, []byte(prefix)) {
				code := strings.TrimSpace(string(r.pending[len(prefix):]))
				if RemoteStages[code] && r.report != nil {
					r.report(code)
				}
			}
			r.pending = nil
			r.discard = false
		}
	}
}

var _ io.Writer = (*boundedWriter)(nil)
