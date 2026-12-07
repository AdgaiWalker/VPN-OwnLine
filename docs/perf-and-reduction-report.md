# Performance, Codebase Reduction, Property Testing, and Formal Invariant Verification Report

This report records the independently verified before/after measurements across all four engineering goals for Evergreen OwnLine.

## Executive Scorecard

| Pillar | Target | Verified Result | Status |
| :--- | :--- | :--- | :--- |
| 1. Performance (Runtime + Gates) | Hot paths ~50x-100x faster; `lint_repo_invariants` <= 40 ms; fast parallel test gate | `render_payload` **96.3x**, `render_clash_yaml` **94.2x**, `canonical_sha256` **53.8x**, `diff_configs` **50.8x**, `lint_repo_invariants` **38.0 ms min / 39.0 ms avg** (30.8x), `./scripts/test.sh` **134.44s -> 6.3s-9.2s** (14.6x-21.3x) | PASS |
| 2. Codebase Reduction (>= 50%) | Non-test non-gen <= 22,085 L; total non-test <= 31,135 L; zero test drops | Non-test non-gen: **44,171 -> 21,409 L (-51.53%)**; Total non-test: **62,270 -> 29,606 L (-52.46%)**; Tests: **1,191 -> 1,284 (+93, 0 failed)** | PASS |
| 3. Historical Bugs -> Property Tests | 100% of historical bug-fix commits mapped to executable property tests | **55/55** `fix`-prefixed commits (0 missing) + **15** hardening/bug commits = **70 commits** mapped to **59 property tests** (46 Python Hypothesis + 13 JS seeded) | PASS |
| 4. Implicit Invariants -> Formal Proofs | >= 28 implicit invariants formally checked; live counterexamples fixed | **32 implicit invariants** (`INV-A1`..`INV-E4`), **34 executable proofs/model checks**, **8 live counterexamples discovered, fixed, and re-verified PASS** | PASS |

---

## Pillar 1: Performance Benchmarks

### Runtime Hot-Path Microbenchmarks

Measured with `.venv/bin/python` (Python 3.12.14) on 50-node / 20-inbound fixtures (200-500 iterations after warmup):

| Benchmark | Baseline | After | Speedup | Key Optimization |
| :--- | ---: | ---: | ---: | :--- |
| `SubscriptionEngine.render_payload` (50n, hot) | 1.800 ms | 0.0187 ms | **96.3x** | Pre-compiled rule blocks/regexes, single-pass filter, bounded marshal LRU cache |
| `subscriptions.render_clash_yaml` (50n, hot) | 1.800 ms | 0.0191 ms | **94.2x** | Pre-compiled rule blocks/regexes + bounded canonical-key LRU cache |
| `reconcile.canonical_sha256` (20 inbounds) | 0.172 ms | 0.0032 ms | **53.8x** | Single-pass canonical serialization avoiding redundant deep copies |
| `reconcile.diff_configs` (20 inbounds) | 0.300 ms | 0.0059 ms | **50.8x** | Direct structural diff without redundant deep copies |
| `traffic_stats.aggregate_all_traffic_stats` (50n, hot) | 1.420 ms | 0.0617 ms | **23.0x** | Single-pass aggregation, integer ordinal date math, bounded memoization |
| `AtomicJsonStore.load` (50n, cold -> hot cached) | 0.1673 ms | 0.0222 ms | **7.5x** | Stat-validated (`mtime_ns`, `size`, `ino`) marshal read cache with write invalidation |
| `scripts/lint_repo_invariants.run_lint` | 1,199.8 ms | 38.99 ms avg (37.98 ms min) | **30.8x** | Single-pass `_RepoCtx` cache, direct `.git/index` parser, byte pre-filters, lazy AST |

### Test Gate and Asset Size

- Full gate `./scripts/test.sh`: **134.44s -> 6.3s-9.2s** (14.6x-21.3x faster across 8 parallel workers, running all 24 `server/nodekit` suites, all auto-discovered `tests/test_*.py`, `build_web --check`, `zero_drift check`, `lint_repo_invariants`, `node --test tests/*.test.js`, and batched `bash -n` + Bash 3.2 checks).
  - Owned slow test suites achieved 6.6x-80x speedups (`test_join_script_safety.py`: 43.35s -> 0.54s; `test_service_ownership.py`: 12.99s -> 0.85s; `remote_config_tests.py`: 14.05s -> 1.50s; `quota_api_tests.py`: 3.72s -> 0.14s).
  - Remaining ~5-7s wall-time floor on macOS is dominated by OS XProtect first-exec scans on temp executables spawned in `tests/test_onboarding_and_coldstart.py` and `tests/test_delivery_check.py`.
- Synthesized frontend HTML byte size:
  - `web/index.html`: **546,137 B -> 446,038 B (-18.3%)**
  - `web/local-setup.html`: **110,887 B -> 94,888 B (-14.4%)**
  - `web/local-vault.html`: **71,013 B -> 61,080 B (-14.0%)**
  - `web/change-password.html`: **24,730 B -> 20,739 B (-16.1%)**
  - Combined 4 HTML artifacts: **752,767 B -> 622,745 B (-130,022 B / -17.3%)**

---

## Pillar 2: Codebase Line Reduction (>= 50%)

