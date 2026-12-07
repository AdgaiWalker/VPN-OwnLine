#!/usr/bin/env python3
"""Formal verification and adversarial counterexample suite for implicit invariants.

Covers 32 distinct implicit invariants across 5 categories:
  A. Control-plane & graph invariants (INV-A1 .. INV-A7)
  B. Quota & traffic accounting invariants (INV-B1 .. INV-B7)
  C. Security, auth, crypto & information-flow invariants (INV-C1 .. INV-C9)
  D. Reconciliation & codec algebra (INV-D1 .. INV-D5)
  E. Storage & concurrency invariants (INV-E1 .. INV-E4)

100% offline, deterministic, zero emojis, fast (<= 1.5s).
"""
from __future__ import annotations

import base64
import datetime
import io
import itertools
import json
import math
import os
import stat
import subprocess
import sys
import tempfile
import threading
import unittest
import urllib.parse
from collections import deque
from copy import deepcopy
from pathlib import Path
from unittest import mock

from hypothesis import HealthCheck, given, settings, strategies as st

ROOT = Path(__file__).resolve().parent.parent
SERVER_DIR = str(ROOT / "server")
if SERVER_DIR not in sys.path:
    sys.path.insert(0, SERVER_DIR)

from nodekit import (  # noqa: E402
    http_utils,
    join_token,
    lifecycle,
    links,
    local_diag,
    node_manager,
    provenance,
    quota_guard,
    reconcile,
    relay_guard,
    remote_config,
    store,
    subscriptions,
    templates,
    traffic_stats,
)

FAST_HYP = settings(
    max_examples=30,
    derandomize=True,
    deadline=None,
    database=None,
    suppress_health_check=[HealthCheck.too_slow, HealthCheck.filter_too_much],
)

_SAMPLE_UUID = "11111111-2222-3333-4444-555555555555"
_SAMPLE_PRIV = "PRIVKEY_0123456789abcdefghijklmnopqrstuvwxyz"
_SAMPLE_PBK = "PUBKEY_0123456789abcdefghijklmnopqrstuvwxyz"
_SAMPLE_SID = "abcdef01"


def _make_node(name="us-exit", host="203.0.113.10", **overrides):
    node = {
        "name": name,
        "host": host,
        "port": 443,
        "uuid": _SAMPLE_UUID,
        "pbk": _SAMPLE_PBK,
        "sid": _SAMPLE_SID,
        "sni": "www.apple.com",
        "role": "exit",
        "type": "vless",
        "health": "ok",
        "enabled": True,
        "exit_country": "US",
        "source": "builtin",
        "quota_control_managed": True,
    }
    node.update(overrides)
    return node


def _fresh_usage(host, used, total, now=None):
    ts = (now or datetime.datetime.now(datetime.timezone.utc)).strftime("%Y-%m-%dT%H:%M:%SZ")
    return {"_ts": ts, host: {"used": used, "total": total, "name": host}}


class _FakeHandler:
    def __init__(self, headers=None, body_bytes=b"", client_address=("127.0.0.1", 12345)):
        self.headers = headers or {}
        self.rfile = io.BytesIO(body_bytes)
        self.wfile = io.BytesIO()
        self.client_address = client_address
        self.status_code = None
        self.resp_headers = []

    def send_response(self, code):
        self.status_code = code

    def send_header(self, k, v):
        self.resp_headers.append((k, v))

    def end_headers(self):
        pass


# =====================================================================
# Category A: Control-Plane & Graph Invariants (INV-A1 .. INV-A7)
# =====================================================================

