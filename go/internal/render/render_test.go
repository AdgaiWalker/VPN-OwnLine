package render

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/contracts"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/core"
)

func sampleNodes() []core.Node {
	return []core.Node{
		{
			Name:        "us-reality",
			Host:        "203.0.113.10",
			Port:        443,
			Role:        "exit",
			Type:        "vless",
			ExitCountry: "US",
			Enabled:     true,
			UUID:        "11111111-2222-3333-4444-555555555555",
			PublicKey:   "test-pbk-01",
			PrivateKey:  "test-priv-01",
			ShortID:     "abcd1234",
			SNI:         "www.cloudflare.com",
		},
		{
			Name:         "us-hy2",
			Host:         "203.0.113.10",
			Port:         8443,
			Role:         "exit",
			Type:         "hysteria2",
			ExitCountry:  "US",
			Enabled:      true,
			Password:     "hy2-secret",
			ObfsPassword: "hy2-obfs",
			SNI:          "hy2.example.com",
			UpMbps:       150,
			DownMbps:     400,
		},
	}
}

func TestRenderSingBoxConfigVLESSAndHY2(t *testing.T) {
	raw, err := RenderSingBoxConfig(sampleNodes(), SingBoxOptions{})
	if err != nil {
		t.Fatalf("RenderSingBoxConfig failed: %v", err)
	}
	var cfg map[string]any
	if err := json.Unmarshal(raw, &cfg); err != nil {
		t.Fatalf("invalid sing-box JSON: %v", err)
	}
	inbounds, ok := cfg["inbounds"].([]any)
	if !ok || len(inbounds) != 2 {
		t.Fatalf("expected 2 inbounds, got %v", cfg["inbounds"])
	}
	ib0 := inbounds[0].(map[string]any)
	ib1 := inbounds[1].(map[string]any)
	if ib0["type"] != "vless" || ib1["type"] != "hysteria2" {
		t.Fatalf("unexpected inbound types: %v, %v", ib0["type"], ib1["type"])
	}
}

func TestRenderSingBoxFailClosedResidentialISP(t *testing.T) {
	isp := &core.ISPConfig{
		Type:       "socks",
		Server:     "198.51.100.20",
		ServerPort: 1080,
		Username:   "ispuser",
		Password:   "isppass",
		UDP:        false,
	}
	raw, err := RenderSingBoxConfig(sampleNodes(), SingBoxOptions{
		ISP:           isp,
		FailClosedISP: true,
	})
	if err != nil {
		t.Fatalf("RenderSingBoxConfig fail-closed ISP failed: %v", err)
	}
	var cfg map[string]any
	if err := json.Unmarshal(raw, &cfg); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}

	route := cfg["route"].(map[string]any)
	if route["final"] != "isp-out" {
		t.Fatalf("expected fail-closed route.final == isp-out, got %v", route["final"])
	}

	// Zero VPS IP leak and sing-box 1.14 compatibility: no "direct" or deprecated "block" outbound.
	outbounds := cfg["outbounds"].([]any)
	hasISP := false
	for _, item := range outbounds {
		ob := item.(map[string]any)
		if ob["type"] == "direct" || ob["tag"] == "direct" {
			t.Fatalf("fail-closed ISP config must not contain direct outbound: %+v", ob)
		}
		if ob["type"] == "block" {
			t.Fatalf("sing-box 1.14 removed block outbound type: %+v", ob)
		}
		if ob["tag"] == "isp-out" && ob["type"] == "socks" {
			hasISP = true
		}
	}
	if !hasISP || len(outbounds) != 1 {
		t.Fatalf("expected only isp-out outbound, got %+v", outbounds)
	}

	// UDP must be rejected when isp.UDP == false.
	rules := route["rules"].([]any)
	foundUDPReject := false
	for _, item := range rules {
		r := item.(map[string]any)
		if r["network"] == "udp" && r["action"] == "reject" {
			foundUDPReject = true
		}
	}
	if !foundUDPReject {
		t.Fatalf("expected UDP reject rule when ISP UDP is disabled")
	}

	// DNS must detour through isp-out.
	dnsCfg := cfg["dns"].(map[string]any)
	if dnsCfg["final"] != "isp-dns" {
		t.Fatalf("expected dns.final == isp-dns, got %v", dnsCfg["final"])
	}
}

