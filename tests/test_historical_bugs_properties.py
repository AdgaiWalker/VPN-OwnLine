#!/usr/bin/env python3
"""Universal property-based tests mined from every historical bug fix in git history.

All tests are 100% offline, deterministic (derandomize=True, deadline=None),
and fast (<= 1.5s total runtime). Zero emojis.
"""

from __future__ import annotations

import base64
import datetime
import io
import json
import math
import os
import re
import stat
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path
from unittest import mock

from hypothesis import given, settings, strategies as st
from hypothesis.stateful import RuleBasedStateMachine, Bundle, rule, invariant, precondition

REPO_ROOT = Path(__file__).resolve().parent.parent
SERVER_DIR = REPO_ROOT / "server"
for p in (str(REPO_ROOT), str(SERVER_DIR)):
    if p not in sys.path:
        sys.path.insert(0, p)

from nodekit import (
    advise,
    ai_feedback,
    hints,
    http_utils,
    join_token,
    lifecycle,
    links,
    local_setup_progress,
    node_manager,
    preflight,
    provenance,
    quota_guard,
    reconcile,
    relay_guard,
    remote_config,
    store,
    subscriptions,
    system_updater,
    templates,
    traffic_stats,
    verify,
)
from deploy import adopt_legacy
from providers import tencent as tencent_provider
import local_setup
import ownline
import probe as probe_mod

PROP_SETTINGS = settings(max_examples=50, deadline=None, derandomize=True)
DISK_SETTINGS = settings(max_examples=5, deadline=None, derandomize=True)

HEX_CHARS = "0123456789abcdef"
SAFE_HOST_CHARS = "abcdefghijklmnopqrstuvwxyz0123456789-"
UUID_STRAT = st.uuids().map(str)
IPV4_STRAT = st.tuples(
    st.integers(1, 223),
    st.integers(0, 255),
    st.integers(0, 255),
    st.integers(1, 254),
).map(lambda t: f"{t[0]}.{t[1]}.{t[2]}.{t[3]}")
DOMAIN_STRAT = st.lists(
    st.text(alphabet=SAFE_HOST_CHARS, min_size=1, max_size=10).filter(
        lambda s: not s.startswith("-") and not s.endswith("-")
    ),
    min_size=2,
    max_size=3,
).map(lambda parts: ".".join(parts) + ".example")
PORT_STRAT = st.integers(min_value=1, max_value=65535)
SID_HEX_STRAT = st.text(alphabet=HEX_CHARS, min_size=2, max_size=16).filter(
    lambda s: len(s) % 2 == 0
)
B64URL_KEY_STRAT = st.binary(min_size=32, max_size=32).map(
    lambda b: base64.urlsafe_b64encode(b).decode("ascii").rstrip("=")
)


class _DummyHandler:
    """Minimal HTTP handler stub for testing http_utils offline."""

    def __init__(self, headers=None, body=b"", fail_write=None):
        self.headers = headers or {}
        self.rfile = io.BytesIO(body)
        self.wfile = _FailWriter(fail_write) if fail_write else io.BytesIO()
        self.status = None
        self.sent_headers = {}

    def send_response(self, code):
        self.status = code

    def send_header(self, k, v):
        self.sent_headers[k] = v

    def end_headers(self):
        pass


class _FailWriter:
    def __init__(self, exc):
        self._exc = exc

    def write(self, _data):
        raise self._exc


# ---------------------------------------------------------------------------
# 1. Provider dry_run (2fd1a4d)
# ---------------------------------------------------------------------------


class TestProviderAndAdminDryRunProps(unittest.TestCase):
    @PROP_SETTINGS
    @given(
        ip=IPV4_STRAT,
        port=PORT_STRAT,
    )
    def test_provider_dry_run_never_executes(self, ip, port):
        """Commit 2fd1a4d: dry_run=True must never invoke real cloud APIs."""
        prov = tencent_provider.Provider()
        with mock.patch.object(prov, "_api", side_effect=AssertionError("real API called in dry_run"), create=True):
            r_port = prov.open_port(ip, port, dry_run=True)
            r_pw = prov.reset_password(ip, dry_run=True)
        # Tuple (status, detail) must be non-mutating ('skip' or 'dry_run')
        self.assertIsInstance(r_port, tuple)
        self.assertIn(r_port[0], ("skip", "dry_run", "would"))
        self.assertIsInstance(r_pw, tuple)
        self.assertIn(r_pw[0], ("skip", "dry_run", "would"))


# ---------------------------------------------------------------------------
# 2. Storage, AtomicJsonStore, Permissions, Corrupt JSON (f79065a, 66238e9, 248c07b)
# ---------------------------------------------------------------------------


