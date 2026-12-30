package render

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"strconv"
	"strings"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/contracts"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/core"
)

const (
	domesticDoH    = "https://223.5.5.5/dns-query"
	domesticDoHAlt = "https://223.6.6.6/dns-query"
	globalDoH      = "https://1.1.1.1/dns-query"
	globalDoHAlt   = "https://8.8.8.8/dns-query"
)

var (
	stunBlockPorts = []int{3478, 5349, 19302, 19305}

	fakeIPFilter = []string{
		"+.lan",
		"+.local",
		"+.msftconnecttest.com",
		"+.msftncsi.com",
		"captive.apple.com",
		"time.*.com",
		"ntp.*.com",
		"+.ntp.org.cn",
		"localhost.ptlogin2.qq.com",
		"localhost.weixin.qq.com",
	}

	domesticDirectSuffixes = []string{
		"cn", "qq.com", "weixin.qq.com", "servicewechat.com", "wechat.com",
		"tencent.com", "qcloud.com", "myqcloud.com", "gtimg.com", "qpic.cn",
		"qqmail.com", "deepseek.com", "moonshot.cn", "kimi.com", "zhipuai.cn",
		"bigmodel.cn", "doubao.com", "volces.com", "feishu.cn", "larkoffice.com",
		"dingtalk.com", "alipay.com", "alicdn.com", "aliyun.com", "aliyuncs.com",
		"alibabacloud.com", "taobao.com", "tmall.com", "1688.com", "ele.me",
		"amap.com", "autonavi.com", "baidu.com", "bdstatic.com", "bdimg.com",
		"bilibili.com", "hdslb.com", "jd.com", "163.com", "126.net",
		"netease.com", "weibo.com", "douyin.com", "bytedance.com", "toutiao.com",
		"xiaohongshu.com", "meituan.com", "dianping.com", "pinduoduo.com",
		"zhihu.com", "csdn.net", "gitee.com", "mi.com", "xiaomi.com",
		"huawei.com", "ctrip.com", "12306.cn", "kuaishou.com", "iqiyi.com",
		"youku.com", "wps.cn", "mihoyo.com",
	}
)

// SingBoxOptions controls sing-box server configuration rendering.
type SingBoxOptions struct {
	ISP                  *core.ISPConfig
	FailClosedISP        bool
	AIOnlyISP            bool
	ContractsOverrideDir string
}

// ConfigRenderer defines the configuration and subscription rendering boundary.
type ConfigRenderer interface {
	RenderSingBoxConfig(nodes []core.Node, opts SingBoxOptions) ([]byte, error)
	RenderClashYAML(nodes []core.Node) ([]byte, error)
	RenderShadowrocketConf(nodes []core.Node) ([]byte, error)
}

// DefaultRenderer is the standard stateless implementation of ConfigRenderer.
type DefaultRenderer struct{}

func (DefaultRenderer) RenderSingBoxConfig(nodes []core.Node, opts SingBoxOptions) ([]byte, error) {
	return RenderSingBoxConfig(nodes, opts)
}

func (DefaultRenderer) RenderClashYAML(nodes []core.Node) ([]byte, error) {
	return RenderClashYAML(nodes)
}

func (DefaultRenderer) RenderShadowrocketConf(nodes []core.Node) ([]byte, error) {
	return RenderShadowrocketConf(nodes)
}

func stripControlChars(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if r < 0x20 || r == 0x7f || r == '\u2028' || r == '\u2029' {
			continue
		}
		b.WriteRune(r)
	}
	return strings.TrimSpace(b.String())
}

func bareHost(raw string) string {
	s := stripControlChars(raw)
	if strings.HasPrefix(s, "[") && strings.HasSuffix(s, "]") && len(s) >= 2 {
		return s[1 : len(s)-1]
	}
	return s
}

func validPort(port int) bool {
	return port >= 1 && port <= 65535
}

