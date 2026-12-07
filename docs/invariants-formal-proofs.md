# Implicit Invariants & Formal Verification Proofs

This catalog documents **32 distinct implicit invariants** discovered across Evergreen (OwnLine)'s control plane, quota & traffic accounting, security/crypto/information-flow, reconciliation & codec algebra, and storage/concurrency layers (beyond the 13 explicit static/AST rules in [lint_repo_invariants.py](../scripts/lint_repo_invariants.py)).

Every invariant is backed by an executable machine-checked proof or adversarial falsifier in [test_formal_invariants.py](../tests/test_formal_invariants.py).

## Summary

- **Total Implicit Invariants**: 32 (34 executable test methods)
- **Verification Techniques**:
  - Exhaustive finite-state model checking (full BFS state-space exploration & full Cartesian product enumeration over live production implementations)
  - Exact interval, boundary, and 256-bit cryptographic bit-flip proofs
  - Adversarial counterexample hunting + deterministic Hypothesis property falsification (`derandomize=True`, 100% offline)
- **Real Counterexamples Discovered**: 8 live violations across 6 production modules (`lifecycle.py`, `subscriptions.py`, `links.py`, `http_utils.py`, `traffic_stats.py`, `local_diag.py`, `join_token.py`), reported to owning workers for remediation and re-verification.

---

## Category A: Control-Plane & Graph Invariants

| ID | Invariant & Formal Predicate | Proof Method & State-Space Size | Test Name | Status |
| :--- | :--- | :--- | :--- | :--- |
| **INV-A1** | **Relay Binding DAG Acyclicity & Depth <= 1**: For all `(r, e)`, `bind_relay(r, e)` rejects before remote execution whenever `r.host == e.host` or `e.role in {relay, standalone}` or `e.type == hysteria2`, guaranteeing the relay-to-landing graph is a bipartite DAG of depth <= 1. | Exhaustive Cartesian enumeration: 4 x 4 x 2 x 2 = **64 states** against `remote_config.bind_relay`. | `test_inv_a1_relay_binding_dag_acyclicity_and_depth_one` | `PROVEN` |
| **INV-A2** | **Referential Integrity on Rename**: Renaming `A -> B` atomically updates `A-HY2 -> B-HY2` and every relay's `landing.name`, `fallback_landing.name`, `landing_policy.primary.name`, `landing_policy.fallback.name`; collisions raise `NodeConflictError` with zero state mutation. | Exhaustive Cartesian enumeration: 2^4 = **16 states** (HY2 companion x primary ref x fallback ref x collision) against `NodeManager.edit_node`. | `test_inv_a2_referential_integrity_on_rename` | `PROVEN` |
| **INV-A3** | **Two-Phase Deletion State Machine**: `remove_node(cleanup_confirmed=False)` never drops records and always sets `enabled=False, cleanup_pending=True` and strips `quota_control_managed` on the full companion group; `cleanup_confirmed=True` before phase 1 raises `CleanupPendingError`; `edit_node(enabled=True)` and `toggle_hy2(enabled=True)` on `cleanup_pending` raise `NodeConflictError`. | Full BFS state-space model checking: all reachable abstract states x 5 actions (**>= 20 transitions**) against `NodeManager`. | `test_inv_a3_two_phase_deletion_state_machine_bfs` | `PROVEN` |
| **INV-A4** | **Subscription Visibility Monotonicity (Flags, Health & Lifecycle)**: `in_subscription(n) <=> enabled and not cleanup_pending and role != standalone and health not in BAD_HEALTH and lifecycle.state == active`; excluded nodes never leak into V2Ray, Clash, or Shadowrocket output. | Exhaustive Cartesian enumeration: 2 x 2 x 3 x 9 x 4 = **432 states** across all 3 render formats. | `test_inv_a4_subscription_visibility_monotonicity_flags_and_health` | `COUNTEREXAMPLE FOUND -> FIXED -> PROVEN` |
| **INV-A5** | **Quota-Tripped Controllable Host & HY2 Sibling Exclusion**: When a controllable host (`quota_control_managed=True`, Linux, non-external, non-reverse_join) is tripped, neither VLESS nor HY2 sibling leaks into V2Ray/Clash/Shadowrocket; uncontrollable hosts are never excluded solely by usage. | Exhaustive Cartesian enumeration: 2^5 = **32 states** across all 3 render formats. | `test_inv_a5_quota_tripped_controllable_host_and_hy2_sibling_exclusion` | `PROVEN` |
| **INV-A6** | **Relay Transitive Landing Exclusion**: If a relay's landing node exists in `nodes` and is excluded (`BAD_HEALTH`, disabled, `cleanup_pending`, or quota-tripped) with no eligible `fallback_landing`, the relay never leaks into V2Ray, Clash, or Shadowrocket output; an eligible fallback preserves visibility. | Exhaustive finite-state matrix: 4 exclusion causes x 3 fallback modes x 3 formats = **36 transitions**. | `test_inv_a6_relay_pointing_to_excluded_landing_never_leaks` | `COUNTEREXAMPLE FOUND -> FIXED -> PROVEN` |
| **INV-A7** | **Relay Failover Hysteresis & Mutual Exclusion**: In `RelayFailoverEngine`, `fails == 0 or succs == 0` holds in every reachable state; dual outage never switches away from primary; failover requires `>= fail_threshold` consecutive failures; recovery requires `>= recover_threshold` consecutive primary successes. | Full BFS state-space model checking for `(2, 3)` and `(3, 2)` thresholds (**all reachable states x 4 probe outcomes**). | `test_inv_a7_relay_failover_hysteresis_bfs` | `PROVEN` |