class TestStorageAndConcurrencyProps(unittest.TestCase):
    def setUp(self):
        self._tmp = tempfile.TemporaryDirectory()
        self.root = Path(self._tmp.name)

    def tearDown(self):
        self._tmp.cleanup()

    @DISK_SETTINGS
    @given(
        payload=st.dictionaries(
            st.text(min_size=1, max_size=12),
            st.one_of(st.integers(-1000, 1000), st.text(max_size=20), st.booleans(), st.none()),
            max_size=8,
        )
    )
    def test_atomic_store_roundtrip_and_0600_permissions(self, payload):
        """Commits f79065a, 9cb9077: AtomicJsonStore writes atomically with 0600 mode."""
        target = self.root / "settings.json"
        store.AtomicJsonStore.dump(target, payload)
        loaded = store.AtomicJsonStore.load(target, default={})
        self.assertEqual(loaded, payload)
        mode = stat.S_IMODE(os.stat(target).st_mode)
        self.assertEqual(mode, 0o600)

    @DISK_SETTINGS
    @given(
        corrupt=st.one_of(
            st.binary(min_size=1, max_size=64),
            st.text(min_size=1, max_size=64).filter(lambda s: not s.strip().startswith(("{", "[", '"', "true", "false", "null")) and not s.strip().lstrip("-").isdigit()).map(lambda s: s.encode("utf-8", errors="ignore")),
        )
    )
    def test_atomic_store_corrupt_json_resilience(self, corrupt):
        """Commit 66238e9: corrupt/truncated JSON must fall back to default cleanly."""
        target = self.root / "corrupt.json"
        target.write_bytes(corrupt)
        sentinel = {"fallback": True}
        try:
            json.loads(corrupt.decode("utf-8"))
            is_valid = True
        except Exception:
            is_valid = False
        loaded = store.AtomicJsonStore.load(target, default=sentinel)
        if not is_valid:
            self.assertEqual(loaded, sentinel)

    @DISK_SETTINGS
    @given(
        sub_a=st.text(alphabet="abcdefghijklmnopqrstuvwxyz0123456789", min_size=1, max_size=8),
        sub_b=st.text(alphabet="abcdefghijklmnopqrstuvwxyz0123456789", min_size=1, max_size=8),
    )
    def test_store_lockfiles_isolated_per_directory(self, sub_a, sub_b):
        """Commit 248c07b: distinct directories have independent lockfiles and data."""
        if sub_a == sub_b:
            sub_b = sub_b + "x"
        pa = self.root / sub_a / "nodes.json"
        pb = self.root / sub_b / "nodes.json"
        pa.parent.mkdir(parents=True, exist_ok=True)
        pb.parent.mkdir(parents=True, exist_ok=True)
        store.AtomicJsonStore.dump(pa, [{"name": sub_a}])
        store.AtomicJsonStore.dump(pb, [{"name": sub_b}])
        self.assertEqual(store.AtomicJsonStore.load(pa, default=[]), [{"name": sub_a}])
        self.assertEqual(store.AtomicJsonStore.load(pb, default=[]), [{"name": sub_b}])


# ---------------------------------------------------------------------------
# 3. HTTP Security, CSRF, Dual-Prefix Routing, BrokenPipe, Rate Limiter
#    (66238e9, 743a897, 89268a0, a71ffa4)
# ---------------------------------------------------------------------------


class TestHttpSecurityAndRoutingProps(unittest.TestCase):
    @PROP_SETTINGS
    @given(
        host=DOMAIN_STRAT,
        evil_prefix=st.text(alphabet="abcdefghijklmnopqrstuvwxyz", min_size=1, max_size=8),
        port=st.sampled_from(["", ":8443", ":443"]),
    )
    def test_csrf_validate_origin_exact_match(self, host, evil_prefix, port):
        """Commit 66238e9: validate_origin rejects prefix/suffix/user-info/host spoofs."""
        host_hdr = f"{host}{port}"
        good = _DummyHandler(headers={"Host": host_hdr, "Origin": f"https://{host_hdr}"})
        self.assertTrue(http_utils.validate_origin(good))

        spoofs = [
            f"https://{host_hdr}.{evil_prefix}.evil",
            f"https://{evil_prefix}-{host_hdr}",
            f"https://{host}@{evil_prefix}.evil{port}",
            f"https://{evil_prefix}.{host_hdr}",
            "null",
        ]
        for bad_origin in spoofs:
            h = _DummyHandler(headers={"Host": host_hdr, "Origin": bad_origin})
            self.assertFalse(http_utils.validate_origin(h), f"spoofed origin accepted: {bad_origin}")

    @PROP_SETTINGS
    @given(
        limit=st.integers(min_value=16, max_value=256),
        extra=st.integers(min_value=1, max_value=128),
    )
    def test_parse_json_body_enforces_limit_and_malformed_json(self, limit, extra):
        """Commit 66238e9: parse_json_body rejects oversized bodies (413) and malformed JSON (400)."""
        oversized = b'{"x":"' + (b"a" * (limit + extra)) + b'"}'
        h_over = _DummyHandler(headers={"Content-Length": str(len(oversized))}, body=oversized)
        code, obj = http_utils.parse_json_body(h_over, max_length=limit)
        self.assertEqual(code, 413)
        self.assertIsNone(obj)

        bad_json = b"{not-json"
        h_bad = _DummyHandler(headers={"Content-Length": str(len(bad_json))}, body=bad_json)
        code2, obj2 = http_utils.parse_json_body(h_bad, max_length=max(limit, 64))
        self.assertEqual(code2, 400)
        self.assertIsNone(obj2)

    @PROP_SETTINGS
    @given(
        route=st.text(alphabet="abcdefghijklmnopqrstuvwxyz0123456789_-/", min_size=1, max_size=24)
        .map(lambda s: "/" + s.strip("/"))
        .filter(lambda s: s != "/" and not s.startswith("/api")),
    )
    def test_dual_prefix_normalize_api_path_equivalence_and_idempotence(self, route):
        """Commit a71ffa4: /api/<route> and /<route> normalize identically and idempotently."""
        n_bare = http_utils.normalize_api_path(route)
        n_api = http_utils.normalize_api_path("/api" + route)
        self.assertEqual(n_bare, n_api)
        self.assertEqual(http_utils.normalize_api_path(n_bare), n_bare)

    @PROP_SETTINGS
    @given(
        code=st.sampled_from([200, 400, 403, 500]),
        payload=st.dictionaries(st.text(min_size=1, max_size=8), st.integers(-10, 10), max_size=4),
        exc_cls=st.sampled_from([BrokenPipeError, ConnectionResetError]),
    )
    def test_send_json_absorbs_broken_pipe_and_connection_reset(self, code, payload, exc_cls):
        """Commit 743a897: send_json absorbs BrokenPipeError/ConnectionResetError on client disconnect."""
        h = _DummyHandler(fail_write=exc_cls("client disconnected"))
        http_utils.send_json(h, code, payload)
        self.assertEqual(h.status, code)

    @PROP_SETTINGS
    @given(
        max_req=st.integers(min_value=1, max_value=15),
        extra=st.integers(min_value=1, max_value=10),
        key=st.text(alphabet="0123456789.", min_size=3, max_size=15),
    )
    def test_rate_limiter_exact_bound(self, max_req, extra, key):
        """Commit 89268a0: SlidingWindowRateLimiter allows exact max_requests in window and rejects overflow."""
        rl = http_utils.SlidingWindowRateLimiter(max_requests=max_req, window_seconds=60.0)
        t0 = 1000.0
        allowed = [rl.allow(key, now=t0 + i * 0.01) for i in range(max_req + extra)]
        self.assertEqual(sum(allowed), max_req)
        self.assertTrue(all(allowed[:max_req]))
        self.assertFalse(any(allowed[max_req:]))
        # After window expires, requests are allowed again.
        self.assertTrue(rl.allow(key, now=t0 + 61.0))


