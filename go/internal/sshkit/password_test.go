package sshkit

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestValidatePasswordStrength(t *testing.T) {
	weakCases := []struct {
		name string
		pw   string
	}{
		{"empty", ""},
		{"whitespace", "            "},
		{"short_5", "Ab12!"},
		{"common_digits", "123456789012"},
		{"common_six_digits", "123456"},
		{"common_password", "Password1234"},
		{"common_admin", "Admin1234567"},
		{"common_qwerty", "qwerty123456"},
		{"repeated", "zzzzzzzzzzzz"},
		{"sequential_alpha", "abcdefghijklm"},
		{"reverse_digits", "987654321098"},
	}

	for _, tc := range weakCases {
		t.Run("weak_"+tc.name, func(t *testing.T) {
			res := ValidatePasswordStrength(tc.pw)
			if res.Valid {
				t.Fatalf("expected weak password %q to be rejected", tc.name)
			}
			if res.Code != ErrWeakPassword {
				t.Fatalf("expected code %s, got %q", ErrWeakPassword, res.Code)
			}
			raw, _ := json.Marshal(res)
			if tc.pw != "" && strings.TrimSpace(tc.pw) != "" && strings.Contains(string(raw), tc.pw) {
				t.Fatalf("password echoed in validation JSON")
			}
		})
	}

	strongCases := []struct {
		name     string
		pw       string
		minScore int
	}{
		{"six_mixed", "Abc12!", 3},
		{"twelve_mixed", "Nebula#2026!", 3},
		{"long_passphrase", "correct-horse-battery-staple", 2},
		{"sixteen_full", "Xy9!mK2@pQ7#vN4$", 4},
	}

	for _, tc := range strongCases {
		t.Run("strong_"+tc.name, func(t *testing.T) {
			res := ValidatePasswordStrength(tc.pw)
			if !res.Valid {
				t.Fatalf("expected strong password %q to pass, got %+v", tc.name, res)
			}
			if res.Code != "" {
				t.Fatalf("expected empty code on valid password, got %q", res.Code)
			}
			if res.Score < tc.minScore {
				t.Fatalf("expected score >= %d, got %d", tc.minScore, res.Score)
			}
		})
	}
}
