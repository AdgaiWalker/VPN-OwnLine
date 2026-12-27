package sshkit

import (
	"context"
	"net"
	"strings"
	"testing"
)

func TestProvisionRemoteNodePureGoSSH(t *testing.T) {
	var sawLock, sawUnlock, sawProvision, sawTuning bool
	srv := startFakeSSHServer(t, "test-pass", func(cmd string, stdin []byte) (int, string, string) {
		switch {
		case strings.Contains(cmd, "ARCH=$(uname -m"):
			return 0, "OS_ID=ubuntu\nOS_VER=24.04\nARCH=x86_64\nIS_ROOT=1\nSUDO_OK=1\nMID=0123456789abcdef0123456789abcdef\nSYSTEMD=1\nFREE_KB=4096000\nEXIST_SB=0\nEXIST_CTL=0\nSB_SVC=inactive\nCD_SVC=inactive\nAD_SVC=inactive\n", ""
		case strings.Contains(cmd, "mkdir /run/ownline-node-install.lock"):
			sawLock = true
			return 0, "", ""
		case strings.Contains(cmd, "rmdir /run/ownline-node-install.lock"):
			sawUnlock = true
			return 0, "", ""
		case strings.Contains(cmd, "curl -fsSL"):
			return 0, "", ""
		case strings.Contains(cmd, "sh -s"):
			script := string(stdin)
			if !strings.Contains(script, "/etc/systemd/system/sing-box.service") || !strings.Contains(script, "systemctl is-active --quiet sing-box") || !strings.Contains(script, "PROVISION_OK") {
				return 1, "", "incomplete service install"
			}
			if !strings.Contains(script, "net.ipv4.tcp_congestion_control = bbr") ||
				!strings.Contains(script, "/etc/sysctl.d/99-ownline-net.conf") ||
				!strings.Contains(script, "/etc/modules-load.d/bbr.conf") {
				return 1, "", "missing network tuning"
			}
			sawProvision = true
			sawTuning = true
			return 0, "PROVISION_OK\n", ""
		default:
			return 0, "", ""
		}
	})
	defer func() { _ = srv.ln.Close(); srv.wg.Wait() }()
	addr := srv.ln.Addr().(*net.TCPAddr)

	res, err := ProvisionRemoteNode(context.Background(), ProvisionNodeRequest{
		Target: Target{
			Host:        addr.IP.String(),
			Address:     addr.IP.String(),
			Port:        addr.Port,
			Username:    "root",
			Fingerprint: srv.fingerprint,
		},
		Creds:        Credentials{Password: "test-pass"},
		Name:         "tokyo-1",
		Port:         443,
		Role:         "exit",
		MasterSecret: []byte("0123456789abcdef0123456789abcdef"),
	})
	if err != nil {
		t.Fatalf("ProvisionRemoteNode failed: %v", err)
	}
	if !res.OK || len(res.Nodes) != 2 || !sawLock || !sawUnlock || !sawProvision || !sawTuning {
		t.Fatalf("unexpected result: %+v lock=%v unlock=%v prov=%v tune=%v", res, sawLock, sawUnlock, sawProvision, sawTuning)
	}
	if len(res.Nodes[0].PublicKey) != 43 {
		t.Fatal("missing generated REALITY public key")
	}
	if res.Nodes[0].PrivateKey != "" {
		t.Fatal("private key must not be returned in node records")
	}
}