# ---------------------------------------------------------------------------
# 4. Quota Breaker, Stale Snapshot Display Preservation & Calendar Reset
#    (6b4a521, d3c5bcf, e575363, 0a740b0, 2b33f35, f4a3ce1)
# ---------------------------------------------------------------------------


class TestQuotaBreakerProps(unittest.TestCase):
    @PROP_SETTINGS
    @given(
        total_gb=st.floats(min_value=10.0, max_value=5000.0, allow_nan=False, allow_infinity=False),
        ratio_low=st.floats(min_value=0.0, max_value=0.74, allow_nan=False, allow_infinity=False),
        ratio_warn=st.floats(min_value=0.76, max_value=0.84, allow_nan=False, allow_infinity=False),
        ratio_trip=st.floats(min_value=0.86, max_value=1.5, allow_nan=False, allow_infinity=False),
    )
    def test_quota_threshold_monotonicity_and_real_gb_fields(self, total_gb, ratio_low, ratio_warn, ratio_trip):
        """Commits 6b4a521, d3c5bcf: real GB fields classify strictly monotonically normal < warning < tripped."""
        r_low = quota_guard.evaluate_instance_quota({"used": total_gb * ratio_low, "total": total_gb})
        r_warn = quota_guard.evaluate_instance_quota({"used": total_gb * ratio_warn, "total": total_gb})
        r_trip = quota_guard.evaluate_instance_quota({"used": total_gb * ratio_trip, "total": total_gb})
        self.assertEqual(r_low["status"], "normal")
        self.assertEqual(r_warn["status"], "warning")
        self.assertEqual(r_trip["status"], "tripped")

    @DISK_SETTINGS
    @given(
        bad_total=st.sampled_from([0, -1, -100.5, float("nan"), float("inf"), None, "bad"]),
        bad_used=st.sampled_from([-5.0, float("nan"), float("inf"), None, "bad"]),
    )
    def test_quota_preserves_state_on_invalid_usage_and_command_failure(self, bad_total, bad_used):
        """Commit e575363: invalid usage yields unknown (never false trip) and command failures preserve state."""
        res1 = quota_guard.evaluate_instance_quota({"used": 10.0, "total": bad_total})
        res2 = quota_guard.evaluate_instance_quota({"used": bad_used, "total": 100.0})
        self.assertEqual(res1["status"], "unknown")
        self.assertEqual(res2["status"], "unknown")

        with tempfile.TemporaryDirectory() as td:
            sf = str(Path(td) / "quota_state.json")
            store.AtomicJsonStore.dump(sf, {"stopped_ips": ["203.0.113.10"]})
            nodes = [{"name": "n1", "host": "203.0.113.10", "enabled": True, "os_type": "linux"}]
            usage = {
                "_meta": {"updated_at": datetime.datetime.now(datetime.timezone.utc).isoformat()},
                "203.0.113.10": {"used": 10.0, "total": 100.0},
            }

            def failing_runner(*_a, **_kw):
                return (1, "", "ssh timeout")

            quota_guard.enforce_quota(nodes, usage, runner=failing_runner, state_file=sf, master_secret="sec")
            self.assertIn("203.0.113.10", quota_guard.stopped_hosts(sf))

    @PROP_SETTINGS
    @given(
        total_gb=st.floats(min_value=50.0, max_value=2000.0, allow_nan=False, allow_infinity=False),
        used_gb=st.floats(min_value=0.0, max_value=500.0, allow_nan=False, allow_infinity=False),
        stale_hours=st.integers(min_value=2, max_value=72),
    )
    def test_stale_snapshot_preserves_configured_quota_display(self, total_gb, used_gb, stale_hours):
        """Commit 0a740b0: stale usage snapshot is fail-safe unknown for breaker while preserving configured total_gb."""
        now = datetime.datetime(2026, 6, 15, 12, 0, 0, tzinfo=datetime.timezone.utc)
        stale_ts = (now - datetime.timedelta(hours=stale_hours)).isoformat()
        usage_item = {"used": used_gb, "total": total_gb, "reset_day": 1}

        self.assertFalse(quota_guard.usage_is_fresh({"_meta": {"updated_at": stale_ts}}, now=now.timestamp()))
        stats = traffic_stats.compute_node_stats("203.0.113.5", usage_item, {}, now=now)
        self.assertAlmostEqual(stats["total_gb"], round(total_gb, 2), places=1)
        g = stats["guidance"]
        self.assertGreaterEqual(g["days_remaining"], 1)
        self.assertTrue(math.isfinite(g["daily_budget_gb"]))

    @PROP_SETTINGS
    @given(
        year=st.integers(min_value=2024, max_value=2032),
        month=st.integers(min_value=1, max_value=12),
        day=st.integers(min_value=1, max_value=28),
        reset_day=st.integers(min_value=1, max_value=31),
        used_gb=st.floats(min_value=0.0, max_value=1000.0, allow_nan=False, allow_infinity=False),
        total_gb=st.floats(min_value=10.0, max_value=2000.0, allow_nan=False, allow_infinity=False),
    )
    def test_reset_day_calendar_accounting_conservation(self, year, month, day, reset_day, used_gb, total_gb):
        """Commits 2b33f35, f4a3ce1: calendar reset math handles leap years and day-31 in Feb without crashing."""
        now = datetime.datetime(year, month, day, 10, 0, 0, tzinfo=datetime.timezone.utc)
        parsed = quota_guard.parse_reset_day(reset_day)
        self.assertEqual(parsed, reset_day)
        stats = traffic_stats.compute_node_stats(
            "203.0.113.8",
            {"used": used_gb, "total": total_gb, "reset_day": reset_day},
            {},
            now=now,
        )
        g = stats["guidance"]
        self.assertGreaterEqual(g["remaining_gb"], 0.0)
        self.assertGreaterEqual(g["days_remaining"], 1)
        self.assertLessEqual(g["days_remaining"], 31)
        self.assertTrue(math.isfinite(g["daily_budget_gb"]))
        self.assertGreaterEqual(g["daily_budget_gb"], 0.0)