func yamlQuote(s string) string {
	clean := stripControlChars(s)
	raw, _ := json.Marshal(clean)
	out := string(raw)
	out = strings.ReplaceAll(out, "\u2028", `\u2028`)
	out = strings.ReplaceAll(out, "\u2029", `\u2029`)
	return out
}

func isRenderableNode(n core.Node) bool {
	if !n.Enabled || n.CleanupPending {
		return false
	}
	return bareHost(n.Host) != "" && validPort(n.Port)
}

func filterRenderableNodes(nodes []core.Node) []core.Node {
	out := make([]core.Node, 0, len(nodes))
	for _, n := range nodes {
		if isRenderableNode(n) {
			out = append(out, n)
		}
	}
	return out
}

func displayName(n core.Node) string {
	if s := stripControlChars(n.DisplayName); s != "" {
		return s
	}
	if s := stripControlChars(n.Name); s != "" {
		return s
	}
	return bareHost(n.Host)
}

func ispAllowsUDP(isp *core.ISPConfig) bool {
	if isp == nil {
		return true
	}
	if strings.EqualFold(stripControlChars(isp.Type), "http") {
		return false
	}
	return isp.UDP
}

func cleanDomain(raw string) (string, bool) {
	if strings.ContainsAny(raw, "\r\n\x00\u2028\u2029") {
		return "", false
	}
	s := strings.ToLower(strings.TrimSpace(raw))
	s = strings.TrimPrefix(s, "+.")
	s = strings.Trim(s, ".")
	if s == "" || len(s) > 253 {
		return "", false
	}
	if _, err := netip.ParseAddr(s); err == nil {
		return "", false
	}
	for _, r := range s {
		if r <= 0x20 || r > 0x7e || r == ',' || r == '/' || r == ':' || r == '*' {
			return "", false
		}
	}
	if !strings.Contains(s, ".") {
		return "", false
	}
	return s, true
}

func collectDirectTargets(nodes []core.Node, v6RuleType string) (cidrs []string, domains []string) {
	seenIP := make(map[string]struct{})
	seenDom := make(map[string]struct{})
	for _, n := range nodes {
		targets := []string{n.Host, n.IP, n.ExitIP}
		if n.ISP != nil {
			// The residential ISP proxy endpoint must stay direct even when ExitIP
			// holds the separately verified egress IP.
			targets = append(targets, n.ISP.Server)
		}
		for _, raw := range targets {
			h := bareHost(raw)
			if h == "" || h == "-" {
				continue
			}
			if addr, err := netip.ParseAddr(h); err == nil {
				if addr.IsLoopback() {
					continue
				}
				key := addr.String()
				if _, ok := seenIP[key]; ok {
					continue
				}
				seenIP[key] = struct{}{}
				if addr.Is4() {
					cidrs = append(cidrs, fmt.Sprintf("IP-CIDR,%s/32,DIRECT,no-resolve", key))
				} else {
					cidrs = append(cidrs, fmt.Sprintf("%s,%s/128,DIRECT,no-resolve", v6RuleType, key))
				}
				continue
			}
			if dom, ok := cleanDomain(h); ok {
				if _, exists := seenDom[dom]; !exists {
					seenDom[dom] = struct{}{}
					domains = append(domains, dom)
				}
			}
		}
	}
	return cidrs, domains
}

func buildDoHServer(tag, detour string) map[string]any {
	srv := map[string]any{
		"tag":         tag,
		"type":        "https",
		"server":      "1.1.1.1",
		"server_port": 443,
		"path":        "/dns-query",
	}
	if detour != "" {
		srv["detour"] = detour
	}
	return srv
}

