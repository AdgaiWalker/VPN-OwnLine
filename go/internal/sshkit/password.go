package sshkit

import (
	"regexp"
	"strings"
	"sync"
	"unicode"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/contracts"
)

const (
	MinPasswordLength = 12
	ErrWeakPassword   = "ERR_WEAK_PASSWORD"
)

// PasswordStrengthResult describes password validation output without echoing the secret.
type PasswordStrengthResult struct {
	Valid  bool   `json:"valid"`
	Code   string `json:"code,omitempty"`
	Reason string `json:"reason,omitempty"`
	Score  int    `json:"score"` // 0..4
}

var (
	policyOnce      sync.Once
	policyMinLen    = MinPasswordLength
	policyMinVar16  = 2
	policyBlocklist map[string]struct{}
	policyPrefixRe  *regexp.Regexp
)

func loadPolicy() {
	policyOnce.Do(func() {
		policyBlocklist = make(map[string]struct{})
		pol, err := contracts.LoadPasswordPolicy()
		if err != nil {
			return
		}
		if pol.MinLength >= 12 {
			policyMinLen = pol.MinLength
		}
		if pol.MinVarietyUnder16 >= 2 {
			policyMinVar16 = pol.MinVarietyUnder16
		}
		for _, w := range pol.Blocklist {
			policyBlocklist[strings.ToLower(strings.TrimSpace(w))] = struct{}{}
		}
		if len(pol.WeakPrefixes) > 0 {
			escaped := make([]string, 0, len(pol.WeakPrefixes))
			for _, p := range pol.WeakPrefixes {
				escaped = append(escaped, regexp.QuoteMeta(strings.ToLower(strings.TrimSpace(p))))
			}
			policyPrefixRe = regexp.MustCompile(`^(?:` + strings.Join(escaped, "|") + `)[0-9!@#$%^&*._-]*$`)
		}
	})
}

func allSameRune(runes []rune) bool {
	if len(runes) == 0 {
		return true
	}
	first := runes[0]
	for _, r := range runes[1:] {
		if r != first {
			return false
		}
	}
	return true
}

func isMonotonicSequence(lower string) bool {
	runes := []rune(lower)
	if len(runes) < 6 {
		return false
	}
	asc, desc := true, true
	for i := 1; i < len(runes); i++ {
		diff := runes[i] - runes[i-1]
		if diff != 1 {
			asc = false
		}
		if diff != -1 {
			desc = false
		}
	}
	return asc || desc
}

func countCharClasses(runes []rune) int {
	var hasLower, hasUpper, hasDigit, hasSymbol bool
	for _, r := range runes {
		switch {
		case unicode.IsLower(r):
			hasLower = true
		case unicode.IsUpper(r):
			hasUpper = true
		case unicode.IsDigit(r):
			hasDigit = true
		default:
			hasSymbol = true
		}
	}
	classes := 0
	for _, b := range []bool{hasLower, hasUpper, hasDigit, hasSymbol} {
		if b {
			classes++
		}
	}
	return classes
}

// ValidatePasswordStrength enforces contracts/password-policy.json (SSOT across Go, TS, and legacy JS).
// Never includes the candidate password in any returned field.
func ValidatePasswordStrength(password string) PasswordStrengthResult {
	loadPolicy()
	trimmed := strings.TrimSpace(password)
	runes := []rune(password)
	if len(trimmed) == 0 || len(runes) < policyMinLen {
		return PasswordStrengthResult{
			Valid:  false,
			Code:   ErrWeakPassword,
			Reason: "password must be at least 12 characters",
			Score:  0,
		}
	}

	lower := strings.ToLower(trimmed)
	if _, weak := policyBlocklist[lower]; weak {
		return PasswordStrengthResult{
			Valid:  false,
			Code:   ErrWeakPassword,
			Reason: "password is in the common weak password list",
			Score:  0,
		}
	}
	if policyPrefixRe != nil && policyPrefixRe.MatchString(lower) {
		return PasswordStrengthResult{
			Valid:  false,
			Code:   ErrWeakPassword,
			Reason: "password matches a common weak password pattern",
			Score:  0,
		}
	}
	if allSameRune(runes) || isMonotonicSequence(lower) {
		return PasswordStrengthResult{
			Valid:  false,
			Code:   ErrWeakPassword,
			Reason: "password uses a trivial repeated or sequential pattern",
			Score:  0,
		}
	}

	classes := countCharClasses(runes)
	if len(runes) < 16 && classes < policyMinVar16 {
		return PasswordStrengthResult{
			Valid:  false,
			Code:   ErrWeakPassword,
			Reason: "password under 16 characters must include at least 2 character classes",
			Score:  1,
		}
	}

	score := 2
	if classes >= 3 && len(runes) >= 16 {
		score = 4
	} else if classes >= 3 || len(runes) >= 16 {
		score = 3
	}
	return PasswordStrengthResult{
		Valid: true,
		Score: score,
	}
}