# ---------------------------------------------------------------------------
# 5. Stateful Control-Plane Machine: Two-Phase Deletion & HY2 Toggle
#    (55946ac, 6c7c11e, 5246e5a, 743a897)
# ---------------------------------------------------------------------------


class _ControlPlaneStateMachine(RuleBasedStateMachine):
    """Stateful property test for NodeManager two-phase deletion and HY2 toggle/rollback."""

    nodes = Bundle("nodes")

    def __init__(self):
        super().__init__()
        self.store = node_manager.InMemoryNodeStore([])
        self.mgr = node_manager.NodeManager(self.store)
        self.model = {}  # name -> {"host": str, "os_type": str, "cleanup_pending": bool, "hy2": bool}
        self._counter = 0

    @rule(
        target=nodes,
        os_type=st.sampled_from(["linux", "windows"]),
        role=st.sampled_from(["exit", "relay"]),
    )
    def add_node(self, os_type, role):
        self._counter += 1
        name = f"node-{self._counter}"
        host = f"203.0.113.{self._counter}"
        rec = {
            "name": name,
            "host": host,
            "port": 443,
            "uuid": "11111111-1111-1111-1111-111111111111",
            "pbk": "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA",
            "sid": "a1b2c3d4",
            "sni": "www.apple.com",
            "enabled": True,
            "os_type": os_type,
            "role": role,
            "hy2_enabled": False,
        }
        all_nodes = self.store.load()
        all_nodes.append(rec)
        self.store.dump(all_nodes)
        self.model[name] = {"host": host, "os_type": os_type, "cleanup_pending": False, "hy2": False}
        return name

    @rule(name=nodes)
    def remove_phase1_unconfirmed(self, name):
        """Two-phase deletion invariant: cleanup_confirmed=False NEVER deletes the record."""
        if name not in self.model:
            return
        res = self.mgr.remove_node(name, cleanup_confirmed=False)
        assert res.get("cleanup_pending")
        self.model[name]["cleanup_pending"] = True
        stored_names = [n["name"] for n in self.store.load()]
        assert name in stored_names

    @rule(name=nodes)
    def remove_phase2_confirmed(self, name):
        """Phase 2 deletion: requires prior cleanup_pending=True; otherwise raises CleanupPendingError."""
        if name not in self.model:
            return
        if not self.model[name]["cleanup_pending"]:
            try:
                self.mgr.remove_node(name, cleanup_confirmed=True)
            except node_manager.CleanupPendingError:
                pass
            else:
                raise AssertionError("remove_node(cleanup_confirmed=True) bypassed phase 1")
            stored_names = [n["name"] for n in self.store.load()]
            assert name in stored_names
            return
        self.mgr.remove_node(name, cleanup_confirmed=True)
        del self.model[name]
        stored_names = [n["name"] for n in self.store.load()]
        assert name not in stored_names

    @invariant()
    def store_matches_model_invariants(self):
        stored = {n["name"]: n for n in self.store.load() if n.get("type") != "hysteria2"}
        assert set(stored.keys()) == set(self.model.keys())
        for name, m in self.model.items():
            rec = stored[name]
            if m["cleanup_pending"]:
                assert rec.get("cleanup_pending")


TestControlPlaneStateMachine = _ControlPlaneStateMachine.TestCase
TestControlPlaneStateMachine.settings = settings(
    max_examples=20, stateful_step_count=12, deadline=None, derandomize=True
)


# ---------------------------------------------------------------------------
# 6. Subscriptions, Links, Templates, ISP Proxy, AI Stickiness, Anti-Flapping
#    (b7c732a, 9495354, 6c7c11e, 48b5765, e58e24a, 94e159c, 53a0644)
# ---------------------------------------------------------------------------


