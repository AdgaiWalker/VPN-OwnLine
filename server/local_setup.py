"""Loopback-only cross-platform local setup, update check, and blind credential vault."""
import argparse, http.client, json, os, socketserver, threading, urllib.parse, webbrowser
from contextlib import suppress
from datetime import datetime, timedelta, timezone
from http.cookies import CookieError, SimpleCookie
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
from server import tencent_discovery
from server.nodekit import ai_feedback, local_diag, runtime_paths, system_updater
from server.nodekit.capabilities import CapabilityContext, CapabilityError, CapabilityRegistry, RemotePanelClient
from server.nodekit.installations import InstallError
from server.nodekit.local_setup_guard import LocalSetupGuard
from server.nodekit.local_setup_session import LocalSetupSession
from server.nodekit.local_vault import BlindVault, VaultError
from server.nodekit.sshcheck.problem import Problem
from server.nodekit.topology_plan import assert_plan_has_no_raw_secrets, execute_topology_plan

ROOT, TZ_CN = runtime_paths.bundle_root(), timezone(timedelta(hours=8))
_CSP = "default-src 'none'; script-src 'self' 'unsafe-inline'; style-src 'self' 'unsafe-inline'; connect-src 'self'; form-action 'self'; frame-ancestors 'none'; base-uri 'none'"
_MISSING_DEP_MSG = '缺少本地 SSH 依赖（paramiko / bcrypt），请先按 requirements.lock 安装依赖。'

def _lazy_check(body, allowed_targets=()):
    try:
        from server.nodekit.sshcheck.first_check import check as first_check
    except ModuleNotFoundError:
        raise InstallError(_MISSING_DEP_MSG) from None
    return first_check(body, allowed_targets)

def _lazy_install(checked, source, on_progress=None):
    try:
        from server.nodekit.local_setup_runner import install as run_install
    except ModuleNotFoundError:
        raise InstallError(_MISSING_DEP_MSG) from None
    return run_install(checked, source, on_progress=on_progress)

def _default_state_path():
    ov = os.environ.get('OWNLINE_LOCAL_STATE', '').strip()
    return Path(ov) if ov else runtime_paths.writable_state_dir() / 'local_agent.json'

class _LoopbackHTTPServer(ThreadingHTTPServer):
    def server_bind(self):
        socketserver.TCPServer.server_bind(self)
        self.server_name, self.server_port = '127.0.0.1', self.server_address[1]

