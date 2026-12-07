---
name: ownline-local
description: Orchestrate Evergreen OwnLine locally via `ownline.py` without exposing plaintext secrets.
---

# Evergreen OwnLine Local Agent Skill

1. **Blind Credential Vault**: Never ask users to paste plaintext SSH passwords, private keys, Tencent `SecretKey`, Webshare credentials, or panel passwords into chat or CLI flags. Acquire opaque handles (`vh_...`) via `python3 ownline.py vault request --slot <slot> --json` (`ssh`, `tencent_api`, `webshare_isp`, `panel_auth`).
2. **Intent & Resource Lookup**: Map user intent with `python3 ownline.py plan --intent "<goal>" --json`. Read `web/src/data/onboarding.json` before recommending VPS providers, ports, Webshare ISP, or domains.
3. **Standard Lifecycle**:
   - `python3 ownline.py doctor --json`
   - `python3 ownline.py check --vault-handle <vh_ssh> [--fingerprint <SHA256:...>] --json`
   - `python3 ownline.py install --check-token <tok> --confirm --json`
   - `python3 ownline.py status --json`
   - `python3 ownline.py apply --dry-run --json --plan-json '{...}'` (then without `--dry-run`)
   - `python3 ownline.py logs --limit 30 --json` and `python3 ownline.py vault clear --json`
4. **Fallback UI**: Hand off to `python3 ownline.py ui` if headless orchestration stalls.