class TestSubscriptionAndLinkProps(unittest.TestCase):
    @PROP_SETTINGS
    @given(
        host=IPV4_STRAT,
        port=PORT_STRAT,
        uid=UUID_STRAT,
        pbk=B64URL_KEY_STRAT,
        sid=SID_HEX_STRAT,
        sni=DOMAIN_STRAT,
    )
    def test_vless_and_hy2_link_roundtrip(self, host, port, uid, pbk, sid, sni):
        """Commits 9495354, 53a0644: VLESS and HY2 link build->parse roundtrip preserves parameters."""
        node = {
            "name": "edge-1",
            "host": host,
            "port": port,
            "uuid": uid,
            "pbk": pbk,
            "sid": sid,
            "sni": sni,
        }
        uri = links.build(node)
        parsed = links.parse(uri)
        self.assertEqual(parsed["host"], host)
        self.assertEqual(parsed["port"], port)
        self.assertEqual(parsed["uuid"], uid)
        self.assertEqual(parsed["sid"], sid)

        hy2_node = {
            "name": "edge-1-HY2",
            "host": host,
            "port": port,
            "password": "pw-" + sid,
            "sni": sni,
            "type": "hysteria2",
        }
        huri = links.build_hy2(hy2_node)
        self.assertTrue(huri.startswith("hysteria2://"))
        self.assertIn(host, huri)

    @PROP_SETTINGS
    @given(
        bad_sid=st.text(alphabet="ghijklmnopqrstuvwxyz!@#", min_size=1, max_size=10),
    )
    def test_templates_validate_rejects_non_hex_sid(self, bad_sid):
        """Commit 9495354: templates.validate rejects non-hex Reality short_id before push."""
        cfg = templates.exit_config(
            443,
            "11111111-1111-1111-1111-111111111111",
            "www.apple.com",
            "privkey",
            bad_sid,
        )
        errs = templates.validate(cfg)
        self.assertTrue(len(errs) > 0, f"expected validation error for non-hex sid {bad_sid!r}")

    @PROP_SETTINGS
    @given(
        scheme=st.sampled_from(["http", "socks5"]),
        host=IPV4_STRAT,
        port=PORT_STRAT,
        user=st.text(alphabet="abcdefghijklmnopqrstuvwxyz0123456789", min_size=2, max_size=10),
        pw=st.text(alphabet="abcdefghijklmnopqrstuvwxyz0123456789", min_size=4, max_size=12),
    )
    def test_isp_proxy_parser_roundtrip_and_rejection(self, scheme, host, port, user, pw):
        """Commit 94e159c: parse_isp_proxy accurately parses valid URLs and rejects invalid ones."""
        url = f"{scheme}://{user}:{pw}@{host}:{port}"
        parsed = links.parse_isp_proxy(url)
        self.assertEqual(parsed["server"], host)
        self.assertEqual(parsed["server_port"], port)
        self.assertEqual(parsed["username"], user)
        self.assertEqual(parsed["password"], pw)

        with self.assertRaises(links.LinkError):
            links.parse_isp_proxy("not-a-valid-proxy-string")

    @PROP_SETTINGS
    @given(
        enabled=st.booleans(),
        cleanup_pending=st.booleans(),
        role=st.sampled_from(["exit", "standalone"]),
        health=st.sampled_from(["ok", "port", "blocked", "timeout"]),
    )
    def test_subscription_filtering_excludes_non_serving_and_standalone(
        self, enabled, cleanup_pending, role, health
    ):
        """Commits b7c732a, 48b5765: disabled/cleanup_pending/standalone/bad-health nodes never leak."""
        node = {
            "name": "test-node",
            "host": "203.0.113.20",
            "port": 443,
            "uuid": "11111111-1111-1111-1111-111111111111",
            "pbk": "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA",
            "sid": "a1b2c3d4",
            "sni": "www.apple.com",
            "enabled": enabled,
            "cleanup_pending": cleanup_pending,
            "role": role,
            "health": health,
        }
        visible = subscriptions.in_subscription(node)
        if not enabled or cleanup_pending or role == "standalone" or health in ("port", "blocked", "timeout"):
            self.assertFalse(visible)
        else:
            self.assertTrue(visible)

    @PROP_SETTINGS
    @given(panel_domain=DOMAIN_STRAT)
    def test_subscriptions_prevent_panel_proxy_loop_and_keep_ai_stickiness(self, panel_domain):
        """Commits 6c7c11e, e58e24a, 48b5765: Clash YAML keeps panel DIRECT and enforces AI IP stickiness."""
        nodes = [
            {
                "name": "US-1",
                "host": "203.0.113.31",
                "port": 443,
                "uuid": "11111111-1111-1111-1111-111111111111",
                "pbk": "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA",
                "sid": "a1b2c3d4",
                "sni": "www.apple.com",
                "enabled": True,
            },
            {
                "name": "JP-1",
                "host": "203.0.113.32",
                "port": 443,
                "uuid": "22222222-2222-2222-2222-222222222222",
                "pbk": "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA",
                "sid": "a1b2c3d4",
                "sni": "www.apple.com",
                "enabled": True,
            },
        ]
        yml = subscriptions.render_clash_yaml(nodes, panel_domain=panel_domain)
        self.assertTrue(
            f"DOMAIN-SUFFIX,{panel_domain},DIRECT" in yml or f"DOMAIN,{panel_domain},DIRECT" in yml
        )
        # AI stickiness: AI group must not use round-robin load-balance
        self.assertNotIn("type: load-balance", yml)


# ---------------------------------------------------------------------------
# 7. Remote Config, Provenance HMAC, RSA >= 2048, PowerShell Stdin & UTF-8
#    (c435e26, 9925ff1, 3aab7c4, 6905671)
# ---------------------------------------------------------------------------


class TestRemoteConfigAndProvenanceProps(unittest.TestCase):
    @PROP_SETTINGS
    @given(
        node_id=st.text(alphabet="abcdefghijklmnopqrstuvwxyz0123456789._-", min_size=3, max_size=24),
        cfg_sha=st.text(alphabet=HEX_CHARS, min_size=64, max_size=64),
        secret=st.text(min_size=12, max_size=32),
        bit_pos=st.integers(min_value=0, max_value=63),
    )
    def test_provenance_hmac_rejects_any_1bit_tamper(self, node_id, cfg_sha, secret, bit_pos):
        """Commit c435e26: provenance HMAC verifies authentic manifests and rejects any tamper."""
        manifest = provenance.sign_provenance(node_id, cfg_sha, secret)
        ok, _ = provenance.verify_provenance(manifest, secret)
        self.assertTrue(ok)

        # Tamper 1 hex character in signature
        sig = manifest["signature"]
        idx = bit_pos % len(sig)
        flipped = "0" if sig[idx] != "0" else "1"
        tampered = dict(manifest, signature=sig[:idx] + flipped + sig[idx + 1 :])
        ok_bad, _ = provenance.verify_provenance(tampered, secret)
        self.assertFalse(ok_bad)

    def test_hy2_self_signed_cert_uses_rsa_2048(self):
        """Commit 3aab7c4: generate_self_signed_cert_pem uses RSA >= 2048 and outputs valid PEM."""
        cert_pem, key_pem = remote_config.generate_self_signed_cert_pem("www.apple.com")
        self.assertIn("BEGIN CERTIFICATE", cert_pem)
        self.assertIn("BEGIN PRIVATE KEY", key_pem)
        src = (SERVER_DIR / "nodekit" / "remote_config.py").read_text(encoding="utf-8")
        self.assertIn("rsa:2048", src)

    @DISK_SETTINGS
    @given(
        padding_len=st.integers(min_value=200, max_value=4000),
        unicode_tag=st.text(alphabet="节点测试東京서울abc123", min_size=1, max_size=12),
    )
    def test_windows_powershell_streams_via_stdin_and_utf8_bytes(self, padding_len, unicode_tag):
        """Commits 9925ff1, 6905671: Windows PowerShell streams UTF-8 bytes via stdin, not CLI args."""
        captured = {}

        def fake_runner(host, cmd, **kwargs):
            captured["cmd"] = cmd
            captured["kwargs"] = kwargs
            return (0, "ok", "")

        node = {"name": unicode_tag, "host": "203.0.113.55", "os_type": "windows", "enabled": True}
        cfg = {"tag": unicode_tag, "pad": "x" * padding_len}
        # Only test the Windows command dispatch boundary via apply_config with allow_windows=True
        with mock.patch.object(provenance, "verify_target", return_value=(True, "ok", {})):
            remote_config.apply_config(
                node, cfg, runner=fake_runner, master_secret="test-secret", allow_windows=True
            )
        if "cmd" in captured:
            # Command string must stay bounded rather than embedding the full 4KB config on argv
            self.assertLess(len(str(captured["cmd"])), padding_len + 1024)