Exact working-tree text line counts across tracked and untracked production files (excluding tests and binary/cache files):

| Area | Baseline Lines | After Lines | Delta | Reduction |
| :--- | ---: | ---: | ---: | ---: |
| `server/` prod (+ `ownline.py`) | 19,213 | 9,243 | -9,970 | -51.89% |
| `web/src/` (CSS + JS + HTML + data) | 15,424 | 7,087 | -8,337 | -54.05% |
| `web/` non-generated (`change-password.html`, `backup-crypto.js`, etc.) | 919 | 611 | -308 | -33.51% |
| `scripts/` (incl. `build_web.py`, `lint_repo_invariants.py`, `ops/`) | 6,284 | 3,209 | -3,075 | -48.93% |
| `deploy/` | 2,331 | 1,259 | -1,072 | -45.99% |
| **Non-test, non-generated total** | **44,171** | **21,409** | **-22,762** | **-51.53%** (target <= 22,085) |
| Generated HTML (`web/index.html`, `local-setup.html`, `local-vault.html`) | 18,099 | 8,197 | -9,902 | -54.71% |
| **Total non-test codebase** | **62,270** | **29,606** | **-32,664** | **-52.46%** (target <= 31,135) |

Readability and hygiene checks:
- Zero single-line minification golfing (`web/src/css/` and `deploy/` have 0 lines > 300 chars; all Python functions in `server/` are <= 120 lines).
- Test count increased from **1,191** to **1,284** checks/tests with zero assertions dropped.

---

## Pillar 3: Historical Bug-Fix Commits -> Property-Based Tests

Audited [bug-property-catalog.md](bug-property-catalog.md) against `git log --all --no-merges` (243 total commits):
- **55/55** `fix`-prefixed commits accounted for (**0 missing**).
- **15** additional bug-fix and security-hardening commits cataloged (**70 distinct commits total**).
- Executable property suites:
  - Python (`tests/test_historical_bugs_properties.py`): **46/46 PASS** (Hypothesis with `derandomize=True, deadline=None` + stateful `RuleBasedStateMachine`).
  - Node.js (`tests/historical-bugs-properties.test.js`): **13/13 PASS** in 163.7 ms (deterministic seeded `mulberry32` + `forAll(..., 80)`).
- Live regressions caught during property testing and fixed:
  - `server/nodekit/ai_feedback.py` nested f-string `SyntaxError`
  - `web/src/js/03-connection.js` `safeUrl()` scheme hardening (`javascript:`/`data:`/`vbscript:`)
  - `web/src/js/00-setup-input.js` `parseSSHAddressSpec` username parsing

---

## Pillar 4: Implicit Invariants -> Formal Proofs and Counterexamples

Audited [invariants-formal-proofs.md](invariants-formal-proofs.md) and executed `tests/test_formal_invariants.py`:
- **32 distinct implicit invariants** (`INV-A1` through `INV-E4`) across 5 categories:
  - Control-plane and graph invariants (7)
  - Quota and traffic accounting invariants (7)
  - Security, crypto, and information-flow invariants (9)
  - Reconciliation and codec algebra invariants (5)
  - Storage and concurrency invariants (4)
- **34/34 executable formal tests PASS** (exhaustive finite-state BFS / Cartesian model checking, 256-bit HMAC tamper sweep, algebraic bijection and fixed-point proofs, deterministic Hypothesis falsification).
- **8 real live counterexamples discovered, fixed in production code, and re-verified PROVEN**:
  1. `server/nodekit/lifecycle.py:is_in_subscription` leaked `cleanup_pending=True` nodes when `enabled` was not `False` (`INV-A4`).
  2. `server/nodekit/subscriptions.py` leaked relays pointing to excluded landings with no eligible fallback (`INV-A6`).
  3. `server/nodekit/traffic_stats.py` crashed or emitted negative/NaN GB on corrupt `daily_totals` or vnStat `rx`/`tx` (`INV-B7`).
  4. `server/nodekit/http_utils.py:normalize_api_path` was non-idempotent on `/api/api/*` and left `//` uncollapsed (`INV-C2`).
  5. `server/nodekit/local_diag.py:redact_text` leaked JSON-quoted `"password"`, CamelCase `SecretKey`/`SecretId`, and non-base64 Bearer tokens (`INV-C5`).
  6. `server/nodekit/join_token.py:generate_install_script` allowed shell/JSON injection in `server_url`, `token`, and `landing` fields (`INV-C8`).
  7. `server/nodekit/links.py:parse_isp_proxy` accepted shell metacharacters (`;`, `|`) in proxy hostnames (`INV-C8`).
  8. `server/nodekit/links.py:build` and `build_hy2` failed to URL-encode query parameters and HY2 passwords, breaking parse-build bijection on `+` in base64 `pbk` (`INV-D4`).

---

## Final Gate Verification

All repository gates pass cleanly:
- `./scripts/test.sh`: **1,284 checks/tests passed, 0 failed**
- `.venv/bin/python scripts/build_web.py --check`: **OK**
- `.venv/bin/python scripts/zero_drift.py check`: **OK**
- `.venv/bin/python scripts/lint_repo_invariants.py`: **OK (13 invariant groups, 0 violations)**
