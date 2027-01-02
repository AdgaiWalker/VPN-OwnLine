package dataplane

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// ExpectedEndpoint describes a TCP or UDP inbound listener expected to be owned
// by the active sing-box MainPID.
type ExpectedEndpoint struct {
	Proto  string
	Listen string
	Port   int
}

type procNetSocket struct {
	ip    net.IP
	port  int
	uid   int
	inode string
}

// ParseExpectedEndpoints extracts deduplicated TCP/UDP listener expectations
// from a sing-box JSON configuration.
func ParseExpectedEndpoints(cfgBytes []byte) []ExpectedEndpoint {
	var doc struct {
		Inbounds []struct {
			Type       string `json:"type"`
			Network    string `json:"network"`
			Listen     string `json:"listen"`
			ListenPort int    `json:"listen_port"`
		} `json:"inbounds"`
	}
	if len(cfgBytes) == 0 || json.Unmarshal(cfgBytes, &doc) != nil {
		return nil
	}
	seen := map[ExpectedEndpoint]bool{}
	eps := make([]ExpectedEndpoint, 0, len(doc.Inbounds))
	for _, ib := range doc.Inbounds {
		if ib.ListenPort <= 0 || ib.ListenPort > 65535 {
			continue
		}
		typ := strings.ToLower(strings.TrimSpace(ib.Type))
		netw := strings.ToLower(strings.TrimSpace(ib.Network))
		proto := "tcp"
		if typ == "hysteria2" || typ == "tuic" || netw == "udp" {
			proto = "udp"
		}
		listen := strings.Trim(strings.TrimSpace(ib.Listen), "[]")
		ep := ExpectedEndpoint{Proto: proto, Listen: listen, Port: ib.ListenPort}
		if !seen[ep] {
			seen[ep] = true
			eps = append(eps, ep)
		}
	}
	return eps
}

func parseProcNetHexIP(hexIP string) net.IP {
	raw, err := hex.DecodeString(hexIP)
	if err != nil {
		return nil
	}
	if len(raw) == 4 {
		return net.IPv4(raw[3], raw[2], raw[1], raw[0])
	}
	if len(raw) == 16 {
		ip := make(net.IP, 16)
		for w := 0; w < 4; w++ {
			off := w * 4
			ip[off] = raw[off+3]
			ip[off+1] = raw[off+2]
			ip[off+2] = raw[off+1]
			ip[off+3] = raw[off]
		}
		if v4 := ip.To4(); v4 != nil {
			return v4
		}
		return ip
	}
	return nil
}

func parseProcNetSockets(content string, requireListen bool) []procNetSocket {
	out := make([]procNetSocket, 0)
	for idx, line := range strings.Split(content, "\n") {
		if idx == 0 {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 10 {
			continue
		}
		state := strings.ToUpper(fields[3])
		if requireListen && state != "0A" {
			continue
		}
		colon := strings.LastIndexByte(fields[1], ':')
		if colon < 0 || colon+1 >= len(fields[1]) {
			continue
		}
		p, err := strconv.ParseInt(fields[1][colon+1:], 16, 32)
		if err != nil || p <= 0 || p > 65535 {
			continue
		}
		uid, uerr := strconv.Atoi(fields[7])
		if uerr != nil || uid < 0 {
			continue
		}
		inode := fields[9]
		if inode == "" || inode == "0" {
			continue
		}
		out = append(out, procNetSocket{
			ip:    parseProcNetHexIP(fields[1][:colon]),
			port:  int(p),
			uid:   uid,
			inode: inode,
		})
	}
	return out
}

func socketMatchesListen(sockIP net.IP, expectedListen string) bool {
	if sockIP == nil {
		return false
	}
	switch expectedListen {
	case "", "0.0.0.0":
		// Wildcard binds accept 0.0.0.0 or dual-stack ::, never loopback/unicast only.
		return sockIP.IsUnspecified()
	case "::":
		// IPv6/dual-stack wildcard requires :: (rejects IPv4-only 0.0.0.0 and loopback).
		return len(sockIP) == net.IPv6len && sockIP.To4() == nil && sockIP.IsUnspecified()
	default:
		want := net.ParseIP(expectedListen)
		return want != nil && (sockIP.IsUnspecified() || sockIP.Equal(want))
	}
}

func readProcPIDUID(procRoot string, pid int) (int, error) {
	raw, err := os.ReadFile(filepath.Join(procRoot, strconv.Itoa(pid), "status"))
	if err != nil {
		return -1, fmt.Errorf("read proc status for pid %d: %w", pid, err)
	}
	for _, line := range strings.Split(string(raw), "\n") {
		if !strings.HasPrefix(line, "Uid:") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) >= 2 {
			uid, perr := strconv.Atoi(fields[1])
			if perr == nil && uid >= 0 {
				return uid, nil
			}
		}
	}
	return -1, fmt.Errorf("missing Uid in proc status for pid %d", pid)
}

