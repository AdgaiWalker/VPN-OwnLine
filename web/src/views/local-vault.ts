export const html: string = `<!doctype html>
<html lang="zh-CN"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><meta name="color-scheme" content="light dark"><link rel="icon" type="image/svg+xml" href="data:image/svg+xml,%3Csvg xmlns='http://www.w3.org/2000/svg' viewBox='0 0 32 32'%3E%3Crect width='32' height='32' rx='8' fill='%23111827'/%3E%3Cpath d='M9 11.5C6.5 11.5 4.8 13.4 4.8 16C4.8 18.6 6.5 20.5 9 20.5C12.8 20.5 15.6 16 16 16C16.4 16 19.2 20.5 23 20.5C25.5 20.5 27.2 18.6 27.2 16C27.2 13.4 25.5 11.5 23 11.5C19.2 11.5 16.4 16 16 16C15.6 16 12.8 11.5 9 11.5Z' fill='none' stroke='%23fff' stroke-width='2.6' stroke-linecap='round' stroke-linejoin='round'/%3E%3C/svg%3E"><title>OwnLine · 本机安全凭据输入</title><style>/* {{STYLE}} */</style></head>
<body>
<svg class="svg-sprite" width="0" height="0" aria-hidden="true" xmlns="http://www.w3.org/2000/svg">
  <symbol id="i-lock" viewBox="0 0 24 24"><rect x="3" y="11" width="18" height="11" rx="2" ry="2"/><path d="M7 11V7a5 5 0 0 1 10 0v4"/></symbol>
  <symbol id="i-shield" viewBox="0 0 24 24"><path d="M20 13c0 5-3.5 7.5-7.66 8.95a1 1 0 0 1-.67-.01C7.5 20.5 4 18 4 13V6a1 1 0 0 1 1-1c2 0 4.5-1.2 6.24-2.72a1.17 1.17 0 0 1 1.52 0C14.5 3.8 17 5 19 5a1 1 0 0 1 1 1z"/></symbol>
  <symbol id="i-check" viewBox="0 0 24 24"><path d="M20 6 9 17l-5-5"/></symbol>
  <symbol id="i-eye" viewBox="0 0 24 24"><path d="M2 12s3-7 10-7 10 7 10 7-3 7-10 7-10-7-10-7Z"/><circle cx="12" cy="12" r="3"/></symbol>
  <symbol id="i-eye-off" viewBox="0 0 24 24"><path d="M9.88 9.88a3 3 0 1 0 4.24 4.24"/><path d="M10.73 5.08A10.43 10.43 0 0 1 12 5c7 0 10 7 10 7a13.16 13.16 0 0 1-1.67 2.68"/><path d="M6.61 6.61A13.526 13.526 0 0 0 2 12s3 7 10 7a9.74 9.74 0 0 0 5.39-1.61"/><line x1="2" x2="22" y1="2" y2="22"/></symbol>
</svg>
<main>
<header>
  <div class="brand-lockup">
    <span class="brand-mark" aria-hidden="true"><svg width="15" height="15" viewBox="0 0 32 32" fill="none"><path d="M9.5 12C7.3 12 5.8 13.7 5.8 16C5.8 18.3 7.3 20 9.5 20C12.8 20 15.6 16 16 16C16.4 16 19.2 20 22.5 20C24.7 20 26.2 18.3 26.2 16C26.2 13.7 24.7 12 22.5 12C19.2 12 16.4 16 16 16C15.6 16 12.8 12 9.5 12Z" stroke="#ffffff" stroke-width="2.6" stroke-linecap="round" stroke-linejoin="round"/></svg></span>
    <strong>OwnLine <small>Evergreen</small></strong>
  </div>
  <span>本机安全输入</span>
</header>
<div class="stage-card">
<p id="vault-fallback" class="notice" role="status">页面尚未就绪，请启用 JavaScript 后重新打开。</p>
<section id="vault-card" hidden aria-labelledby="vault-title">
  <h1 id="vault-title" tabindex="-1"><svg class="ico" aria-hidden="true"><use href="#i-lock"/></svg>输入本机凭据</h1>
  <p id="vault-context" class="vault-context" hidden></p>
  <div class="vault-badge"><svg class="ico" aria-hidden="true"><use href="#i-shield"/></svg><span>仅驻本机内存 · 不落盘</span></div>
  <form id="vault-form" method="post" novalidate>
    <fieldset id="slot-ssh" hidden disabled aria-label="SSH 服务器凭据">
      <label>服务器地址<input id="vault-ssh-host" name="host" required placeholder="公网 IPv4 或域名" autocomplete="off" autocapitalize="off" spellcheck="false"></label>
      <label for="vault-ssh-credential" class="secret-label vault-field-spaced">服务器密码或 SSH 私钥</label>
      <div class="secret-field"><input id="vault-ssh-credential" name="password" type="password" required placeholder="输入密码或粘贴完整私钥" autocomplete="off" spellcheck="false" aria-describedby="vault-ssh-key-status"><button type="button" class="pw-toggle" data-toggle-secret="vault-ssh-credential" aria-label="显示密码" aria-pressed="false"><svg class="ico" aria-hidden="true"><use href="#i-eye"/></svg></button></div>
      <span id="vault-ssh-key-status" role="status"></span>
      <div id="vault-ssh-passphrase-wrap" class="passphrase-wrap" hidden><label for="vault-ssh-passphrase">私钥密码<input id="vault-ssh-passphrase" name="passphrase" type="password" autocomplete="off"></label></div>
    </fieldset>
    <fieldset id="slot-tencent_api" hidden disabled aria-label="腾讯云只读 API 密钥">
      <div class="row">
        <label>SecretId<input id="vault-tencent-id" name="secret_id" type="password" required maxlength="256" autocomplete="off" spellcheck="false"></label>
        <label>SecretKey<input id="vault-tencent-key" name="secret_key" type="password" required maxlength="256" autocomplete="off" spellcheck="false"></label>
      </div>
    </fieldset>
    <fieldset id="slot-webshare_isp" hidden disabled aria-label="Webshare 静态住宅代理">
      <label for="vault-isp-proxy" class="secret-label">静态住宅代理串</label>
      <div class="secret-field"><input id="vault-isp-proxy" name="proxy_url" type="password" required placeholder="粘贴 ip:port:user:pass 或代理串" autocomplete="off" spellcheck="false"><button type="button" class="pw-toggle" data-toggle-secret="vault-isp-proxy" aria-label="显示密码" aria-pressed="false"><svg class="ico" aria-hidden="true"><use href="#i-eye"/></svg></button></div>
      <!-- {{VAULT_WEBSHARE_GUIDE}} -->
    </fieldset>
    <fieldset id="slot-panel_auth" hidden disabled aria-label="管理后台密码">
      <label>管理面板地址（可选）<input id="vault-panel-url" name="dashboard_url" type="url" placeholder="https://..." autocomplete="off" autocapitalize="off" spellcheck="false"></label>
      <div class="row vault-field-spaced">
        <label>管理员账号<input id="vault-panel-user" name="username" value="admin" required autocomplete="off" autocapitalize="off" spellcheck="false"></label>
        <label>面板密码<div class="secret-field"><input id="vault-panel-password" name="password" type="password" required autocomplete="off"><button type="button" class="pw-toggle" data-toggle-secret="vault-panel-password" aria-label="显示密码" aria-pressed="false"><svg class="ico" aria-hidden="true"><use href="#i-eye"/></svg></button></div></label>
      </div>
    </fieldset>
    <div class="actions"><button id="vault-submit" type="submit"><svg class="ico" aria-hidden="true"><use href="#i-shield"/></svg><span>安全存入本机内存</span></button><button id="vault-cancel" class="secondary" type="button">取消</button></div>
  </form>
</section>
<section id="vault-done" hidden aria-labelledby="vault-done-title">
  <h1 id="vault-done-title" tabindex="-1"><svg class="ico" aria-hidden="true"><use href="#i-check"/></svg>已存入本机内存</h1>
  <div class="target-card"><div><strong id="vault-handle-out"></strong><span id="vault-summary-out"></span></div></div>
</section>
<p id="vault-status" role="status" aria-live="polite"></p>
</div>
</main><script>/* {{SCRIPT}} */</script></body></html>
`;