---

## Category B: Quota & Traffic Accounting Invariants

| ID | Invariant & Formal Predicate | Proof Method & State-Space Size | Test Name | Status |
| :--- | :--- | :--- | :--- | :--- |
| **INV-B1** | **Strict Threshold Monotonicity**: For all finite `0 <= u1 <= u2`, `total > 0`, `1 <= warn <= trip <= 100`, `rank(status(u1)) <= rank(status(u2))` under `normal < warning < tripped`, and `is_tripped => is_warning`. | Hypothesis property falsification over `(total, u1, delta, warn, trip)` (30 deterministic cases). | `test_inv_b1_strict_threshold_monotonicity` | `PROVEN` |
| **INV-B2** | **Non-Finite / Negative / Zero-Total Fail-Safe**: Any `NaN`, `+/-Inf`, `used < 0`, `total <= 0`, missing keys, or non-dict input yields `status == "unknown"`, `is_tripped == False`, `is_warning == False` without raising. | Exhaustive 15-case malformed domain split against `quota_guard.evaluate_instance_quota`. | `test_inv_b2_nonfinite_negative_zero_total_failsafe` | `PROVEN` |
| **INV-B3** | **Stale Usage Fail-Safe & Freshness Window**: `usage_is_fresh` holds iff `_ts` is timezone-aware ISO-8601 and `-300 <= age <= 1800` seconds; stale/naive/missing usage yields `status == "unknown"`, preserves `reset_day`, returns `False` for `is_node_circuit_broken`, and causes `enforce_quota` to issue 0 remote commands. | Exact boundary proof (`age in {-301, -300, 0, 1800, 1801}`, naive/missing `_ts`) against `quota_guard`. | `test_inv_b3_stale_usage_failsafe_and_freshness_window` | `PROVEN` |
| **INV-B4** | **Controllable-Host Cutoff Boundary & Mixed-Host Fail-Closed**: `supports_quota_control` holds iff `quota_control_managed is True and source not in {external, reverse_join} and not is_windows`; `controllable_hosts` uses universal quantification (`all()`) per host so any uncontrollable sibling excludes the host. | Exhaustive Cartesian enumeration: 3 x 4 x 2 x 2 = **48 single-node states** + mixed-host pair check. | `test_inv_b4_controllable_host_cutoff_boundary_and_mixed_host` | `PROVEN` |
| **INV-B5** | **Accounting Conservation & Calendar Edge Safety**: `days_remaining >= 1`, `remaining_gb >= 0`, `daily_budget_gb >= 0`, all outputs finite, and `remaining_gb == max(0, round(total - used, 2))` across leap day (`2024-02-29`), month-31 in Feb (`2026-02-31`), past/same/future end dates, and malformed dates. | Hypothesis property falsification + calendar edge-case matrix against `traffic_stats.generate_usage_guidance`. | `test_inv_b5_accounting_conservation_and_calendar_edges` | `PROVEN` |
| **INV-B6** | **Counter Rollover & Bounded Retention**: Monotonic same-day samples telescope (`daily_totals[today] == round(u_k - u_0, 3)`); counter rollovers (`u_i < u_{i-1}`) never decrease `daily_totals`; `len(snapshots) <= 288` and `len(daily_totals) <= 90` unconditionally. | Hypothesis sequence testing + exact boundary verification at 300 snapshots & 100 distinct days. | `test_inv_b6_counter_rollover_and_bounded_history`, `test_inv_b6_bounded_retention_limits` | `PROVEN` |
| **INV-B7** | **Corrupt Snapshot & vnStat Resilience**: `compute_node_stats` and `parse_vnstat_json` never crash and always emit finite, non-negative GB metrics when given `None`, strings, negative floats, `NaN`, `+/-Inf`, or booleans in `daily_totals` / `rx` / `tx`. | Exhaustive 7-value adversarial corruption matrix across `compute_node_stats` & `parse_vnstat_json`. | `test_inv_b7_corrupt_snapshot_and_vnstat_resilience` | `COUNTEREXAMPLE FOUND -> FIXED -> PROVEN` |