class TestControlPlaneGraphInvariants(unittest.TestCase):
    """Machine-checked proofs for control-plane topology, lifecycle, and visibility."""

    def test_inv_a1_relay_binding_dag_acyclicity_and_depth_one(self):
        """INV-A1: Exhaustive 64-state Cartesian proof of relay DAG acyclicity & depth <= 1."""
        roles = ("exit", "relay", "standalone", "")
        types = ("vless", "hysteria2")
        same_host_opts = (True, False)
        checked = 0

        for relay_role, exit_role, exit_type, same_host in itertools.product(
            roles, roles, types, same_host_opts
        ):
            checked += 1
            relay_node = _make_node(
                name="cn-relay", host="198.51.100.1", role=relay_role, exit_country="CN"
            )
            exit_host = "198.51.100.1" if same_host else "203.0.113.20"
            exit_node = _make_node(
                name="target-exit", host=exit_host, role=exit_role, type=exit_type
            )

            # Should bind_relay reject before touching SSH?
            must_reject = (
                same_host
                or exit_role in ("relay", "standalone")
                or exit_type == "hysteria2"
            )
            called_runner = False

            def _forbidden_runner(*_a, **_kw):
                nonlocal called_runner
                called_runner = True
                return subprocess.CompletedProcess([], 1, "", "should not reach ssh")

            res = remote_config.bind_relay(relay_node, exit_node, runner=_forbidden_runner)
            if must_reject:
                self.assertFalse(
                    res["ok"],
                    f"INV-A1 violated for relay_role={relay_role}, exit_role={exit_role}, "
                    f"exit_type={exit_type}, same_host={same_host}",
                )
                self.assertFalse(
                    called_runner,
                    "INV-A1 violated: invalid relay binding reached remote runner",
                )
        self.assertEqual(checked, 64)

    def test_inv_a2_referential_integrity_on_rename(self):
        """INV-A2: Exhaustive check of rename propagation across companions & relay refs."""
        for has_hy2, has_primary_ref, has_fallback_ref, has_collision in itertools.product(
            (False, True), (False, True), (False, True), (False, True)
        ):
            exit_primary = _make_node(name="us-a", host="203.0.113.10")
            exit_backup = _make_node(name="sg-b", host="203.0.113.11")
            nodes = [exit_primary, exit_backup]
            if has_hy2:
                nodes.append(_make_node(name="us-a-HY2", host="203.0.113.10", type="hysteria2"))
            relay = _make_node(name="bj-relay", host="198.51.100.2", role="relay", exit_country="CN")
            policy = {}
            if has_primary_ref:
                relay["landing"] = {"name": "us-a", "host": "203.0.113.10"}
                policy["primary"] = {"name": "us-a", "host": "203.0.113.10"}
            if has_fallback_ref:
                relay["fallback_landing"] = {"name": "us-a", "host": "203.0.113.10"}
                policy["fallback"] = {"name": "us-a", "host": "203.0.113.10"}
            if policy:
                relay["landing_policy"] = policy
            nodes.append(relay)

            new_name = "sg-b" if has_collision else "us-renamed"
            mgr = node_manager.NodeManager(store=node_manager.InMemoryNodeStore(nodes))
            if has_collision:
                with self.assertRaises(node_manager.NodeConflictError):
                    mgr.edit_node("us-a", {"newname": new_name})
                # State must remain completely unchanged on conflict
                self.assertIsNotNone(mgr.get_node("us-a"))
            else:
                res = mgr.edit_node("us-a", {"newname": new_name})
                self.assertTrue(res["ok"])
                self.assertIsNone(mgr.get_node("us-a"))
                self.assertIsNotNone(mgr.get_node(new_name))
                if has_hy2:
                    self.assertIsNone(mgr.get_node("us-a-HY2"))
                    self.assertIsNotNone(mgr.get_node(new_name + "-HY2"))
                updated_relay = mgr.get_node("bj-relay")
                if has_primary_ref:
                    self.assertEqual(updated_relay["landing"]["name"], new_name)
                    self.assertEqual(updated_relay["landing_policy"]["primary"]["name"], new_name)
                if has_fallback_ref:
                    self.assertEqual(updated_relay["fallback_landing"]["name"], new_name)
                    self.assertEqual(updated_relay["landing_policy"]["fallback"]["name"], new_name)

    def test_inv_a3_two_phase_deletion_state_machine_bfs(self):
        """INV-A3: Full BFS model checking of 2-phase deletion state machine."""

        def _abstract_state(mgr):
            ns = mgr.list_nodes()
            if not ns:
                return ("deleted", False, False, False)
            return (
                "present",
                all(n.get("enabled") is True for n in ns),
                all(n.get("cleanup_pending") is True for n in ns),
                any("quota_control_managed" in n for n in ns),
            )

        def _make_mgr(state_nodes):
            return node_manager.NodeManager(store=node_manager.InMemoryNodeStore(deepcopy(state_nodes)))

        init_nodes = [
            _make_node(name="us-1", host="203.0.113.10", quota_control_managed=True),
            _make_node(name="us-1-HY2", host="203.0.113.10", type="hysteria2", quota_control_managed=True),
        ]

        # BFS over reachable concrete states keyed by abstract state
        start_abs = _abstract_state(_make_mgr(init_nodes))
        visited = {start_abs: init_nodes}
        queue = deque([start_abs])
        transitions_checked = 0

        actions = (
            "remove_phase1",
            "remove_confirmed",
            "edit_enable",
            "edit_disable",
            "toggle_hy2_on",
        )

        while queue:
            cur_abs = queue.popleft()
            cur_nodes = visited[cur_abs]
            presence, all_enabled, all_pending, _has_qcm = cur_abs

            for act in actions:
                transitions_checked += 1
                mgr = _make_mgr(cur_nodes)
                if act == "remove_phase1":
                    if presence == "deleted":
                        with self.assertRaises(node_manager.NodeNotFoundError):
                            mgr.remove_node("us-1", cleanup_confirmed=False)
                        continue
                    res = mgr.remove_node("us-1", cleanup_confirmed=False)
                    self.assertTrue(res["cleanup_pending"])
                    # Phase 1 NEVER drops records and ALWAYS sets enabled=False, cleanup_pending=True, strips qcm
                    after = mgr.list_nodes()
                    self.assertEqual(len(after), len(cur_nodes))
                    for n in after:
                        self.assertIs(n["enabled"], False)
                        self.assertIs(n["cleanup_pending"], True)
                        self.assertNotIn("quota_control_managed", n)
                elif act == "remove_confirmed":
                    if presence == "deleted":
                        with self.assertRaises(node_manager.NodeNotFoundError):
                            mgr.remove_node("us-1", cleanup_confirmed=True)
                        continue
                    if not all_pending:
                        with self.assertRaises(node_manager.CleanupPendingError):
                            mgr.remove_node("us-1", cleanup_confirmed=True)
                        self.assertEqual(len(mgr.list_nodes()), len(cur_nodes))
                        continue
                    res = mgr.remove_node("us-1", cleanup_confirmed=True)
                    self.assertTrue(res["confirmed_by_user"])
                    self.assertEqual(mgr.list_nodes(), [])
                elif act == "edit_enable":
                    if presence == "deleted":
                        with self.assertRaises(node_manager.NodeNotFoundError):
                            mgr.edit_node("us-1", {"enabled": True})
                        continue
                    if all_pending:
                        with self.assertRaises(node_manager.NodeConflictError):
                            mgr.edit_node("us-1", {"enabled": True})
                        continue
                    mgr.edit_node("us-1", {"enabled": True})
                elif act == "edit_disable":
                    if presence == "deleted":
                        with self.assertRaises(node_manager.NodeNotFoundError):
                            mgr.edit_node("us-1", {"enabled": False})
                        continue
                    mgr.edit_node("us-1", {"enabled": False})
                elif act == "toggle_hy2_on":
                    if presence == "deleted":
                        with self.assertRaises(node_manager.NodeNotFoundError):
                            mgr.toggle_hy2(name="us-1", enabled=True)
                        continue
                    if all_pending:
                        with self.assertRaises(node_manager.NodeConflictError):
                            mgr.toggle_hy2(name="us-1", enabled=True)
                        continue
                    # Non-pending without remote_cfg raises NodeValidationError
                    with self.assertRaises(node_manager.NodeValidationError):
                        mgr.toggle_hy2(name="us-1", enabled=True)
                    continue

                nxt_abs = _abstract_state(mgr)
                if nxt_abs not in visited:
                    visited[nxt_abs] = mgr.list_nodes()
                    queue.append(nxt_abs)

        self.assertGreaterEqual(len(visited), 4)
        self.assertGreaterEqual(transitions_checked, 20)

    def test_inv_a4_subscription_visibility_monotonicity_flags_and_health(self):
        """INV-A4: Exhaustive 432-state Cartesian proof of subscription visibility monotonicity."""
        now_ts = 1_750_000_000
        health_states = ("ok", "unknown", *sorted(subscriptions.BAD_HEALTH))
        lifecycle_variants = (
            ("active", {}),
            ("draining_manual", {"lifecycle": {"state": "draining"}}),
            ("expired", {"expire_at": now_ts - 3600}),
            ("future", {"expire_at": now_ts + 86400 * 30}),
        )
        checked = 0
        with mock.patch.object(quota_guard, "stopped_hosts", return_value=set()):
            for enabled, cleanup_pending, role, health, (lc_name, lc_fields) in itertools.product(
                (True, False),
                (False, True),
                ("exit", "relay", "standalone"),
                health_states,
                lifecycle_variants,
            ):
                checked += 1
                node = _make_node(
                    name="probe-node",
                    host="203.0.113.55",
                    enabled=enabled,
                    cleanup_pending=cleanup_pending,
                    role=role,
                    health=health,
                    **lc_fields,
                )
                expected_visible = (
                    enabled
                    and not cleanup_pending
                    and role != "standalone"
                    and health not in subscriptions.BAD_HEALTH
                    and lc_name in ("active", "future")
                )
                actual = subscriptions.in_subscription(node, now_ts=now_ts, usage_data={})
                self.assertEqual(
                    actual,
                    expected_visible,
                    f"INV-A4 violated: enabled={enabled}, cleanup_pending={cleanup_pending}, "
                    f"role={role}, health={health}, lc={lc_name}",
                )
                if not expected_visible:
                    v2 = base64.b64decode(subscriptions.render_v2ray_base64([node], now_ts=now_ts)).decode()
                    clash = subscriptions.render_clash_yaml([node], now_ts=now_ts)
                    sr = subscriptions.render_shadowrocket_conf([node], now_ts=now_ts)
                    self.assertNotIn("203.0.113.55", v2)
                    self.assertNotIn("203.0.113.55", clash)
                    self.assertNotIn("203.0.113.55", sr)
        self.assertEqual(checked, 2 * 2 * 3 * len(health_states) * 4)

    def test_inv_a5_quota_tripped_controllable_host_and_hy2_sibling_exclusion(self):
        """INV-A5: Exhaustive 32-state check of quota cutoff across controllable hosts & HY2 siblings."""
        now = datetime.datetime.now(datetime.timezone.utc)
        now_ts = int(now.timestamp())
        host = "203.0.113.77"
        tripped_usage = _fresh_usage(host, used=950.0, total=1000.0, now=now)
        normal_usage = _fresh_usage(host, used=100.0, total=1000.0, now=now)

        checked = 0
        with mock.patch.object(quota_guard, "stopped_hosts", return_value=set()), \
             mock.patch.object(quota_guard, "quota_threshold", return_value=85):
            for qcm, source, is_win, tripped, with_hy2 in itertools.product(
                (True, False),
                ("builtin", "external"),
                (False, True),
                (False, True),
                (False, True),
            ):
                checked += 1
                extra = {"os": "windows"} if is_win else {}
                primary = _make_node(
                    name="us-q", host=host, quota_control_managed=qcm, source=source, **extra
                )
                nodes = [primary]
                if with_hy2:
                    nodes.append(
                        _make_node(
                            name="us-q-HY2",
                            host=host,
                            type="hysteria2",
                            password="pw",
                            obfs_password="obfs",
                            quota_control_managed=qcm,
                            source=source,
                            **extra,
                        )
                    )
                usage = tripped_usage if tripped else normal_usage
                controllable = qcm and source not in ("external", "reverse_join") and not is_win
                should_exclude = controllable and tripped

                v2 = base64.b64decode(
                    subscriptions.render_v2ray_base64(nodes, now_ts=now_ts, usage_data=usage)
                ).decode()
                clash = subscriptions.render_clash_yaml(nodes, now_ts=now_ts, usage_data=usage)
                sr = subscriptions.render_shadowrocket_conf(nodes, now_ts=now_ts, usage_data=usage)

                if should_exclude:
                    self.assertNotIn(host, v2)
                    self.assertNotIn(host, clash)
                    self.assertNotIn(host, sr)
                else:
                    self.assertIn(host, v2)
                    self.assertIn(host, clash)
                    self.assertIn(host, sr)
        self.assertEqual(checked, 32)

    def test_inv_a6_relay_pointing_to_excluded_landing_never_leaks(self):
        """INV-A6: Exhaustive 12-case check of relay transitive landing exclusion across 3 formats."""
        now = datetime.datetime.now(datetime.timezone.utc)
        now_ts = int(now.timestamp())
        bad_landing_host = "203.0.113.88"
        fb_host = "203.0.113.89"
        relay_host = "198.51.100.88"

        exclusion_causes = (
            ("bad_health", {"health": "blocked"}, {}),
            ("disabled", {"enabled": False}, {}),
            ("cleanup_pending", {"cleanup_pending": True, "enabled": False}, {}),
            ("quota_tripped", {"quota_control_managed": True}, _fresh_usage(bad_landing_host, 950, 1000, now=now)),
        )
        fallback_modes = ("none", "excluded", "healthy")

        with mock.patch.object(quota_guard, "stopped_hosts", return_value=set()), \
             mock.patch.object(quota_guard, "quota_threshold", return_value=85):
            for cause_name, landing_overrides, usage in exclusion_causes:
                for fb_mode in fallback_modes:
                    landing = _make_node(name="us-bad", host=bad_landing_host, **landing_overrides)
                    relay = _make_node(
                        name="cn-r",
                        host=relay_host,
                        port=8443,
                        role="relay",
                        exit_country="US",
                        landing={"host": bad_landing_host, "name": "us-bad"},
                    )
                    nodes = [relay, landing]
                    if fb_mode != "none":
                        fb = _make_node(
                            name="sg-fb",
                            host=fb_host,
                            health="ok" if fb_mode == "healthy" else "blocked",
                        )
                        relay["fallback_landing"] = {"host": fb_host, "name": "sg-fb"}
                        nodes.append(fb)

                    v2 = base64.b64decode(
                        subscriptions.render_v2ray_base64(nodes, now_ts=now_ts, usage_data=usage)
                    ).decode()
                    clash = subscriptions.render_clash_yaml(nodes, now_ts=now_ts, usage_data=usage)
                    sr = subscriptions.render_shadowrocket_conf(nodes, now_ts=now_ts, usage_data=usage)

                    if fb_mode == "healthy":
                        self.assertIn(relay_host, v2, f"Healthy fallback should keep relay ({cause_name})")
                    else:
                        self.assertNotIn(
                            relay_host, v2,
                            f"INV-A6 violated (v2ray): relay leaked with {cause_name} landing and fb={fb_mode}",
                        )
                        self.assertNotIn(
                            relay_host, clash,
                            f"INV-A6 violated (clash): relay leaked with {cause_name} landing and fb={fb_mode}",
                        )
                        self.assertNotIn(
                            relay_host, sr,
                            f"INV-A6 violated (shadowrocket): relay leaked with {cause_name} landing and fb={fb_mode}",
                        )

    def test_inv_a7_relay_failover_hysteresis_bfs(self):
        """INV-A7: Full BFS model checking of RelayFailoverEngine hysteresis & mutual exclusion."""
        for fail_th, rec_th in ((2, 3), (3, 2)):
            # State = (active_target, capped_fails, capped_succs)
            cap_f, cap_s = fail_th + 1, rec_th + 1
            start = ("P", 0, 0)
            visited = {start}
            queue = deque([start])
            transitions = 0

            while queue:
                active, fails, succs = queue.popleft()
                # Mutual exclusion invariant
                self.assertTrue(fails == 0 or succs == 0, f"Both counters nonzero: {(active, fails, succs)}")

                for p_ok, f_ok in itertools.product((False, True), (False, True)):
                    transitions += 1
                    eng = relay_guard.RelayFailoverEngine("P", 443, "F", 443, fail_th, rec_th)
                    eng.active_target = active
                    eng.consecutive_primary_fails = fails
                    eng.consecutive_primary_successes = succs

                    did_switch, new_target, _ = eng.evaluate_step(p_ok, f_ok, now_ts=1000)

                    # 1. Mutual exclusion preserved
                    self.assertTrue(
                        eng.consecutive_primary_fails == 0 or eng.consecutive_primary_successes == 0
                    )
                    # 2. Switch iff active_target changed
                    self.assertEqual(did_switch, new_target != active)
                    # 3. Dual outage never switches away from P
                    if active == "P" and not p_ok and not f_ok:
                        self.assertFalse(did_switch)
                        self.assertEqual(new_target, "P")
                    # 4. Failover requires >= fail_th consecutive failures
                    if active == "P" and did_switch:
                        self.assertGreaterEqual(eng.consecutive_primary_fails, fail_th)
                        self.assertTrue(f_ok)
                    # 5. Recovery requires >= rec_th consecutive primary successes
                    if active == "F" and did_switch:
                        self.assertGreaterEqual(eng.consecutive_primary_successes, rec_th)
                        self.assertTrue(p_ok)

                    nxt = (
                        new_target,
                        min(eng.consecutive_primary_fails, cap_f),
                        min(eng.consecutive_primary_successes, cap_s),
                    )
                    if nxt not in visited:
                        visited.add(nxt)
                        queue.append(nxt)

            self.assertGreaterEqual(len(visited), fail_th + rec_th)
            self.assertGreaterEqual(transitions, 20)


