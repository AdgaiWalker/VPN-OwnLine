export const css: string = `:root {
  color-scheme: light dark; interpolate-size: allow-keywords;
  --frame-margin-x: clamp(20px, 16vw, 260px); --frame-margin-y: clamp(28px, 5svh, 64px); --section-gap: clamp(28px, 4svh, 44px);
  --paper: #fbfbfa; --canvas-bg: linear-gradient(180deg, #fbfbfa 0%, #fbfbfa 100%); --surface: #ffffff; --soft: #f3f3ef; --ink: #111315; --muted: #525866; --subtle: #596273;
  --line: #e4e4df; --line-strong: #8b93a1; --accent: #111827; --accent-fill: #111827; --accent-fill-hover: #000000; --accent-fg: #ffffff;
  --ok: #166534; --danger: #b91c1c; --danger-bg: #fdf2f2; --danger-border: #dc2626;
  --ease-standard: cubic-bezier(0.22, 1, 0.36, 1); --ease-swift: cubic-bezier(0.16, 1, 0.3, 1);
  --ease-spring: linear(0, .2459, .6526, .9468, 1.0764, 1.0915, 1.0585, 1.0219, .9993, .9914, .9921, .9957, .9988, 1.0004, 1);
  --dur-fast: 60ms; --dur-snap: 120ms; --dur-micro: 140ms; --dur-base: 200ms; --dur-panel: 220ms; --dur-slow: 450ms;
  --ring-hairline: 1px; accent-color: var(--accent); scrollbar-gutter: stable;
  font: 15.5px/1.6 -apple-system, BlinkMacSystemFont, "Segoe UI", "PingFang SC", "Hiragino Sans GB", "Microsoft YaHei", sans-serif;
  color: var(--ink); background: var(--paper);
}
@media (prefers-color-scheme: dark) {
  :root {
    --paper: #0b0d10; --canvas-bg: linear-gradient(180deg, #0b0d10 0%, #0b0d10 100%); --surface: #12161d; --soft: #181e28; --ink: #f1f3f5; --muted: #98a2b3; --subtle: #8b9bb4;
    --line: #202734; --line-strong: #4f627d; --accent: #60a5fa; --accent-fill: #2563eb; --accent-fill-hover: #1d4ed8; --accent-fg: #ffffff;
    --ok: #4ade80; --danger: #f87171; --danger-bg: rgba(248, 113, 113, 0.12); --danger-border: rgba(248, 113, 113, 0.45);
  }
  .brand-mark { background: #1c2433; }
}
@media (min-resolution: 2dppx), (-webkit-min-device-pixel-ratio: 2) { :root { --ring-hairline: 0.5px; } }
@media (min-resolution: 3dppx), (-webkit-min-device-pixel-ratio: 3) { :root { --ring-hairline: calc(1px / 3); } }
@media (max-width: 640px) { :root { --frame-margin-x: 20px; --frame-margin-y: 20px; --section-gap: 24px; } }
@media (forced-colors: active) { body { background-image: none; } }
@media (prefers-reduced-motion: reduce) {
  :root { --dur-fast: 0ms; --dur-snap: 0ms; --dur-micro: 0ms; --dur-base: 0ms; --dur-panel: 0ms; --dur-slow: 0ms; --ease-spring: var(--ease-swift); }
  :is(button, .primary-link), :is(button, .primary-link):active { transition: none; transform: none; }
}
* { box-sizing: border-box; }
[hidden] { display: none !important; }
.svg-sprite { position: absolute; width: 0; height: 0; overflow: hidden; pointer-events: none; }
body { margin: 0; overflow-x: clip; padding-block: var(--frame-margin-y); padding-inline: var(--frame-margin-x); background-color: var(--paper); background-image: var(--canvas-bg); background-repeat: no-repeat; background-size: 100% 720px; color: var(--ink); min-height: 100vh; min-block-size: 100svh; -webkit-font-smoothing: antialiased; }
main { max-inline-size: min(100%, 760px); min-block-size: calc(100svh - 2 * var(--frame-margin-y)); margin-inline: auto; display: flex; flex-direction: column; }
.ico { width: 15px; height: 15px; stroke: currentColor; stroke-width: 1.75; stroke-linecap: round; stroke-linejoin: round; fill: none; flex: none; vertical-align: -2px; }
h1 .ico { width: 21px; height: 21px; color: var(--accent); vertical-align: -3px; margin-inline-end: 8px; }
@keyframes ownline-spin { to { transform: rotate(360deg); } }
@media (prefers-reduced-motion: no-preference) { .spin-ico { animation: ownline-spin 1.2s linear infinite; } }

header { display: flex; justify-content: space-between; align-items: center; gap: 8px 16px; padding-block-end: 12px; margin-block-end: 12px; }
.brand-lockup { display: inline-flex; align-items: center; gap: 9px; min-inline-size: 0; }
.brand-mark { width: 24px; height: 24px; border-radius: 6px; background: #111827; display: inline-flex; align-items: center; justify-content: center; flex: none; }
header span, small { color: var(--muted); font-size: 13px; }
header strong { display: inline-flex; align-items: baseline; gap: 6px; white-space: nowrap; font-size: 16px; font-weight: 600; letter-spacing: -0.02em; }
header strong small { display: none; }

/* L1 Borderless Pure Stage */
.stage-card { flex: 1; display: flex; flex-direction: column; justify-content: center; background: transparent; border: 0; padding: 16px 0 24px; box-shadow: none; }
.stage-card:has(:is(#connection, #tencent, #confirmation, #progress, #delivery):not([hidden])) { justify-content: flex-start; padding-top: 24px; }
.experience-preview { display: flex; flex-direction: column; align-items: center; text-align: center; padding-block: clamp(48px, 11svh, 96px); }
.experience-preview h1 { font-size: clamp(32px, 5vw, 42px); letter-spacing: -0.035em; line-height: 1.15; margin: 0 0 18px; text-wrap: balance; }
#start-setup { min-block-size: 52px; padding: 10px 36px; border-radius: 999px; font-size: 16px; font-weight: 600; }
.preview-quiet-links { margin-top: 20px; display: flex; align-items: center; justify-content: center; flex-wrap: wrap; gap: 8px 18px; }

h1 { font-size: clamp(24px, 4.2vw, 30px); line-height: 1.2; letter-spacing: -0.03em; margin: 0 0 8px; }
h2 { font-size: 18px; margin: 0 0 12px; }
p { margin: 0 0 14px; color: var(--muted); }
.setup-top-row { display: flex; align-items: baseline; justify-content: space-between; gap: 12px; margin-bottom: 6px; }
.setup-context-note { font-size: 13.5px; color: var(--muted); margin: 0 0 18px; }
a { color: var(--ink); text-underline-offset: 3px; }
a:hover { text-decoration-thickness: 2px; }
fieldset { border: 0; margin: 0; min-inline-size: 0; padding: 0; }
label { display: block; font-size: 13.5px; font-weight: 500; color: var(--muted); }
input { display: block; inline-size: 100%; min-block-size: 46px; border: 1px solid var(--line-strong); border-radius: 8px; padding: 11px 13px; margin-top: 7px; background: transparent; color: var(--ink); font: inherit; font-size: 15px; transition: border-color var(--dur-micro) var(--ease-standard), background-color var(--dur-micro) var(--ease-standard); }
input::placeholder { color: var(--subtle); }
input:focus { border-color: var(--ink); background: var(--surface); outline: none; }
:is(input:user-invalid, input[aria-invalid="true"]) { border-color: var(--danger-border); background-color: var(--danger-bg); }
input:user-valid { border-color: var(--ink); }
.secret-field { position: relative; margin-top: 7px; }
.secret-field input { margin-top: 0; padding-inline-end: 46px; }
.pw-toggle { position: absolute; inset-block: 3px; inset-inline-end: 3px; inline-size: 40px; min-block-size: 40px; padding: 0; border: 0; border-radius: 6px; background: transparent; color: var(--muted); }
.pw-toggle:hover:not(:disabled) { background: var(--soft); color: var(--ink); }
:where(button, a, input, summary):focus-visible { outline: 2px solid var(--accent); outline-offset: 3px; }

button, .primary-link { display: inline-flex; align-items: center; justify-content: center; gap: 8px; min-block-size: 44px; padding: 10px 18px; border: 1px solid transparent; border-radius: 999px; background: var(--accent-fill); color: var(--accent-fg); cursor: pointer; font: inherit; font-size: 14.5px; font-weight: 600; text-decoration: none; transition: background-color var(--dur-micro) var(--ease-standard), border-color var(--dur-micro) var(--ease-standard), color var(--dur-micro) var(--ease-standard), transform var(--dur-slow) var(--ease-spring); }
:is(button, .primary-link):hover:not(:disabled) { background: var(--accent-fill-hover); }
:is(button, .primary-link):active:not(:disabled) { transform: scale(0.975); transition: transform var(--dur-fast) ease-out; }
:is(#connection-methods button, .pw-toggle):active:not(:disabled) { transform: none; }
button:disabled { cursor: default; opacity: .55; }
button.secondary { background: transparent; color: var(--ink); border-color: var(--line-strong); border-radius: 8px; min-block-size: 38px; padding: 7px 14px; font-size: 13.5px; font-weight: 500; }
button.secondary:hover:not(:disabled) { background: var(--soft); border-color: var(--ink); }
button.text-button { justify-content: flex-start; min-block-size: 36px; background: transparent; border-radius: 6px; color: var(--muted); padding: 6px 8px; margin-inline: -4px; text-align: left; font-size: 13.5px; font-weight: 500; }
button.text-button:hover:not(:disabled) { background: transparent; color: var(--ink); }

:is(#experience-preview, #connection-intro, #fingerprint, #confirmation, #progress, #delivery, #vault-card, #vault-done, #ssh-passphrase-wrap, #vault-ssh-passphrase-wrap):not([hidden]) { opacity: 1; transition: opacity var(--dur-panel) var(--ease-standard), transform var(--dur-panel) var(--ease-standard); }
@starting-style { :is(#experience-preview, #fingerprint, #confirmation, #progress, #delivery, #vault-card, #vault-done, #ssh-passphrase-wrap, #vault-ssh-passphrase-wrap):not([hidden]) { opacity: 0; } }
@media (prefers-reduced-motion: no-preference) {
  :is(#experience-preview, #fingerprint, #confirmation, #progress, #delivery, #vault-card, #vault-done, #ssh-passphrase-wrap, #vault-ssh-passphrase-wrap):not([hidden]) { transform: none; }
  @starting-style { :is(#experience-preview, #fingerprint, #confirmation, #progress, #delivery, #vault-card, #vault-done, #ssh-passphrase-wrap, #vault-ssh-passphrase-wrap):not([hidden]) { transform: translateY(4px); } }
}

summary { cursor: pointer; color: var(--muted); font-size: 13.5px; }
summary:hover { color: var(--ink); }
details { font-size: 13.5px; }
details > p { margin: 10px 0; }
details::details-content { overflow: clip; contain: layout; }
details:not([open])::details-content { block-size: 0; }
@media (prefers-reduced-motion: no-preference) { details::details-content { transition: block-size var(--dur-panel) var(--ease-standard), content-visibility var(--dur-panel) allow-discrete, display var(--dur-panel) allow-discrete; } }

.row, .actions, .help-links { display: flex; gap: 10px; flex-wrap: wrap; }
.row label { flex: 1 1 140px; min-inline-size: 0; }
.actions { margin-top: 22px; gap: 12px; }
.help-links { align-items: center; column-gap: 16px; }
.field-note { font-size: 13px; color: var(--muted); }
.notice { background: var(--soft); padding: 12px 14px; border-radius: 8px; color: var(--ink); }
.passphrase-wrap { margin-top: 12px; }
.prompt-copy-actions { margin: 8px 0; align-items: center; }
.vault-field-spaced { margin-top: 14px; }
.vault-context { font-size: 13.5px; color: var(--muted); margin: -2px 0 12px; }
.vault-badge { display: inline-flex; align-items: center; gap: 7px; padding: 4px 0; margin-bottom: 16px; color: var(--muted); font-size: 12.5px; font-weight: 500; }

.step-rail { display: flex; align-items: center; gap: 16px; list-style: none; margin: 0 0 20px; padding: 0; font-size: 12.5px; color: var(--subtle); }
.step-rail li { display: inline-flex; align-items: center; gap: 6px; white-space: nowrap; }
.step-rail li[data-state="active"] { color: var(--ink); font-weight: 600; }
.step-rail li[data-state="done"] { color: var(--ok); font-weight: 500; }

#connection-methods { display: flex; inline-size: 100%; gap: 20px; margin: 0 0 22px; border-bottom: 1px solid var(--line); }
#connection-methods button { flex: none; display: inline-flex; align-items: center; gap: 6px; min-block-size: 38px; padding: 6px 2px 10px; border: 0; border-bottom: 2px solid transparent; margin-bottom: -1px; border-radius: 0; background: transparent; color: var(--muted); font-size: 13.5px; font-weight: 500; }
#connection-methods button[aria-pressed="true"] { border-bottom-color: var(--ink); color: var(--ink); font-weight: 600; }
#connection-methods button:hover:not(:disabled) { color: var(--ink); background: transparent; }

:is(#connection-fields > label + label, #connection-fields > .secret-label, #connection-fields .target-card + label, #connection-fields .target-card + .secret-label) { margin-top: 16px; }
.key-status-row { display: flex; align-items: center; gap: 10px; margin-top: 6px; }
.key-status-row:has(#ssh-key-status:empty) #ssh-key-status { display: none; }
#ssh-key-status:not(:empty) { color: var(--ink); font-size: 13px; font-weight: 500; }
#check, #tencent-read { display: flex; margin-top: 22px; inline-size: 100%; min-block-size: 48px; border-radius: 999px; }

.ai-helper-strip { display: flex; align-items: center; flex-wrap: wrap; gap: 10px; margin: 0 0 18px; }
.missing-guidance { margin-top: 14px; padding: 12px 14px; border-inline-start: 2px solid var(--ink); background: var(--soft); font-size: 13px; color: var(--ink); line-height: 1.55; }
.missing-guidance strong { display: block; margin-bottom: 3px; }
.missing-guidance .actions { margin-top: 8px; }

#tencent-results { margin-bottom: 8px; }
#tencent-instances, #progress-stages, #setup-events { padding-inline-start: 20px; color: var(--muted); }
#tencent-instances { list-style: none; padding: 0; margin: 0; max-block-size: 22rem; overflow: auto; }
#tencent-instances li + li { margin-top: 8px; }
#tencent-instances button, .target-card { overflow-wrap: anywhere; background: transparent; border: 1px solid var(--line); border-radius: 8px; color: var(--ink); padding: 12px 14px; }
#tencent-instances button { display: block; inline-size: 100%; text-align: left; font-weight: 500; font-variant-numeric: tabular-nums; }
#tencent-instances button:hover:not(:disabled) { background: var(--soft); }
.target-card { display: flex; align-items: center; justify-content: space-between; gap: 12px; }
.target-card div { min-inline-size: 0; }
.target-card .text-button { border: 0; }
#selected-address { display: block; color: var(--muted); font-size: 13px; font-variant-numeric: tabular-nums; }
#change-instance, #quit { flex: none; }
#progress-stage { font-weight: 600; color: var(--ink); }
:is(#progress-time, #target, #progress-stages li, #setup-events li) { font-variant-numeric: tabular-nums; }
#progress-stages li, #setup-events li { padding-block: 4px; }
#progress-stages [data-state="running"] { color: var(--ink); font-weight: 600; }
#progress-stages [data-state="attention"] { color: var(--danger); font-weight: 600; }
#progress-details, #setup-diagnostics { margin-top: 12px; }
#status, #vault-status { white-space: pre-wrap; margin: 14px 0 0; font-size: 13.5px; }
:is(#status, #vault-status, #progress-time, #progress-stage, #ssh-copy-status, #user-ai-copy-status, #tc-ai-copy-status):empty { display: none; margin: 0; }
:is(#status, #vault-status)[data-kind="error"] { border-inline-start: 2px solid var(--danger); padding: 10px 12px; color: var(--danger); background: var(--danger-bg); }
#vault-card fieldset > label + label { margin-top: 14px; }
#vault-ssh-key-status:not(:empty) { display: block; margin-top: 6px; color: var(--ink); font-size: 13px; }
#vault-handle-out { font-family: ui-monospace, SFMono-Regular, Menlo, monospace; }

#ssh-help { margin-top: 18px; border-top: 1px solid var(--line); padding-top: 12px; font-size: 13.5px; }
#ssh-help-details { margin-top: 6px; }
:is(#ssh-help-details, .guide-disclosure) summary { padding: 6px 0; font-weight: 500; }
.guide-disclosure { margin-top: 4px; }
.guide-body { background: var(--soft); border-radius: 8px; padding: 12px 14px; margin-top: 6px; color: var(--muted); }
.guide-body p { margin: 8px 0; overflow-wrap: anywhere; }
.guide-body p:first-child { margin-top: 0; }
.guide-body p:last-child { margin-bottom: 0; }
.guide-list { margin: 0 0 10px; padding-inline-start: 18px; }
.guide-list li { padding-block: 3px; overflow-wrap: anywhere; }
.guide-body code { display: inline-block; margin: 2px 4px 2px 0; padding: 2px 6px; border-radius: 4px; background: var(--surface); border: 1px solid var(--line); color: var(--ink); font-size: 12px; }
#ssh-prompt { white-space: pre-wrap; overflow-wrap: anywhere; background: var(--surface); border: 1px solid var(--line); border-radius: 8px; padding: 12px; font: 12px/1.5 ui-monospace, SFMono-Regular, Menlo, monospace; color: var(--ink); }
.delivery-credentials { border-block: 1px solid var(--line); margin: 18px 0; padding: 14px 0 8px; }
.delivery-credentials input { max-inline-size: 25rem; }

footer { margin-top: auto; padding-top: 16px; display: flex; justify-content: space-between; align-items: center; gap: 8px 12px; flex-wrap: wrap; }
footer:has(#quit[hidden]) { display: none; }
.footer-left { display: flex; align-items: center; gap: 10px; flex-wrap: wrap; min-inline-size: 0; }
#check-update, #quit { color: var(--muted); font-weight: 400; font-size: 12.5px; }
:is(#check-update, #quit):hover:not(:disabled) { color: var(--ink); }
#update-status:not(:empty) { color: var(--muted); font-size: 12.5px; }

@media (pointer: coarse) { :is(.pw-toggle, button.text-button, summary) { min-inline-size: 44px; min-block-size: 44px; } }
@media (max-width: 480px) { .row label { flex-basis: 100%; } .actions { flex-direction: column; } .actions :is(button, .primary-link) { inline-size: 100%; } }
`;