func buildISPOutbound(isp *core.ISPConfig) (map[string]any, error) {
	srv := bareHost(isp.Server)
	if srv == "" || !validPort(isp.ServerPort) {
		return nil, errors.New("invalid residential ISP server or port")
	}
	typ := strings.ToLower(stripControlChars(isp.Type))
	if typ == "" {
		typ = "socks"
	}
	if typ != "socks" && typ != "http" {
		return nil, fmt.Errorf("unsupported residential ISP type: %s", typ)
	}
	ob := map[string]any{
		"type":        typ,
		"tag":         "isp-out",
		"server":      srv,
		"server_port": isp.ServerPort,
	}
	if u := stripControlChars(isp.Username); u != "" {
		ob["username"] = u
	}
	if p := stripControlChars(isp.Password); p != "" {
		ob["password"] = p
	}
	return ob, nil
}

// RenderSingBoxConfig renders a deterministic sing-box JSON configuration supporting
// VLESS Reality, Hysteria2, fail-closed residential ISP (block fallback, zero VPS IP leak),
// and optional AI-only residential split using contracts.LoadAIDomains().
func RenderSingBoxConfig(nodes []core.Node, opts SingBoxOptions) ([]byte, error) {
	valid := filterRenderableNodes(nodes)
	if len(valid) == 0 {
		return nil, errors.New("no enabled renderable nodes provided")
	}

	inbounds := make([]map[string]any, 0, len(valid))
	var detectedISP *core.ISPConfig
	for i, n := range valid {
		if detectedISP == nil && n.ISP != nil && bareHost(n.ISP.Server) != "" {
			detectedISP = n.ISP
		}
		sni := stripControlChars(n.SNI)
		if sni == "" {
			sni = bareHost(n.Host)
		}
		typ := strings.ToLower(stripControlChars(n.Type))
		if typ == "hysteria2" {
			upMbps := n.UpMbps
			if upMbps <= 0 {
				upMbps = 200
			}
			downMbps := n.DownMbps
			if downMbps <= 0 {
				downMbps = 500
			}
			certPath := stripControlChars(n.CertPath)
			if certPath == "" {
				certPath = "/opt/sing-box/hy2.crt"
			}
			keyPath := stripControlChars(n.KeyPath)
			if keyPath == "" {
				keyPath = "/opt/sing-box/hy2.key"
			}
			tag := "hy2"
			if i > 0 {
				tag = fmt.Sprintf("hy2-%d", i+1)
			}
			ib := map[string]any{
				"type":        "hysteria2",
				"tag":         tag,
				"listen":      "::",
				"listen_port": n.Port,
				"users":       []map[string]any{{"password": stripControlChars(n.Password)}},
				"up_mbps":     upMbps,
				"down_mbps":   downMbps,
				"tls": map[string]any{
					"enabled":          true,
					"server_name":      sni,
					"alpn":             []string{"h3"},
					"certificate_path": certPath,
					"key_path":         keyPath,
				},
			}
			if obfs := stripControlChars(n.ObfsPassword); obfs != "" {
				ib["obfs"] = map[string]any{
					"type":     "salamander",
					"password": obfs,
				}
			}
			inbounds = append(inbounds, ib)
			continue
		}

		tag := "vless-reality"
		if i > 0 {
			tag = fmt.Sprintf("vless-reality-%d", i+1)
		}
		ib := map[string]any{
			"type":          "vless",
			"tag":           tag,
			"listen":        "::",
			"listen_port":   n.Port,
			"tcp_fast_open": true,
			"users": []map[string]any{
				{
					"uuid": stripControlChars(n.UUID),
					"flow": "xtls-rprx-vision",
				},
			},
			"tls": map[string]any{
				"enabled":     true,
				"server_name": sni,
				"reality": map[string]any{
					"enabled": true,
					"handshake": map[string]any{
						"server":      sni,
						"server_port": 443,
					},
					"private_key": stripControlChars(n.PrivateKey),
					"short_id":    []string{stripControlChars(n.ShortID)},
				},
			},
		}
		inbounds = append(inbounds, ib)
	}

	isp := opts.ISP
	if isp == nil {
		isp = detectedISP
	}

	bootstrapDNS := map[string]any{"tag": "bootstrap-dns", "type": "local"}
	directOutbound := map[string]any{"type": "direct", "tag": "direct"}

	cfg := map[string]any{
		"log": map[string]any{
			"level":     "warn",
			"output":    "/var/log/sing-box.log",
			"timestamp": true,
		},
		"inbounds": inbounds,
	}

	egress, err := explicitEgress(valid, isp)
	if err != nil {
		return nil, err
	}
	if egress != nil {
		tag := egress["tag"].(string)
		cfg["outbounds"] = []map[string]any{egress}
		cfg["dns"] = map[string]any{"servers": []map[string]any{bootstrapDNS, buildDoHServer("egress-dns", tag)}, "final": "egress-dns", "strategy": "ipv4_only"}
		rules := []map[string]any{{"action": "sniff"}, {"protocol": "dns", "action": "hijack-dns"}}
		if tag == "warp-out" {
			rules = append(rules, map[string]any{"network": "udp", "action": "reject"})
		}
		cfg["route"] = map[string]any{"default_domain_resolver": map[string]any{"server": "bootstrap-dns"}, "rules": rules, "final": tag}
	} else if isp != nil {
		ispOut, err := buildISPOutbound(isp)
		if err != nil {
			return nil, err
		}
		allowUDP := ispAllowsUDP(isp)
		aiOnly := opts.AIOnlyISP || isp.AIOnly

		if aiOnly {
			aiDomains, err := contracts.LoadAIDomains(opts.ContractsOverrideDir)
			if err != nil {
				return nil, fmt.Errorf("load ai domains: %w", err)
			}
			kw := append([]string(nil), aiDomains.Keywords...)
			suf := append([]string(nil), aiDomains.Suffixes...)

			cfg["dns"] = map[string]any{
				"servers": []map[string]any{
					buildDoHServer("exit-dns", ""),
					buildDoHServer("isp-dns", "isp-out"),
					bootstrapDNS,
				},
				"rules": []map[string]any{
					{"domain_keyword": kw, "server": "isp-dns", "strategy": "ipv4_only"},
					{"domain_suffix": suf, "server": "isp-dns", "strategy": "ipv4_only"},
				},
				"final":    "exit-dns",
				"strategy": "ipv4_only",
			}
			cfg["outbounds"] = []map[string]any{ispOut, directOutbound}
			rules := []map[string]any{
				{"action": "sniff"},
				{"protocol": "dns", "action": "hijack-dns"},
			}
			if !allowUDP {
				rules = append(rules, map[string]any{
					"type": "logical",
					"mode": "and",
					"rules": []map[string]any{
						{"network": "udp"},
						{
							"type": "logical",
							"mode": "or",
							"rules": []map[string]any{
								{"domain_keyword": kw},
								{"domain_suffix": suf},
							},
						},
					},
					"action": "reject",
				})
			}
			rules = append(rules,
				map[string]any{
					"type": "logical",
					"mode": "or",
					"rules": []map[string]any{
						{"domain_keyword": kw},
						{"domain_suffix": suf},
					},
					"action":   "resolve",
					"server":   "isp-dns",
					"strategy": "ipv4_only",
				},
				map[string]any{"domain_keyword": kw, "outbound": "isp-out"},
				map[string]any{"domain_suffix": suf, "outbound": "isp-out"},
				map[string]any{"action": "resolve", "server": "exit-dns", "strategy": "ipv4_only"},
				map[string]any{"outbound": "direct"},
			)
			cfg["route"] = map[string]any{
				"default_domain_resolver": map[string]any{"server": "bootstrap-dns", "strategy": "ipv4_only"},
				"rules":                   rules,
				"final":                   "direct",
			}
		} else {
			// Fail-closed residential ISP (sing-box 1.11+/1.14 compatible: zero direct outbound, zero deprecated block outbound).
			cfg["dns"] = map[string]any{
				"servers": []map[string]any{
					buildDoHServer("isp-dns", "isp-out"),
					bootstrapDNS,
				},
				"final":    "isp-dns",
				"strategy": "ipv4_only",
			}
			cfg["outbounds"] = []map[string]any{ispOut}
			rules := []map[string]any{
				{"action": "sniff"},
				{"protocol": "dns", "action": "hijack-dns"},
			}
			if !allowUDP {
				rules = append(rules, map[string]any{"network": "udp", "action": "reject"})
			}
			rules = append(rules,
				map[string]any{"action": "resolve", "server": "isp-dns", "strategy": "ipv4_only"},
				map[string]any{"outbound": "isp-out"},
			)
			cfg["route"] = map[string]any{
				"default_domain_resolver": map[string]any{"server": "bootstrap-dns", "strategy": "ipv4_only"},
				"rules":                   rules,
				"final":                   "isp-out",
			}
		}
	} else {
		cfg["dns"] = map[string]any{
			"servers": []map[string]any{
				buildDoHServer("exit-dns", ""),
				bootstrapDNS,
			},
			"final":    "exit-dns",
			"strategy": "ipv4_only",
		}
		cfg["outbounds"] = []map[string]any{directOutbound}
		cfg["route"] = map[string]any{
			"default_domain_resolver": map[string]any{"server": "bootstrap-dns", "strategy": "ipv4_only"},
			"rules": []map[string]any{
				{"action": "sniff"},
				{"protocol": "dns", "action": "hijack-dns"},
				{"action": "resolve", "server": "exit-dns", "strategy": "ipv4_only"},
				{"outbound": "direct"},
			},
			"final": "direct",
		}
	}

	raw, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(raw, '\n'), nil
}

