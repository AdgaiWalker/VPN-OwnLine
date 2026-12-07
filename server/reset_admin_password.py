#!/usr/bin/env python3
"""Reset only the standard, project-owned single-site Caddy administrator."""
import base64, fcntl, getpass, http.client, ipaddress, os, re, socket, ssl, stat, subprocess, sys, tempfile, urllib.request
from pathlib import Path

CADDYFILE, LOCKFILE = Path('/etc/caddy/Caddyfile'), Path('/run/ownline-reset-admin.lock')
INITIAL_PASSWORD_MARKER = Path('/opt/web-data/.initial-password-required')
HASH = r'\$2[aby]\$\d{2}\$[./A-Za-z0-9]{53}'
DOMAIN_RE = re.compile(r'^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?(?:\.[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?)+$')
_SEC_HEADERS = ['header -Server', 'header X-Content-Type-Options "nosniff"', 'header X-Frame-Options "DENY"', 'header Referrer-Policy "no-referrer"']
_GLOBAL_OPTS = ['{', 'auto_https disable_redirects', 'servers {', 'protocols h1 h2', '}', '}']

def _build_app_block(initial_gate, *, include_headers=False, include_handle_errors=False, route_order='s_first'):
    app = ['(app) {'] + (_SEC_HEADERS if include_headers else []) + (['handle_errors {', 'header -Server', '}'] if include_handle_errors else []) + ['redir /p / 308', 'redir /p/* / 308']
    routes = [('handle /join/* {', 'reverse_proxy 127.0.0.1:8099', '}'), ('handle /s/* {', 'reverse_proxy 127.0.0.1:8099', '}')]
    for r in (routes if route_order == 'join_first' else reversed(routes)): app.extend(r)
    app.extend(['@blocked path /sub*', 'handle @blocked {', 'respond 404', '}'])
    if initial_gate:
        app.extend(['handle /change-password {', 'basic_auth {', 'USER HASH', '}', 'root * /opt/web', 'rewrite * /change-password.html', 'file_server', '}',
                    'handle /api/password/* {', 'basic_auth {', 'USER HASH', '}', 'reverse_proxy 127.0.0.1:8099', '}'])
    app.extend(['handle_path /api/* {', 'basic_auth {', 'USER HASH', '}', 'reverse_proxy 127.0.0.1:8099', '}',
                '@sensitive path /tc.json /nodes.json /retired-nodes-*.json', 'handle @sensitive {', 'respond 404', '}',
                '@pubjson path /status.json /servers.json /usage.json /quota.json',
                'handle @pubjson {', 'basic_auth {', 'USER HASH', '}', 'header Cache-Control "no-store"', 'root * /opt/web-data', 'file_server', '}',
                'handle {', 'basic_auth {', 'USER HASH', '}', 'header Cache-Control "no-store"', 'root * /opt/web', 'file_server', '}', '}'])
    if initial_gate:
        for target in ('handle_path /api/* {', 'handle @pubjson {', 'handle {'):
            end = app.index('}', app.index(target)) + 1
            app[end:end] = ['forward_auth 127.0.0.1:8099 {', 'uri /password-gate', '}']
    return app