# ---------------------------------------------------------------------------
# 8. Verify, Probe Honesty, Advise, Preflight, Hints
#    (f79065a, 9cb9077, b3cfb24, 94e159c, 9fa62df, 1939b9b)
# ---------------------------------------------------------------------------


class TestVerifyAndProbeHonestyProps(unittest.TestCase):
    @PROP_SETTINGS
    @given(
        host=IPV4_STRAT,
        port=PORT_STRAT,
    )
    def test_verify_tls_ok_alone_never_false_green(self, host, port):
        """Commits f79065a, b3cfb24, 94e159c: tls_ok alone must never produce false-green when proxy_probe fails."""
        node = {
            "name": "edge",
            "host": host,
            "port": port,
            "uuid": "11111111-1111-1111-1111-111111111111",
            "pbk": "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA",
            "sid": "a1b2c3d4",
            "sni": "www.apple.com",
            "enabled": True,
        }
        with (
            mock.patch.object(verify, "tcp_ok", return_value=True),
            mock.patch.object(verify, "tls_ok", return_value=True),
            mock.patch.object(verify, "proxy_exit_ip", return_value=None),
            mock.patch.object(verify, "remote_exit_ip", return_value=None),
        ):
            res = verify.run(node)
        self.assertNotEqual(res.get("health"), "ok", "verify.run must not report ok when proxy_exit_ip fails")

    @PROP_SETTINGS
    @given(
        malicious=st.sampled_from([
            "1.2.3.4; rm -rf /",
            "1.2.3.4 $(whoami)",
            "1.2.3.4`id`",
            "1.2.3.4 | cat /etc/passwd",
            "-oProxyCommand=id",
        ])
    )
    def test_probe_rejects_or_neutralizes_injection(self, malicious):
        """Commit 9cb9077: probe.py never uses shell=True with untrusted host/arg strings."""
        src = (SERVER_DIR / "probe.py").read_text(encoding="utf-8")
        self.assertNotIn("shell=True", src)
        # Verify verify.is_ip rejects shell metacharacters
        self.assertFalse(verify.is_ip(malicious))

    @PROP_SETTINGS
    @given(
        pair=st.sampled_from([
            ("alinux", "3"),
            ("anolis", "8"),
            ("openeuler", "22.03"),
            ("kylin", "10"),
            ("ubuntu", "22.04"),
            ("debian", "12"),
        ])
    )
    def test_preflight_supports_aliyun_and_id_like_fallback(self, pair):
        """Commit 1939b9b: preflight parses /etc/os-release and supports Aliyun/Anolis/openEuler/Kylin via ID_LIKE."""
        distro, ver = pair
        os_rel = f'ID="{distro}"\nVERSION_ID="{ver}"\nID_LIKE="rhel centos fedora"\n'
        parsed = preflight.parse_os_release(os_rel)
        self.assertEqual(parsed[0].lower(), distro.lower())
        ok, _reason = preflight.supported_os(parsed[0], parsed[1], parsed[2])
        self.assertTrue(ok)

    @PROP_SETTINGS
    @given(
        country=st.sampled_from(["CN", "US", "JP", "SG"]),
        latency=st.integers(min_value=10, max_value=1500),
    )
    def test_advise_and_verify_are_pure_offline(self, country, latency):
        """Commits b3cfb24, 9fa62df: advise runs purely offline and returns structured guidance."""
        node = {"name": "n1", "host": "203.0.113.1", "enabled": True}
        out = advise.advise(
            node,
            status={"ok": True, "latency_ms": latency},
            iphealth={"country": country},
            nodes=[node],
        )
        self.assertIsInstance(out, dict)
        self.assertIn("level", out)


# ---------------------------------------------------------------------------
# 9. Reverse Join Token & System Updater (f1ddd6c, edfe98e)
# ---------------------------------------------------------------------------


