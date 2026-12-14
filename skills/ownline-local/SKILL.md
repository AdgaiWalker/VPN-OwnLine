---
name: ownline-local
description: Orchestrate Evergreen OwnLine locally via the pure-Go `ownline` CLI without exposing plaintext secrets.
---

# Evergreen OwnLine Local Agent Skill

Use the prebuilt `ownline` binary bundled in `OwnLine-Setup` (or run `cd go && go run -mod=vendor ./cmd/ownline` from the repo root):

1. **Blind Credential Vault**: Never ask users to paste plaintext SSH passwords, private keys, Tencent `SecretKey`, Webshare credentials, or panel passwords into chat or CLI flags. Acquire opaque handles (`vh_...`) via `ownline vault request --slot <slot> --json` (`ssh`, `tencent_api`, `webshare_isp`, `panel_auth`).
2. **Intent & Resource Lookup**: Map user intent with `ownline plan --intent "<goal>" --json`. Read `web/src/data/onboarding.json` before recommending VPS providers, ports, Webshare ISP, or domains.
3. **Standard Lifecycle**:
   - `ownline doctor --json`
   - `ownline check --vault-handle <vh_ssh> [--fingerprint <SHA256:...>] --json`
   - `ownline install --check-token <tok> --confirm --json`
   - `ownline status --json`
   - `ownline apply --dry-run --json --plan-json '{...}'` (then without `--dry-run`)
   - `ownline logs --limit 30 --json` and `ownline vault clear --json`
4. **Fallback UI**: Hand off to `ownline ui` (or `OwnLine-Setup`) if headless orchestration stalls.
