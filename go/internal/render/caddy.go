package render

import (
	"fmt"
	"net"
	"strings"
)

// FormatCaddySiteHost formats an IPv4, IPv6, or domain host for use in a Caddyfile site address or URL.
func FormatCaddySiteHost(domain string) string {
	d := strings.TrimSpace(domain)
	if strings.HasPrefix(d, "[") && strings.HasSuffix(d, "]") {
		return d
	}
	if ip := net.ParseIP(d); ip != nil && ip.To4() == nil {
		return "[" + ip.String() + "]"
	}
	return d
}

// RenderCanonicalCaddyfile renders the hardened OwnLine Caddyfile for IP or custom-domain deployments.
func RenderCanonicalCaddyfile(domain, passHash, setupJob string, tlsInternal bool) string {
	tlsLine := ""
	if tlsInternal {
		tlsLine = "\ttls internal\n"
	}
	siteHost := FormatCaddySiteHost(domain)
	return fmt.Sprintf(`# ownline-setup-job:%s
# ownline-managed-password-v1
{
	auto_https disable_redirects
	servers {
		protocols h1 h2
	}
}

(app) {
	encode zstd gzip
	header -Server
	header X-Content-Type-Options "nosniff"
	header X-Frame-Options "DENY"
	header Referrer-Policy "no-referrer"
	handle_errors {
		header -Server
	}

	redir /p / 308
	redir /p/* / 308

	handle /s/* {
		reverse_proxy 127.0.0.1:8099
	}

	handle /join/* {
		reverse_proxy 127.0.0.1:8099
	}

	@blocked path /sub*
	handle @blocked {
		respond 404
	}

	handle /change-password {
		basic_auth {
			admin %s
		}
		root * /opt/web
		header Cache-Control "no-cache, private"
		rewrite * /change-password.html
		file_server
	}

	handle /api/password/* {
		basic_auth {
			admin %s
		}
		reverse_proxy 127.0.0.1:8099
	}

	handle_path /api/* {
		basic_auth {
			admin %s
		}
		forward_auth 127.0.0.1:8099 {
			uri /password-gate
		}
		reverse_proxy 127.0.0.1:8099
	}

	@sensitive path /tc.json /nodes.json /fleet_state.json /retired-nodes-*.json
	handle @sensitive {
		respond 404
	}

	@pubjson path /status.json /servers.json /usage.json /quota.json /traffic_stats.json
	handle @pubjson {
		basic_auth {
			admin %s
		}
		forward_auth 127.0.0.1:8099 {
			uri /password-gate
		}
		header Cache-Control "no-store"
		reverse_proxy 127.0.0.1:8099
	}

	@immutableAssets path /assets/*.js /assets/*.css
	handle @immutableAssets {
		basic_auth {
			admin %s
		}
		header Cache-Control "public, max-age=31536000, immutable"
		root * /opt/web
		file_server
	}

	handle {
		basic_auth {
			admin %s
		}
		forward_auth 127.0.0.1:8099 {
			uri /password-gate
		}
		header Cache-Control "no-cache, private"
		root * /opt/web
		file_server
	}
}

https://%s:8443 {
%s	import app
}
`, setupJob, passHash, passHash, passHash, passHash, passHash, passHash, siteHost, tlsLine)
}