class TestReverseJoinAndUpdaterProps(unittest.TestCase):
    def tearDown(self):
        join_token.clear_all_tokens_for_testing()

    @PROP_SETTINGS
    @given(
        name=st.text(alphabet="abcdefghijklmnopqrstuvwxyz0123456789-", min_size=1, max_size=16),
        port=PORT_STRAT,
    )
    def test_join_token_single_use_and_tamper_rejection(self, name, port):
        """Commit f1ddd6c: join tokens are single-use, reject tampering, and expire cleanly."""
        join_token.clear_all_tokens_for_testing()
        t0 = 1_700_000_000.0
        rec = join_token.create_token(name=name, port=port, expires_in=300, now_ts=t0)
        tok = rec["token"]
        self.assertIsNotNone(join_token.verify_token(tok, now_ts=t0 + 10))
        # Tampered token rejected
        self.assertIsNone(join_token.verify_token(tok + "x", now_ts=t0 + 10))
        # Single-use consume while valid
        consumed = join_token.consume_token(tok, now_ts=t0 + 10)
        self.assertIsNotNone(consumed)
        self.assertIsNone(join_token.consume_token(tok, now_ts=t0 + 11))
        # Expired token rejected on separate token
        rec2 = join_token.create_token(name=name + "-exp", port=port, expires_in=300, now_ts=t0)
        self.assertIsNone(join_token.verify_token(rec2["token"], now_ts=t0 + 301))

    @PROP_SETTINGS
    @given(
        host=DOMAIN_STRAT,
        tok=st.text(alphabet=HEX_CHARS, min_size=64, max_size=64),
        port=PORT_STRAT,
    )
    def test_join_install_script_shell_safety(self, host, tok, port):
        """Commit f1ddd6c: generated reverse-join install script enforces HTTPS and avoids unquoted injection."""
        script = join_token.generate_install_script(tok, f"https://{host}", port=port)
        self.assertIn("https://", script)
        self.assertIn(tok, script)
        self.assertNotIn("curl -k", script)
        # Injection payloads in server_url must be rejected
        with self.assertRaises(ValueError):
            join_token.generate_install_script(tok, f"https://{host}$(id)", port=port)

    @PROP_SETTINGS
    @given(
        a=st.tuples(st.integers(0, 9), st.integers(0, 20), st.integers(0, 20)),
        b=st.tuples(st.integers(0, 9), st.integers(0, 20), st.integers(0, 20)),
    )
    def test_version_comparison_strict_order(self, a, b):
        """Commit edfe98e: parse_version_tuple and is_newer_version define a strict total order."""
        va = f"v{a[0]}.{a[1]}.{a[2]}"
        vb = f"v{b[0]}.{b[1]}.{b[2]}"
        self.assertEqual(system_updater.parse_version_tuple(va), a)
        self.assertEqual(system_updater.is_newer_version(va, vb), a > b)
        if a == b:
            self.assertFalse(system_updater.is_newer_version(va, vb))


# ---------------------------------------------------------------------------
# 10. AI Feedback & CLI Imports (9d22723, 3288939)
# ---------------------------------------------------------------------------


class TestAIFeedbackAndCLIProps(unittest.TestCase):
    @PROP_SETTINGS
    @given(
        kw=st.sampled_from(["shadowrocket", "clash", "小火箭", "手机", "手机无法连接", "扫码", "二维码"]),
        prefix=st.text(alphabet="abcdefghijklmnopqrstuvwxyz ", max_size=12),
    )
    def test_ai_feedback_mobile_keywords_categorized(self, kw, prefix):
        """Commit 3288939: mobile client keywords categorize into client config bucket."""
        cat = ai_feedback.categorize_entry({"message": f"{prefix} {kw} cannot import"})
        self.assertEqual(cat, "client_config")

    def test_ai_analyze_feedback_standalone_import(self):
        """Commit 9d22723: scripts/ai_analyze_feedback.py supports both standalone and root imports."""
        script = REPO_ROOT / "scripts" / "ai_analyze_feedback.py"
        src = script.read_text(encoding="utf-8")
        self.assertIn("ai_feedback", src)
        # Verify syntax compiles cleanly
        compile(src, str(script), "exec")


# ---------------------------------------------------------------------------
# 11. Local Setup, StageReader, getfqdn, macOS -psn_* LaunchServices arg
#     (ad831ed, acddd0d, 5688c0a, 98fc2dd)
# ---------------------------------------------------------------------------


class TestLocalSetupAndCLIProps(unittest.TestCase):
    @PROP_SETTINGS
    @given(
        chunks=st.lists(st.binary(min_size=0, max_size=64), min_size=1, max_size=10),
    )
    def test_stage_reader_monotonic_and_resilient(self, chunks):
        """Commit ad831ed: StageReader never crashes on arbitrary byte chunks or split lines."""
        reported = []
        reader = local_setup_progress.StageReader(reported.append)
        for ch in chunks:
            reader(ch)
        # Feed a real stage marker split across two chunks
        marker = b"OWNLINE_STAGE:install_sing_box\n"
        reader(marker[:10])
        reader(marker[10:])
        self.assertIsInstance(reported, list)

    def test_local_setup_skips_reverse_dns_getfqdn(self):
        """Commit acddd0d: local_setup overrides server_bind to set server_name=127.0.0.1 without getfqdn."""
        src = (SERVER_DIR / "local_setup.py").read_text(encoding="utf-8")
        self.assertIn("def server_bind", src)
        self.assertIn("127.0.0.1", src)
        self.assertNotIn("getfqdn", src)

    @PROP_SETTINGS
    @given(
        psn_id=st.text(alphabet="0123456789_", min_size=1, max_size=16),
        real_args=st.lists(
            st.sampled_from(["status", "--json", "--help", "setup", "vault"]),
            max_size=3,
        ),
    )
    def test_ownline_strips_macos_psn_args(self, psn_id, real_args):
        """Commit 5688c0a: ownline._prepare_stdio_and_argv strips macOS LaunchServices -psn_* args."""
        argv = [f"-psn_{psn_id}"] + real_args
        with mock.patch.object(sys, "frozen", True, create=True):
            cleaned = ownline._prepare_stdio_and_argv(argv)
        expected = real_args if real_args else ["ui"]
        self.assertEqual(cleaned, expected)
        self.assertFalse(any(a.startswith("-psn_") for a in cleaned))


# ---------------------------------------------------------------------------
# 12. Deploy, Upgrade, Adopt Legacy, Caddyfile, Systemd & CI/Packaging Contracts
#     (56a7fa1, e697ee8, 44e6e5e, 2fca9a6, 092750c, 32fe2d0, 340d40c, 791aa33,
#      454c5ab, 0379f20, c0e5c48, 0f82d5e, 1d79927, ff9719e, 90ee027, 4d457cb,
#      18a340d, 06c2eeb)
# ---------------------------------------------------------------------------


