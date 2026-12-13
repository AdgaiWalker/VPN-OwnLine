"""Product-grade invariant, concurrency, security, and performance regression tests (100% offline)."""
from __future__ import annotations

import base64
import concurrent.futures
import email.message
import io
import json
import os
import stat
import sys
import tempfile
import threading
import time
import unittest
from pathlib import Path
from unittest import mock

ROOT = Path(__file__).resolve().parents[1]
SERVER_DIR = ROOT / "server"
if str(SERVER_DIR) not in sys.path:
    sys.path.insert(0, str(SERVER_DIR))

import admin  # noqa: E402
from nodekit import links, local_diag, local_vault, subscriptions  # noqa: E402
from nodekit.store import AtomicJsonStore  # noqa: E402


def _make_node(
    name="US-Exit-1",
    host="203.0.113.10",
    port=443,
    node_type="vless",
    enabled=True,
    role="exit",
    **extra,
):
    base = {
        "name": name,
        "type": node_type,
        "role": role,
        "host": host,
        "port": port,
        "uuid": "11111111-2222-3333-4444-555555555555",
        "pbk": "AbCdEfGhIjKlMnOpQrStUvWxYz0123456789_-abcde",
        "sid": "a1b2c3d4",
        "sni": "www.apple.com",
        "flow": "xtls-rprx-vision",
        "enabled": enabled,
        "health": "ok",
        "exit_country": "US",
    }
    if node_type == "hysteria2":
        base["password"] = "hy2-pass-secret"
        base["obfs_password"] = "obfs-pass-secret"
    base.update(extra)
    return base


class _FakeHeaders(email.message.Message):
    def __init__(self, mapping=None):
        super().__init__()
        for k, v in (mapping or {}).items():
            self[k] = str(v)


def _invoke_admin_request(method, path, body_bytes=b"", headers=None):
    hdr_map = {"Host": "127.0.0.1:8099"}
    if body_bytes is not None and method == "POST":
        hdr_map["Content-Length"] = str(len(body_bytes))
        hdr_map.setdefault("Content-Type", "application/json")
    if headers:
        hdr_map.update(headers)

    captured = {"status": None, "headers": {}, "body": bytearray()}
    handler = mock.MagicMock()
    handler.path = path
    handler.headers = _FakeHeaders(hdr_map)
    handler.client_address = ("127.0.0.1", 54321)
    handler.rfile = io.BytesIO(body_bytes if isinstance(body_bytes, (bytes, bytearray)) else b"")
    handler.wfile = io.BytesIO()
    handler.send_response = lambda code: captured.__setitem__("status", code)
    handler.send_header = lambda k, v: captured["headers"].__setitem__(k.lower(), v)
    handler.end_headers = lambda: None
    handler._json = lambda code, obj: admin.http_utils.send_json(handler, code, obj)

    if method == "GET":
        admin.H.do_GET(handler)
    elif method == "POST":
        admin.H.do_POST(handler)
    else:
        raise ValueError(f"Unsupported method: {method}")

    captured["body"] = handler.wfile.getvalue()
    return captured