func TestRenderSingBoxAIOnlyResidentialSplit(t *testing.T) {
	aiDomains, err := contracts.LoadAIDomains()
	if err != nil {
		t.Fatalf("LoadAIDomains failed: %v", err)
	}
	isp := &core.ISPConfig{
		Type:       "socks",
		Server:     "198.51.100.30",
		ServerPort: 1080,
		UDP:        true,
	}
	raw, err := RenderSingBoxConfig(sampleNodes(), SingBoxOptions{
		ISP:       isp,
		AIOnlyISP: true,
	})
	if err != nil {
		t.Fatalf("RenderSingBoxConfig AI-only ISP failed: %v", err)
	}
	text := string(raw)
	for _, kw := range aiDomains.Keywords {
		if !strings.Contains(text, kw) {
			t.Fatalf("missing AI keyword %q in AI-only sing-box config", kw)
		}
	}
	for _, suf := range aiDomains.Suffixes {
		if !strings.Contains(text, suf) {
			t.Fatalf("missing AI suffix %q in AI-only sing-box config", suf)
		}
	}

	var cfg map[string]any
	if err := json.Unmarshal(raw, &cfg); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}
	route := cfg["route"].(map[string]any)
	if route["final"] != "direct" {
		t.Fatalf("expected route.final == direct for AI-only split, got %v", route["final"])
	}
	dnsCfg := cfg["dns"].(map[string]any)
	if dnsCfg["final"] != "exit-dns" {
		t.Fatalf("expected dns.final == exit-dns for AI-only split, got %v", dnsCfg["final"])
	}
}

func TestRenderClashAndShadowrocketDoHSTUNAndAI(t *testing.T) {
	aiDomains, err := contracts.LoadAIDomains()
	if err != nil {
		t.Fatalf("LoadAIDomains failed: %v", err)
	}
	nodes := sampleNodes()

	clashBytes, err := RenderClashYAML(nodes)
	if err != nil {
		t.Fatalf("RenderClashYAML failed: %v", err)
	}
	clash := string(clashBytes)
	for _, needle := range []string{
		"https://223.5.5.5/dns-query",
		"https://1.1.1.1/dns-query",
		"AND,((NETWORK,UDP),(DST-PORT,3478)),REJECT",
		"AND,((NETWORK,UDP),(DST-PORT,5349)),REJECT",
		"AND,((NETWORK,UDP),(DST-PORT,19302)),REJECT",
		"AND,((NETWORK,UDP),(DST-PORT,19305)),REJECT",
		"type: vless",
		"type: hysteria2",
	} {
		if !strings.Contains(clash, needle) {
			t.Fatalf("Clash YAML missing %q", needle)
		}
	}
	for _, kw := range aiDomains.Keywords {
		if !strings.Contains(clash, "DOMAIN-KEYWORD,"+kw+",AI-Services") {
			t.Fatalf("Clash YAML missing AI keyword rule for %q", kw)
		}
	}
	for _, suf := range aiDomains.Suffixes {
		if !strings.Contains(clash, "DOMAIN-SUFFIX,"+suf+",AI-Services") {
			t.Fatalf("Clash YAML missing AI suffix rule for %q", suf)
		}
	}

	srBytes, err := RenderShadowrocketConf(nodes)
	if err != nil {
		t.Fatalf("RenderShadowrocketConf failed: %v", err)
	}
	sr := string(srBytes)
	for _, needle := range []string{
		"[General]",
		"dns-server = https://223.5.5.5/dns-query",
		"AND,((PROTOCOL,UDP),(DEST-PORT,3478)),REJECT-NO-DROP",
		"AND,((PROTOCOL,UDP),(DEST-PORT,19302)),REJECT-NO-DROP",
		"FINAL,PROXY,dns-failed",
	} {
		if !strings.Contains(sr, needle) {
			t.Fatalf("Shadowrocket conf missing %q", needle)
		}
	}
	for _, suf := range aiDomains.Suffixes {
		if !strings.Contains(sr, "DOMAIN-SUFFIX,"+suf+",PROXY") {
			t.Fatalf("Shadowrocket conf missing AI suffix rule for %q", suf)
		}
	}
}