# =====================================================================
# Category B: Quota & Traffic Accounting Invariants (INV-B1 .. INV-B7)
# =====================================================================

class TestQuotaTrafficAccountingInvariants(unittest.TestCase):
    """Formal proofs for quota monotonicity, fail-safes, and traffic accounting conservation."""

    _RANK = {"normal": 0, "warning": 1, "tripped": 2}

    @FAST_HYP
    @given(
        total=st.floats(min_value=1.0, max_value=100_000.0, allow_nan=False, allow_infinity=False),
        u1=st.floats(min_value=0.0, max_value=120_000.0, allow_nan=False, allow_infinity=False),
        delta=st.floats(min_value=0.0, max_value=20_000.0, allow_nan=False, allow_infinity=False),
        warn=st.integers(min_value=1, max_value=99),
        trip_extra=st.integers(min_value=1, max_value=99),
    )
    def test_inv_b1_strict_threshold_monotonicity(self, total, u1, delta, warn, trip_extra):
        """INV-B1: Monotonicity (normal < warning < tripped) and is_tripped => is_warning."""
        trip = min(100, warn + trip_extra)
        r1 = quota_guard.evaluate_instance_quota({"used": u1, "total": total}, warning_pct=warn, tripped_pct=trip)
        r2 = quota_guard.evaluate_instance_quota({"used": u1 + delta, "total": total}, warning_pct=warn, tripped_pct=trip)
        self.assertLessEqual(self._RANK[r1["status"]], self._RANK[r2["status"]])
        for r in (r1, r2):
            if r["is_tripped"]:
                self.assertTrue(r["is_warning"])
                self.assertEqual(r["status"], "tripped")

    def test_inv_b2_nonfinite_negative_zero_total_failsafe(self):
        """INV-B2: NaN, +/-Inf, negative used, zero/negative total, malformed payloads -> unknown."""
        bad_payloads = [
            None,
            [],
            "bad",
            {},
            {"used": float("nan"), "total": 100.0},
            {"used": 10.0, "total": float("nan")},
            {"used": float("inf"), "total": 100.0},
            {"used": 10.0, "total": float("inf")},
            {"used": float("-inf"), "total": 100.0},
            {"used": -0.01, "total": 100.0},
            {"used": 10.0, "total": 0.0},
            {"used": 10.0, "total": -100.0},
            {"used": "not-a-number", "total": 100.0},
            {"traffic_package": {"used_bytes": -1, "total_bytes": 1000}},
            {"traffic_package": {"used_bytes": 10, "total_bytes": 0}},
        ]
        for payload in bad_payloads:
            res = quota_guard.evaluate_instance_quota(payload)
            self.assertEqual(res["status"], "unknown", f"Payload should be unknown: {payload!r}")
            self.assertFalse(res["is_tripped"])
            self.assertFalse(res["is_warning"])

    def test_inv_b3_stale_usage_failsafe_and_freshness_window(self):
        """INV-B3: Exact boundary proof of [-300s, +1800s] freshness window & stale fail-safe."""
        now = datetime.datetime(2026, 6, 1, 12, 0, 0, tzinfo=datetime.timezone.utc)
        host = "203.0.113.10"
        cases = [
            (1801, False),
            (1800, True),
            (0, True),
            (-300, True),
            (-301, False),
        ]
        for age_sec, expected_fresh in cases:
            ts = (now - datetime.timedelta(seconds=age_sec)).strftime("%Y-%m-%dT%H:%M:%SZ")
            usage = {"_ts": ts, host: {"used": 999.0, "total": 1000.0, "reset_day": 15}}
            self.assertEqual(quota_guard.usage_is_fresh(usage, now=now), expected_fresh)

        # Naive and missing timestamps must be rejected
        self.assertFalse(quota_guard.usage_is_fresh({"_ts": "2026-06-01T12:00:00"}, now=now))
        self.assertFalse(quota_guard.usage_is_fresh({host: {"used": 999.0, "total": 1000.0}}, now=now))

        # Stale usage yields unknown in evaluate_all, False in is_node_circuit_broken, and 0 actions in enforce_quota
        stale_ts = (now - datetime.timedelta(seconds=3600)).strftime("%Y-%m-%dT%H:%M:%SZ")
        stale_usage = {"_ts": stale_ts, host: {"used": 999.0, "total": 1000.0, "reset_day": 15}}
        with mock.patch.object(quota_guard, "stopped_hosts", return_value=set()), \
             mock.patch.object(quota_guard, "quota_threshold", return_value=85):
            ev = quota_guard.evaluate_all(stale_usage)
            self.assertEqual(ev[host]["status"], "unknown")
            self.assertFalse(ev[host]["is_tripped"])
            self.assertEqual(ev[host]["reset_day"], 15)
            self.assertFalse(quota_guard.is_node_circuit_broken(host, stale_usage))

            runner_called = False

            def _runner(*_a, **_kw):
                nonlocal runner_called
                runner_called = True
                return subprocess.CompletedProcess([], 0, "", "")

            with tempfile.TemporaryDirectory() as td:
                acts = quota_guard.enforce_quota(
                    [_make_node(host=host)], stale_usage, runner=_runner, state_file=os.path.join(td, "qs.json")
                )
            self.assertEqual(acts, [])
            self.assertFalse(runner_called)

    def test_inv_b4_controllable_host_cutoff_boundary_and_mixed_host(self):
        """INV-B4: Exhaustive 48-state single-node + mixed-host controllable boundary proof."""
        checked = 0
        for qcm, source, os_val, ssh_user in itertools.product(
            (True, False, None),
            ("builtin", "external", "reverse_join", "imported"),
            ("linux", "windows"),
            ("root", "Administrator"),
        ):
            checked += 1
            node = _make_node(
                host="203.0.113.40",
                quota_control_managed=qcm,
                source=source,
                os=os_val,
                ssh_user=ssh_user,
            )
            expected = (
                qcm is True
                and source not in ("external", "reverse_join")
                and os_val != "windows"
                and ssh_user != "Administrator"
            )
            self.assertEqual(quota_guard.supports_quota_control(node), expected)
        self.assertEqual(checked, 48)

        # Mixed-host universal quantifier: 1 controllable + 1 uncontrollable on same host -> excluded
        good = _make_node(name="a", host="203.0.113.41", quota_control_managed=True)
        bad = _make_node(name="a-HY2", host="203.0.113.41", type="hysteria2", quota_control_managed=False)
        self.assertNotIn("203.0.113.41", quota_guard.controllable_hosts([good, bad]))

    @FAST_HYP
    @given(
        used=st.floats(min_value=0.0, max_value=5000.0, allow_nan=False, allow_infinity=False),
        total=st.floats(min_value=0.0, max_value=5000.0, allow_nan=False, allow_infinity=False),
        today_used=st.floats(min_value=0.0, max_value=500.0, allow_nan=False, allow_infinity=False),
        end_offset=st.integers(min_value=-40, max_value=40),
    )
    def test_inv_b5_accounting_conservation_and_calendar_edges(self, used, total, today_used, end_offset):
        """INV-B5: Conservation, non-negativity, days_remaining >= 1, finite daily_budget_gb."""
        now = datetime.datetime(2024, 2, 29, 10, 0, tzinfo=traffic_stats.CN_TZ)  # leap day
        end_str = (now.date() + datetime.timedelta(days=end_offset)).isoformat()
        g = traffic_stats.generate_usage_guidance(used, total, "2024-02-01", end_str, today_used, now=now)
        self.assertGreaterEqual(g["days_remaining"], 1)
        self.assertGreaterEqual(g["remaining_gb"], 0.0)
        self.assertGreaterEqual(g["daily_budget_gb"], 0.0)
        self.assertTrue(math.isfinite(g["remaining_gb"]))
        self.assertTrue(math.isfinite(g["daily_budget_gb"]))
        self.assertTrue(math.isfinite(g["pacing_ratio"]))
        if total > 0 and used <= total:
            self.assertAlmostEqual(g["remaining_gb"], max(0.0, round(total - used, 2)), places=2)

        # Month-31 reset day in February & malformed end date never crash
        for bad_end in ("2026-02-31", "not-a-date", ""):
            g2 = traffic_stats.generate_usage_guidance(50.0, 100.0, "", bad_end, 1.0, now=now)
            self.assertGreaterEqual(g2["days_remaining"], 1)
            self.assertTrue(math.isfinite(g2["daily_budget_gb"]))

    @FAST_HYP
    @given(
        readings=st.lists(
            st.floats(min_value=0.0, max_value=1000.0, allow_nan=False, allow_infinity=False),
            min_size=2,
            max_size=15,
        )
    )
    def test_inv_b6_counter_rollover_and_bounded_history(self, readings):
        """INV-B6: Telescoping conservation, non-negative rollover deltas, bounded snapshots/days."""
        history = {}
        now = datetime.datetime(2026, 6, 1, 12, 0, tzinfo=traffic_stats.CN_TZ)
        today = now.strftime("%Y-%m-%d")

        # Monotonic ascending sequence -> exact telescoping sum
        mono = sorted(readings)
        h_mono = {}
        for u in mono:
            traffic_stats.record_history_snapshot(h_mono, {"used": u, "total": 1000.0}, "1.1.1.1", now=now)
        self.assertAlmostEqual(
            h_mono["nodes"]["1.1.1.1"]["daily_totals"][today],
            round(mono[-1] - mono[0], 3),
            places=2,
        )

        # Arbitrary sequence with rollovers -> daily_totals never decreases and stays >= 0
        prev_day_total = 0.0
        for u in readings:
            traffic_stats.record_history_snapshot(history, {"used": u, "total": 1000.0}, "1.1.1.1", now=now)
            cur_day_total = history["nodes"]["1.1.1.1"]["daily_totals"][today]
            self.assertGreaterEqual(cur_day_total, prev_day_total - 1e-6)
            prev_day_total = cur_day_total

    def test_inv_b6_bounded_retention_limits(self):
        """INV-B6b: Snapshot retention <= 288 and daily_totals retention <= 90."""
        history = {}
        base = datetime.datetime(2026, 1, 1, 0, 0, tzinfo=traffic_stats.CN_TZ)
        for i in range(300):
            ts = base + datetime.timedelta(minutes=10 * i)
            traffic_stats.record_history_snapshot(history, {"used": float(i), "total": 1000.0}, "1.1.1.1", now=ts)
        self.assertLessEqual(len(history["nodes"]["1.1.1.1"]["snapshots"]), 288)

        history2 = {}
        for d in range(100):
            ts = base + datetime.timedelta(days=d)
            traffic_stats.record_history_snapshot(history2, {"used": float(d), "total": 1000.0}, "1.1.1.1", now=ts)
        self.assertLessEqual(len(history2["nodes"]["1.1.1.1"]["daily_totals"]), 90)

    def test_inv_b7_corrupt_snapshot_and_vnstat_resilience(self):
        """INV-B7: Corrupt daily_totals and vnStat payloads never crash or emit negative/NaN GB."""
        now = datetime.datetime(2026, 6, 1, 12, 0, tzinfo=traffic_stats.CN_TZ)
        today = now.strftime("%Y-%m-%d")
        yesterday = (now - datetime.timedelta(days=1)).strftime("%Y-%m-%d")
        corrupt_values = [None, "corrupt", -10.5, float("nan"), float("inf"), float("-inf"), True]

        for bad_val in corrupt_values:
            hist = {"nodes": {"1.2.3.4": {"daily_totals": {today: bad_val, yesterday: bad_val}}}}
            st_node = traffic_stats.compute_node_stats(
                "1.2.3.4", {"used": 10.0, "total": 100.0}, hist, now=now
            )
            for k in ("today_gb", "yesterday_gb", "this_week_gb", "this_month_gb", "this_year_gb"):
                self.assertIsInstance(st_node[k], (int, float))
                self.assertTrue(math.isfinite(st_node[k]), f"{k} not finite for {bad_val!r}")
                self.assertGreaterEqual(st_node[k], 0.0, f"{k} negative for {bad_val!r}")

            vn_raw = {
                "jsonversion": "2",
                "interfaces": [{
                    "traffic": {
                        "day": [{"date": {"year": 2026, "month": 6, "day": 1}, "rx": bad_val, "tx": bad_val}],
                        "month": [{"date": {"year": 2026, "month": 6}, "rx": bad_val, "tx": 0}],
                        "year": [{"date": {"year": 2026}, "rx": 0, "tx": bad_val}],
                    }
                }],
            }
            vn = traffic_stats.parse_vnstat_json(vn_raw)
            for k in ("today_gb", "yesterday_gb", "this_week_gb", "this_month_gb", "this_year_gb"):
                self.assertTrue(math.isfinite(vn[k]), f"vnstat {k} not finite for {bad_val!r}")
                self.assertGreaterEqual(vn[k], 0.0, f"vnstat {k} negative for {bad_val!r}")