def inspect_credentials(raw):
    if not re.match(r'\A# ownline-setup-job:[A-Za-z0-9_-]*\n', raw): raise ValueError('配置没有项目安装标记')
    lines = [' '.join(ln.strip().split()) for ln in raw.splitlines() if ln.strip() and not ln.strip().startswith('#')]
    initial_gate = '# ownline-managed-password-v1\n' in raw
    pairs = [m.groups() for ln in lines if (m := re.fullmatch(r'([A-Za-z0-9_.-]{1,64}) (' + HASH + r')', ln))]
    if len(pairs) != (5 if initial_gate else 3) or len({u for u, _ in pairs}) != 1 or len({h for _, h in pairs}) != 1:
        raise ValueError('认证配置不符合受支持模板')
    username, hash_val = pairs[0]
    domains = [m.group(1) for ln in lines if (m := re.fullmatch(r'https://([A-Za-z0-9.-]+):8443 \{', ln))]
    if len(domains) != 1: raise ValueError('管理地址不符合受支持模板')
    domain = domains[0]
    norm = [ln.replace(hash_val, 'HASH').replace(username + ' HASH', 'USER HASH').replace(f'https://{domain}:8443', 'https://DOMAIN:8443') for ln in lines]
    has_tls = 'tls internal' in norm
    if has_tls: norm = ['TLS' if ln == 'tls internal' else ln for ln in norm]
    site_tail = ['https://DOMAIN:8443 {', *(['TLS'] if has_tls else []), 'import app', '}']
    legacy_tail = [':80 {', 'redir https://DOMAIN:8443{uri} 308', '}', *site_tail]
    cands = []
    for inc_h, inc_e, pref, tail in ((False, False, [], legacy_tail), (True, False, _GLOBAL_OPTS, site_tail), (True, True, _GLOBAL_OPTS, site_tail)):
        for ro in ('s_first', 'join_first'):
            base = pref + _build_app_block(initial_gate, include_headers=inc_h, include_handle_errors=inc_e, route_order=ro) + tail
            cands.append(base)
            prox = list(base); idx = prox.index('root * /opt/web-data'); prox[idx:idx + 2] = ['reverse_proxy 127.0.0.1:8099']; cands.append(prox)
    if norm not in cands: raise ValueError('检测到自定义或共享 Caddy 配置，不做修改')
    return domain, username, hash_val

def inspect_config(raw):
    d, _, h = inspect_credentials(raw); return d, h

def render_canonical_caddyfile(raw):
    domain, username, hash_val = inspect_credentials(raw)
    lines = [' '.join(ln.strip().split()) for ln in raw.splitlines() if ln.strip() and not ln.strip().startswith('#')]
    ig = '# ownline-managed-password-v1\n' in raw
    cred, gate = f'\t\t\t{username} {hash_val}', ('\n\t\tforward_auth 127.0.0.1:8099 {\n\t\t\turi /password-gate\n\t\t}' if ig else '')
    pw = (f'\n\thandle /change-password {{\n\t\tbasic_auth {{\n{cred}\n\t\t}}\n\t\troot * /opt/web\n\t\trewrite * /change-password.html\n\t\tfile_server\n\t}}\n'
          f'\n\thandle /api/password/* {{\n\t\tbasic_auth {{\n{cred}\n\t\t}}\n\t\treverse_proxy 127.0.0.1:8099\n\t}}\n') if ig else ''
    hdr = raw.splitlines()[0].rstrip() + ('\n# ownline-managed-password-v1' if ig else '')
    rendered = (
        f'{hdr}\n{{\n\tauto_https disable_redirects\n\tservers {{\n\t\tprotocols h1 h2\n\t}}\n}}\n\n'
        f'(app) {{\n\theader -Server\n\theader X-Content-Type-Options "nosniff"\n\theader X-Frame-Options "DENY"\n\theader Referrer-Policy "no-referrer"\n'
        f'\thandle_errors {{\n\t\theader -Server\n\t}}\n\n\tredir /p / 308\n\tredir /p/* / 308\n\n'
        f'\thandle /s/* {{\n\t\treverse_proxy 127.0.0.1:8099\n\t}}\n\n\thandle /join/* {{\n\t\treverse_proxy 127.0.0.1:8099\n\t}}\n\n'
        f'\t@blocked path /sub*\n\thandle @blocked {{\n\t\trespond 404\n\t}}\n{pw}\n'
        f'\thandle_path /api/* {{\n\t\tbasic_auth {{\n{cred}\n\t\t}}{gate}\n\t\treverse_proxy 127.0.0.1:8099\n\t}}\n\n'
        f'\t@sensitive path /tc.json /nodes.json /retired-nodes-*.json\n\thandle @sensitive {{\n\t\trespond 404\n\t}}\n\n'
        f'\t@pubjson path /status.json /servers.json /usage.json /quota.json\n\thandle @pubjson {{\n\t\tbasic_auth {{\n{cred}\n\t\t}}{gate}\n\t\theader Cache-Control "no-store"\n\t\treverse_proxy 127.0.0.1:8099\n\t}}\n\n'
        f'\thandle {{\n\t\tbasic_auth {{\n{cred}\n\t\t}}{gate}\n\t\theader Cache-Control "no-store"\n\t\troot * /opt/web\n\t\tfile_server\n\t}}\n}}\n\n'
        f'https://{domain}:8443 {{\n{"\ttls internal\n" if "tls internal" in lines else ""}\timport app\n}}\n'
    )
    if inspect_credentials(rendered) != (domain, username, hash_val): raise ValueError('规范化 Caddyfile 凭据校验失败')
    return rendered