// RenderClashYAML renders a deterministic Clash/Mihomo YAML client configuration
// with DoH, STUN UDP blocking, and AI domain rules loaded from contracts.LoadAIDomains().
func RenderClashYAML(nodes []core.Node) ([]byte, error) {
	aiDomains, err := contracts.LoadAIDomains()
	if err != nil {
		return nil, fmt.Errorf("load ai domains: %w", err)
	}
	valid := filterRenderableNodes(core.SubscriptionNodes(nodes, nil, nil))
	if len(valid) == 0 {
		return nil, errors.New("no enabled renderable nodes for clash yaml")
	}
	lines := []string{
		"# Generated by ownlined",
		"mixed-port: 7890",
		"allow-lan: false",
		"mode: rule",
		"log-level: info",
		"ipv6: false",
		"unified-delay: true",
		"tcp-concurrent: true",
		"keep-alive-idle: 15",
		"keep-alive-interval: 15",
		"",
		"dns:",
		"  enable: true",
		"  listen: 127.0.0.1:1053",
		"  ipv6: false",
		"  enhanced-mode: fake-ip",
		"  fake-ip-range: 198.18.0.1/16",
		"  fake-ip-filter:",
	}
	for _, pat := range fakeIPFilter {
		lines = append(lines, "    - "+yamlQuote(pat))
	}
	lines = append(lines,
		"  respect-rules: true",
		"  default-nameserver:",
		"    - 223.5.5.5",
		"    - 223.6.6.6",
		"  proxy-server-nameserver:",
		"    - "+domesticDoH,
		"    - "+domesticDoHAlt,
		"  direct-nameserver:",
		"    - "+domesticDoH,
		"    - "+domesticDoHAlt,
		"  nameserver:",
		"    - "+globalDoH,
		"    - "+globalDoHAlt,
		"  nameserver-policy:",
	)
	for _, d := range domesticDirectSuffixes {
		lines = append(lines, fmt.Sprintf("    %s: [%s]", yamlQuote("+."+d), yamlQuote(domesticDoH)))
	}
	lines = append(lines,
		"",
		"sniffer:",
		"  enable: true",
		"  force-dns-mapping: true",
		"  parse-pure-ip: true",
		"  sniff:",
		"    HTTP:",
		"      ports: [80, 8080-8880]",
		"      override-destination: true",
		"    TLS:",
		"      ports: [443, 8443]",
		"    QUIC:",
		"      ports: [443, 8443]",
		"",
		"tun:",
		"  enable: false",
		"  stack: mixed",
		"  auto-route: true",
		"  strict-route: true",
		"  auto-detect-interface: true",
		"  dns-hijack:",
		`    - "any:53"`,
		`    - "tcp://any:53"`,
		"",
		"proxies:",
	)

	names := make([]string, 0, len(valid))
	aiCandidates := make([]string, 0, len(valid))
	usedNames := make(map[string]int, len(valid))
	for _, n := range valid {
		baseName := displayName(n)
		usedNames[baseName]++
		nm := baseName
		if usedNames[baseName] > 1 {
			nm = fmt.Sprintf("%s-%d", baseName, usedNames[baseName])
		}
		names = append(names, nm)
		if n.ISP != nil || strings.EqualFold(n.ExitCountry, "US") {
			aiCandidates = append(aiCandidates, nm)
		}
		server := bareHost(n.Host)
		sni := stripControlChars(n.SNI)
		if sni == "" {
			sni = server
		}
		if strings.EqualFold(stripControlChars(n.Type), "hysteria2") {
			upMbps := n.UpMbps
			if upMbps <= 0 {
				upMbps = 100
			}
			downMbps := n.DownMbps
			if downMbps <= 0 {
				downMbps = 300
			}
			lines = append(lines,
				"  - name: "+yamlQuote(nm),
				"    type: hysteria2",
				"    server: "+yamlQuote(server),
				fmt.Sprintf("    port: %d", n.Port),
				"    password: "+yamlQuote(n.Password),
				fmt.Sprintf(`    up: "%d Mbps"`, upMbps),
				fmt.Sprintf(`    down: "%d Mbps"`, downMbps),
				"    sni: "+yamlQuote(sni),
				"    skip-cert-verify: true",
				"    alpn: [h3]",
				"    fast-open: true",
			)
			if obfs := stripControlChars(n.ObfsPassword); obfs != "" {
				lines = append(lines,
					"    obfs: salamander",
					"    obfs-password: "+yamlQuote(obfs),
				)
			}
		} else {
			udpStr := "true"
			if n.ISP != nil && !n.ISP.AIOnly && !ispAllowsUDP(n.ISP) {
				udpStr = "false"
			}
			lines = append(lines,
				"  - name: "+yamlQuote(nm),
				"    type: vless",
				"    server: "+yamlQuote(server),
				fmt.Sprintf("    port: %d", n.Port),
				"    uuid: "+yamlQuote(n.UUID),
				"    network: tcp",
				"    udp: "+udpStr,
				"    tfo: true",
				"    tls: true",
				"    flow: xtls-rprx-vision",
				"    servername: "+yamlQuote(sni),
				"    client-fingerprint: chrome",
				"    reality-opts:",
				"      public-key: "+yamlQuote(n.PublicKey),
				"      short-id: "+yamlQuote(n.ShortID),
			)
		}
	}

	quotedAll := make([]string, 0, len(names))
	for _, nm := range names {
		quotedAll = append(quotedAll, yamlQuote(nm))
	}
	escAll := strings.Join(quotedAll, ", ")

	aiList := make([]string, 0, len(names))
	seenAI := make(map[string]struct{})
	for _, nm := range append(aiCandidates, names...) {
		if _, ok := seenAI[nm]; !ok {
			seenAI[nm] = struct{}{}
			aiList = append(aiList, yamlQuote(nm))
		}
	}
	escAI := strings.Join(aiList, ", ")

	reserved := []string{"Auto-Select", "Failover", "AI-Services"}
	selList := make([]string, 0, len(reserved)+len(names))
	reservedSet := make(map[string]struct{}, len(reserved))
	for _, r := range reserved {
		reservedSet[r] = struct{}{}
		selList = append(selList, yamlQuote(r))
	}
	for _, nm := range names {
		if _, isRes := reservedSet[nm]; !isRes {
			selList = append(selList, yamlQuote(nm))
		}
	}
	escSel := strings.Join(selList, ", ")

	lines = append(lines,
		"",
		"proxy-groups:",
		`  - name: "Auto-Select"`,
		"    type: url-test",
		fmt.Sprintf("    proxies: [%s]", escAll),
		"    url: http://www.gstatic.com/generate_204",
		"    interval: 120",
		"    tolerance: 50",
		"    lazy: true",
		"",
		`  - name: "Failover"`,
		"    type: fallback",
		fmt.Sprintf("    proxies: [%s]", escAll),
		"    url: http://www.gstatic.com/generate_204",
		"    interval: 120",
		"    lazy: true",
		"",
		`  - name: "AI-Services"`,
		"    type: select",
		fmt.Sprintf("    proxies: [%s]", escAI),
		"",
		`  - name: "Proxy"`,
		"    type: select",
		fmt.Sprintf("    proxies: [%s]", escSel),
		"",
		"rules:",
	)

	cidrs, domHosts := collectDirectTargets(valid, "IP-CIDR6")
	for _, r := range cidrs {
		lines = append(lines, "  - "+r)
	}
	for _, d := range domHosts {
		lines = append(lines, "  - DOMAIN,"+d+",DIRECT")
	}
	for _, p := range stunBlockPorts {
		lines = append(lines, fmt.Sprintf("  - AND,((NETWORK,UDP),(DST-PORT,%d)),REJECT", p))
	}
	for _, kw := range aiDomains.Keywords {
		lines = append(lines, "  - DOMAIN-KEYWORD,"+stripControlChars(kw)+",AI-Services")
	}
	for _, suf := range aiDomains.Suffixes {
		lines = append(lines, "  - DOMAIN-SUFFIX,"+stripControlChars(suf)+",AI-Services")
	}
	for _, d := range domesticDirectSuffixes {
		lines = append(lines, "  - DOMAIN-SUFFIX,"+d+",DIRECT")
	}
	lines = append(lines,
		"  - GEOIP,CN,DIRECT,no-resolve",
		"  - MATCH,Proxy",
		"",
	)
	return []byte(strings.Join(lines, "\n")), nil
}