class AtomicJsonStoreInvariantsTests(unittest.TestCase):
    def setUp(self):
        self._tmp = tempfile.TemporaryDirectory()
        self.tmp_dir = Path(self._tmp.name)

    def tearDown(self):
        self._tmp.cleanup()

    def test_16_thread_concurrent_read_write_update_stress(self):
        counter_path = self.tmp_dir / "counter.json"
        scratch_path = self.tmp_dir / "scratch.json"
        AtomicJsonStore.dump(counter_path, {"count": 0, "tags": []})
        AtomicJsonStore.dump(scratch_path, {"ver": 0})

        workers = 16
        iters = 15
        errors = []
        barrier = threading.Barrier(workers)

        def _worker(tid):
            try:
                barrier.wait(timeout=5)
                for i in range(iters):
                    if tid % 2 == 0:
                        def _inc(cur):
                            cur = dict(cur) if isinstance(cur, dict) else {"count": 0, "tags": []}
                            cur["count"] = int(cur.get("count", 0)) + 1
                            return cur
                        AtomicJsonStore.update(counter_path, _inc, default={"count": 0, "tags": []})
                    else:
                        snap = AtomicJsonStore.load(counter_path, default={})
                        if not isinstance(snap, dict) or "count" not in snap:
                            raise AssertionError(f"corrupt load snapshot: {snap!r}")
                        AtomicJsonStore.dump(scratch_path, {"ver": tid * 100 + i, "tid": tid})
            except Exception as exc:
                errors.append((tid, exc))

        with concurrent.futures.ThreadPoolExecutor(max_workers=workers) as ex:
            futs = [ex.submit(_worker, t) for t in range(workers)]
            for fut in futs:
                fut.result()

        self.assertEqual(errors, [], f"Concurrent store errors: {errors}")
        final_counter = json.loads(counter_path.read_text(encoding="utf-8"))
        self.assertEqual(final_counter["count"], (workers // 2) * iters)
        final_scratch = json.loads(scratch_path.read_text(encoding="utf-8"))
        self.assertIn("ver", final_scratch)

    def test_settings_json_enforces_0600_mode(self):
        if os.name != "posix":
            self.skipTest("POSIX file permissions only")
        settings_path = self.tmp_dir / "settings.json"
        AtomicJsonStore.dump(settings_path, {"sub_token": "abc12345"})
        mode_after_dump = stat.S_IMODE(os.stat(settings_path).st_mode)
        self.assertEqual(mode_after_dump, 0o600, f"expected 0o600 after dump, got {oct(mode_after_dump)}")

        os.chmod(settings_path, 0o644)
        AtomicJsonStore.update(
            settings_path,
            lambda cur: {**(cur if isinstance(cur, dict) else {}), "domain": "example.com"},
            default={},
        )
        mode_after_update = stat.S_IMODE(os.stat(settings_path).st_mode)
        self.assertEqual(mode_after_update, 0o600, f"expected 0o600 after update, got {oct(mode_after_update)}")

    def test_mutable_default_isolation_and_cache_copy_safety(self):
        missing = self.tmp_dir / "does_not_exist.json"
        default_dict = {"nested": [1, 2]}
        loaded = AtomicJsonStore.load(missing, default=default_dict)
        loaded["nested"].append(99)
        self.assertEqual(default_dict["nested"], [1, 2], "load(missing) must not alias caller mutable default")

        existing = self.tmp_dir / "existing.json"
        AtomicJsonStore.dump(existing, {"items": ["a"]})
        first = AtomicJsonStore.load(existing, default={})
        first["items"].append("mutated")
        second = AtomicJsonStore.load(existing, default={})
        self.assertEqual(second["items"], ["a"], "cached load must return isolated copy")

        upd_target = self.tmp_dir / "new_upd.json"
        upd_default = {"list": []}
        AtomicJsonStore.update(upd_target, lambda cur: {**cur, "list": cur["list"] + ["x"]}, default=upd_default)
        self.assertEqual(upd_default["list"], [], "update(missing) must not mutate caller default")

    def test_corrupt_json_recovery_in_update(self):
        corrupt = self.tmp_dir / "corrupt.json"
        corrupt.write_text("{truncated: [1, 2,", encoding="utf-8")

        def _mut(cur):
            cur = dict(cur) if isinstance(cur, dict) else {}
            cur["recovered"] = True
            return cur

        result = AtomicJsonStore.update(corrupt, _mut, default={"seed": 42})
        self.assertEqual(result, {"seed": 42, "recovered": True})
        reloaded = AtomicJsonStore.load(corrupt, default={})
        self.assertEqual(reloaded, {"seed": 42, "recovered": True})


class AdminBoundaryTests(unittest.TestCase):
    def setUp(self):
        self._tmp = tempfile.TemporaryDirectory()
        self.tmp_dir = Path(self._tmp.name)
        self._orig_data = admin.DATA
        self._orig_marker = admin.INITIAL_PASSWORD_MARKER
        self._orig_caddy = admin.CADDY
        admin.DATA = str(self.tmp_dir)
        admin.INITIAL_PASSWORD_MARKER = self.tmp_dir / ".initial-password-required"
        with admin._JSON_CACHE_LOCK:
            admin._JSON_CACHE.clear()

    def tearDown(self):
        admin.DATA = self._orig_data
        admin.INITIAL_PASSWORD_MARKER = self._orig_marker
        admin.CADDY = self._orig_caddy
        with admin._JSON_CACHE_LOCK:
            admin._JSON_CACHE.clear()
        self._tmp.cleanup()

    def test_non_dict_json_bodies_return_400_not_500(self):
        for raw_body in (b"[]", b'"str"', b"123", b"null"):
            resp = _invoke_admin_request("POST", "/api/quota/settings", body_bytes=raw_body)
            self.assertEqual(resp["status"], 400, f"body={raw_body!r} must return 400, got {resp['status']}")
            payload = json.loads(resp["body"].decode("utf-8"))
            self.assertFalse(payload.get("ok"))

    def test_jobs_bounded_eviction(self):
        orig_jobs = dict(admin.JOBS)
        try:
            admin.JOBS.clear()
            max_jobs = getattr(admin, "_MAX_JOBS", getattr(admin, "MAX_JOBS", 64))
            prune_fn = getattr(admin, "_prune_jobs", None) or getattr(admin, "_evict_jobs", None)
            now = time.time()
            total_insert = max_jobs + 30
            for idx in range(total_insert):
                admin.JOBS[f"job-{idx:04d}"] = {
                    "state": "done",
                    "step": 5,
                    "stepname": "done",
                    "log": [],
                    "_ts": now - (total_insert - idx),
                    "created_at": now - (total_insert - idx),
                    "updated_at": now - (total_insert - idx),
                }
            if callable(prune_fn):
                prune_fn()
            else:
                self.fail("admin.py must expose bounded JOBS eviction helper (_prune_jobs or _evict_jobs)")
            self.assertLessEqual(
                len(admin.JOBS),
                max_jobs,
                f"JOBS must be bounded to <= {max_jobs}, found {len(admin.JOBS)}",
            )
        finally:
            admin.JOBS.clear()
            admin.JOBS.update(orig_jobs)

    def test_raw_bytes_snapshot_parity_and_cached_speedup(self):
        status_payload = {
            f"node-{i:03d}": {"ok": True, "ms": 20 + i, "cn_ok": True, "cn_ms": 40 + i}
            for i in range(120)
        }
        status_payload["_ts"] = "2026-12-07T00:00:00Z"
        status_file = self.tmp_dir / "status.json"
        status_file.write_text(json.dumps(status_payload, ensure_ascii=False), encoding="utf-8")

        for path in ("/status.json", "/api/status.json"):
            resp = _invoke_admin_request("GET", path)
            self.assertEqual(resp["status"], 200)
            self.assertIn("application/json", resp["headers"].get("content-type", ""))
            self.assertEqual(json.loads(resp["body"].decode("utf-8")), status_payload)

        # Measure cold vs warm cached snapshot reads
        cold_t0 = time.perf_counter()
        _invoke_admin_request("GET", "/status.json")
        cold_dt = time.perf_counter() - cold_t0

        iters = 80
        warm_t0 = time.perf_counter()
        for _ in range(iters):
            r = _invoke_admin_request("GET", "/status.json")
            self.assertEqual(r["status"], 200)
        warm_avg = (time.perf_counter() - warm_t0) / iters
        self.assertLess(warm_avg, max(cold_dt * 2.0, 0.005))

        # Verify cache invalidation on file update
        updated_payload = dict(status_payload, _ts="2026-12-07T00:01:00Z", marker="updated")
        tmp_new = self.tmp_dir / "status.json.new"
        tmp_new.write_text(json.dumps(updated_payload, ensure_ascii=False), encoding="utf-8")
        os.replace(tmp_new, status_file)
        resp2 = _invoke_admin_request("GET", "/status.json")
        self.assertEqual(resp2["status"], 200)
        self.assertEqual(json.loads(resp2["body"].decode("utf-8")).get("marker"), "updated")

    def test_caddy_token_cache_thread_safety(self):
        caddy_path = self.tmp_dir / "Caddyfile"
        tok_a = "a1b2c3d4e5f60708"
        tok_b = "1122334455667788"
        caddy_path.write_text(f"handle /s/{tok_a}* {{\n}}\n", encoding="utf-8")
        admin.CADDY = str(caddy_path)

        valid_tokens = {tok_a, tok_b}
        errors = []
        stop_flag = threading.Event()

        def _writer():
            try:
                for idx in range(30):
                    tok = tok_a if idx % 2 == 0 else tok_b
                    tmp_f = self.tmp_dir / f"Caddyfile.{idx}.tmp"
                    tmp_f.write_text(f"handle /s/{tok}* {{\n}}\n", encoding="utf-8")
                    os.replace(tmp_f, caddy_path)
            except Exception as exc:
                errors.append(exc)
            finally:
                stop_flag.set()

        def _reader():
            try:
                while not stop_flag.is_set():
                    got = admin.get_sub_token()
                    if got not in valid_tokens:
                        raise AssertionError(f"unexpected token: {got!r}")
            except Exception as exc:
                errors.append(exc)

        threads = [threading.Thread(target=_writer)] + [threading.Thread(target=_reader) for _ in range(12)]
        for t in threads:
            t.start()
        for t in threads:
            t.join(timeout=5)
        self.assertEqual(errors, [], f"Concurrent get_sub_token errors: {errors}")


class BlindVaultBoundaryTests(unittest.TestCase):
    def test_max_requests_64_cap_returns_429(self):
        now = [1000.0]
        vault = local_vault.BlindVault(clock=lambda: now[0])
        self.assertEqual(getattr(vault, "max_requests", None), 64)

        created = []
        for i in range(64):
            req = vault.create_request("ssh", label=f"node-{i}", target_hint=f"198.51.100.{i + 1}")
            created.append(req["request_id"])

        with self.assertRaises(local_vault.VaultError) as ctx:
            vault.create_request("ssh", label="overflow", target_hint="198.51.100.200")
        self.assertEqual(ctx.exception.status, 429)

        # Cancelling or expiring frees capacity
        vault.cancel_request(created[0])
        now[0] += max(vault.request_ttl, 600) + 10
        req_after = vault.create_request("ssh", label="recovered", target_hint="198.51.100.201")
        self.assertEqual(req_after["state"], "pending")

    def test_control_chars_and_crlf_rejected_in_label_target_hint_username(self):
        vault = local_vault.BlindVault()
        bad_strings = ("bad\r\ninjected", "bad\nline", "bad\x00null", "bad\x07bell", "bad\x1besc")

        for bad in bad_strings:
            with self.assertRaises(local_vault.VaultError) as ctx_lbl:
                vault.create_request("ssh", label=bad, target_hint="203.0.113.10")
            self.assertEqual(ctx_lbl.exception.status, 400, f"label={bad!r} must be rejected")

            with self.assertRaises(local_vault.VaultError) as ctx_hint:
                vault.create_request("ssh", label="ok", target_hint=bad)
            self.assertEqual(ctx_hint.exception.status, 400, f"target_hint={bad!r} must be rejected")

            with self.assertRaises(local_vault.VaultError) as ctx_put_lbl:
                vault.put_direct(
                    "ssh",
                    {"host": "203.0.113.10", "username": "root", "password": "secret"},
                    label=bad,
                )
            self.assertEqual(ctx_put_lbl.exception.status, 400, f"put_direct label={bad!r} must be rejected")

            with self.assertRaises(local_vault.VaultError) as ctx_panel_u:
                vault.put_direct("panel_auth", {"username": bad, "password": "secret"})
            self.assertEqual(ctx_panel_u.exception.status, 400, f"panel username={bad!r} must be rejected")

            with self.assertRaises(local_vault.VaultError) as ctx_isp_u:
                vault.put_direct(
                    "webshare_isp",
                    {"host": "203.0.113.50", "port": 1080, "username": bad, "password": "secret"},
                )
            self.assertEqual(ctx_isp_u.exception.status, 400, f"isp username={bad!r} must be rejected")

            with self.assertRaises(local_vault.VaultError) as ctx_ssh_u:
                vault.put_direct(
                    "ssh",
                    {"host": "203.0.113.10", "username": bad, "password": "secret"},
                )
            self.assertEqual(ctx_ssh_u.exception.status, 400, f"ssh username={bad!r} must be rejected")


class LocalDiagTailSeekTests(unittest.TestCase):
    def setUp(self):
        self._tmp = tempfile.TemporaryDirectory()
        self.tmp_dir = Path(self._tmp.name)

    def tearDown(self):
        self._tmp.cleanup()

    @staticmethod
    def _reference_full_scan(path: Path, limit: int):
        bounded = min(max(int(limit), 1), 500)
        lines = path.read_text(encoding="utf-8", errors="replace").splitlines()
        out = []
        for ln in lines:
            if not ln.strip():
                continue
            try:
                obj = json.loads(ln)
                if isinstance(obj, dict):
                    out.append(obj)
            except ValueError:
                pass
        return out[-bounded:]

    def test_tail_seek_matches_full_scan_with_multibyte_utf8_and_cached_speedup(self):
        log_file = self.tmp_dir / "diag_large.jsonl"
        lines = []
        for idx in range(1200):
            if idx % 97 == 0:
                lines.append("   ")
                continue
            if idx % 131 == 0:
                lines.append("{corrupt json line")
                continue
            rec = {
                "seq": idx,
                "msg": f"节点巡检状态正常-{idx}-中文多字节测试数据-" + ("硅谷东京新加坡" * (1 + (idx % 4))),
                "ok": (idx % 5) != 0,
            }
            lines.append(json.dumps(rec, ensure_ascii=False))
        log_file.write_text("\n".join(lines) + "\n", encoding="utf-8")

        for lim in (1, 17, 100, 200, 500):
            got = local_diag.read_bounded_jsonl(log_file, limit=lim)
            expected = self._reference_full_scan(log_file, lim)
            self.assertEqual(got, expected, f"tail-seek mismatch at limit={lim}")

        # Measure cold read (fresh file) vs cached repeat reads
        fresh_file = self.tmp_dir / "diag_bench.jsonl"
        fresh_file.write_text("\n".join(lines) + "\n", encoding="utf-8")
        t0 = time.perf_counter()
        first = local_diag.read_bounded_jsonl(fresh_file, limit=200)
        cold_dt = time.perf_counter() - t0

        repeat_n = 50
        t1 = time.perf_counter()
        for _ in range(repeat_n):
            again = local_diag.read_bounded_jsonl(fresh_file, limit=200)
        warm_avg = (time.perf_counter() - t1) / repeat_n
        self.assertEqual(first, again)
        self.assertLess(warm_avg, cold_dt, f"cached repeat ({warm_avg:.6f}s) should beat cold read ({cold_dt:.6f}s)")

        # Cache must invalidate when file changes
        local_diag.append_bounded_jsonl(fresh_file, {"seq": 99999, "msg": "最新追加记录"}, max_lines=500)
        after_append = local_diag.read_bounded_jsonl(fresh_file, limit=5)
        self.assertEqual(after_append[-1]["seq"], 99999)


class SubscriptionsAndLinksInvariantsTests(unittest.TestCase):
    def test_yaml_and_uri_control_char_injection_resistance(self):
        evil_node = _make_node(
            name="Evil\r\n  - DOMAIN,attacker.example,DIRECT\x00",
            host="203.0.113.99",
            sni="www.apple.com\n  - MATCH,DIRECT",
            pbk="pbk123\r\ninjected",
            sid="abcd\n1234",
        )
        evil_hy2 = _make_node(
            name="EvilHY2\n  - DOMAIN,bad.example,DIRECT",
            host="203.0.113.100",
            port=8443,
            node_type="hysteria2",
            password="pw\r\ninjected",
            obfs_password="obfs\nkey",
        )
        nodes = [evil_node, evil_hy2]

        yaml_text = subscriptions.render_clash_yaml(
            nodes,
            now_ts=1700000000,
            direct_domains=["good.example", "bad.example\n  - MATCH,DIRECT"],
            panel_domain="panel.example\r\nEvil",
        )
        for line in yaml_text.splitlines():
            self.assertNotIn("attacker.example,DIRECT", line.strip()[:30])
            self.assertNotEqual(line.strip(), "- DOMAIN,attacker.example,DIRECT")
            self.assertNotEqual(line.strip(), "- DOMAIN,bad.example,DIRECT")
            self.assertNotIn("\x00", line)

        b64_text = subscriptions.render_v2ray_base64(nodes, now_ts=1700000000)
        decoded_lines = base64.b64decode(b64_text).decode("utf-8").splitlines()
        self.assertEqual(len(decoded_lines), 2, "control chars must not split URIs into extra lines")
        for uri in decoded_lines:
            self.assertNotIn("\r", uri)
            self.assertNotIn("\n", uri)
            self.assertNotIn("\x00", uri)

        sr_conf = subscriptions.render_shadowrocket_conf(
            nodes,
            now_ts=1700000000,
            direct_domains=["safe.example", "evil.example\nFINAL,DIRECT"],
            config_url="https://panel.example/s/abc\r\nEvil",
            sub_url="https://panel.example/s/abc\nEvil",
        )
        self.assertNotIn("evil.example", sr_conf)
        self.assertNotIn("#!MANAGED-CONFIG", sr_conf)

    def test_ipv6_bracket_formatting_in_links(self):
        v6_vless = _make_node(name="IPv6-VLESS", host="2001:db8::1", port=443)
        uri = links.build(v6_vless)
        self.assertIn("@[2001:db8::1]:443?", uri)
        self.assertNotIn("[[2001:db8::1]]", uri)
        parsed = links.parse(uri)
        self.assertEqual(parsed["host"], "2001:db8::1")
        self.assertEqual(parsed["port"], 443)

        v6_bracketed = _make_node(name="IPv6-Bracketed", host="[2001:db8::2]", port=443)
        uri_b = links.build(v6_bracketed)
        self.assertIn("@[2001:db8::2]:443?", uri_b)
        self.assertNotIn("[[", uri_b)

        v6_hy2 = _make_node(name="IPv6-HY2", host="2001:db8::3", port=8443, node_type="hysteria2")
        uri_h = links.build_hy2(v6_hy2)
        self.assertIn("@[2001:db8::3]:8443?", uri_h)

    def test_empty_and_all_disabled_node_lists(self):
        disabled_only = [_make_node(name="Disabled-1", host="203.0.113.55", enabled=False)]
        for node_list in ([], disabled_only):
            b64 = subscriptions.render_v2ray_base64(node_list, now_ts=1700000000)
            self.assertEqual(base64.b64decode(b64).decode("utf-8"), "")
            yaml_out = subscriptions.render_clash_yaml(node_list, now_ts=1700000000)
            self.assertIn("proxies:", yaml_out)
            sr_out = subscriptions.render_shadowrocket_conf(node_list, now_ts=1700000000)
            self.assertIn("[General]", sr_out)
            resp = subscriptions.SubscriptionEngine.handle_request(
                node_list, "/s/abc/clash", "", "ClashMeta", now_ts=1700000000
            )
            self.assertEqual(resp["status"], 200)
            self.assertEqual(resp["node_count"], 0)

    def test_cache_invalidation_on_node_mutation_and_repeat_speedup(self):
        nodes = [_make_node(name=f"Node-{i}", host=f"203.0.113.{10 + i}", port=443 + i) for i in range(12)]
        cold_samples = []
        for _ in range(3):
            subscriptions._RENDER_CACHE.clear()
            t0 = time.perf_counter()
            out_first = subscriptions.render_clash_yaml(nodes, now_ts=1700000100)
            cold_samples.append(time.perf_counter() - t0)
        cold_dt = sorted(cold_samples)[1]
        self.assertGreaterEqual(len(subscriptions._RENDER_CACHE), 1)

        repeat_n = 100
        warm_samples = []
        for _ in range(3):
            t_warm0 = time.perf_counter()
            for _ in range(repeat_n):
                out_cached = subscriptions.render_clash_yaml(nodes, now_ts=1700000100)
            warm_samples.append((time.perf_counter() - t_warm0) / repeat_n)
        warm_avg = min(warm_samples)

        self.assertEqual(out_first, out_cached)
        speedup = cold_dt / max(warm_avg, 1e-9)
        self.assertGreater(
            speedup,
            5.0,
            f"repeat render speedup too low: {speedup:.1f}x (cold={cold_dt*1000:.3f}ms, warm={warm_avg*1000:.5f}ms)",
        )

        # Mutate a node in place and verify cache invalidates immediately
        nodes[0]["port"] = 8443
        out_mutated = subscriptions.render_clash_yaml(nodes, now_ts=1700000100)
        self.assertNotEqual(out_first, out_mutated)
        self.assertIn("port: 8443", out_mutated)


if __name__ == "__main__":
    unittest.main()