func TestIPv6ControlCharSafetyAndDeterminism(t *testing.T) {
	nodes := []core.Node{
		{
			Name:      "evil\r\n-injected\u2028node\x00",
			Host:      "[2001:db8::1]\r\n",
			Port:      443,
			Role:      "exit",
			Type:      "vless",
			Enabled:   true,
			UUID:      "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee",
			PublicKey: "pbk\nline2",
			ShortID:   "deadbeef",
			SNI:       "sni.example.com\r\n",
		},
	}

	clash1, err := RenderClashYAML(nodes)
	if err != nil {
		t.Fatalf("RenderClashYAML failed: %v", err)
	}
	clash2, err := RenderClashYAML(nodes)
	if err != nil {
		t.Fatalf("second RenderClashYAML failed: %v", err)
	}
	if !bytes.Equal(clash1, clash2) {
		t.Fatalf("RenderClashYAML output is not deterministic")
	}

	clashText := string(clash1)
	if strings.Contains(clashText, "\r") || strings.Contains(clashText, "\x00") || strings.Contains(clashText, "\u2028") {
		t.Fatalf("Clash YAML leaked raw control characters")
	}
	if !strings.Contains(clashText, `server: "2001:db8::1"`) {
		t.Fatalf("expected stripped IPv6 server in Clash YAML, got:\n%s", clashText)
	}
	if !strings.Contains(clashText, "IP-CIDR6,2001:db8::1/128,DIRECT,no-resolve") {
		t.Fatalf("expected IP-CIDR6 direct rule for IPv6 host")
	}

	sr1, err := RenderShadowrocketConf(nodes)
	if err != nil {
		t.Fatalf("RenderShadowrocketConf failed: %v", err)
	}
	sr2, err := RenderShadowrocketConf(nodes)
	if err != nil {
		t.Fatalf("second RenderShadowrocketConf failed: %v", err)
	}
	if !bytes.Equal(sr1, sr2) {
		t.Fatalf("RenderShadowrocketConf output is not deterministic")
	}
	if !strings.Contains(string(sr1), "IP-CIDR6,2001:db8::1/128,DIRECT,no-resolve") {
		t.Fatalf("expected IP-CIDR6 direct rule in Shadowrocket conf")
	}

	sb1, err := RenderSingBoxConfig(nodes, SingBoxOptions{})
	if err != nil {
		t.Fatalf("RenderSingBoxConfig failed: %v", err)
	}
	sb2, err := RenderSingBoxConfig(nodes, SingBoxOptions{})
	if err != nil {
		t.Fatalf("second RenderSingBoxConfig failed: %v", err)
	}
	if !bytes.Equal(sb1, sb2) {
		t.Fatalf("RenderSingBoxConfig output is not deterministic")
	}
	if strings.Contains(string(sb1), `"type": "block"`) {
		t.Fatalf("RenderSingBoxConfig must not emit deprecated block outbound")
	}
}

func TestClashEmptyErrorDedupAndHY2EmptyObfs(t *testing.T) {
	if _, err := RenderClashYAML([]core.Node{{Name: "off", Host: "203.0.113.1", Port: 443, Enabled: false}}); err == nil {
		t.Fatalf("expected error on empty renderable node list")
	}
	nodes := []core.Node{
		{Name: "same", DisplayName: "US Node", Host: "203.0.113.10", Port: 443, Role: "exit", Type: "vless", Enabled: true, UUID: "u1", PublicKey: "p1", ShortID: "s1"},
		{Name: "same-hy2", DisplayName: "US Node", Host: "203.0.113.10", Port: 443, Role: "exit", Type: "hysteria2", Enabled: true, Password: "pw1", ObfsPassword: ""},
	}
	raw, err := RenderClashYAML(nodes)
	if err != nil {
		t.Fatalf("RenderClashYAML failed: %v", err)
	}
	txt := string(raw)
	if !strings.Contains(txt, `name: "US Node"`) || !strings.Contains(txt, `name: "US Node-2"`) {
		t.Fatalf("expected deduplicated node names in Clash YAML:\n%s", txt)
	}
	if strings.Contains(txt, "obfs: salamander") {
		t.Fatalf("expected no obfs: salamander when ObfsPassword is empty:\n%s", txt)
	}
}

func TestDirectRulesCoverResidentialISPIngressAndVerifiedExit(t *testing.T) {
	nodes := []core.Node{{
		Name: "sv", Host: "43.153.56.137", Port: 443, Role: "exit", Type: "vless", Enabled: true, Local: true,
		UUID: "11111111-1111-4111-8111-111111111111", PublicKey: "PUBKEY", ShortID: "abcd1234", SNI: "www.apple.com",
		ExitIP: "168.158.185.30",
		ISP:    &core.ISPConfig{Type: "socks", Server: "168.158.184.163", ServerPort: 6174, Username: "u", Password: "p"},
	}}
	clash, err := RenderClashYAML(nodes)
	if err != nil {
		t.Fatalf("RenderClashYAML failed: %v", err)
	}
	text := string(clash)
	if !strings.Contains(text, "IP-CIDR,168.158.184.163/32,DIRECT,no-resolve") {
		t.Fatalf("ISP ingress must remain direct to avoid routing loop:\n%s", text)
	}
	if !strings.Contains(text, "IP-CIDR,168.158.185.30/32,DIRECT,no-resolve") {
		t.Fatalf("verified exit IP must remain direct:\n%s", text)
	}
	if !strings.Contains(text, "udp: false") {
		t.Fatalf("global ISP without UDP must keep udp: false:\n%s", text)
	}

	nodes[0].ISP.AIOnly = true
	clashAIOnly, err := RenderClashYAML(nodes)
	if err != nil {
		t.Fatalf("RenderClashYAML ai_only failed: %v", err)
	}
	if !strings.Contains(string(clashAIOnly), "udp: true") {
		t.Fatalf("ai_only ISP must allow udp: true for general Clash VLESS traffic:\n%s", string(clashAIOnly))
	}
}
