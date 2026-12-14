export const html: string = `<!doctype html>
<html lang="en">
<head>
  <meta charset="utf-8">
  <meta name="viewport" content="width=device-width,initial-scale=1">
  <meta name="color-scheme" content="light dark">
  <meta name="referrer" content="no-referrer">
  <link rel="icon" type="image/svg+xml" href="data:image/svg+xml,%3Csvg xmlns='http://www.w3.org/2000/svg' viewBox='0 0 32 32'%3E%3Crect width='32' height='32' rx='8' fill='%23111827'/%3E%3Cpath d='M9 11.5C6.5 11.5 4.8 13.4 4.8 16C4.8 18.6 6.5 20.5 9 20.5C12.8 20.5 15.6 16 16 16C16.4 16 19.2 20.5 23 20.5C25.5 20.5 27.2 18.6 27.2 16C27.2 13.4 25.5 11.5 23 11.5C19.2 11.5 16.4 16 16 16C15.6 16 12.8 11.5 9 11.5Z' fill='none' stroke='%23fff' stroke-width='2.6' stroke-linecap='round' stroke-linejoin='round'/%3E%3C/svg%3E">
  <title>Account Settings · OwnLine</title>
  <style>
    :root {
      color-scheme: light dark; interpolate-size: allow-keywords;
      --frame-margin-x: clamp(20px, 16vw, 260px); --frame-margin-y: clamp(28px, 5svh, 64px); --section-gap: clamp(28px, 4svh, 44px);
      --paper: #fbfbfa; --canvas-bg: linear-gradient(180deg, #fbfbfa 0%, #fbfbfa 100%); --card-bg: #ffffff; --soft: #f3f3ef; --ink: #111315; --muted: #525866;
      --border: #e4e4df; --border-input: #8b93a1; --navy: #111827;
      --btn-primary-bg: #111827; --btn-primary-hover: #000000; --accent-fg: #ffffff;
      --ok: #166534; --warn: #92400e; --danger: #b91c1c; --danger-bg: #fdf2f2;
      --radius: 8px; --ease-standard: cubic-bezier(0.22, 1, 0.36, 1);
      --ease-spring: linear(0, .2459, .6526, .9468, 1.0764, 1.0915, 1.0585, 1.0219, .9993, .9914, .9921, .9957, .9988, 1.0004, 1);
      --dur-fast: 60ms; --dur-micro: 140ms; --dur-panel: 220ms; --dur-slow: 450ms;
      --mono: ui-monospace, SFMono-Regular, "SF Mono", Menlo, Monaco, Consolas, monospace;
      accent-color: var(--navy);
    }
    @media (prefers-color-scheme: dark) {
      :root {
        --paper: #0b0d10; --canvas-bg: linear-gradient(180deg, #0b0d10 0%, #0b0d10 100%); --card-bg: #12161d; --soft: #181e28; --ink: #f1f3f5; --muted: #98a2b3;
        --border: #202734; --border-input: #4f627d; --navy: #60a5fa;
        --btn-primary-bg: #2563eb; --btn-primary-hover: #1d4ed8;
        --ok: #4ade80; --warn: #fbbf24; --danger: #f87171; --danger-bg: rgba(248, 113, 113, 0.12);
      }
      .evergreen-icon { background: #1c2433; }
    }
    @media (max-width: 640px) { :root { --frame-margin-x: 20px; --frame-margin-y: 20px; --section-gap: 24px; } }
    @media (forced-colors: active) { body { background-image: none; } }
    @media (prefers-reduced-motion: reduce) {
      :root { --dur-fast: 0ms; --dur-micro: 0ms; --dur-panel: 0ms; --dur-slow: 0ms; }
      button.submit-btn, button.submit-btn:active { transition: none; transform: none; }
    }
    * { box-sizing: border-box; }
    [hidden] { display: none !important; }
    .svg-sprite { position: absolute; width: 0; height: 0; overflow: hidden; pointer-events: none; }
    .ico { width: 15px; height: 15px; fill: none; stroke: currentColor; stroke-width: 1.75; stroke-linecap: round; stroke-linejoin: round; flex: none; }
    body {
      margin: 0; padding-block: var(--frame-margin-y); padding-inline: var(--frame-margin-x);
      background-color: var(--paper); background-image: var(--canvas-bg); background-repeat: no-repeat; background-size: 100% 720px; color: var(--ink); overflow-x: clip;
      font: 15.5px/1.6 -apple-system, BlinkMacSystemFont, "Segoe UI", "PingFang SC", "Hiragino Sans GB", "Microsoft YaHei", sans-serif;
      min-height: 100vh; min-block-size: 100svh; -webkit-font-smoothing: antialiased;
    }
    main { max-inline-size: min(100%, 560px); margin-inline: auto; margin-block: clamp(12px, 4svh, 48px); }
    .header-bar { display: flex; justify-content: space-between; align-items: center; gap: 12px; margin-bottom: var(--section-gap); padding-bottom: 12px; }
    .brand { display: inline-flex; align-items: center; gap: 9px; min-width: 0; }
    .evergreen-icon { width: 24px; height: 24px; border-radius: 6px; background: #111827; display: flex; align-items: center; justify-content: center; flex: none; }
    .brand-title { font-weight: 600; font-size: 16px; letter-spacing: -0.02em; }
    .brand-pill { display: none; }
    h1 { display: flex; align-items: center; gap: 10px; font-size: 26px; font-weight: 600; letter-spacing: -0.03em; margin: 0 0 18px; }
    h1 .ico { width: 22px; height: 22px; color: var(--navy); }
    .account-chip { margin-bottom: 20px; padding: 10px 0; border-bottom: 1px solid var(--border); display: flex; justify-content: space-between; align-items: center; font-size: 13.5px; }
    .account-chip-lbl { color: var(--muted); }
    .account-chip-val { font-family: var(--mono); font-variant-numeric: tabular-nums; }
    label { display: flex; justify-content: space-between; align-items: baseline; gap: 6px; margin: 16px 0 6px; font-size: 13px; font-weight: 600; }
    .label-hint { font-weight: 400; font-size: 12px; color: var(--muted); }
    input {
      width: 100%; min-height: 44px; padding: 10px 12px; border: 1px solid var(--border-input); border-radius: var(--radius);
      font: inherit; font-size: 14.5px; background: transparent; color: var(--ink);
      transition: border-color var(--dur-micro) var(--ease-standard), background-color var(--dur-micro) var(--ease-standard);
    }
    input:focus { outline: none; border-color: var(--ink); background: var(--card-bg); }
    :is(input:user-invalid, input[aria-invalid="true"]) { border-color: var(--danger); background-color: var(--danger-bg); }
    .pw-wrap { position: relative; display: flex; align-items: center; }
    .pw-wrap input { padding-inline-end: 46px; }
    .pw-toggle {
      position: absolute; inset-inline-end: 4px; width: 38px; height: 38px; display: inline-flex; align-items: center; justify-content: center;
      background: transparent; border: 0; border-radius: 6px; color: var(--muted); cursor: pointer;
      transition: background-color var(--dur-micro) var(--ease-standard), color var(--dur-micro) var(--ease-standard);
    }
    @media (pointer: coarse) { .pw-toggle { width: 44px; height: 44px; inset-inline-end: 2px; } }
    .pw-toggle:hover { background: var(--soft); color: var(--ink); }
    .user-collapse { margin: 12px 0 4px; }
    .user-collapse > summary { list-style: none; cursor: pointer; display: inline-flex; align-items: center; gap: 6px; min-height: 44px; font-size: 13px; font-weight: 600; color: var(--navy); padding: 6px 0; user-select: none; }
    .user-collapse > summary::-webkit-details-marker { display: none; }
    .user-collapse-arrow { transform: rotate(-90deg); transition: transform var(--dur-micro) var(--ease-standard); }
    .user-collapse[open] .user-collapse-arrow { transform: rotate(0deg); }
    .user-collapse-body { padding-inline-start: 12px; border-inline-start: 2px solid var(--border); margin-top: 6px; }
    .user-collapse-body label { margin-top: 4px; }
    details::details-content { overflow: clip; contain: layout; }
    details:not([open])::details-content { block-size: 0; }
    @media (prefers-reduced-motion: no-preference) {
      details::details-content { transition: block-size var(--dur-panel) var(--ease-standard), content-visibility var(--dur-panel) allow-discrete, display var(--dur-panel) allow-discrete; }
      button.submit-btn:active:not(:disabled) { transform: scale(0.975); transition: transform var(--dur-fast) ease-out; }
    }
    .pwd-strength-wrap { margin-top: 8px; }
    .pwd-strength-bar { display: flex; gap: 4px; height: 4px; border-radius: 2px; overflow: hidden; }
    .pwd-strength-seg { flex: 1; height: 100%; background: var(--border); border-radius: 2px; transition: background-color var(--dur-panel) var(--ease-standard); }
    .pwd-strength-seg.lvl-1 { background: var(--danger); }
    .pwd-strength-seg.lvl-2 { background: var(--warn); }
    .pwd-strength-seg.lvl-3 { background: var(--navy); }
    .pwd-strength-seg.lvl-4 { background: var(--ok); }
    .pwd-meta-note { margin-top: 4px; font-size: 12px; color: var(--muted); }
    .pwd-meta-note.is-ok { color: var(--ok); }
    .pwd-meta-note.is-bad { color: var(--danger); }
    :where(button, a, input, summary):focus-visible { outline: 2px solid var(--navy); outline-offset: 2px; }
    button.submit-btn {
      display: inline-flex; align-items: center; justify-content: center; gap: 8px;
      width: 100%; min-height: 52px; margin-top: 24px; padding: 12px; background: var(--btn-primary-bg); color: var(--accent-fg);
      border: 0; border-radius: 999px; font: inherit; font-size: 15px; font-weight: 600; cursor: pointer;
      transition: background-color var(--dur-micro) var(--ease-standard), transform var(--dur-slow) var(--ease-spring);
    }
    button.submit-btn:hover:not(:disabled) { background: var(--btn-primary-hover); }
    button.submit-btn:disabled { opacity: 0.55; cursor: not-allowed; }
    #status { min-height: 1.5em; margin: 14px 0 0; font-size: 13px; color: var(--danger); text-align: center; }
    #status:empty { display: none; }
    #status.success { color: var(--ok); }
    .back-link { display: inline-flex; align-items: center; justify-content: center; gap: 6px; width: 100%; min-height: 44px; margin-top: 12px; font-size: 13px; color: var(--navy); text-decoration: none; }
    .back-link:hover { text-decoration: underline; }
  </style>
</head>
<body>
<svg class="svg-sprite" aria-hidden="true">
  <symbol id="i-lock" viewBox="0 0 24 24"><rect x="3" y="11" width="18" height="11" rx="2" ry="2"/><path d="M7 11V7a5 5 0 0 1 10 0v4"/></symbol>
  <symbol id="i-user" viewBox="0 0 24 24"><path d="M19 21v-2a4 4 0 0 0-4-4H9a4 4 0 0 0-4 4v2"/><circle cx="12" cy="7" r="4"/></symbol>
  <symbol id="i-chevron-down" viewBox="0 0 24 24"><polyline points="6 9 12 15 18 9"/></symbol>
  <symbol id="i-arrow-left" viewBox="0 0 24 24"><path d="m12 19-7-7 7-7"/><path d="M19 12H5"/></symbol>
  <symbol id="i-eye" viewBox="0 0 24 24"><path d="M2 12s3-7 10-7 10 7 10 7-3 7-10 7-10-7-10-7Z"/><circle cx="12" cy="12" r="3"/></symbol>
  <symbol id="i-eye-off" viewBox="0 0 24 24"><path d="M9.88 9.88a3 3 0 1 0 4.24 4.24"/><path d="M10.73 5.08A10.43 10.43 0 0 1 12 5c7 0 10 7 10 7a13.16 13.16 0 0 1-1.67 2.68"/><path d="M6.61 6.61A13.526 13.526 0 0 0 2 12s3 7 10 7a9.74 9.74 0 0 0 5.39-1.61"/><line x1="2" x2="22" y1="2" y2="22"/></symbol>
</svg>
<main>
  <div class="header-bar">
    <div class="brand">
      <div class="evergreen-icon" aria-hidden="true">
        <svg width="16" height="16" viewBox="0 0 32 32" fill="none">
          <path d="M9 11.5C6.5 11.5 4.8 13.4 4.8 16C4.8 18.6 6.5 20.5 9 20.5C12.8 20.5 15.6 16 16 16C16.4 16 19.2 20.5 23 20.5C25.5 20.5 27.2 18.6 27.2 16C27.2 13.4 25.5 11.5 23 11.5C19.2 11.5 16.4 16 16 16C15.6 16 12.8 11.5 9 11.5Z" stroke="#ffffff" stroke-width="2.6" stroke-linecap="round" stroke-linejoin="round"/>
        </svg>
      </div>
      <span class="brand-title">OwnLine</span>
      <span class="brand-pill">Evergreen</span>
    </div>
  </div>
  <h1><svg class="ico" aria-hidden="true"><use href="#i-lock"/></svg><span id="title">Change Login Credentials</span></h1>
  <div class="account-chip">
    <span class="account-chip-lbl"><svg class="ico" width="14" height="14" aria-hidden="true"><use href="#i-user"/></svg> <span id="lbl-curr-account">Current Account</span></span>
    <strong id="display-username" class="account-chip-val">admin</strong>
  </div>
  <form id="form" novalidate>
    <label for="current"><span id="lbl-current">Current Password</span></label>
    <div class="pw-wrap">
      <input id="current" type="password" autocomplete="current-password" required>
      <button type="button" class="pw-toggle" data-target="current" onclick="togglePw('current', this)" aria-label="Show password">
        <svg class="ico eye-open" width="16" height="16" aria-hidden="true"><use href="#i-eye"/></svg>
        <svg class="ico eye-closed" width="16" height="16" aria-hidden="true" hidden><use href="#i-eye-off"/></svg>
      </button>
    </div>
    <details class="user-collapse" id="user-collapse">
      <summary><svg class="ico user-collapse-arrow" width="13" height="13" aria-hidden="true"><use href="#i-chevron-down"/></svg><span id="lbl-opt-user">Change Login Username</span></summary>
      <div class="user-collapse-body">
        <label for="username"><span id="lbl-username">New Username</span></label>
        <input id="username" type="text" autocomplete="off" autocapitalize="none" spellcheck="false" data-lpignore="true" data-1p-ignore="true" placeholder="留空不修改">
      </div>
    </details>
    <label for="next"><span id="lbl-next">New Password</span></label>
    <div class="pw-wrap">
      <input id="next" type="password" autocomplete="new-password" minlength="12" required placeholder="至少 12 位" oninput="updateStrength(this.value)">
      <button type="button" class="pw-toggle" data-target="next" onclick="togglePw('next', this)" aria-label="Show password">
        <svg class="ico eye-open" width="16" height="16" aria-hidden="true"><use href="#i-eye"/></svg>
        <svg class="ico eye-closed" width="16" height="16" aria-hidden="true" hidden><use href="#i-eye-off"/></svg>
      </button>
    </div>
    <div id="cp-strength-wrap" class="pwd-strength-wrap" hidden>
      <div class="pwd-strength-bar"><div class="pwd-strength-seg" id="cp-seg-1"></div><div class="pwd-strength-seg" id="cp-seg-2"></div><div class="pwd-strength-seg" id="cp-seg-3"></div><div class="pwd-strength-seg" id="cp-seg-4"></div></div>
      <div id="cp-strength-text" class="pwd-meta-note"></div>
    </div>
    <label for="confirm"><span id="lbl-confirm">Confirm New Password</span></label>
    <div class="pw-wrap">
      <input id="confirm" type="password" autocomplete="new-password" minlength="12" required oninput="checkMatch()">
      <button type="button" class="pw-toggle" data-target="confirm" onclick="togglePw('confirm', this)" aria-label="Show password">
        <svg class="ico eye-open" width="16" height="16" aria-hidden="true"><use href="#i-eye"/></svg>
        <svg class="ico eye-closed" width="16" height="16" aria-hidden="true" hidden><use href="#i-eye-off"/></svg>
      </button>
    </div>
    <div id="cp-match-text" class="pwd-meta-note" hidden></div>
    <button id="submit" type="submit" class="submit-btn"><svg class="ico" aria-hidden="true"><use href="#i-lock"/></svg><span id="btn-text">Save Changes</span></button>
    <p id="status" role="status" aria-live="polite"></p>
    <a href="/" class="back-link" id="link-back"><svg class="ico" width="14" height="14" aria-hidden="true"><use href="#i-arrow-left"/></svg><span id="link-back-text">Back to Dashboard</span></a>
  </form>
</main>
<script>
'use strict';
const $ = (id) => document.getElementById(id);
const I18N = {
  en: {
    title: 'Change Login Credentials', lblCurrAccount: 'Current Account', lblCurrent: 'Current Password',
    lblOptUser: 'Change Login Username', lblUser: 'New Username', hintUser: '(leave empty to keep current)',
    placeholderUser: 'Leave empty to keep current', lblNext: 'New Password', hintNext: '(at least 12 characters)',
    lblConfirm: 'Confirm New Password', btnSave: 'Save Changes', backLink: 'Back to Dashboard',
    showPw: 'Show password', hidePw: 'Hide password',
    secReq: 'Please use a secure connection approved by your browser.',
    needCurr: 'Please enter your current password.', shortNext: 'New password must be at least 12 characters.',
    mismatch: 'Passwords must match, and the new password must differ from current.',
    noChange: 'No changes detected. Please provide a new username or new password.',
    saving: 'Saving changes…', saveFailed: 'Save failed. Please check inputs and try again.',
    saved: 'Credentials updated. Please log in with your new credentials.',
    unconfirmed: 'Could not confirm result immediately. Please try logging in with new credentials.',
    strength: ['Strength: Weak', 'Strength: Fair', 'Strength: Good', 'Strength: Strong'],
    matchOk: 'Passwords match', matchBad: 'Passwords do not match',
  },
  zh: {
    title: '修改管理登录凭据', lblCurrAccount: '当前账号', lblCurrent: '当前密码',
    lblOptUser: '修改登录用户名', lblUser: '新用户名', hintUser: '',
    placeholderUser: '留空不修改', lblNext: '新密码', hintNext: '',
    lblConfirm: '再次输入新密码', btnSave: '保存更改', backLink: '返回管理首页',
    showPw: '显示密码', hidePw: '隐藏密码',
    secReq: '请使用浏览器认可的安全连接访问管理网页。',
    needCurr: '请输入当前密码。', shortNext: '新密码至少需要 12 个字符。',
    mismatch: '两次输入的新密码必须一致，且不能与当前密码相同。',
    noChange: '未做任何修改（如需修改请提供新密码或新用户名）',
    saving: '正在保存更改…', saveFailed: '保存失败，请检查输入后重试。',
    saved: '凭据已修改。请使用新凭据重新登录。',
    unconfirmed: '暂时无法确认结果，请尝试使用新凭据重新登录。',
    strength: ['密码强度：弱', '密码强度：一般', '密码强度：良好', '密码强度：极佳'],
    matchOk: '两次输入的密码一致', matchBad: '两次输入的密码不一致',
  },
};
const currentLang = (typeof navigator !== 'undefined' && /^zh\\b/i.test(navigator.language || '')) ? 'zh' : 'en';
const dict = I18N[currentLang] || I18N.en;
let currentUsername = 'admin';

function updatePwToggleLabel(btn, visible) {
  if (!btn) return;
  btn.setAttribute('aria-label', visible ? dict.hidePw : dict.showPw);
  btn.setAttribute('aria-pressed', visible ? 'true' : 'false');
}
function togglePw(id, btn) {
  const input = $(id);
  if (!input) return;
  const visible = input.type === 'password';
  input.type = visible ? 'text' : 'password';
  const open = btn.querySelector('.eye-open'), closed = btn.querySelector('.eye-closed');
  if (open) open.hidden = visible;
  if (closed) closed.hidden = !visible;
  updatePwToggleLabel(btn, visible);
}
function updateStrength(val) {
  const wrap = $('cp-strength-wrap'), txt = $('cp-strength-text');
  if (!wrap || !txt) return;
  if (!val) { wrap.hidden = true; return; }
  wrap.hidden = false;
  let score = (val.length >= 12) + (val.length >= 16) + (/[a-z]/.test(val) && /[A-Z]/.test(val)) + /\\d/.test(val) + /[^a-zA-Z0-9]/.test(val);
  const level = score <= 1 ? 1 : score === 2 ? 2 : score <= 4 ? 3 : 4;
  for (let i = 1; i <= 4; i++) { const seg = $('cp-seg-' + i); if (seg) seg.className = 'pwd-strength-seg' + (i <= level ? ' lvl-' + level : ''); }
  txt.textContent = dict.strength[level - 1];
  checkMatch();
}
function checkMatch() {
  const p1 = $('next').value, p2 = $('confirm').value, el = $('cp-match-text');
  if (!el) return;
  if (!p2) { el.hidden = true; return; }
  el.hidden = false;
  const ok = p1 === p2;
  el.className = 'pwd-meta-note ' + (ok ? 'is-ok' : 'is-bad');
  el.textContent = ok ? dict.matchOk : dict.matchBad;
}
function applyLang() {
  document.documentElement.lang = currentLang === 'zh' ? 'zh-CN' : 'en';
  document.title = currentLang === 'zh' ? '修改管理登录凭据 · OwnLine' : 'Account Settings · OwnLine';
  const map = {
    title: 'title', 'lbl-curr-account': 'lblCurrAccount', 'lbl-current': 'lblCurrent',
    'lbl-opt-user': 'lblOptUser', 'lbl-username': 'lblUser', 'hint-username': 'hintUser',
    'lbl-next': 'lblNext', 'hint-next': 'hintNext', 'lbl-confirm': 'lblConfirm',
    'btn-text': 'btnSave', 'link-back-text': 'backLink',
  };
  for (const [id, key] of Object.entries(map)) if ($(id)) $(id).textContent = dict[key];
  $('username').placeholder = dict.placeholderUser;
  document.querySelectorAll('.pw-toggle').forEach((btn) => {
    const target = $(btn.getAttribute('data-target') || '');
    updatePwToggleLabel(btn, Boolean(target && target.type === 'text'));
  });
}
async function init() {
  applyLang();
  const clearStatus = (ev) => {
    const st = $('status'); if (st) { st.className = ''; st.textContent = ''; }
    if (ev && ev.target && ev.target.getAttribute && ev.target.getAttribute('aria-invalid') === 'true') {
      ev.target.removeAttribute('aria-invalid'); ev.target.removeAttribute('aria-describedby');
    }
  };
  const formEl = $('form');
  if (formEl) { formEl.addEventListener('input', clearStatus); formEl.addEventListener('invalid', clearStatus, true); }
  try {
    const [uRes, sRes] = await Promise.allSettled([fetch('/api/user', { cache: 'no-store' }), fetch('/api/password/state', { cache: 'no-store' })]);
    if (uRes.status === 'fulfilled' && uRes.value.ok) {
      const data = await uRes.value.json();
      if (data.username) { currentUsername = data.username; if ($('display-username')) $('display-username').textContent = data.username; }
    }
    if (sRes.status === 'fulfilled' && sRes.value.ok) {
      const stData = await sRes.value.json();
      if ($('link-back') && stData && stData.required === true) $('link-back').hidden = true;
    }
  } catch (_) {}
}
$('form').addEventListener('submit', async (event) => {
  event.preventDefault();
  const status = $('status'), button = $('submit');
  const markBad = (el, msg) => { if (el) { el.setAttribute('aria-invalid', 'true'); el.setAttribute('aria-describedby', 'status'); el.focus(); } status.textContent = msg; };
  $('form').querySelectorAll('[aria-invalid="true"]').forEach((el) => { el.removeAttribute('aria-invalid'); el.removeAttribute('aria-describedby'); });
  status.className = '';
  if (!window.isSecureContext) { status.textContent = dict.secReq; return; }
  const current = $('current').value, next = $('next').value, confirm = $('confirm').value, username = $('username').value.trim();
  if (!current) { markBad($('current'), dict.needCurr); return; }
  const isChangingUser = username && username !== currentUsername, isChangingPass = !!next;
  if (!isChangingUser && !isChangingPass) { markBad($('next'), dict.noChange); return; }
  if (isChangingPass && next.length < 12) { markBad($('next'), dict.shortNext); return; }
  if (isChangingPass && (next !== confirm || (next === current && !isChangingUser))) { markBad(next !== confirm ? $('confirm') : $('next'), dict.mismatch); return; }
  button.disabled = true;
  status.textContent = dict.saving;
  try {
    const payload = { current };
    if (isChangingPass) { payload.new = next; payload.confirm = confirm; }
    if (isChangingUser) payload.username = username;
    const response = await fetch('/api/password/change', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(payload), cache: 'no-store' });
    const result = await response.json();
    if (!response.ok || !result.ok) { status.textContent = result.error || dict.saveFailed; return; }
    status.className = 'success'; status.textContent = dict.saved;
    $('form').reset(); $('cp-strength-wrap').hidden = true; $('cp-match-text').hidden = true;
    setTimeout(() => window.location.replace('/'), 1500);
  } catch (_) {
    status.textContent = dict.unconfirmed;
  } finally {
    button.disabled = false;
  }
});
init();
</script>
</body>
</html>
`;