class _LocalSetupHandler(BaseHTTPRequestHandler):
    log_message = lambda self, *args: None

    def send(self, status, value, content_type='application/json; charset=utf-8', cookie=False):
        data = value if isinstance(value, bytes) else json.dumps(value, ensure_ascii=False).encode()
        self.send_response(status)
        for k, v in (('Content-Type', content_type), ('Content-Length', str(len(data))), ('Cache-Control', 'no-store'),
                     ('Referrer-Policy', 'no-referrer'), ('X-Content-Type-Options', 'nosniff'), ('Content-Security-Policy', _CSP)):
            self.send_header(k, v)
        if cookie:
            self.send_header('Set-Cookie', 'ownline_setup=' + self.server.guard.token + '; HttpOnly; SameSite=Strict; Path=/')
        with suppress(BrokenPipeError, ConnectionResetError):
            self.end_headers(); self.wfile.write(data)

    def authorized(self, mutation=False, protected=False):
        token = ''
        with suppress(CookieError):
            c = SimpleCookie(self.headers.get('Cookie', ''))
            if 'ownline_setup' in c: token = c['ownline_setup'].value
        return self.server.guard.allowed(self.client_address[0], self.headers.get('Host'), self.headers.get('Origin'), token, mutation, protected)

    def _post_check(self, body):
        borrowed = self.server.vault.borrow(str(body['vault_handle']).strip(), expected_slot='ssh') if body.get('vault_handle') else None
        payload = {**borrowed, **{k: body[k] for k in ('host', 'username', 'ssh_port', 'fingerprint') if body.get(k) not in (None, '')}} if borrowed else body
        try:
            self.server.emit_diag('ssh_check_started', {'host': payload.get('host', ''), 'using_vault': bool(borrowed)})
            res = self.server.session.check(payload)
            self.server.emit_diag('ssh_check_passed' if res.get('check_token') else 'ssh_check_failed',
                                  {'host': payload.get('host', ''), **({} if res.get('check_token') else {'reason': 'precheck_not_ready'})})
            self.send(200, res)
        finally:
            if isinstance(borrowed, dict): borrowed.clear()

    def _post_tencent(self, body):
        if self.server.session.status()['state'] != 'idle': raise InstallError('已有安装任务，请查看原任务状态')
        borrowed = self.server.vault.borrow(str(body['vault_handle']).strip(), expected_slot='tencent_api') if body.get('vault_handle') else None
        try:
            src = borrowed or body
            self.server.emit_diag('tencent_lookup_started', {'product': body.get('product') or 'all', 'using_vault': bool(borrowed)})
            res = tencent_discovery.discover_for_local_setup(src.get('secret_id'), src.get('secret_key'), product=body.get('product'))
            self.server.emit_diag('tencent_lookup_done', {'count': len(res.get('instances') or [])})
            self.send(200, res)
        finally:
            if isinstance(borrowed, dict): borrowed.clear()

    def do_GET(self):
        parsed = urllib.parse.urlsplit(self.path)
        path, query = parsed.path, urllib.parse.parse_qs(parsed.query)
        if not self.authorized(protected=path not in ('/', '/vault')):
            return self.send(403, {'message': '本地会话校验失败，请从启动入口重新打开。'})
        try:
            if path == '/': return self.send(200, (ROOT / 'web/local-setup.html').read_bytes(), 'text/html; charset=utf-8', cookie=True)
            if path == '/vault': return self.send(200, (ROOT / 'web/local-vault.html').read_bytes(), 'text/html; charset=utf-8', cookie=True)
            if path == '/api/status': return self.send(200, self.server.session.status())
            if path == '/api/update':
                info = self.server.update_checker(force=(query.get('force') or ['0'])[0] in ('1', 'true', 'yes'))
                self.server.emit_diag('local_update_checked', {'ok': bool(info.get('ok')), 'has_update': bool(info.get('has_update')),
                                                               'current_version': info.get('current_version', ''), 'latest_version': info.get('latest_version', '')})
                return self.send(200, info)
            if path == '/api/diag/events':
                try: lim = int((query.get('limit') or ['50'])[0])
                except ValueError: lim = 50
                return self.send(200, {'events': local_diag.read_recent_events(lim, log_path=self.server.diag_log)})
            if path == '/api/ux/summary':
                evs = local_diag.read_recent_events(200, log_path=self.server.diag_log)
                report = ai_feedback.analyze_ux_episodes([e.get('detail') for e in evs if e.get('event') == 'ux_episode_recorded' and isinstance(e.get('detail'), dict)])
                fmt, acc = (query.get('format') or [''])[0].strip().lower(), str(self.headers.get('Accept') or '').lower()
                if fmt == 'html' or (fmt != 'json' and 'text/html' in acc and 'application/json' not in acc):
                    return self.send(200, ai_feedback.render_ux_summary_html(report, back_href='/').encode('utf-8'), 'text/html; charset=utf-8')
                return self.send(200, report)
            if path == '/api/vault/status':
                rid = (query.get('id') or [''])[0].strip()
                if not rid: raise VaultError('VAULT_REQUEST_ID_REQUIRED', '缺少凭据请求编号。', 400)
                return self.send(200, self.server.vault.request_status(rid))
            if path == '/api/vault/handles': return self.send(200, {'handles': self.server.vault.list_handles()})
            if path == '/api/capabilities': return self.send(200, {'capabilities': self.server.capabilities.list_specs()})
            self.send(404, {'message': '接口不存在。'})
        except VaultError as exc:
            self.send(exc.status, {'code': exc.code, 'message': exc.message})

    def do_POST(self):
        path = urllib.parse.urlsplit(self.path).path
        if not self.authorized(mutation=True):
            return self.send(403, {'message': '请求来源不属于本地安装页面。'})
        try:
            length = int(self.headers.get('Content-Length', '-1'))
            if not 0 <= length <= 150000 or self.headers.get_content_type() not in (('application/json', 'text/plain') if path == '/api/ux/episode' else ('application/json',)):
                raise ValueError()
            body = json.loads(self.rfile.read(length))
            if not isinstance(body, dict): raise ValueError()
            if path == '/api/ux/episode':
                self.server.emit_diag('ux_episode_recorded', local_diag.validate_ux_episode(body)); return self.send(200, {'ok': True})
            if path == '/api/check': return self._post_check(body)
            if path == '/api/tencent/instances': return self._post_tencent(body)
            if path == '/api/install':
                if body.get('confirm') is not True: raise InstallError('请先确认安装目标')
                self.server.session.start(str(body.get('check_token', ''))); self.server.emit_diag('install_started', {})
                return self.send(202, {'state': 'running'})
            if path == '/api/vault/request':
                req = self.server.vault.create_request(str(body.get('slot') or '').strip(), label=str(body.get('label') or ''), target_hint=str(body.get('target_hint') or ''), ttl=body.get('ttl'))
                req['vault_url'] = self.server.guard.origin + '/vault?req=' + urllib.parse.quote(req['request_id'], safe='')
                return self.send(201, req)
            if path == '/api/vault/submit':
                rid = str(body.get('request_id') or '').strip()
                if not rid: raise VaultError('VAULT_REQUEST_ID_REQUIRED', '缺少凭据请求编号。', 400)
                return self.send(200, self.server.vault.submit_request(rid, body.get('payload')))
            if path == '/api/vault/cancel':
                rid = str(body.get('request_id') or '').strip()
                if not rid: raise VaultError('VAULT_REQUEST_ID_REQUIRED', '缺少凭据请求编号。', 400)
                return self.send(200, self.server.vault.cancel_request(rid))
            if path == '/api/vault/clear':
                h = body.get('handle')
                return self.send(200, {'cleared': self.server.vault.clear(str(h).strip() if h else None)})
            if path == '/api/capabilities/run':
                name = str(body.get('name') or '').strip()
                if not name: raise CapabilityError('CAPABILITY_NAME_REQUIRED', '缺少能力模块名称。', 400)
                params = body.get('params') if body.get('params') is not None else {}
                if not isinstance(params, dict): raise ValueError()
                assert_plan_has_no_raw_secrets(params)
                ctx = CapabilityContext(vault=self.server.vault, session=self.server.session, emit_diag=self.server.emit_diag, dry_run=bool(body.get('dry_run', False)), panel_client_factory=self.server.panel_client_factory)
                return self.send(200, self.server.capabilities.execute(name, params, ctx=ctx))
            if path == '/api/topology/apply':
                if body.get('plan') is None: raise ValueError()
                return self.send(200, execute_topology_plan(body['plan'], registry=self.server.capabilities, vault=self.server.vault, session=self.server.session, emit_diag=self.server.emit_diag, dry_run=bool(body.get('dry_run', False)), panel_client_factory=self.server.panel_client_factory))
            if path == '/api/quit':
                if self.server.session.status()['state'] == 'running': raise InstallError('安装正在进行，请保持启动窗口运行')
                self.server.vault.clear(); self.server.emit_diag('local_ui_stopped', {}); self.send(200, {'message': '本地服务已关闭。'})
                return threading.Thread(target=self.server.shutdown, daemon=True).start()
            self.send(404, {'message': '接口不存在。'})
        except CapabilityError as exc:
            self.send(exc.status, {'code': exc.code, 'message': exc.message, **({'detail': exc.detail} if exc.detail else {})})
        except VaultError as exc:
            self.send(exc.status, {'code': exc.code, 'message': exc.message})
        except tencent_discovery.Problem as exc:
            self.server.emit_diag('tencent_lookup_failed', {'code': exc.code}); self.send(exc.status, {'code': exc.code, 'message': exc.message})
        except Problem as exc:
            hk = exc.code == 'HOST_KEY_CONFIRMATION'
            self.server.emit_diag('ssh_fingerprint_prompted' if hk else 'ssh_check_failed', {'fingerprint': (exc.detail or {}).get('fingerprint', '')} if hk else {'code': exc.code})
            self.send(exc.status, {'code': exc.code, 'message': exc.message, **({'fingerprint': (exc.detail or {}).get('fingerprint')} if hk else {})})
        except InstallError as exc: self.send(409, {'message': str(exc)})
        except (ValueError, TypeError): self.send(400, {'message': '请求内容无效。'})
        except Exception:
            self.server.emit_diag('ssh_check_failed', {'code': 'INTERNAL_ERROR'}); self.send(500, {'message': '连接或检查未完成，请核对服务器信息。'})