// RenderShadowrocketConf renders a deterministic Shadowrocket client configuration
// with DoH, STUN UDP blocking, and AI domain rules loaded from contracts.LoadAIDomains().
func RenderShadowrocketConf(nodes []core.Node) ([]byte, error) {
	aiDomains, err := contracts.LoadAIDomains()
	if err != nil {
		return nil, fmt.Errorf("load ai domains: %w", err)
	}
	valid := filterRenderableNodes(core.SubscriptionNodes(nodes, nil, nil))
	cidrs, domHosts := collectDirectTargets(valid, "IP-CIDR6")

	lines := []string{
		"[General]",
		"bypass-system = true",
		"skip-proxy = 192.168.0.0/16, 10.0.0.0/8, 172.16.0.0/12, 100.64.0.0/10, localhost, *.local, captive.apple.com",
		"tun-excluded-routes = 127.0.0.0/8, 169.254.0.0/16, 172.16.0.0/12, 192.168.0.0/16, 224.0.0.0/4, 255.255.255.255/32, 239.255.255.250/32, ff02::fb/128",
		"dns-server = " + domesticDoH,
		"fallback-dns-server = " + domesticDoH,
		"ipv6 = false",
		"prefer-ipv6 = false",
		"dns-direct-system = false",
		"dns-fallback-system = false",
		"dns-direct-fallback-proxy = true",
		"icmp-auto-reply = true",
		"private-ip-answer = true",
		"udp-policy-not-supported-behaviour = REJECT",
		"use-local-host-item-for-proxy = false",
		"hijack-dns = :53",
		"always-real-ip = *.msftconnecttest.com, *.msftncsi.com, captive.apple.com, time.apple.com, *.local, localhost.ptlogin2.qq.com, localhost.weixin.qq.com",
		"",
		"[Host]",
		"localhost = 127.0.0.1",
		"",
		"[Rule]",
	}
	lines = append(lines, cidrs...)
	for _, d := range domHosts {
		lines = append(lines, "DOMAIN,"+d+",DIRECT")
	}
	for _, p := range stunBlockPorts {
		lines = append(lines, fmt.Sprintf("AND,((PROTOCOL,UDP),(DEST-PORT,%d)),REJECT-NO-DROP", p))
	}
	for _, kw := range aiDomains.Keywords {
		lines = append(lines, "DOMAIN-KEYWORD,"+stripControlChars(kw)+",PROXY")
	}
	for _, suf := range aiDomains.Suffixes {
		lines = append(lines, "DOMAIN-SUFFIX,"+stripControlChars(suf)+",PROXY")
	}
	for _, d := range domesticDirectSuffixes {
		lines = append(lines, "DOMAIN-SUFFIX,"+d+",DIRECT")
	}
	lines = append(lines,
		"IP-CIDR,192.168.0.0/16,DIRECT,no-resolve",
		"IP-CIDR,10.0.0.0/8,DIRECT,no-resolve",
		"IP-CIDR,172.16.0.0/12,DIRECT,no-resolve",
		"IP-CIDR,127.0.0.0/8,DIRECT,no-resolve",
		"GEOIP,CN,DIRECT,no-resolve",
		"FINAL,PROXY,dns-failed",
		"",
	)
	return []byte(strings.Join(lines, "\n")), nil
}

