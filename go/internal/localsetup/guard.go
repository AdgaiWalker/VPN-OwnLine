package localsetup

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"fmt"
	"net"
	"net/http"
	"strings"
)

const CSPHeader = "default-src 'none'; script-src 'self' 'unsafe-inline'; style-src 'self' 'unsafe-inline'; connect-src 'self'; form-action 'self'; frame-ancestors 'none'; base-uri 'none'"

type Guard struct {
	Host   string
	Origin string
	Token  string
}

func NewGuard(port int, token string) (*Guard, error) {
	if port < 1 || port > 65535 {
		return nil, fmt.Errorf("invalid port %d", port)
	}
	if token == "" {
		buf := make([]byte, 32)
		_, _ = rand.Read(buf)
		token = base64.RawURLEncoding.EncodeToString(buf)
	}
	host := fmt.Sprintf("127.0.0.1:%d", port)
	return &Guard{
		Host:   host,
		Origin: "http://" + host,
		Token:  token,
	}, nil
}

func (g *Guard) Allowed(r *http.Request, mutation, protected bool) bool {
	peerHost, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		peerHost = r.RemoteAddr
	}
	ip := net.ParseIP(strings.Trim(peerHost, "[]"))
	if ip == nil || !ip.IsLoopback() {
		return false
	}
	if r.Host != g.Host {
		return false
	}
	origin := r.Header.Get("Origin")
	if mutation {
		if origin != g.Origin {
			return false
		}
	} else if origin != "" && origin != g.Origin {
		return false
	}
	if !mutation && !protected {
		return true
	}
	c, err := r.Cookie("ownline_setup")
	if err != nil || c == nil {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(c.Value), []byte(g.Token)) == 1
}