// VerifyPIDOwnsEndpoints verifies that pid owns every expected TCP/UDP socket
// in procRoot/net/{tcp,tcp6,udp,udp6}. When /proc/<pid>/fd is unreadable
// without CAP_SYS_PTRACE, it falls back to matching socket owner UID against
// /proc/<pid>/status plus a TCP dial check for TCP endpoints.
func VerifyPIDOwnsEndpoints(procRoot string, pid int, endpoints []ExpectedEndpoint, dialTCP func(addr string) error) error {
	if len(endpoints) == 0 {
		return nil
	}
	fdDir := filepath.Join(procRoot, strconv.Itoa(pid), "fd")
	permDenied := false
	pidInodes := map[string]bool{}
	entries, err := os.ReadDir(fdDir)
	if err != nil {
		if errors.Is(err, os.ErrPermission) {
			permDenied = true
		} else {
			return fmt.Errorf("read %s: %w", fdDir, err)
		}
	} else {
		for _, entry := range entries {
			target, rerr := os.Readlink(filepath.Join(fdDir, entry.Name()))
			if rerr != nil {
				if errors.Is(rerr, os.ErrPermission) {
					permDenied = true
					break
				}
				continue
			}
			if strings.HasPrefix(target, "socket:[") && strings.HasSuffix(target, "]") {
				inode := target[len("socket:[") : len(target)-1]
				if inode != "" {
					pidInodes[inode] = true
				}
			}
		}
	}

	readSockets := func(files []string, requireListen bool) ([]procNetSocket, error) {
		var socks []procNetSocket
		anyRead := false
		for _, rel := range files {
			raw, rerr := os.ReadFile(filepath.Join(procRoot, rel))
			if rerr != nil {
				if errors.Is(rerr, os.ErrNotExist) {
					continue
				}
				return nil, fmt.Errorf("read %s: %w", rel, rerr)
			}
			anyRead = true
			socks = append(socks, parseProcNetSockets(string(raw), requireListen)...)
		}
		if !anyRead {
			return nil, fmt.Errorf("no proc net tables available under %s for %v", procRoot, files)
		}
		return socks, nil
	}

	var tcpSocks, udpSocks []procNetSocket
	var pidUID int
	uidLoaded := false
	loadUID := func() (int, error) {
		if uidLoaded {
			return pidUID, nil
		}
		u, uerr := readProcPIDUID(procRoot, pid)
		if uerr != nil {
			return -1, uerr
		}
		pidUID = u
		uidLoaded = true
		return pidUID, nil
	}

	for _, ep := range endpoints {
		var socks []procNetSocket
		if ep.Proto == "tcp" {
			if tcpSocks == nil {
				tcpSocks, err = readSockets([]string{"net/tcp", "net/tcp6"}, true)
				if err != nil {
					return err
				}
			}
			socks = tcpSocks
		} else {
			if udpSocks == nil {
				udpSocks, err = readSockets([]string{"net/udp", "net/udp6"}, false)
				if err != nil {
					return err
				}
			}
			socks = udpSocks
		}

		if !permDenied {
			matched := false
			for _, s := range socks {
				if pidInodes[s.inode] && s.port == ep.Port && socketMatchesListen(s.ip, ep.Listen) {
					matched = true
					break
				}
			}
			if !matched {
				return fmt.Errorf("pid %d does not own %s port %d (listen=%q)", pid, ep.Proto, ep.Port, ep.Listen)
			}
			continue
		}

		// Fallback for non-ptrace units (e.g. default admin.service): match socket
		// owner UID against world-readable /proc/<pid>/status plus TCP dial check.
		ownerUID, uerr := loadUID()
		if uerr != nil {
			return uerr
		}
		matched := false
		for _, s := range socks {
			if s.uid == ownerUID && s.port == ep.Port && socketMatchesListen(s.ip, ep.Listen) {
				matched = true
				break
			}
		}
		if !matched {
			return fmt.Errorf("uid %d (pid %d) does not own %s port %d (listen=%q)", ownerUID, pid, ep.Proto, ep.Port, ep.Listen)
		}
		if ep.Proto == "tcp" && dialTCP != nil {
			var candidates []string
			switch ep.Listen {
			case "", "0.0.0.0":
				candidates = []string{net.JoinHostPort("127.0.0.1", strconv.Itoa(ep.Port))}
			case "::":
				candidates = []string{
					net.JoinHostPort("127.0.0.1", strconv.Itoa(ep.Port)),
					net.JoinHostPort("::1", strconv.Itoa(ep.Port)),
				}
			default:
				candidates = []string{net.JoinHostPort(ep.Listen, strconv.Itoa(ep.Port))}
			}
			var derr error
			dialOK := false
			for _, addr := range candidates {
				if derr = dialTCP(addr); derr == nil {
					dialOK = true
					break
				}
			}
			if !dialOK {
				return fmt.Errorf("tcp listener %v not accepting connections: %w", candidates, derr)
			}
		}
	}
	return nil
}