def replace_hash(raw, new_hash, new_user=None):
    domain, old_user, old_hash = inspect_credentials(raw)
    if not re.fullmatch(HASH, new_hash): raise ValueError('新密码哈希无效')
    target_user = old_user
    if new_user is not None:
        target_user = new_user.strip()
        if not re.fullmatch(r'[A-Za-z0-9_.-]{1,64}', target_user): raise ValueError('用户名格式无效，仅支持 1-64 位字母、数字、下划线、点或横线')
    new, count = re.subn(r'(?m)^([ \t]*)' + re.escape(old_user) + r'([ \t]+)' + re.escape(old_hash) + r'([ \t]*)$',
                         lambda m: m.group(1) + target_user + m.group(2) + new_hash + m.group(3), raw)
    if count != (5 if '# ownline-managed-password-v1\n' in raw else 3) or inspect_credentials(new) != (domain, target_user, new_hash):
        raise ValueError('新配置检查失败')
    return domain, new

def validate_custom_domain(raw_domain):
    domain = str(raw_domain or '').strip().lower().rstrip('.')
    if not domain or len(domain) > 253 or not DOMAIN_RE.fullmatch(domain): raise ValueError('域名格式无效，请输入类似 vpn.example.com 的域名')
    try:
        ipaddress.ip_address(domain); raise ValueError('请填写域名而不是纯 IP 地址')
    except ValueError as exc:
        if '纯 IP' in str(exc): raise
    return domain

def replace_domain(raw, new_domain):
    old_domain, username, hash_val = inspect_credentials(raw)
    target = validate_custom_domain(new_domain)
    new, count = re.subn(r'(?m)^([ \t]*)https://' + re.escape(old_domain) + r':8443([ \t]*\{[ \t]*)$', lambda m: f'{m.group(1)}https://{target}:8443{m.group(2)}', raw)
    if count != 1 or inspect_credentials(new) != (target, username, hash_val): raise ValueError('域名配置检查失败')
    return old_domain, new

def _detect_public_ip():
    for url in ('https://api.ipify.org', 'https://ifconfig.me/ip'):
        try:
            with urllib.request.urlopen(url, timeout=4) as r:
                ip = ipaddress.ip_address(r.read(64).decode('ascii', errors='ignore').strip())
            if ip.version == 4 and ip.is_global: return str(ip)
        except Exception: continue
    return ''

def _resolve_domain_ipv4(domain):
    try:
        infos = socket.getaddrinfo(domain, 443, socket.AF_INET, socket.SOCK_STREAM)
        return str(infos[0][4][0]) if infos else ''
    except OSError: return ''

def _update_settings_domain(settings_path, new_domain):
    sp = Path(settings_path)
    try: from nodekit.store import AtomicJsonStore
    except ImportError: from server.nodekit.store import AtomicJsonStore
    updated = AtomicJsonStore.update(str(sp), lambda cur: {**(cur if isinstance(cur, dict) else {}), 'domain': new_domain}, default={})
    if os.name == 'posix' and sp.exists(): os.chmod(sp, 0o600)
    return updated

def run_quiet(args, *, input_bytes=None):
    return subprocess.run(args, input=input_bytes, stdout=subprocess.PIPE, stderr=subprocess.DEVNULL, check=False, timeout=30)