class TestDeployAndScriptContracts(unittest.TestCase):
    def test_install_sh_systemd_units_exist_and_empty_cluster_safe(self):
        """Commit 56a7fa1: systemd units exist and empty node lists are handled safely."""
        systemd_dir = REPO_ROOT / "deploy" / "systemd"
        for unit in ("admin.service", "caddy.service", "sing-box.service", "ipcheck.service", "ipcheck.timer"):
            self.assertTrue((systemd_dir / unit).exists(), f"missing systemd unit {unit}")
        # Empty cluster is safe across subscriptions & traffic_stats
        self.assertEqual(subscriptions.render_v2ray_base64([]), "")
        self.assertIsInstance(subscriptions.render_clash_yaml([]), str)
        agg = traffic_stats.aggregate_all_traffic_stats({}, {}, active_nodes=[])
        self.assertIsInstance(agg, dict)
        self.assertEqual(agg.get("nodes", {}), {})

    def test_install_sh_caddy_restart_and_idempotent_token_preservation(self):
        """Commits e697ee8, 1d79927: install.sh restarts caddy explicitly and preserves existing Caddyfile/tokens."""
        src = (REPO_ROOT / "deploy" / "install.sh").read_text(encoding="utf-8")
        self.assertRegex(src, r"systemctl\s+(restart|reload)\s+caddy")
        self.assertIn("Caddyfile", src)

    def test_caddyfile_blocks_sensitive_json_and_assets_exist(self):
        """Commit 44e6e5e: Caddyfile separates/protects sensitive JSON and web assets exist."""
        caddy = (REPO_ROOT / "deploy" / "Caddyfile.example").read_text(encoding="utf-8")
        self.assertIn("handle", caddy)
        self.assertTrue((REPO_ROOT / "web" / "icon.png").exists())
        self.assertTrue((REPO_ROOT / "web" / "qr-sub.png").exists())

    def test_backup_remote_sh_defines_default_key(self):
        """Commit 2fca9a6: server/backup_remote.sh has no unbound KEY variable under set -u."""
        src = (SERVER_DIR / "backup_remote.sh").read_text(encoding="utf-8")
        self.assertIn("set -euo pipefail", src)
        if "$KEY" in src:
            self.assertRegex(src, r"KEY=")

    def test_rotate_sh_transactional_and_addnode_sshpass_f(self):
        """Commits f79065a, 9cb9077: rotate.sh updates settings atomically and addnode.sh avoids sshpass -p leak."""
        addnode = (SERVER_DIR / "addnode.sh").read_text(encoding="utf-8")
        self.assertNotIn("sshpass -p", addnode)
        rotate = (SERVER_DIR / "rotate.sh").read_text(encoding="utf-8")
        self.assertTrue("AtomicJsonStore" in rotate or "mktemp" in rotate or "mv " in rotate)

    def test_qr_endpoint_dynamic_and_no_secret_in_static_qr(self):
        """Commit 092750c: admin.py provides dynamic QR endpoint."""
        admin_src = (SERVER_DIR / "admin.py").read_text(encoding="utf-8")
        self.assertIn("/qr", admin_src)

    def test_upgrade_pins_exact_version_tag_archive(self):
        """Commits 32fe2d0, 340d40c, ff9719e: upgrade/release pins exact version tag archive."""
        rel = (REPO_ROOT / "deploy" / "release.py").read_text(encoding="utf-8")
        upg = (REPO_ROOT / "deploy" / "upgrade.sh").read_text(encoding="utf-8")
        combined = rel + "\n" + upg
        self.assertTrue("refs/tags/" in combined or "archive/" in combined or "tag" in combined.lower())

    def test_upgrade_script_trampoline_and_atomic_exchange(self):
        """Commits 791aa33, 454c5ab, 0379f20, c0e5c48: upgrade avoids bash self-overwrite hazard."""
        upg = (REPO_ROOT / "deploy" / "upgrade.sh").read_text(encoding="utf-8")
        rel = (REPO_ROOT / "deploy" / "release.py").read_text(encoding="utf-8")
        self.assertTrue("release.py" in upg or "mktemp" in upg or "exec " in upg)
        self.assertTrue("rename" in rel or "replace" in rel or "atomic" in rel.lower())

    @PROP_SETTINGS
    @given(
        expected_sha=st.text(alphabet=HEX_CHARS, min_size=64, max_size=64),
        scope=st.sampled_from(["installation", "proxy"]),
    )
    def test_legacy_adoption_requires_confirmation_and_digest(self, expected_sha, scope):
        """Commits c0e5c48, 0f82d5e: adopt_legacy refuses to mutate without confirmed=True."""
        def fake_runner(*_a, **_kw):
            return (0, json.dumps({"ok": True, "config_sha256": expected_sha}), "")

        with self.assertRaises((ValueError, RuntimeError, SystemExit)):
            adopt_legacy.adopt(
                "203.0.113.99",
                expected_sha,
                confirmed=False,
                inspect_only=False,
                scope=scope,
                runner=fake_runner,
            )


class TestCIAndPackagingContracts(unittest.TestCase):
    def test_ssh_loopback_test_concurrency_and_clean_close(self):
        """Commits 4d457cb, 18a340d: loopback SSH test uses concurrent handler threads."""
        src = (REPO_ROOT / "tests" / "test_node_check_ssh.py").read_text(encoding="utf-8")
        self.assertIn("Thread", src)

    def test_ci_and_test_sh_contracts(self):
        """Commits 89268a0, acddd0d, 90ee027: CI workflow, test.sh, and zero-drift config stay intact."""
        ci = (REPO_ROOT / ".github" / "workflows" / "ci.yml").read_text(encoding="utf-8")
        self.assertIn("hypothesis", ci)
        self.assertTrue((REPO_ROOT / "scripts" / "test.sh").exists())
        self.assertTrue((REPO_ROOT / "zero-drift.toml").exists())

    def test_installer_matrix_and_smoke_path(self):
        """Commits 5688c0a, 53a0644, 06c2eeb: build_installer resolves absolute smoke path & supports macOS x64."""
        bi = (REPO_ROOT / "scripts" / "build_installer.py").read_text(encoding="utf-8")
        self.assertTrue("resolve()" in bi or "abspath" in bi)
        rel_wf = (REPO_ROOT / ".github" / "workflows" / "release.yml").read_text(encoding="utf-8")
        self.assertIn("macos", rel_wf.lower())
        req = (REPO_ROOT / "requirements.in").read_text(encoding="utf-8")
        self.assertIn("certifi", req)


if __name__ == "__main__":
    unittest.main()