func TestProvisionRemoteNodeAutoAttachAgentSuccess(t *testing.T) {
	var sawAgentBash, rolledBack bool
	srv := startFakeSSHServer(t, "test-pass", func(cmd string, stdin []byte) (int, string, string) {
		switch {
		case strings.Contains(cmd, "ARCH=$(uname -m"):
			return 0, "OS_ID=ubuntu\nOS_VER=24.04\nARCH=x86_64\nIS_ROOT=1\nSUDO_OK=1\nMID=0123456789abcdef0123456789abcdef\nSYSTEMD=1\nFREE_KB=4096000\nEXIST_SB=0\nEXIST_CTL=0\nSB_SVC=inactive\nCD_SVC=inactive\nAD_SVC=inactive\n", ""
		case strings.Contains(cmd, "bash -s"):
			if !strings.Contains(string(stdin), "ownline-agent") {
				return 1, "", "missing agent script"
			}
			sawAgentBash = true
			return 0, "[INFO] ownline-agent attached for host=test\n", ""
		case strings.Contains(cmd, "sh -s"):
			return 0, "PROVISION_OK\n", ""
		default:
			return 0, "", ""
		}
	})
	defer func() { _ = srv.ln.Close(); srv.wg.Wait() }()
	addr := srv.ln.Addr().(*net.TCPAddr)

	res, err := ProvisionRemoteNode(context.Background(), ProvisionNodeRequest{
		Target: Target{
			Host:        addr.IP.String(),
			Address:     addr.IP.String(),
			Port:        addr.Port,
			Username:    "root",
			Fingerprint: srv.fingerprint,
		},
		Creds:        Credentials{Password: "test-pass"},
		Name:         "tokyo-auto",
		Port:         443,
		Role:         "exit",
		MasterSecret: []byte("0123456789abcdef0123456789abcdef"),
		PrepareAgentAttach: func(host string) (string, func(), error) {
			return "echo '[INFO] ownline-agent attached for host=" + host + "'\n", func() { rolledBack = true }, nil
		},
	})
	if err != nil {
		t.Fatalf("ProvisionRemoteNode failed: %v", err)
	}
	if !res.OK || !sawAgentBash || !res.AgentAttached || res.AgentAttachError != "" || rolledBack {
		t.Fatalf("unexpected auto-attach result: %+v saw=%v rolledBack=%v", res, sawAgentBash, rolledBack)
	}
}

func TestProvisionRemoteNodeAutoAttachAgentDegradesGracefully(t *testing.T) {
	var rolledBack bool
	srv := startFakeSSHServer(t, "test-pass", func(cmd string, stdin []byte) (int, string, string) {
		switch {
		case strings.Contains(cmd, "ARCH=$(uname -m"):
			return 0, "OS_ID=ubuntu\nOS_VER=24.04\nARCH=x86_64\nIS_ROOT=1\nSUDO_OK=1\nMID=0123456789abcdef0123456789abcdef\nSYSTEMD=1\nFREE_KB=4096000\nEXIST_SB=0\nEXIST_CTL=0\nSB_SVC=inactive\nCD_SVC=inactive\nAD_SVC=inactive\n", ""
		case strings.Contains(cmd, "bash -s"):
			return 1, "", "curl failed"
		case strings.Contains(cmd, "sh -s"):
			return 0, "PROVISION_OK\n", ""
		default:
			return 0, "", ""
		}
	})
	defer func() { _ = srv.ln.Close(); srv.wg.Wait() }()
	addr := srv.ln.Addr().(*net.TCPAddr)

	res, err := ProvisionRemoteNode(context.Background(), ProvisionNodeRequest{
		Target: Target{
			Host:        addr.IP.String(),
			Address:     addr.IP.String(),
			Port:        addr.Port,
			Username:    "root",
			Fingerprint: srv.fingerprint,
		},
		Creds:        Credentials{Password: "test-pass"},
		Name:         "tokyo-fallback",
		Port:         443,
		Role:         "exit",
		MasterSecret: []byte("0123456789abcdef0123456789abcdef"),
		PrepareAgentAttach: func(host string) (string, func(), error) {
			return "echo installing ownline-agent\n", func() { rolledBack = true }, nil
		},
	})
	if err != nil {
		t.Fatalf("provisioning must succeed even when agent attach fails: %v", err)
	}
	if !res.OK || len(res.Nodes) != 2 || res.AgentAttached || res.AgentAttachError == "" || !rolledBack {
		t.Fatalf("expected graceful degradation with rollback: %+v rolledBack=%v", res, rolledBack)
	}
}
