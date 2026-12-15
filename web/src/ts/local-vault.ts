(() => {
  'use strict';
  const $ = (id) => document.getElementById(id);
  const SLOTS = ['ssh', 'tencent_api', 'webshare_isp', 'panel_auth'];
  const TITLES = { ssh: '输入服务器 SSH 凭据', tencent_api: '输入腾讯云只读 API 密钥', webshare_isp: '输入静态住宅代理凭据', panel_auth: '输入管理面板登录凭据' };
  const sshCred = $('vault-ssh-credential'), vaultForm = $('vault-form');
  let reqId = '', activeSlot = '', sshPrivateKey = '', busy = false;
  const setStatus = (text, kind = '') => { const el = $('vault-status'); el.textContent = text; el.dataset.kind = kind; };
  const setBusy = (v) => { busy = v; $('vault-submit').disabled = $('vault-cancel').disabled = v; };

  function setSSHKey(key) {
    if (sshPrivateKey && key !== sshPrivateKey) $('vault-ssh-passphrase').value = '';
    sshPrivateKey = key; sshCred.required = !key;
    $('vault-ssh-key-status').textContent = key ? '已粘贴 SSH 私钥' : '';
    const wrap = $('vault-ssh-passphrase-wrap'); if (!wrap) return;
    const needPass = Boolean(key && typeof isSSHPrivateKeyEncrypted === 'function' && isSSHPrivateKeyEncrypted(key));
    wrap.hidden = !needPass; if (!needPass) $('vault-ssh-passphrase').value = '';
  }
  function clearAllSecrets() {
    ['vault-ssh-credential', 'vault-ssh-passphrase', 'vault-tencent-id', 'vault-tencent-key', 'vault-isp-proxy', 'vault-panel-password'].forEach((id) => { if ($(id)) $(id).value = ''; });
    if (typeof resetSecretToggles === 'function') resetSecretToggles(document);
    setSSHKey('');
  }
  const formatSummary = (slot, s) => !s ? '' : ({ ssh: `${s.username || 'root'}@${s.host || ''}:${s.ssh_port || 22}`, tencent_api: `SecretId ${s.secret_id_masked || '****'}`, webshare_isp: `${s.protocol || 'socks'}://${s.host || ''}:${s.port || ''}`, panel_auth: `${s.username || 'admin'}${s.dashboard_url ? ' · ' + s.dashboard_url : ''}` }[slot] || '');
  function showDone(slot, handle, summary) {
    clearAllSecrets(); $('vault-card').hidden = true;
    $('vault-handle-out').textContent = handle || ''; $('vault-summary-out').textContent = formatSummary(slot, summary);
    $('vault-done').hidden = false; $('vault-done-title').focus(); setStatus('');
  }
  async function api(path: string, body?: any) {
    const resp: any = await fetch(path, body ? { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) } : { cache: 'no-store' });
    let data: any = {}; if (typeof resp.text === 'function') { const raw = await resp.text(); try { data = raw ? JSON.parse(raw) : {}; } catch (_) {} } else if (typeof resp.json === 'function') { data = await resp.json(); }
    if (!resp.ok) { const err: any = new Error(data.message || data.error || `操作未完成（HTTP ${resp.status}）。`); err.data = data; err.status = resp.status; throw err; }
    return data;
  }

  bindSSHKeyPaste(sshCred, setSSHKey);
  const clearInvalid = () => { if (typeof vaultForm?.querySelectorAll === 'function') vaultForm.querySelectorAll('[aria-invalid="true"]').forEach((el) => { el.removeAttribute('aria-invalid'); el.removeAttribute('aria-describedby'); }); };
  const failField = (el, msg) => { if (el) { el.setAttribute?.('aria-invalid', 'true'); el.setAttribute?.('aria-describedby', 'vault-status'); el.focus?.(); } setStatus(msg, 'error'); };
  if (typeof vaultForm?.addEventListener === 'function') {
    vaultForm.addEventListener('input', (e) => { if (e.target?.getAttribute?.('aria-invalid') === 'true') { e.target.removeAttribute('aria-invalid'); e.target.removeAttribute('aria-describedby'); } });
  }
  vaultForm.onsubmit = async (event) => {
    event.preventDefault(); if (busy || !reqId || !activeSlot) return;
    clearInvalid(); let payload = {};
    if (activeSlot === 'ssh') {
      if (!sshPrivateKey && hasSSHPrivateKeyHeader(sshCred.value)) return failField(sshCred, '请在凭据栏粘贴完整的 SSH 私钥。');
      const rawHost = $('vault-ssh-host').value.trim();
      const spec = typeof parseSSHAddressSpec === 'function' ? parseSSHAddressSpec(rawHost) : { host: rawHost, username: 'root', port: 22, validPort: true, normalized: rawHost };
      if (!rawHost || !spec.validPort || !spec.host) return failField($('vault-ssh-host'), !spec.validPort ? 'SSH 端口须为 1–65535 的整数。' : '请输入有效的服务器地址。');
      if (!sshPrivateKey && !sshCred.value.trim()) return failField(sshCred, '请输入服务器密码或粘贴 SSH 私钥。');
      $('vault-ssh-host').value = spec.normalized || spec.host;
      payload = { host: spec.host, username: spec.username, ssh_port: spec.port, ...(sshPrivateKey ? { private_key: sshPrivateKey, ...($('vault-ssh-passphrase').value ? { passphrase: $('vault-ssh-passphrase').value } : {}) } : { password: sshCred.value }) };
    } else if (activeSlot === 'tencent_api') {
      const sid = $('vault-tencent-id').value.trim(), skey = $('vault-tencent-key').value.trim();
      if (!sid) return failField($('vault-tencent-id'), '请输入腾讯云只读子账号 SecretId。');
      if (!skey) return failField($('vault-tencent-key'), '请输入腾讯云只读子账号 SecretKey。');
      payload = { secret_id: sid, secret_key: skey };
    } else if (activeSlot === 'webshare_isp') {
      const proxyUrl = $('vault-isp-proxy').value.trim();
      if (!proxyUrl) return failField($('vault-isp-proxy'), '请粘贴静态住宅代理串。');
      payload = { proxy_url: proxyUrl };
    } else if (activeSlot === 'panel_auth') {
      const pw = $('vault-panel-password').value;
      if (!pw) return failField($('vault-panel-password'), '请输入管理面板密码。');
      payload = { dashboard_url: $('vault-panel-url').value.trim(), username: $('vault-panel-user').value.trim() || 'admin', password: pw };
    }
    setBusy(true); setStatus('正在存入本机内存…');
    try { const data = await api('/api/vault/submit', { request_id: reqId, payload }); showDone(activeSlot, data.handle, data.summary); }
    catch (err) {
      if (err?.data?.code === 'INVALID_KEY' && sshPrivateKey && $('vault-ssh-passphrase-wrap')) { $('vault-ssh-passphrase-wrap').hidden = false; $('vault-ssh-passphrase').focus(); }
      setStatus(err.message || '提交未成功，请核对输入。', 'error');
    } finally { payload = {}; setBusy(false); }
  };

  $('vault-cancel').onclick = async () => {
    if (busy || !reqId) return;
    setBusy(true); clearAllSecrets();
    try { await api('/api/vault/cancel', { request_id: reqId }); $('vault-card').hidden = true; setStatus('已取消输入，可关闭此页面。'); }
    catch (err) { setStatus(err.message || '取消失败。', 'error'); } finally { setBusy(false); }
  };

  (async function init() {
    $('vault-fallback').hidden = true;
    reqId = new URLSearchParams(typeof location !== 'undefined' ? location.search : '').get('req') || '';
    if (!reqId) return setStatus('缺少凭据请求编号，请回到刚才的界面重新发起授权页。', 'error');
    try {
      const info = await api(`/api/vault/status?id=${encodeURIComponent(reqId)}`);
      if (info.state === 'submitted') return showDone(info.slot, info.handle, info.summary);
      if (info.state !== 'pending') return setStatus(info.state === 'expired' ? '凭据输入请求已超时，请回到刚才的界面重新发起。' : '该凭据输入请求已取消。', 'error');
      activeSlot = info.slot; $('vault-title').textContent = TITLES[activeSlot] || '输入本机凭据';
      const ctx = [info.label, info.target_hint].filter(Boolean).join(' · ');
      if (ctx) { $('vault-context').textContent = ctx; $('vault-context').hidden = false; }
      if (activeSlot === 'ssh' && info.target_hint && !$('vault-ssh-host').value) $('vault-ssh-host').value = info.target_hint;
      SLOTS.forEach((name) => { const fs = $(`slot-${name}`); fs.hidden = fs.disabled = name !== activeSlot; });
      $('vault-card').hidden = false;
      (activeSlot === 'ssh' ? ($('vault-ssh-host').value ? sshCred : $('vault-ssh-host')) : $(`slot-${activeSlot}`).querySelector('input'))?.focus();
    } catch (err) { setStatus(err.message || '无法读取凭据请求状态。', 'error'); }
  })();
  if (typeof initSecretToggles === 'function') initSecretToggles(document);
  if (typeof initAccessibleValidation === 'function') initAccessibleValidation(document);
  if (typeof OwnlineImeGuard !== 'undefined' && OwnlineImeGuard && OwnlineImeGuard.init) OwnlineImeGuard.init(document);
})();