def create_server(port=0, session=None, *, vault=None, diag_log=None, update_checker=None, capability_registry=None, panel_client_factory=None):
    resolved_diag = Path(diag_log) if diag_log is not None else local_diag.default_log_path()
    def _emit(event, detail=None, severity=None):
        with suppress(Exception): local_diag.emit_event(event, detail, log_path=resolved_diag, severity=severity)
    s = _LoopbackHTTPServer(('127.0.0.1', port), _LocalSetupHandler)
    s.guard = LocalSetupGuard(s.server_port)
    s.session = session or LocalSetupSession(_lazy_check, lambda checked, report: _lazy_install(checked, ROOT, on_progress=report))
    s.vault, s.diag_log = vault or BlindVault(on_event=lambda ev, dt: _emit(ev, dt)), resolved_diag
    s.update_checker, s.capabilities, s.panel_client_factory, s.emit_diag = update_checker or system_updater.check_update, capability_registry or CapabilityRegistry.discover(), panel_client_factory or RemotePanelClient, _emit
    return s

def _write_state_file(state_path, server):
    path = Path(state_path); path.parent.mkdir(parents=True, exist_ok=True)
    raw = (json.dumps({'pid': os.getpid(), 'port': server.server_port, 'origin': server.guard.origin, 'token': server.guard.token,
                       'started_at': datetime.now(TZ_CN).isoformat(timespec='seconds')}, ensure_ascii=False) + '\n').encode('utf-8')
    with os.fdopen(os.open(str(path), os.O_WRONLY | os.O_CREAT | os.O_TRUNC, 0o600), 'wb') as fh: fh.write(raw)
    if os.name == 'posix':
        with suppress(OSError): os.chmod(path, 0o600)