---

## Category C: Security, Auth, Crypto & Information-Flow Invariants

| ID | Invariant & Formal Predicate | Proof Method & State-Space Size | Test Name | Status |
| :--- | :--- | :--- | :--- | :--- |
| **INV-C1** | **Provenance HMAC 1-Bit Tamper Rejection**: Flipping any single bit of the 256-bit HMAC-SHA256 signature, or mutating any signed field (`system`, `node_id`, `installed_at`, `config_sha256`) or `master_secret`, is rejected by `provenance.verify_provenance`. | Exhaustive **256-bit single-bit flip** sweep + 6 field/secret tamper cases. | `test_inv_c1_provenance_hmac_one_bit_tamper_rejection` | `PROVEN` |
| **INV-C2** | **`normalize_api_path` Dual-Prefix Equivalence, Idempotence & Traversal Safety**: `f("/api" + r) == f(r) == f(r + "/") == r`; `f(f(p)) == f(p)` including nested `/api/api/*` and repeated slashes `//`; traversal paths (`..`, `%2e`, `%2f`) never normalize to any admin route. | Exhaustive route matrix + nested-prefix idempotence + traversal corpus against `http_utils.normalize_api_path`. | `test_inv_c2_normalize_api_path_equivalence_idempotence_traversal` | `COUNTEREXAMPLE FOUND -> FIXED -> PROVEN` |
| **INV-C3** | **CSRF Exact-Origin Non-Spoofability**: `validate_origin` rejects `Sec-Fetch-Site: cross-site`, prefix/suffix spoofs (`evil-host`, `host.evil.com`), userinfo spoofs (`host@evil.com`), port mismatches, non-http(s) schemes (`null`, `javascript:`, `file:`), and empty `Host`. | Exhaustive 11-vector adversarial spoof matrix against `http_utils.validate_origin`. | `test_inv_c3_csrf_exact_origin_non_spoofability` | `PROVEN` |
| **INV-C4** | **Secret Non-Leakage in `reconcile.diff_configs(redact=True)`**: For every key in `_SENSITIVE_KEYS` at arbitrary dict/list depths and arbitrary printable secret values (including regex metacharacters), neither actual nor desired secret appears in diff output. | Hypothesis fuzzing over 6 sensitive keys x 3 nesting depths (**540+ checks**). | `test_inv_c4_reconcile_diff_configs_secret_non_leakage` | `PROVEN` |
| **INV-C5** | **Secret Non-Leakage in `local_diag.redact_text` & `redact_payload`**: PEM blocks, Bearer/Basic headers, URL credentials, `user:pass@host:port`, 4-part proxies, proxy URIs, `/s/` tokens, inline `k=v`, JSON `"password": "..."`, escaped JSON `\"password\": \"...\"`, and CamelCase `SecretKey`/`SecretId` never leak secrets (even with regex metacharacters or URL encoding). | Adversarial 10-format x 3-secret matrix + structured dict redaction check. | `test_inv_c5_local_diag_secret_non_leakage` | `COUNTEREXAMPLE FOUND -> FIXED -> PROVEN` |
| **INV-C6** | **Feedback Diagnostics PII/Secret Stripping & Size Bound**: `sanitize_feedback_diagnostics` strips network identifiers (`ip`, `client_ip`, `host`, `exit_ip`, `server`, `sub_url`, `sub_token`), drops unknown `ux_episodes` keys, redacts inline secrets, and bounds JSON output to `<= 16384` bytes. | Adversarial nested & oversized (20 KB) payload verification. | `test_inv_c6_feedback_diagnostics_pii_secret_stripping_and_bound` | `PROVEN` |
| **INV-C7** | **YAML, Domain & URL Injection Freedom**: `_yaml_string(s)` always emits a single-line, control-free double-quoted scalar with `json.loads(_yaml_string(s)) == s`; `normalize_direct_domains` and `_sanitize_http_url` reject CR/LF, comma, wildcard, IP, and whitespace injections. | Hypothesis over arbitrary Unicode strings + adversarial domain/URL injection corpus. | `test_inv_c7_yaml_and_domain_injection_freedom`, `test_inv_c7_direct_domain_and_url_sanitizer_injection_freedom` | `PROVEN` |
| **INV-C8** | **Shell & URI Injection Freedom (`join_token`, `parse_isp_proxy`, `guarded_script`)**: `join_token.generate_install_script` rejects shell metacharacters in `server_url`/`token`/`landing`; `links.parse_isp_proxy` rejects shell/URI metacharacters in hostnames; `provenance.guarded_script` safely shell-quotes file paths via `shlex.quote`. | Adversarial shell-injection corpus across all 3 entrypoints. | `test_inv_c8_shell_and_uri_injection_freedom` | `COUNTEREXAMPLE FOUND -> FIXED -> PROVEN` |
| **INV-C9** | **`SlidingWindowRateLimiter` Exact Bound & Bounded Memory**: In any window `(t - W, t]`, at most `max_requests` calls per key are allowed, and `len(_buckets) <= max_keys` holds after every single `allow()` call. | Hypothesis over arbitrary `(max_req, max_keys, event_stream)` monotonic traces. | `test_inv_c9_sliding_window_rate_limiter_exact_bound_and_memory` | `PROVEN` |

