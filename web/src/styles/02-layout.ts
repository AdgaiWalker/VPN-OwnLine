export const css: string = `.page { max-inline-size: 960px; margin-inline: auto; min-block-size: calc(100svh - 2 * var(--frame-margin-y)); display: flex; flex-direction: column; }
.svg-sprite { position: absolute; width: 0; height: 0; overflow: hidden; pointer-events: none; }
.sr-only { position: absolute; width: 1px; height: 1px; padding: 0; margin: -1px; overflow: hidden; clip: rect(0, 0, 0, 0); white-space: nowrap; border: 0; }
.ico { width: 15px; height: 15px; vertical-align: -2px; fill: none; stroke: currentColor; stroke-width: 1.75; stroke-linecap: round; stroke-linejoin: round; flex: none; }
.ico-inline { vertical-align: -1px; }
.ico-lead-xs { vertical-align: -1px; margin-inline-end: 3px; }
.ico-lead { vertical-align: -1.5px; margin-inline-end: 4px; }
.ico-lead-md { vertical-align: -2px; margin-inline-end: 6px; }
.text-ok { color: var(--green); }
.text-warn { color: var(--amber); }
.text-bad { color: var(--red); }
.small { font-size: 13px; }
.muted { color: var(--ink-muted); }
.wx-tip-banner { margin: 8px 0 16px; padding: 10px 14px; border-inline-start: 2px solid var(--amber); background: var(--paper-card-subtle); font-size: 13px; line-height: 1.5; }
.wx-tip-head { display: flex; align-items: center; gap: 6px; font-weight: 600; margin-bottom: 2px; }

/* L3 Quiet Borderless Topbar */
header.topbar { display: flex; justify-content: space-between; align-items: center; flex-wrap: wrap; gap: 10px 16px; min-block-size: 52px; padding-block-end: 12px; margin-block-end: 12px; }
.topbar-actions { display: flex; align-items: center; flex-wrap: wrap; justify-content: flex-end; gap: 6px; }
.topbar-icon-btn { position: relative; display: inline-flex; align-items: center; justify-content: center; min-width: 38px; min-height: 38px; padding: 0 8px; background: transparent; border: none; border-radius: 8px; color: var(--ink-muted); cursor: pointer; text-decoration: none; transition: color var(--dur-micro) var(--ease-standard), background-color var(--dur-micro) var(--ease-standard); }
.topbar-icon-btn:hover { color: var(--ink); background: var(--paper-card-subtle); }
.brand { display: inline-flex; align-items: center; gap: 9px; min-height: 40px; text-decoration: none; cursor: pointer; }
.evergreen-icon { width: 24px; height: 24px; border-radius: 6px; background: #111827; display: flex; align-items: center; justify-content: center; flex: none; transition: opacity var(--dur-micro) var(--ease-standard); }
@media (prefers-color-scheme: dark) { .evergreen-icon { background: #1c2433; } }
.brand:hover .evergreen-icon { opacity: 0.85; }
.brand-text-wrap { display: inline-flex; align-items: baseline; gap: 6px; }
.brand-title { font-size: 16px; font-weight: 600; letter-spacing: -0.02em; color: var(--ink); line-height: 1.2; }
.brand-pill, .footer-brand-sub, .user-avatar-badge { display: none; }
.quiet-nav-btn, .user-pill-btn { display: inline-flex; align-items: center; gap: 6px; background: transparent; border: none; padding: 6px 4px; font: 500 13.5px var(--font); color: var(--ink-muted); cursor: pointer; border-radius: 6px; transition: color var(--dur-micro) var(--ease-standard); }
:is(.quiet-nav-btn, .user-pill-btn):hover, .quiet-nav-btn[aria-expanded="true"] { color: var(--ink); }
.user-pill-name { font-size: 13.5px; color: inherit; max-width: 110px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.pill-preview { display: inline-flex; align-items: center; gap: 6px; padding: 5px 4px; border-radius: 999px; font: 500 13px var(--font); font-variant-numeric: tabular-nums; background: transparent; color: var(--ink-muted); border: 1px solid transparent; cursor: pointer; outline: none; transition: color var(--dur-micro) var(--ease-standard), background-color var(--dur-micro) var(--ease-standard), border-color var(--dur-micro) var(--ease-standard); }
.pill-preview:hover { color: var(--ink); }
.pill-preview.ok #status-dot { background: var(--green); }
.pill-preview.warn { padding: 4px 10px; background: rgba(146, 64, 14, 0.08); color: var(--amber); border-color: rgba(146, 64, 14, 0.24); }
.pill-preview.bad { padding: 4px 10px; background: rgba(185, 28, 28, 0.08); color: var(--red); border-color: rgba(185, 28, 28, 0.24); }
.pill-preview #status-dot { width: 6px; height: 6px; border-radius: 50%; display: inline-block; background: currentColor; flex: none; }

/* Main Stage & L2 Form Controls */
.panel-card { flex: 1; display: flex; flex-direction: column; justify-content: flex-start; background: transparent; border: 0; padding: 0; margin-block-end: var(--section-gap); }
.panel-card:has(#ops-workspace[hidden]):has(#view-setup[hidden]) { justify-content: center; }
h1, h2, h3 { margin: 0; font-weight: 600; color: var(--ink); }
h1, .main-title { font-size: clamp(30px, 4.8vw, 42px); letter-spacing: -0.035em; line-height: 1.15; text-wrap: balance; }
h2 { font-size: 19px; letter-spacing: -0.02em; }
.sub-header { display: flex; flex-direction: column; align-items: flex-start; gap: 6px; margin-block-end: 10px; }
.sub-header:not(:has(span:not([hidden]))) { margin-block-end: 0; gap: 0; }
.stage-eyebrow { font-size: 13px; font-weight: 500; color: var(--ink-muted); letter-spacing: 0.01em; }
.sub-status { font-size: 14px; color: var(--ink-muted); font-variant-numeric: tabular-nums; }
.field { margin-bottom: 16px; }
.field:last-child { margin-bottom: 0; }
label { display: block; font-size: 13px; font-weight: 500; color: var(--ink-muted); margin-bottom: 6px; }
:is(input[type="text"], input[type="password"], input[type="number"], textarea, select) { width: 100%; min-height: 44px; padding: 10px 13px; font: 400 14.5px var(--font); color: var(--ink); background: transparent; border: 1px solid var(--line-input); border-radius: 8px; outline: none; transition: border-color var(--dur-micro) var(--ease-standard), background-color var(--dur-micro) var(--ease-standard); }
:is(input, textarea, select):focus { border-color: var(--ink); background: var(--paper-card); }
:is(input:not([type="range"]):user-invalid, input:not([type="range"])[aria-invalid="true"], textarea:user-invalid, textarea[aria-invalid="true"]) { border-color: var(--red); }
:is(input, textarea)::placeholder { color: var(--ink-subtle); }
#other-ip, #other-credential { min-height: 46px; font-size: 15px; }
#other-credential { resize: vertical; }
#ssh-connection-fields .other-actions { display: flex; align-items: center; flex-wrap: wrap; gap: 12px 16px; margin-top: 18px; }

/* L3 Minimal Site Footer */
.site-footer { margin-top: auto; padding-top: 16px; font-size: 12.5px; color: var(--ink-subtle); display: flex; justify-content: space-between; align-items: center; flex-wrap: wrap; gap: 12px; }
.footer-brand { display: inline-flex; align-items: center; gap: 6px; }
.footer-brand-name { font-weight: 500; color: var(--ink-muted); }
.footer-version-tag { font: 400 11.5px var(--mono); color: var(--ink-subtle); font-variant-numeric: tabular-nums; }
.settings-update-dot { position: absolute; top: 7px; inset-inline-end: 7px; width: 6px; height: 6px; border-radius: 50%; background: var(--navy); }
@media (pointer: coarse) { :is(.topbar-icon-btn, button.pill-preview, .quiet-nav-btn, .user-pill-btn) { min-height: 44px; min-width: 44px; } }
@media (max-width: 480px) {
  header.topbar { padding-block-end: 8px; margin-block-end: 8px; }
  .topbar-actions { gap: 4px; }
  .pill-preview { font-size: 12px; max-width: 118px; white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
  .quiet-nav-btn { font-size: 12.5px; }
  :is(.topbar-icon-btn, button.pill-preview, .quiet-nav-btn, .user-pill-btn, .quiet-inline-link, .setup-seg .segbtn, .pwd-eye-btn) { min-height: 40px; min-width: 40px; }
}
`;
