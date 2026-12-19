package sshkit

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"testing"

	"golang.org/x/crypto/ssh"
)

type fakeSSHServer struct {
	ln          net.Listener
	fingerprint string
	handler     func(cmd string, stdin []byte) (int, string, string)
	wg          sync.WaitGroup
}

func startFakeSSHServer(t *testing.T, wantPass string, handler func(cmd string, stdin []byte) (int, string, string)) *fakeSSHServer {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	cfg := &ssh.ServerConfig{
		PasswordCallback: func(_ ssh.ConnMetadata, pass []byte) (*ssh.Permissions, error) {
			if string(pass) == wantPass {
				return &ssh.Permissions{}, nil
			}
			return nil, fmt.Errorf("bad password")
		},
	}
	cfg.AddHostKey(signer)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := &fakeSSHServer{
		ln:          ln,
		fingerprint: ssh.FingerprintSHA256(signer.PublicKey()),
		handler:     handler,
	}
	srv.wg.Add(1)
	go func() {
		defer srv.wg.Done()
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				sconn, chans, reqs, err := ssh.NewServerConn(c, cfg)
				if err != nil {
					return
				}
				defer sconn.Close()
				go ssh.DiscardRequests(reqs)
				for ch := range chans {
					if ch.ChannelType() != "session" {
						_ = ch.Reject(ssh.UnknownChannelType, "unsupported")
						continue
					}
					channel, requests, err := ch.Accept()
					if err != nil {
						continue
					}
					go func() {
						defer channel.Close()
						for req := range requests {
							if req.Type == "exec" && len(req.Payload) >= 4 {
								l := binary.BigEndian.Uint32(req.Payload[:4])
								cmd := string(req.Payload[4 : 4+l])
								_ = req.Reply(true, nil)
								var stdinBuf bytes.Buffer
								if strings.Contains(cmd, "sh -s") || strings.Contains(cmd, "cat >") || strings.Contains(cmd, "tar xzf") || strings.Contains(cmd, "--setup-stdin") {
									_, _ = io.Copy(&stdinBuf, channel)
								}
								rc, out, errOut := handler(cmd, stdinBuf.Bytes())
								if out != "" {
									_, _ = channel.Write([]byte(out))
								}
								if errOut != "" {
									_, _ = channel.Stderr().Write([]byte(errOut))
								}
								var statusPayload [4]byte
								binary.BigEndian.PutUint32(statusPayload[:], uint32(rc))
								_, _ = channel.SendRequest("exit-status", false, statusPayload[:])
								return
							}
							_ = req.Reply(false, nil)
						}
					}()
				}
			}(conn)
		}
	}()
	t.Cleanup(func() {
		_ = ln.Close()
		srv.wg.Wait()
	})
	return srv
}

func TestDialSSHTOFUAndZeroPythonPreflight(t *testing.T) {
	if strings.Contains(PosixPreflightScript, "python") {
		t.Fatalf("PosixPreflightScript must not reference python")
	}

	srv := startFakeSSHServer(t, "testpass", func(cmd string, _ []byte) (int, string, string) {
		if strings.Contains(cmd, "OS_ID=") {
			return 0, strings.Join([]string{
				"OS_ID=ubuntu",
				"OS_VER=24.04",
				"ARCH=x86_64",
				"IS_ROOT=1",
				"SUDO_OK=0",
				"MID=0123456789abcdef0123456789abcdef",
				"SYSTEMD=1",
				"FREE_KB=2048000",
				"EXIST_SB=0",
				"EXIST_CTL=0",
				"SB_SVC=inactive",
				"CD_SVC=inactive",
				"AD_SVC=inactive",
			}, "\n") + "\n", ""
		}
		return 0, "", ""
	})
	port := srv.ln.Addr().(*net.TCPAddr).Port

	// 1. Missing fingerprint triggers HOST_KEY_CONFIRMATION (409) with exact fingerprint.
	_, err := CheckController(context.Background(), Target{Host: "127.0.0.1", Port: port, Username: "root"}, Credentials{Password: "testpass"}, false)
	var prob *Problem
	if !errors.As(err, &prob) || prob.Code != "HOST_KEY_CONFIRMATION" || prob.Status != 409 || prob.Fingerprint != srv.fingerprint {
		t.Fatalf("expected HOST_KEY_CONFIRMATION with %s, got %+v (%v)", srv.fingerprint, prob, err)
	}

	// 2. Wrong fingerprint triggers HOST_KEY_CHANGED (409).
	_, err = CheckController(context.Background(), Target{Host: "127.0.0.1", Port: port, Username: "root", Fingerprint: "SHA256:wrong"}, Credentials{Password: "testpass"}, false)
	if !errors.As(err, &prob) || prob.Code != "HOST_KEY_CHANGED" || prob.Status != 409 {
		t.Fatalf("expected HOST_KEY_CHANGED, got %+v (%v)", prob, err)
	}

	// 3. Matching fingerprint passes zero-Python POSIX preflight.
	res, err := CheckController(context.Background(), Target{Host: "127.0.0.1", Port: port, Username: "root", Fingerprint: srv.fingerprint}, Credentials{Password: "testpass"}, false)
	if err != nil {
		t.Fatalf("CheckController failed: %v", err)
	}
	if res["ready_for_install"] != true || res["os"] != "ubuntu" || res["disk_ok"] != true {
		t.Fatalf("unexpected preflight result: %+v", res)
	}
}

