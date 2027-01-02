package core

import "github.com/AdgaiWalker/VPN-OwnLine/go/internal/redact"

// RedactText removes credentials, tokens, private keys, join/attach tokens, and proxy URIs from text.
func RedactText(s string) string {
	return redact.RedactText(s)
}
