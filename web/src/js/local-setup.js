(() => {
  'use strict';
  const $ = id => document.getElementById(id);
  const hide = (h, ...ids) => ids.forEach(id => { const el = typeof id === 'string' ? $(id) : id; if (el) el.hidden = h; });
  const setText = (id, t) => { const el = $(id); if (el && el.textContent !== t) el.textContent = t; };
  const onClick = (id, fn) => { const el = $(id); if (el) el.onclick = fn; };
  const setDis = (v, ...ids) => ids.forEach(id => { const el = $(id); if (el) el.disabled = v; });
  const mkEl = (tag, props = {}) => Object.assign(document.createElement(tag), props);
  const ux = (fn, ...a) => { if (typeof OwnlineUxTracker !== 'undefined' && OwnlineUxTracker?.[fn]) OwnlineUxTracker[fn](...a); };

  const sshForm = $('connection'), sshCredential = $('ssh-credential');
  let ticket = '', busy = false, timer = null, stopped = false, readingStatus = false, jobStarted = false;
  let privateKey = '', cvmActive = false, selectedInstance = null, manualHost = '';
  let cloudLookup = null, checkLookup = null, answerFingerprint = null, lastDiagnostic = '';
  const diagnostics = [];
  const statusUnavailable = '无法获取本地任务状态，页面将在 3 秒后重试。请检查启动窗口，安装可能仍在运行，不要重复安装。';
  const idle = () => !busy && !jobStarted && !stopped;
  const setCheckCancelVisible = show => hide(!show, 'cancel-check');
  const status = (text, kind = '') => { setText('status', text); $('status').dataset.kind = kind; };

  function setFieldValidityState(field, invalid, extraIds = []) {
    if (!field?.setAttribute) return;
    field.setAttribute('aria-invalid', invalid ? 'true' : 'false');
    if (!field.getAttribute) return;
    const managed = new Set(['status', 'missing-guidance']);
    const base = (field.getAttribute('aria-describedby') || '').split(/\s+/).filter(id => id && !managed.has(id));
    const next = invalid ? base.concat(extraIds.filter(Boolean)) : base;
    if (next.length) field.setAttribute('aria-describedby', next.join(' '));
    else field.removeAttribute?.('aria-describedby');
  }
  const clearSetupFieldErrors = () => [sshForm?.elements?.host, sshCredential, $('tencent-secret-id'), $('tencent-secret-key')].forEach(el => setFieldValidityState(el, false));
  const hideMissingGuidance = () => { clearSetupFieldErrors(); const box = $('missing-guidance'); if (box) { box.hidden = true; box.replaceChildren(); } };
  const failField = (el, msg, guide) => { status(msg, 'error'); if (guide) showMissingGuidance(guide); setFieldValidityState(el, true, guide ? ['status', 'missing-guidance'] : ['status']); el.focus(); };

  const GUIDANCE = {
    missing_host: ['还没有服务器，或不确定地址填什么？', '可查看高性价比服务器推荐，或复制提示词发给你的 AI（豆包 / ChatGPT / Claude / Kimi）带你选购并找到公网 IPv4。', '我准备搭建个人加密网络工具 OwnLine，目前需要准备一台海外云服务器（Ubuntu 22.04+ 或 Debian 12+，带公网 IPv4）。请根据性价比帮我对比购买渠道，或一步步指引我在云控制台找到已购实例的公网 IPv4 地址。', 'missing_host_guide', '', true],
    missing_pwd: ['缺少服务器登录密码', '可在云厂商控制台实例详情页点击「重置密码」，或复制提示词让你的 AI 一步步带你完成。', '我有一台云服务器，需要获取或重置它的 SSH 登录密码以便接入 OwnLine。请一步步指导我在云控制台找到「重置实例密码」并重启生效（请勿让我在聊天窗口发送密码明文）。', 'missing_pwd_guide', '', false],
    firewall: ['连接未响应 · 云防火墙可能未放行端口', '请在云厂商后台安全组 / 防火墙放行 22、80/TCP、8443/TCP 与 443(TCP/UDP)，也可复制提示词让 AI 带你操作。', '我的云服务器无法通过 SSH 连通，或尚未放行端口。请一步步带我在云控制台「防火墙 / 安全组」添加入站放行规则：22/TCP、80/TCP、8443/TCP、443/TCP、443/UDP。', 'firewall_guide', 'ssh_timeout', false],
    auth: ['密码或密钥未通过验证', '如忘记初始密码，可在云控制台重置实例密码并重启生效；也可复制提示词让你的 AI 带你完成。', '我的云服务器 SSH 登录提示密码或密钥不匹配。请指导我在云控制台找到「重置实例密码」并重启生效（请勿让我在聊天窗口发送密码明文）。', 'auth_guide', 'ssh_auth_failed', false],
    tc_subaccount: ['还没有腾讯云只读子账号密钥？', '复制提示词发给你的 AI（豆包 / ChatGPT / Claude / Kimi），让它一步步带你在腾讯云建好只读子账号，拿到密钥填回上方即可。', '', 'tc_subaccount_guide', '', false],
  };

  function showMissingGuidance(kind) {
    const box = $('missing-guidance'), cfg = GUIDANCE[kind];
    if (!box || !cfg || typeof document.createElement !== 'function') return;
    const [title, desc, prompt, trigger, infra, showExtras] = cfg;
    if (trigger) ux('recordTrigger', trigger, 'setup_server');
    if (infra) ux('setInfra', infra);
    const actRow = mkEl('div', { className: 'actions' });
    const copyBtn = mkEl('button', { type: 'button', className: 'secondary', textContent: '复制提示词发给我的 AI' });
    copyBtn.onclick = async () => {
      const basePrompt = kind === 'tc_subaccount' ? ($('user-ai-prompt')?.textContent || '') : prompt;
      const sshPort = typeof parseSSHAddressSpec === 'function' && sshForm?.elements?.host ? parseSSHAddressSpec(sshForm.elements.host.value).port : 22;
      const ok = await copySetupText(typeof compileOwnlineAiBrief === 'function' ? compileOwnlineAiBrief(kind, { surface: 'local_setup', basePrompt, sshPort }) : basePrompt);
      if (ok) ux('recordTrigger', 'ai_prompt_copied', 'setup_server');
      copyBtn.textContent = ok ? '已复制提示词' : '复制受限，请稍后重试';
    };
    actRow.appendChild(copyBtn);
    if (showExtras && $('ssh-help')) actRow.appendChild(mkEl('button', { type: 'button', className: 'text-button', textContent: '查看推荐服务器 →', onclick: () => { hide(false, 'ssh-help'); if ($('no-server-guide')) $('no-server-guide').open = true; } }));
    if (showExtras && $('method-cvm')) actRow.appendChild(mkEl('button', { type: 'button', className: 'text-button', textContent: '服务器在腾讯云？自动读取 →', onclick: () => $('method-cvm').onclick() }));
    box.replaceChildren(mkEl('strong', { textContent: title }), mkEl('span', { textContent: desc }), actRow);
    box.hidden = false;
  }

  function setStep(activeStep) {
    if (!$('step-rail')) return;
    $('step-rail').hidden = activeStep <= 0;
    for (let i = 1; i <= 3; i += 1) { const n = $(`step-${i}`); if (n) n.dataset.state = activeStep > i ? 'done' : (activeStep === i ? 'active' : 'pending'); }
  }
  function record(label, attention = false) {
    if (label !== lastDiagnostic) {
      diagnostics.unshift(mkEl('li', { textContent: `${new Date().toLocaleTimeString('zh-CN', { hour12: false })} · ${label}` }));
      if (diagnostics.length > 12) diagnostics.pop();
      $('setup-events').replaceChildren(...diagnostics);
      lastDiagnostic = label;
    }
    if (attention) $('setup-diagnostics').hidden = false;
  }
  async function request(path, body, controller = new AbortController()) {
    const opts = body ? { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) } : { cache: 'no-store' };
    opts.signal = controller.signal;
    const timeout = setTimeout(() => controller.abort(), path === '/api/check' || path === '/api/tencent/instances' ? 90000 : 15000);
    try {
      const response = await fetch(path, opts), data = await response.json();
      if (!response.ok) { const error = new Error(data.message || '操作未完成。'); error.data = data; throw error; }
      return data;
    } finally { clearTimeout(timeout); }
  }
  const duration = sec => { const v = Math.max(0, Math.floor(Number(sec) || 0)); return v >= 60 ? `${Math.floor(v / 60)} 分 ${v % 60} 秒` : `${v} 秒`; };
  function renderProgress(job) {
    const running = job.state === 'running', done = job.state === 'done';
    hide(done, 'progress'); hide(!running, 'progress-keep-open');
    setText('progress-title', running ? '正在创建节点' : '创建未完成');
    setText('progress-stage', job.stage_label || '');
    $('progress-time').textContent = job.stage ? `总耗时 ${duration(job.elapsed_seconds)} · ${running ? '当前阶段' : '失败阶段'} ${duration(job.stage_elapsed_seconds)}` : '';
    $('progress-summary').textContent = done ? `查看安装记录 · 总耗时 ${duration(job.elapsed_seconds)}` : '查看安装记录';
    const rows = (job.stages || []).map(step => {
      const row = mkEl('li', { textContent: `${step.label} · ${step.state === 'done' ? '已完成' : (step.state === 'attention' ? '未完成' : '进行中')} · ${duration(step.elapsed_seconds)}` });
      row.dataset.state = step.state;
      return row;
    });
    $('progress-details').hidden = rows.length === 0;
    $('progress-stages').replaceChildren(...rows);
  }

  function clearSecrets() { sshCredential.value = sshForm.elements.passphrase.value = ''; if (typeof resetSecretToggles === 'function') resetSecretToggles(document); setSSHKey(''); }
  function invalidate() { ticket = ''; hideMissingGuidance(); hide(true, 'confirmation'); $('install').disabled = true; }
  sshForm.addEventListener('input', invalidate);
  function setSSHKey(key) {
    if (privateKey && key !== privateKey && sshForm.elements.passphrase) sshForm.elements.passphrase.value = '';
    privateKey = key; sshCredential.required = !key; $('ssh-key-status').textContent = key ? '已粘贴 SSH 私钥' : ''; hide(!key, 'clear-ssh-key');
    if ($('ssh-passphrase-wrap')) {
      const needPass = Boolean(key && typeof isSSHPrivateKeyEncrypted === 'function' && isSSHPrivateKeyEncrypted(key));
      $('ssh-passphrase-wrap').hidden = !needPass;
      if (needPass) ux('recordTrigger', 'encrypted_key_passphrase', 'setup_server');
      else if (sshForm.elements.passphrase) sshForm.elements.passphrase.value = '';
    }
  }
  onClick('clear-ssh-key', () => { clearSecrets(); invalidate(); sshCredential.focus(); });
  bindSSHKeyPaste(sshCredential, key => { setSSHKey(key); invalidate(); });
  onClick('copy-ssh-prompt', async () => {
    const raw = $('ssh-prompt')?.textContent || '', copied = await copySetupText(typeof sanitizeAiPromptText === 'function' ? sanitizeAiPromptText(raw) : raw);
    $('ssh-copy-status').textContent = copied ? '已复制' : '请手动选择任务书文字复制。';
    if (!copied) { hide(false, 'ssh-help'); if ($('ssh-help-details')) $('ssh-help-details').open = true; }
  });
  onClick('copy-user-ai-prompt', async () => {
    const raw = $('user-ai-prompt')?.textContent || '', text = typeof compileOwnlineAiBrief === 'function' ? compileOwnlineAiBrief('cloud_general', { surface: 'local_setup', basePrompt: raw }) : raw;
    const copied = text ? await copySetupText(text) : false;
    if (copied) ux('recordTrigger', 'ai_prompt_copied', 'setup_server');
    setText('user-ai-copy-status', copied ? '提示词已复制，直接发给你的 AI 即可。' : '复制受限，请稍后重试。');
  });

  const clearTencentKeys = () => { $('tencent-secret-id').value = $('tencent-secret-key').value = ''; };
  const resetTencentResults = () => { hide(false, 'tencent-credentials'); hide(true, 'tencent-results', 'tencent-retry'); $('tencent-instances').replaceChildren(); };
  const leaveTencent = () => { cloudLookup?.abort(); cloudLookup = null; selectedInstance = null; $('tencent-fields').disabled = false; clearTencentKeys(); resetTencentResults(); hide(true, 'tencent'); };
  function showConnectionMethod(cvm) {
    cvmActive = cvm;
    const sel = cvm && Boolean(selectedInstance);
    $('method-ssh').setAttribute('aria-pressed', String(!cvm)); $('method-cvm').setAttribute('aria-pressed', String(cvm));
    sshForm.hidden = cvm && !sel; $('tencent').hidden = !cvm || sel; $('server-address').hidden = sel; $('selected-instance').hidden = !sel;
  }
  const lockConnectionMethods = locked => setDis(locked, 'method-ssh', 'method-cvm');
  onClick('method-cvm', () => {
    if (!idle() || cvmActive) return;
    ux('noteModeSwitch'); if ($('experience-preview') && !$('experience-preview').hidden) showConnectionStep(true);
    manualHost = sshForm.elements.host.value; clearSecrets(); invalidate(); showConnectionMethod(true); status('');
  });
  onClick('method-ssh', () => {
    if (!idle() || !cvmActive) return;
    ux('noteModeSwitch'); if ($('experience-preview') && !$('experience-preview').hidden) showConnectionStep(true);
    clearSecrets(); leaveTencent(); hideMissingGuidance(); sshForm.elements.host.value = manualHost; showConnectionMethod(false); status('');
  });
  onClick('change-instance', () => { if (!idle() || !selectedInstance) return; selectedInstance = null; clearSecrets(); invalidate(); showConnectionMethod(true); status(''); $('tencent-results-title').focus(); });
  onClick('tencent-retry', () => { resetTencentResults(); status(''); $('tencent-secret-id').focus(); });
  $('tencent-credentials')?.addEventListener?.('input', () => { hideMissingGuidance(); if ($('status')?.dataset.kind === 'error') status(''); });

  $('tencent-credentials').onsubmit = async event => {
    event.preventDefault();
    if (!idle() || cloudLookup || !cvmActive) return;
    hideMissingGuidance();
    const sid = String($('tencent-secret-id').value || '').trim(), skey = String($('tencent-secret-key').value || '').trim();
    if (!sid || !skey) return failField(!sid ? $('tencent-secret-id') : $('tencent-secret-key'), '请填写腾讯云只读子账号 SecretId 与 SecretKey。', 'tc_subaccount');
    const credentials = Object.fromEntries(new FormData($('tencent-credentials'))), controller = new AbortController();
    cloudLookup = controller; setCheckCancelVisible(true); $('tencent-fields').disabled = true;
    status('正在读取腾讯云实例…'); record('开始读取腾讯云实例');
    try {
      const data = await request('/api/tencent/instances', credentials, controller);
      if (cloudLookup !== controller || jobStarted || stopped) return;
      clearTencentKeys();
      const instances = data.instances || [], incomplete = data.incomplete_regions?.length > 0;
      if (!instances.length) {
        record(incomplete ? '部分腾讯云实例未读取' : '没有可连接的腾讯云实例', true);
        status(incomplete ? '部分实例未能读取。请检查腾讯云只读权限，或改用直接填服务器。' : '未找到带公网 IPv4 的实例。可检查实例网络，或改用直接填服务器。', 'error');
        if (incomplete) showMissingGuidance('tc_subaccount');
        return;
      }
      $('tencent-instances').replaceChildren(...instances.map(inst => { const li = document.createElement('li'); li.appendChild(mkEl('button', { type: 'button', textContent: inst.product ? `${inst.name}（${inst.product}）· ${inst.ip} · ${inst.region}` : `${inst.name} · ${inst.ip} · ${inst.region}`, onclick: () => selectTencentInstance(inst) })); return li; }));
      hide(true, 'tencent-credentials'); hide(false, 'tencent-results', 'tencent-retry');
      record(incomplete ? '部分腾讯云实例未读取' : '腾讯云实例读取完成', incomplete);
      if (!incomplete && instances.length === 1) selectTencentInstance(instances[0]);
      else { status(incomplete ? '列表可能不完整。可选择已读取的实例，或检查权限后重新读取。' : '', incomplete ? 'error' : ''); $('tencent-results-title').focus(); }
    } catch (error) {
      if (cloudLookup === controller && !jobStarted && !stopped) { record('腾讯云实例读取失败', true); status(error.data ? error.message : '读取实例超时或连接中断。可重试，或改用直接填服务器。', 'error'); showMissingGuidance('tc_subaccount'); }
    } finally {
      credentials.secret_id = credentials.secret_key = '';
      if (cloudLookup === controller) { cloudLookup = null; $('tencent-fields').disabled = false; setCheckCancelVisible(Boolean(checkLookup)); }
    }
  };

  function selectTencentInstance(instance) {
    if (!instance.ip || !cvmActive || !idle()) return;
    clearSecrets(); selectedInstance = instance;
    $('selected-name').textContent = instance.name; $('selected-address').textContent = `${instance.ip} · ${instance.region}`;
    sshForm.elements.host.value = instance.ip; showConnectionMethod(true); invalidate(); status(''); sshCredential.focus();
  }
  function showExperiencePreview() {
    setStep(0); hideMissingGuidance(); status(''); hide(false, 'experience-preview');
    hide(true, 'connection-intro', 'connection-methods', 'ssh-help', 'user-ai-strip', 'tencent', sshForm);
    if ($('setup-context-note')) { $('setup-context-note').textContent = ''; $('setup-context-note').hidden = true; }
  }
  function showConnectionStep(show) {
    hide(true, 'experience-preview'); if (show) setStep(1); hide(!show, 'connection-intro', 'connection-methods');
    if (!show) hide(true, 'ssh-help', 'user-ai-strip', sshForm, 'tencent'); else showConnectionMethod(cvmActive);
  }
  function triggerActionSetup(intent) {
    if (!idle()) return;
    ux('startEpisode', 'setup_server', { surface: 'local_setup', default_attempt: 'ssh_direct' }); ux('recordTrigger', 'zero_node_redirect', 'setup_server');
    const notes = { connect: '尚未接入服务器，填入服务器地址与密码即可连上。', copy: '尚未生成连接链接，先接入一台服务器即可自动生成。', qr: '尚未生成连接二维码，先接入一台服务器即可扫码连接。' };
    showConnectionStep(true);
    if ($('setup-context-note')) { $('setup-context-note').textContent = notes[intent] || notes.connect; $('setup-context-note').hidden = false; }
    sshForm.elements.host.focus();
  }
  onClick('start-setup', () => triggerActionSetup('connect')); onClick('preview-copy-link', () => triggerActionSetup('copy')); onClick('preview-qr-link', () => triggerActionSetup('qr'));
  onClick('back-to-preview', () => { if (!idle()) return; ux('finishEpisode', 'cancelled'); clearSecrets(); leaveTencent(); invalidate(); showExperiencePreview(); $('start-setup')?.focus(); });
  function confirmFingerprint(fingerprint) {
    showConnectionStep(false); $('fingerprint-value').textContent = fingerprint; hide(false, 'fingerprint'); $('fingerprint-title').focus(); status('');
    return new Promise(resolve => { answerFingerprint = ok => { answerFingerprint = null; hide(true, 'fingerprint'); $('fingerprint-value').textContent = ''; resolve(ok); }; });
  }
  onClick('trust-host', () => answerFingerprint?.(true)); onClick('reject-host', () => answerFingerprint?.(false));

  sshForm.onsubmit = async event => {
    event.preventDefault();
    if (!idle()) return;
    if ($('experience-preview') && !$('experience-preview').hidden) showConnectionStep(true);
    hideMissingGuidance();
    const hostEl = sshForm.elements.host, rawHost = String(hostEl.value || '').trim();
    const spec = typeof parseSSHAddressSpec === 'function' ? parseSSHAddressSpec(rawHost) : { host: rawHost, username: 'root', port: 22, explicitUser: false, validPort: true, normalized: rawHost };
    if (!rawHost || !spec.validPort || !spec.host) return failField(hostEl, !spec.validPort ? 'SSH 端口须为 1–65535 的整数。' : '请输入有效的公网 IPv4 或域名。', (!rawHost || !spec.host) ? 'missing_host' : '');
    hostEl.value = spec.normalized || spec.host;
    if (!privateKey && !sshCredential.value) return failField(sshCredential, '请输入服务器登录密码或粘贴 SSH 私钥。', 'missing_pwd');
    if (!privateKey && hasSSHPrivateKeyHeader(sshCredential.value)) return failField(sshCredential, '请在凭据栏粘贴完整的 SSH 私钥。');
    const values = { host: spec.host, username: spec.username, ssh_port: spec.port, auto_user: !spec.explicitUser };
    if (privateKey) { values.private_key = privateKey; if (sshForm.elements.passphrase?.value) values.passphrase = sshForm.elements.passphrase.value; }
    else values.password = sshCredential.value;

    busy = true;
    const controller = new AbortController();
    checkLookup = controller; setCheckCancelVisible(true); invalidate(); lockConnectionMethods(true);
    setDis(true, 'connection-fields', 'quit');
    status('正在检查连接和服务器条件…'); record('开始测试 SSH 连接');
    let focusCredential = false;
    try {
      ux('startEpisode', 'setup_server', { surface: 'local_setup', default_attempt: cvmActive ? 'tencent_api' : 'ssh_direct' });
      let data;
      try {
        ux('beginNetWait'); data = await request('/api/check', values, controller);
      } catch (error) {
        ux('endNetWait');
        const fp = error.data?.fingerprint;
        if (error.data?.code !== 'HOST_KEY_CONFIRMATION' || !/^SHA256:[A-Za-z0-9+/]{43}$/.test(fp || '')) throw error;
        if (checkLookup !== controller || jobStarted || stopped) return;
        const accepted = await confirmFingerprint(fp);
        if (checkLookup !== controller || jobStarted || stopped) return;
        showConnectionStep(true); focusCredential = true;
        if (!accepted) { ux('finishEpisode', 'cancelled', { redline: 'ssh_fingerprint', infra_code: 'host_key_untrusted' }); record('取消 SSH 指纹确认', true); return status('请核对服务器指纹后重新测试连接。', 'error'); }
        status('正在检查连接和服务器条件…'); values.fingerprint = fp;
        ux('beginNetWait'); data = await request('/api/check', values, controller);
      } finally { ux('endNetWait'); }
      if (checkLookup !== controller || jobStarted || stopped) return;
      if (!data.check_token) {
        record('服务器条件检查未通过', true);
        const noPriv = data.result.root === false && data.result.sudo_nopasswd !== true;
        return status(data.result.message + (noPriv ? '\n可使用 user@IP 指定带免密 sudo 权限的账号后重试。' : ''), 'error');
      }
      ux('finishEpisode', 'direct_hit'); clearSecrets(); record('SSH 连接检查通过');
      ticket = data.check_token;
      $('target').textContent = `${data.result.username}@${data.result.address}:${data.result.ssh_port} · ${data.result.os} ${data.result.version}`;
      showConnectionStep(false); setStep(2); hide(true, 'setup-diagnostics');
      $('confirmation').hidden = $('install').disabled = false;
      status(''); $('confirmation-title').focus();
    } catch (error) {
      if (checkLookup === controller && !jobStarted && !stopped) {
        const errMsg = error.data ? error.message : '连接检查超时或中断。请检查服务器地址和 SSH 端口后重试。';
        if (error.data?.code === 'INVALID_KEY' && privateKey && $('ssh-passphrase-wrap')) { $('ssh-passphrase-wrap').hidden = false; $('ssh-passphrase')?.focus(); }
        else showMissingGuidance(/密码|认证|auth|permission/i.test(errMsg) ? 'auth' : 'firewall');
        record('SSH 连接检查失败', true); status(errMsg, 'error');
      }
    } finally {
      values.password = values.private_key = values.passphrase = '';
      if (checkLookup === controller) {
        checkLookup = null; busy = false; setCheckCancelVisible(Boolean(cloudLookup));
        lockConnectionMethods(false); $('connection-fields').disabled = false;
        if (!jobStarted && !stopped) $('quit').disabled = false;
        if (focusCredential && !$('connection').hidden) sshCredential.focus();
      }
    }
  };

  onClick('edit-connection', () => { if (!idle()) return; invalidate(); showConnectionStep(true); status(''); (selectedInstance ? sshCredential : sshForm.elements.host).focus(); });
  onClick('install', async () => {
    if (!idle() || !ticket) return;
    busy = true; const checkToken = ticket; ticket = '';
    setDis(true, 'install', 'edit-connection', 'quit'); status('正在提交安装请求…');
    try { await request('/api/install', { check_token: checkToken, confirm: true }); if (!jobStarted && !stopped) renderJob({ state: 'running' }); }
    catch (error) {
      if (!jobStarted && !stopped) { record('创建请求未确认', true); status(error.data ? error.message + '\n请查看任务状态，或修改连接后重新检查。' : '暂时无法确认安装请求是否送达。页面会继续读取任务状态，请勿重复提交。', 'error'); }
    } finally { busy = false; if (!jobStarted && !stopped) setDis(false, 'edit-connection', 'quit'); poll(); }
  });

  function renderJob(job) {
    const firstRender = !jobStarted; jobStarted = true; answerFingerprint?.(false);
    if (cvmActive && firstRender) leaveTencent();
    clearSecrets(); hideMissingGuidance(); showConnectionStep(false); setStep(job.state === 'done' ? 4 : 3);
    hide(true, 'confirmation', 'setup-diagnostics'); renderProgress(job);
    $('quit').disabled = job.state === 'running' || busy;
    if (job.state === 'done') {
      const url = new URL(job.delivery.dashboard_url);
      if (url.protocol !== 'https:') throw new Error('交付地址无效');
      $('dashboard').href = url.href; $('initial-password').value = job.delivery.temp_password;
      if ($('delivery').hidden) { $('delivery').hidden = false; $('delivery-title').focus(); }
    } else if (firstRender) $('progress-title').focus();
    status(job.state === 'attention' ? job.message : '', job.state === 'attention' ? 'error' : '');
  }
  async function poll() {
    if (stopped || readingStatus) return;
    readingStatus = true; if (timer) clearTimeout(timer);
    try {
      const job = await request('/api/status');
      if (stopped) return;
      if (job.state === 'idle') { if ($('status').textContent === statusUnavailable) status(''); return; }
      renderJob(job);
    } catch (_) { if (!stopped && !busy && !cloudLookup) { record('任务状态读取异常', true); status(statusUnavailable, 'error'); } }
    finally { readingStatus = false; if (!stopped) timer = setTimeout(poll, (typeof document !== 'undefined' && document.visibilityState === 'hidden') ? 15000 : 3000); }
  }
  document?.addEventListener?.('visibilitychange', () => { if (!stopped && document.visibilityState === 'visible') poll(); });

  onClick('reveal', () => { const f = $('initial-password'), show = f.type === 'password'; f.type = show ? 'text' : 'password'; $('reveal').textContent = show ? '隐藏密码' : '显示密码'; $('reveal').setAttribute('aria-pressed', String(show)); });
  onClick('copy-password', async () => { const val = $('initial-password')?.value || '', copied = val ? await copySetupText(val) : false; setText('copy-password-status', copied ? '初始密码已复制，请妥善保存。' : '请先点击“显示密码”后手动复制。'); });
  onClick('check-update', async () => {
    const btn = $('check-update'), note = $('update-status'); btn.disabled = true; note.hidden = false; note.textContent = '正在检查更新…';
    try {
      const info = await request('/api/update');
      note.textContent = !info.ok ? (info.error || '当前处于离线或受限网络，无法检查更新。') : info.has_update ? `发现新版本 ${info.latest_version}（当前 ${info.current_version}），请到发布页或更新仓库。` : `当前已是最新版本 ${info.current_version || ''}`.trim();
    } catch (err) { note.textContent = err?.message || '无法检查更新。'; }
    finally { btn.disabled = false; }
  });
  onClick('quit', async () => {
    try {
      await request('/api/quit', {}); stopped = true; clearTimeout(timer); answerFingerprint?.(false); clearSecrets(); leaveTencent(); hideMissingGuidance();
      $('initial-password').value = ''; diagnostics.length = 0; $('setup-events').replaceChildren();
      hide(true, 'experience-preview', 'step-rail', 'connection-intro', 'connection-methods', 'connection', 'confirmation', 'delivery', 'progress', 'progress-details', 'setup-diagnostics', 'user-ai-strip', 'ssh-help', 'quit', 'check-update', 'update-status');
      status('本地服务已关闭，可以关闭此页面和启动窗口。');
    } catch (error) { status(error.message); }
  });
  onClick('cancel-check', () => {
    const c1 = checkLookup, c2 = cloudLookup; checkLookup = cloudLookup = null; c1?.abort(); c2?.abort();
    busy = false; setCheckCancelVisible(false); lockConnectionMethods(false); setDis(false, 'connection-fields', 'tencent-fields');
    if ($('quit') && !jobStarted && !stopped) $('quit').disabled = false;
    status('已取消检查，可修改信息后重试。');
  });
  if (typeof initSecretToggles === 'function') initSecretToggles(document);
  if (typeof initAccessibleValidation === 'function') initAccessibleValidation(document);
  if (typeof OwnlineInputPin !== 'undefined' && OwnlineInputPin && OwnlineInputPin.init) OwnlineInputPin.init(document);
  if (typeof OwnlineImeGuard !== 'undefined' && OwnlineImeGuard && OwnlineImeGuard.init) OwnlineImeGuard.init(document);
  ux('initWatchers', document); hide(true, 'startup-fallback'); showExperiencePreview(); hide(false, 'quit', 'check-update'); poll();
})();