# =====================================================================
# Category C: Security, Auth, Crypto & Information-Flow (INV-C1 .. INV-C9)
# =====================================================================

class TestSecurityCryptoInfoFlowInvariants(unittest.TestCase):
    """Formal security proofs for provenance HMAC, path normalization, CSRF, redaction, injection, rate limit."""

    def test_inv_c1_provenance_hmac_one_bit_tamper_rejection(self):
        """INV-C1: Exhaustive 256-bit single-bit flip rejection on HMAC-SHA256 provenance."""
        secret = b"0123456789abcdef0123456789abcdef"
        cfg_sha = provenance.compute_config_sha256('{"inbounds":[]}')
        manifest = provenance.sign_provenance("node-us-01", cfg_sha, secret, installed_at=1750000000)

        ok, _ = provenance.verify_provenance(manifest, secret)
        self.assertTrue(ok)

        # Flip every single bit of the 256-bit signature
        sig_bytes = bytearray(bytes.fromhex(manifest["signature"]))
        for bit_idx in range(256):
            tampered = bytearray(sig_bytes)
            tampered[bit_idx // 8] ^= 1 << (bit_idx % 8)
            bad_m = dict(manifest, signature=tampered.hex())
            v_ok, _ = provenance.verify_provenance(bad_m, secret)
            self.assertFalse(v_ok, f"Bit flip at bit {bit_idx} was accepted!")

        # Mutate each metadata field and secret
        for field, bad_val in (
            ("system", "Other-System"),
            ("node_id", "node-us-02"),
            ("installed_at", 1750000001),
            ("config_sha256", "0" * 64),
        ):
            v_ok, _ = provenance.verify_provenance(dict(manifest, **{field: bad_val}), secret)
            self.assertFalse(v_ok, f"Mutation of {field} was accepted!")

        self.assertFalse(provenance.verify_provenance(manifest, b"wrong-secret")[0])
        self.assertFalse(provenance.verify_provenance(manifest, b"")[0])

    def test_inv_c2_normalize_api_path_equivalence_idempotence_traversal(self):
        """INV-C2: /api/* equivalence, idempotence (incl. /api/api/*), and traversal safety."""
        bare_routes = ("/nodes", "/ping", "/settings", "/removenode", "/delnode", "/resetpw", "/quota")
        for r in bare_routes:
            self.assertEqual(http_utils.normalize_api_path("/api" + r), r)
            self.assertEqual(http_utils.normalize_api_path(r), r)
            self.assertEqual(http_utils.normalize_api_path(r + "/"), r)
            self.assertEqual(http_utils.normalize_api_path("/api" + r + "/"), r)

        # Pinned contract from lint_repo_invariants.py
        self.assertEqual(http_utils.normalize_api_path("/api"), "")

        # Idempotence on nested /api/api/* and repeated slashes
        for raw in ("/api/api/nodes", "/api/api/api/ping/", "//api//nodes", "/api//nodes///"):
            once = http_utils.normalize_api_path(raw)
            twice = http_utils.normalize_api_path(once)
            self.assertEqual(once, twice, f"Not idempotent on {raw!r}: once={once!r}, twice={twice!r}")
            self.assertNotIn("//", once)

        # Traversal payloads never normalize to any real admin route
        for trav in ("/api/../settings", "/api/nodes/../settings", "/api/%2e%2e/settings", "/..%2fsettings"):
            norm = http_utils.normalize_api_path(trav)
            self.assertNotIn(norm, bare_routes)

    def test_inv_c3_csrf_exact_origin_non_spoofability(self):
        """INV-C3: CSRF validate_origin rejects all spoofs, mismatches, and cross-site fetch."""
        host = "panel.example.com"
        # Valid exact matches
        self.assertTrue(http_utils.validate_origin(_FakeHandler({"Host": host, "Origin": f"https://{host}"})))
        self.assertTrue(http_utils.validate_origin(_FakeHandler({"Host": host, "Referer": f"https://{host}/nodes"})))
        self.assertTrue(http_utils.validate_origin(_FakeHandler({"Host": host})))

        # Exhaustive adversarial spoof matrix
        spoof_headers = [
            {"Host": host, "Sec-Fetch-Site": "cross-site", "Origin": f"https://{host}"},
            {"Host": host, "Origin": f"https://evil-{host}"},
            {"Host": host, "Origin": f"https://{host}.evil.com"},
            {"Host": host, "Origin": f"https://{host}@evil.com"},
            {"Host": host, "Origin": f"https://evil.com/{host}"},
            {"Host": host, "Origin": f"https://{host}:8443"},
            {"Host": f"{host}:8443", "Origin": f"https://{host}"},
            {"Host": host, "Origin": "null"},
            {"Host": host, "Origin": f"javascript://{host}"},
            {"Host": host, "Origin": f"file://{host}"},
            {"Host": "", "Origin": f"https://{host}"},
        ]
        for hdrs in spoof_headers:
            self.assertFalse(
                http_utils.validate_origin(_FakeHandler(hdrs)),
                f"INV-C3 violated: accepted spoofed headers {hdrs!r}",
            )

    @FAST_HYP
    @given(
        secret=st.text(
            alphabet=st.characters(min_codepoint=33, max_codepoint=126),
            min_size=6,
            max_size=32,
        )
    )
    def test_inv_c4_reconcile_diff_configs_secret_non_leakage(self, secret):
        """INV-C4: diff_configs(redact=True) never leaks sensitive values at any nesting depth."""
        other = secret + "_DIFF"
        for key in reconcile._SENSITIVE_KEYS:
            for actual, desired in (
                ({key: secret}, {key: other}),
                ({"inbounds": [{"tls": {"reality": {key: [secret]}}}]}, {"inbounds": [{"tls": {"reality": {key: [other]}}}]}),
                ({"nested": {"obfs": {key: secret}}}, {"nested": {"obfs": {key: other}}}),
            ):
                diffs = reconcile.diff_configs(actual, desired, redact=True)
                self.assertTrue(diffs)
                joined = "\n".join(diffs)
                self.assertNotIn(secret, joined, f"Leaked secret for key={key}")
                self.assertNotIn(other, joined, f"Leaked other secret for key={key}")
                self.assertIn("[REDACTED]", joined)

    def test_inv_c5_local_diag_secret_non_leakage(self):
        """INV-C5: local_diag.redact_text & redact_payload never leak secrets across formats."""
        secrets_samples = [
            "SuperSecret999",
            "Sec$Re+t[0-9].*(foo)?",
            "p%40ss%26word123",
        ]
        for sec in secrets_samples:
            payloads = [
                f"-----BEGIN PRIVATE KEY-----\n{sec}\n-----END PRIVATE KEY-----",
                f"Authorization: Bearer {sec}",
                f"https://admin:{sec}@panel.example.com/api",
                f"admin:{sec}@203.0.113.10:8080",
                f"203.0.113.10:8080:user:{sec}",
                f"vless://{sec}@203.0.113.10:443?security=reality",
                f"password={sec}",
                f'{{"password": "{sec}", "SecretKey": "{sec}", "SecretId": "{sec}"}}',
                f'{{\\"password\\": \\"{sec}\\", \\"SecretKey\\": \\"{sec}\\"}}',
            ]
            for raw in payloads:
                redacted = local_diag.redact_text(raw)
                self.assertNotIn(
                    sec,
                    redacted,
                    f"INV-C5 violated: secret leaked in redact_text({raw!r}) -> {redacted!r}",
                )

        # /s/<sub_token> redaction (URL-safe & URL-encoded subscription tokens)
        for sub_tok in ("SuperSecret999", "p%40ss%26word123", "tok_ABC-12345678"):
            redacted = local_diag.redact_text(f"https://panel.example.com/s/{sub_tok}")
            self.assertNotIn(sub_tok, redacted)
            self.assertIn("/s/[REDACTED]", redacted)

        # Structured dict redaction
        d = {"SecretKey": "TC_SECRET_VALUE", "nested": {"ssh_password": "SSH_PW_VALUE"}, "ok_field": "safe"}
        cleaned = local_diag.redact_payload(d)
        self.assertEqual(cleaned["SecretKey"], "[REDACTED]")
        self.assertEqual(cleaned["nested"]["ssh_password"], "[REDACTED]")
        self.assertEqual(cleaned["ok_field"], "safe")

    def test_inv_c6_feedback_diagnostics_pii_secret_stripping_and_bound(self):
        """INV-C6: sanitize_feedback_diagnostics strips PII/secrets and enforces <=16KB bound."""
        raw = {
            "version": "1.0",
            "ip": "203.0.113.99",
            "client_ip": "198.51.100.7",
            "sub_token": "SECRET_SUB_TOKEN_123456",
            "SecretKey": "TC_KEY_SECRET",
            "note": "password=INLINE_SECRET_ABC",
            "ux_episodes": [{
                "episode": "connect_device",
                "outcome": "direct_hit",
                "raw_secret": "SHOULD_BE_DROPPED",
            }],
            "huge_blob": "x" * 20000,
        }
        san = local_diag.sanitize_feedback_diagnostics(raw)
        dumped = json.dumps(san, ensure_ascii=False)
        for forbidden in ("203.0.113.99", "198.51.100.7", "SECRET_SUB_TOKEN_123456", "TC_KEY_SECRET", "INLINE_SECRET_ABC", "SHOULD_BE_DROPPED"):
            self.assertNotIn(forbidden, dumped)
        self.assertLessEqual(len(dumped), 16384)

    @FAST_HYP
    @given(val=st.text(min_size=0, max_size=60))
    def test_inv_c7_yaml_and_domain_injection_freedom(self, val):
        """INV-C7: _yaml_string is single-line, control-free, and JSON/YAML-1.2 lossless."""
        escaped = subscriptions._yaml_string(val)
        self.assertTrue(escaped.startswith('"') and escaped.endswith('"'))
        for forbidden_ch in ("\n", "\r", "\x00", "\u2028", "\u2029"):
            self.assertNotIn(forbidden_ch, escaped)
        self.assertEqual(json.loads(escaped), val)

    def test_inv_c7_direct_domain_and_url_sanitizer_injection_freedom(self):
        """INV-C7b: normalize_direct_domains & _sanitize_http_url reject injection payloads."""
        bad_domains = [
            "example.com\n  - MATCH,DIRECT",
            "example.com,DIRECT",
            "*.example.com",
            "1.2.3.4",
            "bad host.com",
            "example.123",
        ]
        self.assertEqual(subscriptions.normalize_direct_domains(bad_domains), [])
        for bad_url in (
            "https://a.com\n[Rule]\nFINAL,DIRECT",
            "https://a.com,policy=DIRECT",
            "javascript:alert(1)",
            "https://a.com/x y",
        ):
            self.assertIsNone(subscriptions._sanitize_http_url(bad_url))

    def test_inv_c8_shell_and_uri_injection_freedom(self):
        """INV-C8: join_token, links.parse_isp_proxy, and provenance.guarded_script resist shell injection."""
        tok = "a" * 64
        # 1. join_token.generate_install_script must reject shell metacharacters
        bad_urls = [
            "https://panel.example.com$(id)",
            "https://panel.example.com`id`",
            'https://panel.example.com";id;#',
            "https://panel.example.com\nid",
        ]
        for bad_url in bad_urls:
            with self.assertRaises(ValueError, msg=f"INV-C8 violated: accepted server_url={bad_url!r}"):
                join_token.generate_install_script(tok, bad_url, role="exit")

        with self.assertRaises(ValueError, msg="INV-C8 violated: accepted unsafe token"):
            join_token.generate_install_script("bad$(id)", "https://panel.example.com", role="exit")

        with self.assertRaises(ValueError, msg="INV-C8 violated: accepted unsafe landing host"):
            join_token.generate_install_script(
                tok,
                "https://panel.example.com",
                role="relay",
                landing={"host": "1.2.3.4$(id)", "uuid": _SAMPLE_UUID, "pbk": _SAMPLE_PBK, "sid": _SAMPLE_SID},
            )

        # 2. links.parse_isp_proxy must reject shell metacharacters in proxy host
        for bad_proxy in ("1.2.3.4;id:8080:u:p", "1.2.3.4|id:8080", "socks5://u:p@1.2.3.4$(id):8080"):
            with self.assertRaises(links.LinkError, msg=f"INV-C8 violated: accepted proxy={bad_proxy!r}"):
                links.parse_isp_proxy(bad_proxy)

        # 3. provenance.guarded_script safely quotes tricky file paths
        snap = {
            "config_path": "/opt/sing-box/a'b$(id).json",
            "provenance_path": "/etc/sing-box/.prov;id",
            "config_sha256": "0" * 64,
            "manifest_sha256": "1" * 64,
        }
        script = provenance.guarded_script({"os": "linux"}, snap, "true")
        self.assertIn("flock -x", script)
        # Single-quoted via shlex.quote so $(id) cannot expand in bash
        self.assertNotIn('"/opt/sing-box/a', script)

    @FAST_HYP
    @given(
        max_req=st.integers(min_value=1, max_value=10),
        max_keys=st.integers(min_value=1, max_value=8),
        events=st.lists(
            st.tuples(st.integers(min_value=0, max_value=15), st.floats(min_value=0.0, max_value=20.0, allow_nan=False, allow_infinity=False)),
            min_size=1,
            max_size=40,
        ),
    )
    def test_inv_c9_sliding_window_rate_limiter_exact_bound_and_memory(self, max_req, max_keys, events):
        """INV-C9: SlidingWindowRateLimiter exact window bound & strict len(_buckets) <= max_keys."""
        window = 5.0
        lim = http_utils.SlidingWindowRateLimiter(max_requests=max_req, window_seconds=window, max_keys=max_keys)
        # Sort timestamps to model monotonic clock
        ordered = sorted(events, key=lambda x: x[1])
        accepted_per_key: dict[str, list[float]] = {}

        for key_id, ts in ordered:
            k = f"k{key_id}"
            allowed = lim.allow(k, now=ts)
            # Strict memory bound after every call
            self.assertLessEqual(len(lim._buckets), max_keys)
            if allowed:
                accepted_per_key.setdefault(k, []).append(ts)
                # Count accepted timestamps for key k in (ts - window, ts]
                in_win = [t for t in accepted_per_key[k] if t > ts - window]
                self.assertLessEqual(len(in_win), max_req)


# =====================================================================
# Category D: Reconciliation & Codec Algebra (INV-D1 .. INV-D5)
# =====================================================================

class TestReconciliationCodecAlgebraInvariants(unittest.TestCase):
    """Algebraic proofs for canonical hashing, reconcile fixed-point, rollback, and link bijections."""

    @FAST_HYP
    @given(
        items=st.lists(
            st.tuples(
                st.text(alphabet="abcdefghij", min_size=1, max_size=5),
                st.one_of(st.integers(-100, 100), st.text(min_size=0, max_size=10), st.booleans()),
            ),
            min_size=2,
            max_size=8,
            unique_by=lambda kv: kv[0],
        )
    )
    def test_inv_d1_canonical_sha256_key_order_invariance(self, items):
        """INV-D1: canonical_sha256 is invariant under dict key permutation and sensitive to value changes."""
        d_fwd = dict(items)
        d_rev = dict(reversed(items))
        nested_fwd = {"b": d_fwd, "a": [d_fwd, 1]}
        nested_rev = {"a": [d_rev, 1], "b": d_rev}
        self.assertEqual(reconcile.canonical_sha256(nested_fwd), reconcile.canonical_sha256(nested_rev))

        # Mutating any leaf changes the digest
        first_k = items[0][0]
        mutated = deepcopy(nested_fwd)
        mutated["b"][first_k] = "__MUTATED__"
        self.assertNotEqual(reconcile.canonical_sha256(nested_fwd), reconcile.canonical_sha256(mutated))

    def test_inv_d2_reconcile_fixed_point_idempotence_all_topologies(self):
        """INV-D2: Exhaustive fixed-point proof (extract_live -> build_desired -> diff == []) across 8 topologies."""
        hy2_rec = {"port": 443, "password": "hy2_pw_value", "obfs_password": "hy2_obfs_value", "sni": "www.apple.com", "enabled": True}
        landing = {"host": "203.0.113.20", "port": 443, "uuid": _SAMPLE_UUID, "pbk": _SAMPLE_PBK, "sid": _SAMPLE_SID, "sni": "www.apple.com"}
        fb_landing = {"host": "203.0.113.21", "port": 443, "uuid": _SAMPLE_UUID, "pbk": _SAMPLE_PBK, "sid": _SAMPLE_SID, "sni": "www.apple.com"}
        warp_wg = {
            "type": "wireguard",
            "private_key": "WARP_PRIV_KEY_BASE64=",
            "local_address": ["172.16.0.2/32"],
            "server": "engage.cloudflareclient.com",
            "server_port": 2408,
            "peer_public_key": "bmXOC+F1FxEMF9dyiK2H5/1SUtzH0JuVo51h2wPfgyo=",
            "mtu": 1280,
        }
        warp_socks = {"type": "socks", "server": "127.0.0.1", "server_port": 40000}

        topologies = [
            ("exit_plain", _make_node(), None, {}),
            ("exit_hy2", _make_node(hy2_enabled=True), hy2_rec, {}),
            ("exit_isp_socks", _make_node(isp={"type": "socks", "server": "198.51.100.5", "server_port": 1080, "username": "u", "password": "p"}), None, {}),
            ("exit_isp_socks_udp", _make_node(isp={"type": "socks", "server": "198.51.100.5", "server_port": 1080, "udp": True}), None, {}),
            ("exit_isp_http", _make_node(isp={"type": "http", "server": "198.51.100.5", "server_port": 8080}), None, {}),
            ("exit_warp_wg", _make_node(warp_enabled=True, warp=warp_wg), None, {}),
            ("exit_warp_socks", _make_node(warp_enabled=True, warp=warp_socks), None, {}),
            ("relay_single", _make_node(role="relay", landing=landing), None, {}),
            ("relay_dual", _make_node(role="relay", landing=landing, fallback_landing=fb_landing), None, {}),
        ]

        base_live = {"port": 443, "uuid": _SAMPLE_UUID, "sni": "www.apple.com", "private_key": _SAMPLE_PRIV, "sid": _SAMPLE_SID}
        for label, node, hy2_n, extra_live in topologies:
            live0 = {**base_live, **extra_live}
            cfg1 = reconcile.build_desired_config(node, live0, hy2_node=hy2_n)
            self.assertEqual(templates.validate(cfg1), [], f"Invalid template for {label}")

            live1 = remote_config.extract_live_params(cfg1, fallback_node=node)
            cfg2 = reconcile.build_desired_config(node, live1, hy2_node=hy2_n)
            diffs = reconcile.diff_configs(cfg1, cfg2, redact=True)
            self.assertEqual(diffs, [], f"INV-D2 fixed-point failed for {label}: {diffs}")
            self.assertEqual(reconcile.canonical_sha256(cfg1), reconcile.canonical_sha256(cfg2))

    def test_inv_d3_rollback_byte_for_byte_restoration_on_verify_failure(self):
        """INV-D3: reconcile_node restores exact pre-apply config bytes when post-apply verification fails."""
        node = _make_node(name="us-rb", host="203.0.113.33", port=8443)
        original_cfg = templates.exit_config(443, _SAMPLE_UUID, "www.apple.com", _SAMPLE_PRIV, _SAMPLE_SID)
        original_bytes = json.dumps(original_cfg, sort_keys=True).encode("utf-8")

        state = {"live_bytes": original_bytes, "bak_bytes": None}

        class _FakeRemoteCfg:
            @staticmethod
            def read_live_config(_n, **_kw):
                return True, "", json.loads(state["live_bytes"].decode("utf-8"))

            @staticmethod
            def extract_live_params(live_cfg, fallback_node=None):
                return remote_config.extract_live_params(live_cfg, fallback_node=fallback_node)

            @staticmethod
            def apply_config(_n, new_cfg, **_kw):
                state["bak_bytes"] = state["live_bytes"]
                state["live_bytes"] = json.dumps(new_cfg, sort_keys=True).encode("utf-8")
                return True, ""

            @staticmethod
            def rollback_config(_n, **_kw):
                state["live_bytes"] = state["bak_bytes"]
                return True

        res = reconcile.reconcile_node(
            node,
            apply=True,
            verifier=lambda _n: {"health": "proxy", "detail": "synthetic failure"},
            remote_cfg_mod=_FakeRemoteCfg,
        )
        self.assertFalse(res["ok"])
        self.assertEqual(res["status"], "rolled_back")
        self.assertTrue(res["rolled_back"])
        self.assertFalse(res["applied"])
        self.assertFalse(res["changed"])
        # Byte-for-byte restoration verified
        self.assertEqual(state["live_bytes"], original_bytes)

    @FAST_HYP
    @given(
        port=st.integers(min_value=1, max_value=65535),
        pbk=st.text(
            alphabet="ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/=-_",
            min_size=8,
            max_size=44,
        ),
        sid=st.text(alphabet="0123456789abcdef", min_size=2, max_size=16),
        name=st.text(
            alphabet=st.characters(min_codepoint=33, max_codepoint=126, blacklist_characters="#"),
            min_size=1,
            max_size=24,
        ),
    )
    def test_inv_d4_vless_parse_build_bijection(self, port, pbk, sid, name):
        """INV-D4: VLESS build -> parse recovers exact fields (including base64 + / = in pbk)."""
        node = {
            "name": name,
            "host": "203.0.113.10",
            "port": port,
            "uuid": _SAMPLE_UUID,
            "pbk": pbk,
            "sid": sid,
            "sni": "www.apple.com",
            "flow": "xtls-rprx-vision",
            "type": "tcp",
        }
        uri = links.build(node)
        parsed = links.parse(uri)
        for field in ("name", "host", "port", "uuid", "pbk", "sid", "sni", "flow", "type"):
            self.assertEqual(parsed[field], node[field], f"INV-D4 mismatch on {field} for uri={uri!r}")
        # Second build is identical (canonical idempotence)
        self.assertEqual(links.build(parsed), uri)

    @FAST_HYP
    @given(
        port=st.integers(min_value=1, max_value=65535),
        user=st.text(alphabet="abcdefghijklmnopqrstuvwxyz0123456789_", min_size=1, max_size=12),
        pw=st.text(alphabet="abcdefghijklmnopqrstuvwxyz0123456789_+-", min_size=1, max_size=16),
        obfs=st.text(alphabet="abcdefghijklmnopqrstuvwxyz0123456789_+-", min_size=1, max_size=16),
    )
    def test_inv_d5_isp_multiformat_equivalence_and_hy2_roundtrip(self, port, user, pw, obfs):
        """INV-D5: All 5 ISP proxy formats parse identically; HY2 build preserves credentials safely."""
        host = "198.51.100.42"
        formats = [
            f"socks5://{user}:{pw}@{host}:{port}",
            f"{user}:{pw}@{host}:{port}",
            f"{host}:{port}:{user}:{pw}",
            f'curl -x "socks5://{user}:{pw}@{host}:{port}" https://api.ipify.org',
            f'curl --proxy {host}:{port} -U "{user}:{pw}" https://api.ipify.org',
        ]
        parsed_list = [links.parse_isp_proxy(fmt) for fmt in formats]
        expected = {"type": "socks", "server": host, "server_port": port, "username": user, "password": pw}
        for fmt, res in zip(formats, parsed_list):
            self.assertEqual(res, expected, f"ISP format mismatch for {fmt!r}")

        hy2_uri = links.build_hy2(
            {"name": "us-hy2", "host": host, "port": port, "password": pw, "obfs_password": obfs, "sni": "www.apple.com"}
        )
        u = urllib.parse.urlparse(hy2_uri)
        q = dict(urllib.parse.parse_qsl(u.query))
        self.assertEqual(u.scheme, "hysteria2")
        self.assertEqual(u.hostname, host)
        self.assertEqual(u.port, port)
        self.assertEqual(urllib.parse.unquote(u.username or ""), pw)
        self.assertEqual(q.get("obfs-password"), obfs)


# =====================================================================
# Category E: Storage & Concurrency Invariants (INV-E1 .. INV-E4)
# =====================================================================

class TestStorageConcurrencyInvariants(unittest.TestCase):
    """Formal proofs for AtomicJsonStore crash-atomicity, 0600 mode, linearizability, and read isolation."""

    def test_inv_e1_atomic_json_store_crash_atomicity(self):
        """INV-E1: Crash in mutator or serialization preserves exact bytes and leaves zero temp files."""
        with tempfile.TemporaryDirectory() as td:
            p = Path(td) / "settings.json"
            store.AtomicJsonStore.dump(p, {"version": 1, "secret": "orig"})
            orig_bytes = p.read_bytes()

            # 1. Exception inside mutator
            with self.assertRaises(RuntimeError):
                def _boom(_cur):
                    raise RuntimeError("simulated crash")
                store.AtomicJsonStore.update(p, _boom)
            self.assertEqual(p.read_bytes(), orig_bytes)

            # 2. Non-serializable payload during json.dump
            with self.assertRaises(TypeError):
                store.AtomicJsonStore.dump(p, {"bad": object()})
            self.assertEqual(p.read_bytes(), orig_bytes)

            # 3. Zero orphaned temp files remain
            leftovers = [f.name for f in Path(td).iterdir() if f.name not in ("settings.json", "settings.json.lock")]
            self.assertEqual(leftovers, [], f"Orphaned temp files leaked: {leftovers}")

    def test_inv_e2_atomic_json_store_0600_permissions_under_open_umask(self):
        """INV-E2: AtomicJsonStore enforces 0600 permissions even when umask is 0000."""
        with tempfile.TemporaryDirectory() as td:
            p = Path(td) / "settings.json"
            old_umask = os.umask(0o000)
            try:
                store.AtomicJsonStore.dump(p, {"k": "v"})
                mode = stat.S_IMODE(p.stat().st_mode)
                self.assertEqual(mode & 0o077, 0, f"Insecure file mode: {oct(mode)}")
                lock_p = Path(str(p) + ".lock")
                if lock_p.exists():
                    lock_mode = stat.S_IMODE(lock_p.stat().st_mode)
                    self.assertEqual(lock_mode & 0o077, 0, f"Insecure lock mode: {oct(lock_mode)}")
            finally:
                os.umask(old_umask)

    def test_inv_e3_lock_serialized_linearizability_zero_lost_updates(self):
        """INV-E3: 8 concurrent writers x 20 atomic increments = exact 160 with zero torn reads."""
        with tempfile.TemporaryDirectory() as td:
            p = Path(td) / "counter.json"
            store.AtomicJsonStore.dump(p, {"count": 0})
            n_threads, n_iters = 8, 20
            errors = []

            def _writer():
                try:
                    for _ in range(n_iters):
                        store.AtomicJsonStore.update(p, lambda d: {"count": int(d["count"]) + 1}, default={"count": 0})
                except Exception as exc:
                    errors.append(exc)

            def _reader():
                try:
                    for _ in range(n_iters * 2):
                        val = store.AtomicJsonStore.load(p, default=None)
                        if not isinstance(val, dict) or not isinstance(val.get("count"), int):
                            errors.append(AssertionError(f"Torn read: {val!r}"))
                except Exception as exc:
                    errors.append(exc)

            threads = [threading.Thread(target=_writer) for _ in range(n_threads)]
            threads.extend(threading.Thread(target=_reader) for _ in range(2))
            for t in threads:
                t.start()
            for t in threads:
                t.join(timeout=10)

            self.assertEqual(errors, [])
            final = store.AtomicJsonStore.load(p)
            self.assertEqual(final["count"], n_threads * n_iters)

    def test_inv_e4_read_isolation_no_cache_aliasing(self):
        """INV-E4: Mutating the object returned by AtomicJsonStore.load never corrupts subsequent loads."""
        with tempfile.TemporaryDirectory() as td:
            p = Path(td) / "nodes.json"
            store.AtomicJsonStore.dump(p, [{"name": "us", "nested": {"k": [1, 2]}}])
            first = store.AtomicJsonStore.load(p)
            first[0]["name"] = "CORRUPTED"
            first[0]["nested"]["k"].append(999)
            second = store.AtomicJsonStore.load(p)
            self.assertEqual(second, [{"name": "us", "nested": {"k": [1, 2]}}])


if __name__ == "__main__":
    unittest.main()