def hash_password(password):
    res = run_quiet(['caddy', 'hash-password'], input_bytes=password.encode() + b'\n')
    h = res.stdout.decode('ascii', errors='replace').strip()
    if res.returncode or not re.fullmatch(HASH, h): raise RuntimeError('密码哈希生成失败')
    return h

def local_login(domain, password, path='/', username='admin'):
    ctx = ssl.SSLContext(ssl.PROTOCOL_TLS_CLIENT); ctx.check_hostname, ctx.verify_mode = False, ssl.CERT_NONE
    def req(auth=None):
        conn = http.client.HTTPSConnection(domain, 8443, context=ctx, timeout=8)
        conn._create_connection = lambda _a, t, *args: socket.create_connection(('127.0.0.1', 8443), t, *args)
        try:
            conn.request('GET', path, headers={'Host': domain + ':8443', **({'Authorization': auth} if auth else {})})
            r = conn.getresponse(); r.read(1); return r.status
        finally: conn.close()
    auth = 'Basic ' + base64.b64encode(((username or 'admin') + ':' + password).encode()).decode()
    return req() == 401 and req(auth) == 200

def private_temp(path, content, original_stat):
    fd, name = tempfile.mkstemp(prefix='.ownline-caddy-', dir=path.parent)
    try:
        with os.fdopen(fd, 'w', encoding='utf-8') as out: out.write(content); out.flush(); os.fsync(out.fileno())
        os.chmod(name, stat.S_IMODE(original_stat.st_mode)); os.chown(name, original_stat.st_uid, original_stat.st_gid)
        return Path(name)
    except BaseException:
        Path(name).unlink(missing_ok=True); raise

def _stat_key(st):
    return (st.st_dev, st.st_ino, st.st_mode, st.st_uid, st.st_gid, st.st_nlink, st.st_mtime_ns)

def _apply_caddyfile_atomic(path, original, candidate, st, run, *, validate_err, conflict_err, reload_err, rollback_err, post_check=None):
    staged = private_temp(path, candidate, st)
    try:
        if run(['caddy', 'validate', '--config', str(staged), '--adapter', 'caddyfile']).returncode: raise RuntimeError(validate_err)
        if _stat_key(path.lstat()) != _stat_key(st) or path.read_text(encoding='utf-8') != original: raise RuntimeError(conflict_err)
        os.replace(staged, path)
        try:
            if run(['systemctl', 'reload', 'caddy']).returncode or (post_check and not post_check()): raise RuntimeError(reload_err)
        except Exception as err:
            if path.read_text(encoding='utf-8') != candidate: raise RuntimeError('重载失败且配置被其他操作修改，请手动检查，不自动覆盖') from err
            rb = private_temp(path, original, st)
            try: os.replace(rb, path)
            finally: rb.unlink(missing_ok=True)
            if run(['systemctl', 'reload', 'caddy']).returncode: raise RuntimeError(rollback_err) from err
            raise RuntimeError(reload_err) from err
    finally: staged.unlink(missing_ok=True)

