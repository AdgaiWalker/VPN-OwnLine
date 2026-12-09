package sshkit

import (
	"net"
	"regexp"
	"strconv"
	"strings"
)

type ParsedServerInput struct {
	Host       string `json:"host"`
	Port       int    `json:"port"`
	Username   string `json:"username"`
	AuthType   string `json:"auth_type"` // password | private_key | ""
	HasSecret  bool   `json:"has_secret"`
	Password   string `json:"-"` // never serialize to JSON
	PrivateKey string `json:"-"` // never serialize to JSON
}

var (
	ipv4Re   = regexp.MustCompile(`\b(?:(?:25[0-5]|2[0-4]\d|1?\d?\d)\.){3}(?:25[0-5]|2[0-4]\d|1?\d?\d)\b`)
	sshCmdRe = regexp.MustCompile(`(?i)\bssh\b[^\n]*?(?:-p\s*(\d{1,5})[^\n]*?)?([a-zA-Z_][a-zA-Z0-9_-]{0,31})@([A-Za-z0-9.-]+)(?::(\d{1,5}))?`)
	portRe   = regexp.MustCompile(`(?i)(?:port|端口)\s*[:=：]\s*(\d{1,5})`)
	userRe   = regexp.MustCompile(`(?i)(?:user(?:name)?|账号|用户名)\s*[:=：]\s*([a-zA-Z_][a-zA-Z0-9_-]{0,31})`)
	passRe   = regexp.MustCompile(`(?i)(?:pass(?:word)?|密码)\s*[:=：]\s*([^\s]+)`)
	pemRe    = regexp.MustCompile(`(?s)-----BEGIN (?:[A-Z0-9]+ )?PRIVATE KEY-----.*?-----END (?:[A-Z0-9]+ )?PRIVATE KEY-----`)
)

func ParseServerInput(raw string) ParsedServerInput {
	out := ParsedServerInput{Port: 22, Username: "root"}
	text := strings.TrimSpace(raw)
	if text == "" {
		return out
	}

	if m := pemRe.FindString(text); m != "" {
		out.PrivateKey = strings.TrimSpace(m)
		out.AuthType = "private_key"
		out.HasSecret = true
		text = strings.Replace(text, m, " ", 1)
	}

	if m := sshCmdRe.FindStringSubmatch(text); len(m) == 5 {
		if m[2] != "" {
			out.Username = m[2]
		}
		if m[3] != "" {
			out.Host = m[3]
		}
		if p, err := strconv.Atoi(m[1]); err == nil && p >= 1 && p <= 65535 {
			out.Port = p
		} else if p, err := strconv.Atoi(m[4]); err == nil && p >= 1 && p <= 65535 {
			out.Port = p
		}
	}

	if out.Host == "" {
		for _, cand := range ipv4Re.FindAllString(text, -1) {
			if ip := net.ParseIP(cand); ip != nil && ip.To4() != nil {
				out.Host = cand
				break
			}
		}
	}

	if m := portRe.FindStringSubmatch(text); len(m) == 2 {
		if p, err := strconv.Atoi(m[1]); err == nil && p >= 1 && p <= 65535 {
			out.Port = p
		}
	}

	if m := userRe.FindStringSubmatch(text); len(m) == 2 {
		out.Username = m[1]
	} else if out.Username == "root" {
		low := strings.ToLower(text)
		if strings.Contains(low, "ubuntu") {
			out.Username = "ubuntu"
		} else if strings.Contains(low, "debian") {
			out.Username = "debian"
		}
	}

	if out.AuthType == "" {
		if m := passRe.FindStringSubmatch(text); len(m) == 2 {
			out.Password = strings.TrimSpace(m[1])
			if out.Password != "" {
				out.AuthType = "password"
				out.HasSecret = true
			}
		}
	}

	return out
}
