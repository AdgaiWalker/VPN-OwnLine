(() => {
  'use strict';
  const $ = id => document.getElementById(id);
  const SLOTS = ['ssh', 'tencent_api', 'webshare_isp', 'panel_auth'];
  const TITLES = { ssh: '输入服务器 SSH 凭据', tencent_api: '输入腾讯云只读 API 密钥', webshare_isp: '输入静态住宅代理凭据', panel_auth: '输入管理面板登录凭据' };
  const sshCred = $('vault-ssh-credential');
  let reqId = '', activeSlot = '', sshPrivateKey = '', busy = false;
  const setStatus = (text, kind = '') => { const el = $('vault-status'); el.textContent = text; el.dataset.kind = kind; };
  const setBusy = v => { busy = v; $('vault-submit').disabled = $('vault-cancel').disabled = v; };

  function setSSHKey(key) {
    if (sshPrivateKey && key !== sshPrivateKey) $('vault-ssh-passphrase').value = '';
    sshPrivateKey = key;
    sshCred.required = !key;
    $('vault-ssh-key-status').textContent = key ? '已粘贴 SSH 私钥' : '';
    const wrap = $('vault-ssh-passphrase-wrap');
    if (!wrap) return;
    const needPass = Boolean(key && typeof isSSHPrivateKeyEncrypted === 'function' && isSSHPrivateKeyEncrypted(key));
    wrap.hidden = !needPass;
    if (!needPass) $('vault-ssh-passphrase').value = '';
  }

  function clearAllSecrets() {
    ['vault-ssh-credential', 'vault-ssh-passphrase', 'vault-tencent-id', 'vault-tencent-key', 'vault-isp-proxy', 'vault-panel-password'].forEach(id => { if ($(id)) $(id).value = ''; });
    if (typeof resetSecretToggles === 'function') resetSecretToggles(document);
    setSSHKey('');
  }
  const formatSummary = (slot, s) => !s ? '' : ({ ssh: `${s.username || 'root'}@${s.host || ''}:${s.ssh_port || 22}`, tencent_api: `SecretId ${s.secret_id_masked || '****'}`, webshare_isp: `${s.protocol || 'socks'}://${s.host || ''}:${s.port || ''}`, panel_auth: `${s.username || 'admin'}${s.dashboard_url ? ' · ' + s.dashboard_url : ''}` }[slot] || '');
  function showDone(slot, handle, summary) {
    clearAllSecrets(); $('vault-card').hidden = true;
    $('vault-handle-out').textContent = handle || ''; $('vault-summary-out').textContent = formatSummary(slot, summary);
    $('vault-done').hidden = false; $('vault-done-title').focus(); setStatus('');
  }

  async function api(path, body) {
    const resp = await fetch(path, body ? { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) } : { cache: 'no-store' });
    const data = await resp.json();
    if (!resp.ok) { const err = new Error(data.message || '操作未完成。'); err.data = data; throw err; }
    return data;
  }

  bindSSHKeyPaste(sshCred, setSSHKey);
  $('vault-form').onsubmit = async event => {
    event.preventDefault();
    if (busy || !reqId || !activeSlot) return;
    let payload = {};
    if (activeSlot === 'ssh') {
      if (!sshPrivateKey && hasSSHPrivateKeyHeader(sshCred.value)) { setStatus('请在凭据栏粘贴完整的 SSH 私钥。', 'error'); sshCred.focus(); return; }
      const rawHost = $('vault-ssh-host').value.trim();
      const spec = typeof parseSSHAddressSpec === 'function' ? parseSSHAddressSpec(rawHost) : { host: rawHost, username: 'root', port: 22, validPort: true, normalized: rawHost };
      if (!rawHost || !spec.validPort || !spec.host) { setStatus(!spec.validPort ? 'SSH 端口须为 1–65535 的整数。' : '请输入有效的服务器地址。', 'error'); $('vault-ssh-host').focus(); return; }
      $('vault-ssh-host').value = spec.normalized || spec.host;
      payload = { host: spec.host, username: spec.username, ssh_port: spec.port };
      if (sshPrivateKey) { payload.private_key = sshPrivateKey; if ($('vault-ssh-passphrase').value) payload.passphrase = $('vault-ssh-passphrase').value; }
      else payload.password = sshCred.value;
    } else if (activeSlot === 'tencent_api') payload = { secret_id: $('vault-tencent-id').value.trim(), secret_key: $('vault-tencent-key').value.trim() };
    else if (activeSlot === 'webshare_isp') payload = { proxy_url: $('vault-isp-proxy').value.trim() };
    else if (activeSlot === 'panel_auth') payload = { dashboard_url: $('vault-panel-url').value.trim(), username: $('vault-panel-user').value.trim() || 'admin', password: $('vault-panel-password').value };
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
    catch (err) { setStatus(err.message || '取消失败。', 'error'); }
    finally { setBusy(false); }
  };

  (async function init() {
    $('vault-fallback').hidden = true;
    reqId = new URLSearchParams(typeof location !== 'undefined' ? location.search : '').get('req') || '';
    if (!reqId) return setStatus('缺少凭据请求编号，请回到刚才的界面重新发起授权页。', 'error');
    try {
      const info = await api(`/api/vault/status?id=${encodeURIComponent(reqId)}`);
      if (info.state === 'submitted') return showDone(info.slot, info.handle, info.summary);
      if (info.state !== 'pending') return setStatus(info.state === 'expired' ? '凭据输入请求已超时，请回到刚才的界面重新发起。' : '该凭据输入请求已取消。', 'error');
      activeSlot = info.slot;
      $('vault-title').textContent = TITLES[activeSlot] || '输入本机凭据';
      const ctx = [info.label, info.target_hint].filter(Boolean).join(' · ');
      if (ctx) { $('vault-context').textContent = ctx; $('vault-context').hidden = false; }
      if (activeSlot === 'ssh' && info.target_hint && !$('vault-ssh-host').value) $('vault-ssh-host').value = info.target_hint;
      SLOTS.forEach(name => { const fs = $(`slot-${name}`); fs.hidden = fs.disabled = name !== activeSlot; });
      $('vault-card').hidden = false;
      (activeSlot === 'ssh' ? ($('vault-ssh-host').value ? sshCred : $('vault-ssh-host')) : $(`slot-${activeSlot}`).querySelector('input'))?.focus();
    } catch (err) { setStatus(err.message || '无法读取凭据请求状态。', 'error'); }
  })();

  if (typeof initSecretToggles === 'function') initSecretToggles(document);
  if (typeof initAccessibleValidation === 'function') initAccessibleValidation(document);
  if (typeof OwnlineImeGuard !== 'undefined') OwnlineImeGuard?.init?.(document);
})();