// QuerySingBoxServiceState reads ActiveState, SubState, and MainPID for
// sing-box.service via systemctl show.
func QuerySingBoxServiceState(ctx context.Context) (activeState, subState string, mainPID int, err error) {
	cctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	out, err := exec.CommandContext(cctx, "systemctl", "show", "--property=ActiveState", "--property=SubState", "--property=MainPID", "sing-box").Output()
	if err != nil {
		return "", "", 0, err
	}
	for _, line := range strings.Split(string(out), "\n") {
		k, v, ok := strings.Cut(strings.TrimSpace(line), "=")
		if !ok {
			continue
		}
		switch k {
		case "ActiveState":
			activeState = v
		case "SubState":
			subState = v
		case "MainPID":
			pid, perr := strconv.Atoi(v)
			if perr == nil {
				mainPID = pid
			}
		}
	}
	return activeState, subState, mainPID, nil
}

// VerifySingBoxReady polls queryState and verifies endpoint ownership in
// procRoot until sing-box stays active/running on the same PID and owns all
// expected endpoints across a stability re-check window.
func VerifySingBoxReady(
	ctx context.Context,
	procRoot string,
	cfgBytes []byte,
	settle time.Duration,
	queryState func(context.Context) (string, string, int, error),
	dialTCP func(addr string) error,
) error {
	if strings.TrimSpace(procRoot) == "" {
		procRoot = "/proc"
	}
	endpoints := ParseExpectedEndpoints(cfgBytes)
	window := 5 * time.Second
	pollInterval := 200 * time.Millisecond
	if settle > 0 && settle < 50*time.Millisecond {
		window = 1 * time.Second
		pollInterval = 10 * time.Millisecond
	}
	deadline := time.Now().Add(window)
	for {
		active, sub, pid, err := queryState(ctx)
		if err == nil && (active != "active" || sub != "running" || pid <= 0) {
			err = fmt.Errorf("unit state active=%q sub=%q pid=%d", active, sub, pid)
		}
		if err == nil && len(endpoints) > 0 {
			err = VerifyPIDOwnsEndpoints(procRoot, pid, endpoints, dialTCP)
		}
		if err == nil {
			// Guard against Type=simple units that briefly look active before exiting
			// or lose their listener right after startup.
			wait := settle
			if wait <= 0 {
				wait = 200 * time.Millisecond
				if len(endpoints) == 0 {
					wait = 400 * time.Millisecond
				}
			}
			select {
			case <-time.After(wait):
			case <-ctx.Done():
				return fmt.Errorf("sing-box failed active health check after restart: %w", ctx.Err())
			}
			active2, sub2, pid2, err2 := queryState(ctx)
			if err2 == nil && active2 == "active" && sub2 == "running" && pid2 == pid {
				if len(endpoints) > 0 {
					if eerr := VerifyPIDOwnsEndpoints(procRoot, pid2, endpoints, dialTCP); eerr != nil {
						err = fmt.Errorf("listener check failed on stability re-check: %w", eerr)
					} else {
						return nil
					}
				} else {
					return nil
				}
			} else if err2 != nil {
				err = err2
			} else {
				err = fmt.Errorf("unit did not remain stable (active=%q sub=%q pid=%d->%d)", active2, sub2, pid, pid2)
			}
		}
		if time.Now().After(deadline) || ctx.Err() != nil {
			return fmt.Errorf("sing-box failed active health check after restart: %w", err)
		}
		time.Sleep(pollInterval)
	}
}

// DefaultVerifySingBoxActive verifies that sing-box.service is active/running
// and owns every expected TCP/UDP inbound socket under procRoot (default "/proc").
// It returns nil immediately when LADDER_SKIP_SYSTEMCTL=1 or quotaPaused is true.
func DefaultVerifySingBoxActive(ctx context.Context, procRoot string, cfgBytes []byte, quotaPaused bool) error {
	if os.Getenv("LADDER_SKIP_SYSTEMCTL") == "1" {
		return nil
	}
	// When quota is paused, sing-box.service is intentionally held stopped via
	// ConditionPathExists=!/var/lib/ownline/quota-paused.
	if quotaPaused {
		return nil
	}
	if _, err := exec.LookPath("systemctl"); err != nil {
		return errors.New("systemctl unavailable")
	}
	if _, err := os.Stat("/etc/systemd/system/sing-box.service"); err != nil {
		if _, err2 := os.Stat("/lib/systemd/system/sing-box.service"); err2 != nil {
			return errors.New("sing-box.service unavailable")
		}
	}
	dialTCP := func(addr string) error {
		conn, derr := net.DialTimeout("tcp", addr, 300*time.Millisecond)
		if derr != nil {
			return derr
		}
		_ = conn.Close()
		return nil
	}
	return VerifySingBoxReady(ctx, procRoot, cfgBytes, 0, QuerySingBoxServiceState, dialTCP)
}