def change_domain(caddyfile_path, new_domain, *, settings_path='/opt/web-data/settings.json', qr_out=None, lock_path=LOCKFILE,
                  skip_dns_check=False, auto_dns_fallback=False, resolve_ip_fn=None, public_ip_fn=None, runner=None):
    run, target = runner or run_quiet, validate_custom_domain(new_domain)
    if not skip_dns_check:
        resolved = (resolve_ip_fn or _resolve_domain_ipv4)(target)
        if auto_dns_fallback:
            if not resolved: raise ValueError('域名尚未生效（未查到 A 记录），请先在域名服务商添加解析后重试')
        else:
            pub = (public_ip_fn or _detect_public_ip)()
            if not pub: raise RuntimeError('无法确认服务器公网 IP；请稍后重试')
            if resolved != pub: raise ValueError(f'域名解析尚未指向当前服务器：当前为 {resolved or "未解析"}，期望 {pub}。请先在域名控制台添加 A 记录后重试')
    path = Path(caddyfile_path)
    with open(lock_path, 'w', encoding='utf-8') as lock:
        fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        st = path.lstat()
        if not stat.S_ISREG(st.st_mode) or st.st_uid != 0 or st.st_nlink != 1: raise RuntimeError('Caddyfile 不是受支持的 root 所有普通文件')
        original = path.read_text(encoding='utf-8')
        _, candidate = replace_domain(original, target)
        _apply_caddyfile_atomic(path, original, candidate, st, run, validate_err='新域名配置未通过 Caddy 校验，原配置未修改',
                                conflict_err='配置已被其他操作修改，未执行域名切换', reload_err='Caddy 重载新域名失败，已自动恢复原配置',
                                rollback_err='已还原原域名配置，但 Caddy 重载失败，请检查服务状态')
        updated = _update_settings_domain(settings_path, target)
    sub_token, sub_port = str(updated.get('sub_token', '') or ''), str(updated.get('sub_port', '') or '')
    pp = (':' + sub_port) if (sub_port and sub_port not in ('80', '443')) else (':8443' if not sub_port else '')
    sub_url = f'https://{target}{pp}/s/{sub_token}' if sub_token else ''
    if qr_out and sub_url:
        try: run(['qrencode', '-o', str(qr_out), '-s', '12', '-m', '2', sub_url])
        except Exception: pass
    return {'domain': target, 'dashboard_url': f'https://{target}:8443/', 'sub_url': sub_url}

def reset(path, password, username=None):
    st = path.lstat()
    if not stat.S_ISREG(st.st_mode) or st.st_uid != 0 or st.st_nlink != 1: raise RuntimeError('Caddyfile 不是受支持的 root 所有普通文件')
    original = path.read_text(encoding='utf-8')
    domain, cur_user, _ = inspect_credentials(original)
    target_user = username or cur_user
    domain, candidate = replace_hash(original, hash_password(password), new_user=target_user)
    probe = '/change-password' if '# ownline-managed-password-v1\n' in candidate else '/'
    _apply_caddyfile_atomic(path, original, candidate, st, run_quiet, validate_err='新配置未通过 Caddy 校验，原配置未修改',
                            conflict_err='配置已被其他操作修改，未执行重置', reload_err='重载或本机认证失败，已还原原配置',
                            rollback_err='已还原原文件，但 Caddy 重载失败，请检查服务状态',
                            post_check=lambda: local_login(domain, password, probe, username=target_user))

def main():
    if os.geteuid() != 0 or not sys.stdin.isatty(): raise RuntimeError('请在服务器终端使用 sudo 交互运行，不支持通过管道输入密码')
    print('只修改长青管理网页凭据；服务器 SSH 密码不会改变。')
    try:
        domain, cur_user, _ = inspect_credentials(CADDYFILE.read_text(encoding='utf-8'))
        print(f'当前管理用户名: {cur_user} (域名: {domain})')
        try: new_user = input(f'请输入新的用户名 (直接回车保持不变 [{cur_user}]): ').strip()
        except EOFError: new_user = ''
        target_user = new_user or cur_user
        if target_user != cur_user and not re.fullmatch(r'[A-Za-z0-9_.-]{1,64}', target_user):
            raise RuntimeError('用户名格式无效，仅支持 1-64 位字母、数字、下划线、点或横线')
    except Exception: target_user = None
    first, second = getpass.getpass('请输入新的管理密码（至少 12 个字符）：'), getpass.getpass('再次输入新密码：')
    if first != second or len(first) < 12 or len(first.encode()) > 72 or any(c in first for c in '\r\n\x00'):
        raise RuntimeError('两次密码不一致，或密码长度不符合要求')
    with open(LOCKFILE, 'w', encoding='utf-8') as lock:
        fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB); reset(CADDYFILE, first, username=target_user)
        INITIAL_PASSWORD_MARKER.unlink(missing_ok=True)
    print(f'管理凭据已更新{" (用户名: " + target_user + ")" if target_user else ""}并通过本机认证验证。公网安全连接仍需单独验证。')

if __name__ == '__main__':
    try: main()
    except (OSError, ValueError, RuntimeError, subprocess.SubprocessError) as exc:
        print('未完成：' + str(exc), file=sys.stderr); sys.exit(1)