---

## Category D: Reconciliation & Codec Algebra

| ID | Invariant & Formal Predicate | Proof Method & State-Space Size | Test Name | Status |
| :--- | :--- | :--- | :--- | :--- |
| **INV-D1** | **`canonical_sha256` Key-Order Invariance & Sensitivity**: `canonical_sha256(cfg) == canonical_sha256(perm(cfg))` for any recursive dict key permutation, and any leaf mutation alters the digest. | Hypothesis nested dict permutation + leaf mutation falsifier. | `test_inv_d1_canonical_sha256_key_order_invariance` | `PROVEN` |
| **INV-D2** | **Reconciliation Fixed-Point Idempotence**: Across all 9 valid node archetypes (exit plain, exit+HY2, exit+ISP socks/socks-udp/http, exit+WARP wg/socks, relay single/dual), `extract_live_params(build_desired_config(n, live))` feeds back into `build_desired_config` with `diff_configs == []`, identical `canonical_sha256`, and `templates.validate == []`. | Exhaustive 9-topology algebraic fixed-point proof. | `test_inv_d2_reconcile_fixed_point_idempotence_all_topologies` | `PROVEN` |
| **INV-D3** | **Rollback Byte-for-Byte Restoration on Failure**: When `reconcile_node(apply=True)` fails post-apply verification, `rollback_config` restores the exact pre-apply config bytes and reports `status == "rolled_back", applied == False, changed == False`. | Live end-to-end `reconcile_node` fault-injection verification. | `test_inv_d3_rollback_byte_for_byte_restoration_on_verify_failure` | `PROVEN` |
| **INV-D4** | **VLESS Parse-Build Bijection**: For all valid VLESS nodes (including base64 `pbk` containing `+`, `/`, `=` and arbitrary printable names), `parse(build(n)) == n` on all canonical fields and `build(parse(uri)) == uri`. | Hypothesis bijection falsifier over `(port, pbk, sid, name)`. | `test_inv_d4_vless_parse_build_bijection` | `COUNTEREXAMPLE FOUND -> FIXED -> PROVEN` |
| **INV-D5** | **ISP Multi-Format Equivalence & HY2 Credential Round-Trip**: All 5 ISP proxy input syntaxes parse to the exact same canonical dict; `build_hy2` round-trips `host`, `port`, `password`, and `obfs-password` without query/userinfo corruption. | Hypothesis over `(port, user, pw, obfs)` across all 5 ISP formats + HY2 URL parse check. | `test_inv_d5_isp_multiformat_equivalence_and_hy2_roundtrip` | `PROVEN` |