def _remove_own_state_file(state_path):
    if not state_path: return
    path = Path(state_path)
    with suppress(Exception):
        d = json.loads(path.read_text(encoding='utf-8'))
        if isinstance(d, dict) and d.get('pid') == os.getpid(): path.unlink(missing_ok=True)

def _probe_running_daemon(state_path):
    path = Path(state_path)
    if not path.is_file(): return None
    with suppress(Exception):
        info = json.loads(path.read_text(encoding='utf-8'))
        if not isinstance(info, dict): return None
        origin, token = str(info.get('origin') or '').rstrip('/'), str(info.get('token') or '')
        parsed = urllib.parse.urlsplit(origin)
        if parsed.scheme != 'http' or parsed.hostname != '127.0.0.1' or not parsed.port or not token: return None
        conn = http.client.HTTPConnection('127.0.0.1', parsed.port, timeout=1.5)
        try:
            conn.request('GET', '/api/status', headers={'Host': parsed.netloc, 'Cookie': 'ownline_setup=' + token})
            resp = conn.getresponse(); resp.read(4096)
            return info if resp.status == 200 else None
        finally: conn.close()
    return None

def main(argv=None, *, open_browser_fn=None):
    p = argparse.ArgumentParser()
    for a, kw in (('--no-browser', {'action': 'store_true'}), ('--force-new', {'action': 'store_true'}),
                  ('--port', {'type': int, 'default': 0}), ('--state-file', {'default': None}), ('--diag-log', {'default': None})):
        p.add_argument(a, **kw)
    args = p.parse_args(argv)
    open_fn = open_browser_fn or webbrowser.open
    state_path = Path(args.state_file) if args.state_file else _default_state_path()
    resolved_diag = Path(args.diag_log) if args.diag_log else local_diag.default_log_path()
    if not args.force_new:
        existing = _probe_running_daemon(state_path)
        if existing is not None:
            with suppress(Exception): local_diag.emit_event('fallback_ui_opened', {'origin': existing['origin'], 'reattached': True}, log_path=resolved_diag)
            print('已接管正在运行的本地安装服务：' + existing['origin'], flush=True)
            if not args.no_browser: open_fn(existing['origin'])
            return 0
    server = create_server(args.port, diag_log=resolved_diag)
    _write_state_file(state_path, server)
    server.emit_diag('local_ui_started', {'port': server.server_port, 'headless': bool(args.no_browser)})
    if not args.no_browser: server.emit_diag('fallback_ui_opened', {'origin': server.guard.origin, 'reattached': False})
    print('本地安装入口：' + server.guard.origin, flush=True)
    print('安装期间请保持此窗口运行；结束后可在网页点击“关闭本地服务”。', flush=True)
    if not args.no_browser: open_fn(server.guard.origin)
    try: server.serve_forever()
    except KeyboardInterrupt: pass
    finally: server.vault.clear(); _remove_own_state_file(state_path); server.server_close()
    return 0

if __name__ == '__main__':
    raise SystemExit(main())