func TestStageReaderAndInstallControllerCleanup(t *testing.T) {
	var seenStages []string
	sr := NewStageReader(func(s string) { seenStages = append(seenStages, s) })
	sr.Feed([]byte("noise\n__OWNLINE_STAGE_"))
	sr.Feed([]byte("V1__:core\n__OWNLINE_STAGE_V1__:services\n__OWNLINE_STAGE_V1__:invalid\n"))
	if len(seenStages) != 2 || seenStages[0] != "core" || seenStages[1] != "services" {
		t.Fatalf("unexpected StageReader output: %+v", seenStages)
	}

	var cmds []string
	var mu sync.Mutex
	srv := startFakeSSHServer(t, "testpass", func(cmd string, stdin []byte) (int, string, string) {
		mu.Lock()
		cmds = append(cmds, cmd)
		mu.Unlock()
		if strings.Contains(cmd, "sha256sum") {
			sum := sha256.Sum256(stdin)
			return 0, hex.EncodeToString(sum[:]) + "\n", ""
		}
		if strings.Contains(cmd, "--setup-stdin") {
			return 0, "__OWNLINE_STAGE_V1__:core\n__OWNLINE_STAGE_V1__:services\n", ""
		}
		return 0, "", ""
	})
	port := srv.ln.Addr().(*net.TCPAddr).Port

	var progress []string
	res, err := InstallController(context.Background(), InstallRequest{
		Target:       Target{Host: "127.0.0.1", Port: port, Username: "root", Fingerprint: srv.fingerprint},
		Creds:        Credentials{Password: "testpass"},
		MachineID:    "0123456789abcdef0123456789abcdef",
		Architecture: "x86_64",
		PayloadTarGz: []byte("fake-tar"),
		SkipDelivery: true,
	}, func(s string) { progress = append(progress, s) })
	if err != nil {
		t.Fatalf("InstallController failed: %v", err)
	}
	if !res.Verified {
		t.Fatalf("expected verified install result")
	}
	joined := strings.Join(cmds, "\n")
	if !strings.Contains(joined, "mkdir /run/ownline-local-install.lock") || !strings.Contains(joined, "rmdir /run/ownline-local-install.lock") {
		t.Fatalf("expected lock acquire and cleanup commands, got:\n%s", joined)
	}
}

func TestInstallControllerFallback84OwnlinedRelay(t *testing.T) {
	attempts := 0
	uploaded := false
	srv := startFakeSSHServer(t, "testpass", func(cmd string, stdin []byte) (int, string, string) {
		if strings.Contains(cmd, "ownlined-linux-amd64") && strings.Contains(cmd, "sha256sum") {
			uploaded = true
			sum := sha256.Sum256(stdin)
			return 0, hex.EncodeToString(sum[:]) + "\n", ""
		}
		if strings.Contains(cmd, "--setup-stdin") {
			attempts++
			if attempts == 1 {
				return 84, "", "need ownlined relay"
			}
			return 0, "__OWNLINE_STAGE_V1__:services\n", ""
		}
		return 0, "", ""
	})
	defer func() { _ = srv.ln.Close(); srv.wg.Wait() }()
	port := srv.ln.Addr().(*net.TCPAddr).Port

	res, err := InstallController(context.Background(), InstallRequest{
		Target:         Target{Host: "127.0.0.1", Port: port, Username: "root", Fingerprint: srv.fingerprint},
		Creds:          Credentials{Password: "testpass"},
		MachineID:      "0123456789abcdef0123456789abcdef",
		Architecture:   "x86_64",
		PayloadTarGz:   []byte("fake-tar"),
		OwnlinedBinary: []byte("FAKE-OWNLINED-ELF"),
		SkipDelivery:   true,
	}, nil)
	if err != nil || !res.Verified || !uploaded || attempts != 2 {
		t.Fatalf("expected 84->relay->0 success, res=%+v err=%v uploaded=%v attempts=%d", res, err, uploaded, attempts)
	}
	if !strings.Contains(installGuardShell, `! systemctl is-active --quiet "$s" || exit 3`) {
		t.Fatalf("installGuardShell must exit 0 when target services are inactive")
	}
}