// NodeURI formats a single renderable node as a standard vless:// or hysteria2:// URI.
func NodeURI(n core.Node) string {
	if !isRenderableNode(n) || !n.SubscriptionEligible() {
		return ""
	}
	host := bareHost(n.Host)
	hostPort := net.JoinHostPort(host, strconv.Itoa(n.Port))
	name := url.QueryEscape(displayName(n))
	sni := stripControlChars(n.SNI)
	if sni == "" {
		sni = "www.apple.com"
	}
	if strings.EqualFold(n.Type, "hysteria2") {
		pw := url.User(stripControlChars(n.Password)).String()
		q := url.Values{}
		q.Set("sni", sni)
		q.Set("insecure", "1")
		if obfs := stripControlChars(n.ObfsPassword); obfs != "" {
			q.Set("obfs", "salamander")
			q.Set("obfs-password", obfs)
		}
		return fmt.Sprintf("hysteria2://%s@%s?%s#%s", pw, hostPort, q.Encode(), name)
	}
	q := url.Values{}
	q.Set("encryption", "none")
	q.Set("flow", "xtls-rprx-vision")
	q.Set("security", "reality")
	q.Set("sni", sni)
	q.Set("fp", "chrome")
	if pbk := stripControlChars(n.PublicKey); pbk != "" {
		q.Set("pbk", pbk)
	}
	if sid := stripControlChars(n.ShortID); sid != "" {
		q.Set("sid", sid)
	}
	q.Set("type", "tcp")
	uid := url.PathEscape(stripControlChars(n.UUID))
	return fmt.Sprintf("vless://%s@%s?%s#%s", uid, hostPort, q.Encode(), name)
}

// RenderV2RayBase64 renders all renderable nodes as a base64-encoded newline-separated URI list.
func RenderV2RayBase64(nodes []core.Node) string {
	uris := make([]string, 0, len(nodes))
	for _, n := range core.SubscriptionNodes(nodes, nil, nil) {
		if u := NodeURI(n); u != "" {
			uris = append(uris, u)
		}
	}
	if len(uris) == 0 {
		return ""
	}
	return base64.StdEncoding.EncodeToString([]byte(strings.Join(uris, "\n")))
}