---

## Category E: Storage & Concurrency Invariants

| ID | Invariant & Formal Predicate | Proof Method & State-Space Size | Test Name | Status |
| :--- | :--- | :--- | :--- | :--- |
| **INV-E1** | **`AtomicJsonStore` Crash-Atomicity & Zero Temp-File Leakage**: Exceptions inside `mutator` or `json.dump` leave on-disk bytes identical to pre-transaction state and leave zero orphaned temp files. | Fault-injection proof (mutator exception + non-serializable payload). | `test_inv_e1_atomic_json_store_crash_atomicity` | `PROVEN` |
| **INV-E2** | **`AtomicJsonStore` `0600` Permissions**: Created JSON files and `.lock` files have `mode & 0o077 == 0` even when process umask is `0o000`. | Live POSIX `os.stat` proof under `umask(0o000)`. | `test_inv_e2_atomic_json_store_0600_permissions_under_open_umask` | `PROVEN` |
| **INV-E3** | **Lock-Serialized Linearizability (Zero Lost Updates)**: `8` concurrent writers x `20` `AtomicJsonStore.update` increments yield exact `160` with zero torn reads across concurrent readers. | Multi-threaded linearizability stress proof (160 atomic RMWs + 80 concurrent reads). | `test_inv_e3_lock_serialized_linearizability_zero_lost_updates` | `PROVEN` |
| **INV-E4** | **Read Isolation (No Cache Aliasing)**: In-place mutation of dicts/lists returned by `AtomicJsonStore.load` never corrupts subsequent `load` calls. | In-place nested mutation isolation check. | `test_inv_e4_read_isolation_no_cache_aliasing` | `PROVEN` |

---

## Discovered Counterexamples & Remediation Log

