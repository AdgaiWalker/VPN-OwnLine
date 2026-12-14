package sshkit

import (
	"context"
	"encoding/json"
	"net"
	"strings"
	"testing"
	"time"
)

func TestParseServerInputChineseAndSSHCommand(t *testing.T) {
	raw := "服务器公网IP：203.0.113.42\n端口：2222\n用户名：ubuntu\n密码：MyPass#2026"
	got := ParseServerInput(raw)
	if got.Host != "203.0.113.42" || got.Port != 2222 || got.Username != "ubuntu" || got.Password != "MyPass#2026" || !got.HasSecret {
		t.Fatalf("unexpected parse result: %+v", got)
	}
	// Secret must never be marshaled to JSON.
	b, _ := json.Marshal(got)
	if strings.Contains(string(b), "MyPass#2026") {
		t.Fatalf("password leaked into JSON: %s", b)
	}

	cmdParsed := ParseServerInput("ssh -p 2022 root@198.51.100.7")
	if cmdParsed.Host != "198.51.100.7" || cmdParsed.Port != 2022 || cmdParsed.Username != "root" {
		t.Fatalf("unexpected ssh cmd parse: %+v", cmdParsed)
	}

	pem := "IP 198.51.100.9\n-----BEGIN OPENSSH PRIVATE KEY-----\nabc123\n-----END OPENSSH PRIVATE KEY-----"
	pemParsed := ParseServerInput(pem)
	if pemParsed.AuthType != "private_key" || !pemParsed.HasSecret || pemParsed.Host != "198.51.100.9" {
		t.Fatalf("unexpected pem parse: %+v", pemParsed)
	}
}

func TestProbePortsLoopbackTCPAndUDP(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			_ = c.Close()
		}
	}()
	tcpPort := ln.Addr().(*net.TCPAddr).Port

	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer pc.Close()
	go func() {
		buf := make([]byte, 128)
		for {
			n, addr, err := pc.ReadFrom(buf)
			if err != nil {
				return
			}
			_, _ = pc.WriteTo(buf[:n], addr)
		}
	}()
	udpPort := pc.LocalAddr().(*net.UDPAddr).Port

	closedLn, _ := net.Listen("tcp", "127.0.0.1:0")
	closedPort := closedLn.Addr().(*net.TCPAddr).Port
	_ = closedLn.Close()

	res := ProbePorts(context.Background(), "127.0.0.1", []PortSpec{
		{Port: tcpPort, Proto: "tcp"},
		{Port: udpPort, Proto: "udp"},
		{Port: closedPort, Proto: "tcp"},
	}, 500*time.Millisecond)

	if len(res) != 3 || res[0].Status != "open" || res[1].Status != "open" || res[2].Status != "closed" {
		t.Fatalf("unexpected probe results: %+v", res)
	}
	if res[2].FirewallOpen == nil || !*res[2].FirewallOpen {
		t.Fatalf("expected TCP RST closed port to mark firewall_open=true: %+v", res[2])
	}
}
