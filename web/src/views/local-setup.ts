export const html: string = `<!doctype html>
<html lang="zh-CN"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><meta name="color-scheme" content="light dark"><link rel="icon" type="image/svg+xml" href="data:image/svg+xml,%3Csvg xmlns='http://www.w3.org/2000/svg' viewBox='0 0 32 32'%3E%3Crect width='32' height='32' rx='8' fill='%23111827'/%3E%3Cpath d='M9 11.5C6.5 11.5 4.8 13.4 4.8 16C4.8 18.6 6.5 20.5 9 20.5C12.8 20.5 15.6 16 16 16C16.4 16 19.2 20.5 23 20.5C25.5 20.5 27.2 18.6 27.2 16C27.2 13.4 25.5 11.5 23 11.5C19.2 11.5 16.4 16 16 16C15.6 16 12.8 11.5 9 11.5Z' fill='none' stroke='%23fff' stroke-width='2.6' stroke-linecap='round' stroke-linejoin='round'/%3E%3C/svg%3E"><title>OwnLine</title><style>/* {{STYLE}} */</style></head>
<body>
<svg class="svg-sprite" width="0" height="0" aria-hidden="true" xmlns="http://www.w3.org/2000/svg">
  <symbol id="i-zap" viewBox="0 0 24 24"><polygon points="13 2 3 14 12 14 11 22 21 10 12 10 13 2"/></symbol>
  <symbol id="i-server" viewBox="0 0 24 24"><rect width="20" height="8" x="2" y="2" rx="2" ry="2"/><rect width="20" height="8" x="2" y="14" rx="2" ry="2"/><line x1="6" x2="6.01" y1="6" y2="6"/><line x1="6" x2="6.01" y1="18" y2="18"/></symbol>
  <symbol id="i-arrow-left" viewBox="0 0 24 24"><path d="m12 19-7-7 7-7"/><path d="M19 12H5"/></symbol>
  <symbol id="i-terminal" viewBox="0 0 24 24"><polyline points="4 17 10 11 4 5"/><line x1="12" x2="20" y1="19" y2="19"/></symbol>
  <symbol id="i-cloud" viewBox="0 0 24 24"><path d="M17.5 19H9a7 7 0 1 1 6.71-9h1.79a4.5 4.5 0 1 1 0 9Z"/></symbol>
  <symbol id="i-shield" viewBox="0 0 24 24"><path d="M20 13c0 5-3.5 7.5-7.66 8.95a1 1 0 0 1-.67-.01C7.5 20.5 4 18 4 13V6a1 1 0 0 1 1-1c2 0 4.5-1.2 6.24-2.72a1.17 1.17 0 0 1 1.52 0C14.5 3.8 17 5 19 5a1 1 0 0 1 1 1z"/></symbol>
  <symbol id="i-check" viewBox="0 0 24 24"><path d="M20 6 9 17l-5-5"/></symbol>
  <symbol id="i-copy" viewBox="0 0 24 24"><rect width="14" height="14" x="8" y="8" rx="2" ry="2"/><path d="M4 16c-1.1 0-2-.9-2-2V4c0-1.1.9-2 2-2h10c1.1 0 2 .9 2 2"/></symbol>
  <symbol id="i-qr" viewBox="0 0 24 24"><rect width="5" height="5" x="3" y="3" rx="1"/><rect width="5" height="5" x="16" y="3" rx="1"/><rect width="5" height="5" x="3" y="16" rx="1"/><path d="M21 16h-3a2 2 0 0 0-2 2v3"/><path d="M21 21v.01"/><path d="M12 7v3a2 2 0 0 1-2 2H7"/><path d="M3 12h.01"/><path d="M12 3h.01"/><path d="M12 16v.01"/><path d="M16 12h1"/><path d="M21 12v.01"/><path d="M12 21v-1"/></symbol>
  <symbol id="i-refresh" viewBox="0 0 24 24"><path d="M3 12a9 9 0 1 0 9-9 9.75 9.75 0 0 0-6.74 2.74L3 8"/><path d="M3 3v5h5"/></symbol>
  <symbol id="i-external-link" viewBox="0 0 24 24"><path d="M15 3h6v6"/><path d="M10 14 21 3"/><path d="M18 13v6a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V8a2 2 0 0 1 2-2h6"/></symbol>
  <symbol id="i-eye" viewBox="0 0 24 24"><path d="M2 12s3-7 10-7 10 7 10 7-3 7-10 7-10-7-10-7Z"/><circle cx="12" cy="12" r="3"/></symbol>
  <symbol id="i-eye-off" viewBox="0 0 24 24"><path d="M9.88 9.88a3 3 0 1 0 4.24 4.24"/><path d="M10.73 5.08A10.43 10.43 0 0 1 12 5c7 0 10 7 10 7a13.16 13.16 0 0 1-1.67 2.68"/><path d="M6.61 6.61A13.526 13.526 0 0 0 2 12s3 7 10 7a9.74 9.74 0 0 0 5.39-1.61"/><line x1="2" x2="22" y1="2" y2="22"/></symbol>
</svg>
<main>
<header>
  <div class="brand-lockup">
    <span class="brand-mark" aria-hidden="true"><svg width="15" height="15" viewBox="0 0 32 32" fill="none"><path d="M9.5 12C7.3 12 5.8 13.7 5.8 16C5.8 18.3 7.3 20 9.5 20C12.8 20 15.6 16 16 16C16.4 16 19.2 20 22.5 20C24.7 20 26.2 18.3 26.2 16C26.2 13.7 24.7 12 22.5 12C19.2 12 16.4 16 16 16C15.6 16 12.8 12 9.5 12Z" stroke="#ffffff" stroke-width="2.6" stroke-linecap="round" stroke-linejoin="round"/></svg></span>
    <strong>OwnLine <small>Evergreen</small></strong>
  </div>
  <span id="header-stage-label" hidden></span>
</header>

<div class="stage-card">
<p id="startup-fallback" class="notice" role="status">页面尚未就绪，请启用 JavaScript 后重新打开安装器。</p>

<section id="experience-preview" class="experience-preview" hidden aria-labelledby="preview-title">
  <h1 id="preview-title">OwnLine</h1>
  <button id="start-setup" type="button"><svg class="ico" aria-hidden="true"><use href="#i-zap"/></svg><span>连接本机</span></button>
  <div class="preview-quiet-links">
    <button id="preview-copy-link" class="text-button" type="button"><svg class="ico" aria-hidden="true"><use href="#i-copy"/></svg><span>复制链接</span></button>
    <button id="preview-qr-link" class="text-button" type="button"><svg class="ico" aria-hidden="true"><use href="#i-qr"/></svg><span>扫码连接</span></button>
    <button id="preview-ai-prompt" class="text-button" type="button"><svg class="ico" aria-hidden="true"><use href="#i-terminal"/></svg><span>复制 AI 提示词</span></button>
  </div>
</section>

<ol id="step-rail" class="step-rail" aria-label="安装步骤" hidden>
  <li id="step-1" data-state="active">1 接入服务器</li>
  <li id="step-2" data-state="pending">2 确认创建</li>
  <li id="step-3" data-state="pending">3 完成启用</li>
</ol>

<div id="connection-intro" hidden>
  <div class="setup-top-row"><h1><svg class="ico" aria-hidden="true"><use href="#i-server"/></svg>接入服务器</h1><button id="back-to-preview" class="text-button" type="button"><svg class="ico" aria-hidden="true"><use href="#i-arrow-left"/></svg><span>返回</span></button></div>
  <p id="setup-context-note" class="setup-context-note" hidden></p>
</div>

<div id="connection-methods" role="group" aria-label="服务器连接方式" hidden>
  <button id="method-ssh" type="button" aria-pressed="true" aria-controls="connection"><svg class="ico" aria-hidden="true"><use href="#i-terminal"/></svg><span>直接填写</span></button>
  <button id="method-cvm" type="button" aria-pressed="false" aria-controls="tencent connection"><svg class="ico" aria-hidden="true"><use href="#i-cloud"/></svg><span>腾讯云 API</span></button>
</div>

<div id="user-ai-strip" class="ai-helper-strip" hidden>
  <pre id="user-ai-prompt" hidden>我已经准备好一台云服务器，正在接入个人加密网络工具 OwnLine。请你一步步指导我（若支持浏览器协助，也可在我的授权下操作）：
1. 如需通过腾讯云子账号自动读取服务器：带我在「腾讯云控制台 -> 访问管理 CAM -> 用户 -> 新建自定义用户」开启编程访问，仅勾选只读权限策略 QcloudLHReadOnlyAccess 与 QcloudCVMReadOnlyAccess，拿到 SecretId 和 SecretKey 后由我本人填回本地页面；
2. 带我在云控制台「防火墙 / 安全组」放行必开端口：SSH（默认 22）、80/TCP（自动签发 HTTPS 证书必需）、8443/TCP、443/TCP 与 443/UDP；
3. 如果我找不到公网 IPv4 地址或忘记了登录密码，带我在实例详情页查看公网 IP，或重置 Ubuntu / Debian 登录密码；
4. 安全原则：请勿要求我在对话窗口发送密码、私钥或 SecretKey 明文。</pre>
  <button id="copy-user-ai-prompt" class="secondary" type="button"><svg class="ico" aria-hidden="true"><use href="#i-copy"/></svg><span>复制提示词发给我的 AI</span></button>
  <span id="user-ai-copy-status" class="field-note" role="status"></span>
</div>

<form id="connection" method="post" hidden novalidate><fieldset id="connection-fields" aria-label="连接信息">
  <label id="server-address">服务器地址<input name="host" required placeholder="公网 IPv4，如 203.0.113.10" autocomplete="off" autocapitalize="off" spellcheck="false"></label>
  <div id="selected-instance" class="target-card" hidden>
    <div><strong id="selected-name"></strong><span id="selected-address"></span></div>
    <button id="change-instance" class="text-button" type="button">更换实例</button>
  </div>
  <label for="ssh-credential" class="secret-label">服务器密码或 SSH 私钥</label>
  <div class="secret-field">
    <input id="ssh-credential" name="password" type="password" required placeholder="输入密码或粘贴整段 SSH 私钥" autocomplete="off" spellcheck="false" aria-describedby="ssh-key-status">
    <button type="button" class="pw-toggle" data-toggle-secret="ssh-credential" aria-label="显示密码" aria-pressed="false"><svg class="ico" aria-hidden="true"><use href="#i-eye"/></svg></button>
  </div>
  <div class="key-status-row"><span id="ssh-key-status" role="status"></span><button id="clear-ssh-key" class="text-button" type="button" hidden>清除私钥</button></div>
  <div id="ssh-passphrase-wrap" class="passphrase-wrap" hidden><label for="ssh-passphrase">私钥密码<input id="ssh-passphrase" name="passphrase" type="password" autocomplete="off"></label></div>
  <button id="check" type="submit">连接</button>
</fieldset></form>

<section id="tencent" hidden aria-label="选择腾讯云实例">
  <form id="tencent-credentials" method="post" novalidate><fieldset id="tencent-fields" aria-label="腾讯云 API 密钥">
    <div class="row">
      <label>SecretId<input id="tencent-secret-id" name="secret_id" type="password" required maxlength="256" autocomplete="off" spellcheck="false" placeholder="只读子账号 SecretId"></label>
      <label>SecretKey<input id="tencent-secret-key" name="secret_key" type="password" required maxlength="256" autocomplete="off" spellcheck="false" placeholder="只读子账号 SecretKey"></label>
    </div>
    <button id="tencent-read" type="submit">读取实例</button>
    <div id="tc-cam-ref" hidden><!-- {{LOCAL_TC_CAM_GUIDE}} --></div>
  </fieldset></form>
  <section id="tencent-results" hidden aria-labelledby="tencent-results-title"><h2 id="tencent-results-title" tabindex="-1">选择实例</h2><ul id="tencent-instances"></ul></section>
  <button id="tencent-retry" class="text-button" type="button" hidden>重新读取</button>
</section>

<section id="fingerprint" hidden aria-labelledby="fingerprint-title">
  <h1 id="fingerprint-title" tabindex="-1"><svg class="ico" aria-hidden="true"><use href="#i-shield"/></svg>首次连接 · 锁定指纹</h1>
  <code id="fingerprint-value" class="target-card"></code>
  <div class="actions"><button id="trust-host" type="button" aria-describedby="fingerprint-value">信任并锁定，继续检查</button><button id="reject-host" class="secondary" type="button">返回修改</button></div>
</section>

<section id="confirmation" hidden aria-labelledby="confirmation-title">
  <h1 id="confirmation-title" tabindex="-1"><svg class="ico" aria-hidden="true"><use href="#i-server"/></svg>确认创建节点</h1>
  <p id="target" class="target-card"></p>
  <p id="install-scope">将部署代理内核与 HTTPS 控制台。</p>
  <div class="actions"><button id="install" type="button" aria-describedby="target install-scope" disabled>确认创建</button><button id="edit-connection" class="secondary" type="button">修改连接</button></div>
</section>

<section id="progress" hidden aria-labelledby="progress-title">
  <h1><svg class="ico spin-ico" aria-hidden="true"><use href="#i-refresh"/></svg><span id="progress-title" tabindex="-1">正在创建节点</span></h1>
  <p id="progress-stage" role="status"></p><p id="progress-time"></p>
  <p id="progress-keep-open">安装期间请保持本机和启动窗口运行。</p>
</section>

<section id="delivery" hidden aria-labelledby="delivery-title">
  <h1 id="delivery-title" tabindex="-1"><svg class="ico" aria-hidden="true"><use href="#i-check"/></svg>节点已创建</h1>
  <div class="delivery-credentials">
    <p>账号 <strong>admin</strong></p>
    <label>初始密码<input id="initial-password" type="password" readonly></label>
    <div class="actions"><button id="reveal" class="text-button" type="button" aria-controls="initial-password" aria-pressed="false">显示密码</button><button id="copy-password" class="text-button" type="button" aria-describedby="copy-password-status">复制密码</button></div>
    <span id="copy-password-status" class="field-note" role="status"></span>
    <p class="field-note">保存初始密码后登录改密，完毕点击页脚「关闭本地服务」。</p>
  </div>
  <a id="dashboard" class="primary-link" target="_blank" rel="noreferrer"><span>打开管理后台</span><svg class="ico" aria-hidden="true"><use href="#i-external-link"/></svg></a>
</section>

<p id="status" role="status" aria-live="polite"></p>
<button id="cancel-check" class="text-button" type="button" hidden>取消检查</button>
<div id="missing-guidance" class="missing-guidance" hidden role="status"></div>
<details id="setup-diagnostics" hidden><summary>查看连接诊断</summary><ol id="setup-events"></ol></details>
<details id="progress-details" hidden><summary id="progress-summary">查看安装记录</summary><ol id="progress-stages"></ol></details>

<section id="ssh-help" aria-label="准备工作与选型参考" hidden>
  <!-- {{LOCAL_NO_SERVER_GUIDE}} -->
  <details id="ssh-help-details"><summary>端口放行清单与本地编程 Agent 任务书（可选）</summary>
    <div class="guide-body">
      <p>使用空白 Ubuntu 22.04+ 或 Debian 12+，放行 SSH（22）、80/TCP、8443/TCP、443/TCP 与 443/UDP。</p>
      <p id="ssh-agent-purpose" class="field-note">可复制任务书交由本地 AI 协助；密码与私钥始终在本机网页填写。</p>
      <div class="actions prompt-copy-actions"><button id="copy-ssh-prompt" class="secondary" type="button" aria-describedby="ssh-agent-purpose ssh-copy-status"><svg class="ico" aria-hidden="true"><use href="#i-copy"/></svg><span>复制 Agent 任务书</span></button><span id="ssh-copy-status" class="field-note" role="status"></span></div>
      <pre id="ssh-prompt" aria-label="Agent 任务书">{{AGENT_BRIEF}}</pre>
      <div class="help-links"><a href="https://github.com/AdgaiWalker/VPN-OwnLine/releases" target="_blank" rel="noopener noreferrer">查看版本发布</a></div>
    </div>
  </details>
</section>
</div>

<footer>
  <div class="footer-left"><button id="check-update" class="text-button" type="button" hidden><svg class="ico" aria-hidden="true"><use href="#i-refresh"/></svg><span>检查更新</span></button><span id="update-status" class="field-note" role="status" hidden></span></div>
  <button id="quit" class="text-button" type="button" title="安装并保存密码后点击此项关闭本机服务并清空内存凭据" hidden>关闭本地服务</button>
</footer></main><script>/* {{SCRIPT}} */</script></body></html>
`;