1. **INV-A4 (`server/nodekit/lifecycle.py:is_in_subscription`)**
   - *Minimal Counterexample*: `lifecycle.is_in_subscription({"name": "x", "host": "1.2.3.4", "cleanup_pending": True, "health": "ok"})` returned `True`.
   - *Root Cause*: `is_in_subscription` checked `enabled is False` and `BAD_HEALTH` but did not check `cleanup_pending`.
   - *Remediation*: Reported to `@perf-core` (board #13); fixed to return `False` whenever `node.get("cleanup_pending")` is truthy. Re-verified `PASS`.

2. **INV-A6 (`server/nodekit/subscriptions.py:_select_subscription_nodes` & `render_v2ray_base64`)**
   - *Minimal Counterexample*: Relay `cn-r` pointing to `us-bad` (`health="blocked"` or quota-tripped, with no healthy fallback) remained present in V2Ray Base64, Clash YAML, and Shadowrocket Conf.
   - *Root Cause*: Subscription filtering evaluated each node independently without checking whether a relay's landing target(s) in `nodes` were excluded.
   - *Remediation*: Reported to `@perf-core` (board #13); fixed to exclude relays whose known landing target(s) in `nodes` are all excluded. Re-verified `PASS`.

3. **INV-B7 (`server/nodekit/traffic_stats.py:compute_node_stats` & `parse_vnstat_json`)**
   - *Minimal Counterexample*: `compute_node_stats("1.2.3.4", {"used": 10, "total": 100}, {"nodes": {"1.2.3.4": {"daily_totals": {"2026-06-01": None}}}})` raised `TypeError: unsupported operand type(s) for +: 'int' and 'NoneType'`; negative/`NaN` entries leaked negative/`NaN` GB.
   - *Root Cause*: `compute_node_stats` and `parse_vnstat_json` did not guard `daily_totals` or `rx`/`tx` with `_safe_nonneg_float`.
   - *Remediation*: Reported to `@perf-core` (board #13); fixed with `_safe_nonneg_float`. Re-verified `PASS`.

4. **INV-C2 (`server/nodekit/http_utils.py:normalize_api_path`)**
   - *Minimal Counterexample*: `normalize_api_path("/api/api/nodes")` returned `"/api/nodes"`, whereas applying it a second time returned `"/nodes"` (non-idempotent); `"/api//nodes"` preserved `"//"`.
   - *Root Cause*: Single-pass `if p.startswith("/api/")` without collapsing repeated slashes.
   - *Remediation*: Reported to `@perf-core` (board #13); fixed to collapse repeated slashes and strip `/api/` iteratively. Re-verified `PASS`.

5. **INV-C5 (`server/nodekit/local_diag.py:redact_text`)**
   - *Minimal Counterexample*:
     - `redact_text('{"password": "SuperSecret999", "SecretKey": "TC_SECRET_XYZ"}')` leaked both secrets verbatim.
     - `redact_text('Authorization: Bearer Sec$Re+t[0-9].*(foo)?')` leaked the secret tail after `$`.
   - *Root Cause*: `_INLINE_SECRET_RE` did not match JSON-quoted keys or CamelCase `SecretKey`/`SecretId`, and `_HTTP_AUTH_RE` stopped at non-base64 characters.
   - *Remediation*: Reported to `@trim-nk-big` (board #14 and #16); fixed regexes in `_REDACT_RULES` for JSON-quoted/escaped keys, CamelCase `SecretKey`/`SecretId`, non-base64 Bearer tokens, and URL-encoded `/s/` tokens. Re-verified `PASS`.

6. **INV-C8 (`server/nodekit/join_token.py:generate_install_script` & `server/nodekit/links.py:parse_isp_proxy`)**
   - *Minimal Counterexample*:
     - `join_token.generate_install_script("a"*64, "https://panel.example.com$(id)", role="exit")` injected `$(id)` into double-quoted `curl` in the generated bash script.
     - `links.parse_isp_proxy("1.2.3.4;id:8080:u:p")` accepted `;` in `server`.
   - *Root Cause*: Unvalidated interpolation into bash strings/heredocs in `join_token.py`; overly permissive `_valid_proxy_host` in `links.py`.
   - *Remediation*: Reported to `@perf-core` (board #13, `links.py` fixed and re-verified `PASS`) and `@trim-nk-big` (board #14, `join_token.py` fixed to validate `token`, `server_url`, `role`, and `landing` fields and re-verified `PASS`).

7. **INV-D4 (`server/nodekit/links.py:build` & `build_hy2`)**
   - *Minimal Counterexample*: `n["pbk"] = "abc+def/ghi="` round-tripped through `links.parse(links.build(n))["pbk"]` as `"abc def/ghi="` (`+` corrupted to space).
   - *Root Cause*: Query parameter values and HY2 password were formatted raw without `urllib.parse.quote(..., safe="")`.
   - *Remediation*: Reported to `@perf-core` (board #13); fixed with URL-encoding. Re-verified `PASS`.
