export const css: string = `/* Buttons, Segmented Controls & L1 Focal Hero */
.btn { display: inline-flex; align-items: center; justify-content: center; gap: 6px; min-height: 38px; padding: 8px 16px; font: 500 13.5px var(--font); text-decoration: none; cursor: pointer; border-radius: 6px; background: var(--paper-card); color: var(--ink); border: 1px solid var(--line); transition: background-color var(--dur-micro) var(--ease-standard), border-color var(--dur-micro) var(--ease-standard), color var(--dur-micro) var(--ease-standard), transform var(--dur-slow) var(--ease-spring); }
.btn:hover { background: var(--paper-card-secondary); border-color: var(--ink-muted); color: var(--ink); }
.btn:is(:disabled, [aria-disabled="true"]) { opacity: 0.55; cursor: not-allowed; }
.btn:is(:disabled, [aria-disabled="true"]):active { transform: none; }
.btn.primary { background: var(--btn-primary-bg); color: var(--accent-fg); border-color: transparent; }
.btn.primary:hover { background: var(--btn-primary-hover); border-color: transparent; color: var(--accent-fg); }
.btn.tiny { min-height: 32px; padding: 5px 12px; font-size: 12.5px; border-radius: 7px; }
.btn-danger-text { color: var(--red); }
.btn-danger-outline { color: var(--red); border-color: var(--red); }
.btn-block { width: 100%; }
.flex-fill { flex: 1; }
#ssh-connection-fields .other-actions .btn { min-height: 40px; min-width: 96px; }
.site-footer-links button.footer-link-btn { background: transparent; border: none; box-shadow: none; color: var(--ink-muted); font-size: 12.5px; font-weight: 400; padding: 8px 10px; min-height: 40px; line-height: 1.4; }
.site-footer-links button.footer-link-btn:hover { background: transparent; color: var(--ink); }
.seg { display: flex; flex-wrap: wrap; gap: 18px; border-bottom: 1px solid var(--line-light); padding: 0; margin: 4px 0 20px; }
.segbtn { flex: none; display: inline-flex; align-items: center; gap: 6px; padding: 8px 2px 10px; border: none; border-bottom: 2px solid transparent; margin-bottom: -1px; background: transparent; color: var(--ink-muted); font: 500 13.5px var(--font); cursor: pointer; word-break: keep-all; transition: color var(--dur-micro) var(--ease-standard), border-color var(--dur-micro) var(--ease-standard); }
.segbtn:hover { color: var(--ink); }
.segbtn:is(.active, [aria-pressed="true"]) { color: var(--ink); font-weight: 600; border-bottom-color: var(--ink); }

.hero-stage-card { background: transparent; border: 0; box-shadow: none; padding-block: 12px 22px; display: flex; flex-direction: column; align-items: flex-start; text-align: left; }
.hero-stage-top { display: flex; flex-direction: column; align-items: flex-start; justify-content: center; gap: 6px; width: 100%; min-block-size: 56px; }
.hero-stage-top .sub-header { margin-block-end: 6px; }
.unready-pill-box, #client-ready-box { display: flex; flex-direction: column; align-items: flex-start; justify-content: center; gap: 10px; min-height: 52px; width: 100%; }
.unready-copy { min-width: 0; }
.unready-title { font-size: 14px; color: var(--ink); font-weight: 600; }
.apple-hero-bar { display: flex; flex-direction: row; flex-wrap: wrap; align-items: center; gap: 12px 16px; }
.hero-quiet-actions { display: inline-flex; align-items: center; flex-wrap: wrap; gap: 8px; }
.apple-hero-connect, .unready-pill-box .btn.primary { min-height: 46px; height: auto; padding: 9px 24px; border-radius: 999px; font-size: 15px; font-weight: 600; letter-spacing: -0.01em; gap: 9px; cursor: pointer; min-width: 0; }
.apple-hero-title { white-space: nowrap; }
.apple-hero-icon { font-size: 14px; display: inline-flex; align-items: center; flex: none; }
.apple-device-pill { font-size: 12px; font-weight: 500; padding: 2px 8px; border-radius: 999px; background: rgba(255, 255, 255, 0.14); color: var(--accent-fg); margin-inline-start: 2px; white-space: nowrap; }
.apple-hero-copy, .apple-hero-qr { min-height: 38px; padding: 6px 10px; border-radius: 8px; background: transparent; color: var(--ink-muted); border: none; font-size: 13.5px; font-weight: 500; display: inline-flex; align-items: center; justify-content: center; gap: 6px; flex: none; cursor: pointer; transition: color var(--dur-micro) var(--ease-standard), background-color var(--dur-micro) var(--ease-standard), transform var(--dur-slow) var(--ease-spring); }
:is(.apple-hero-copy, .apple-hero-qr):hover { background: var(--paper-card-subtle); color: var(--ink); }
.apple-hero-copy.is-copied { color: var(--green); }
.stage-attention-bar { margin-top: 12px; padding-top: 10px; border-top: 1px solid var(--line-light); width: 100%; }
.copy-fallback-note { margin-top: 6px; color: var(--green); }
.import-status-note { margin: 6px 0 0; }

/* L2 Ops Workspace, Popovers & Quota Strip */
.ops-workspace { width: 100%; padding-top: 4px; border-top: 1px solid var(--line-light); }
:is(#import-note, #unready-note, #update-status-desc, #settings-status, #backup-error, #tc-read-status):empty { display: none; }
.quota-hero-card { anchor-name: --quota-hero-anchor; padding: 16px 0; border-bottom: 1px solid var(--line-light); }
.quota-hero-card:hover { border-color: var(--line); }
.quota-strip-trigger { display: flex; align-items: center; gap: 14px; width: 100%; background: transparent; border: none; padding: 2px 0; cursor: pointer; text-align: left; color: inherit; font: inherit; border-radius: 8px; }
.quota-strip-trigger:hover .quota-strip-label { color: var(--navy); }
.quota-strip-left { display: inline-flex; align-items: center; gap: 8px; flex: none; }
.quota-strip-label { font-size: 13.5px; font-weight: 600; color: var(--ink); transition: color var(--dur-micro) var(--ease-standard); }
.quota-strip-bar { position: relative; flex: 1 1 160px; min-width: 90px; height: 7px; background: var(--paper-card-secondary); border-radius: 999px; overflow: visible; }
.quota-strip-bar i { display: block; width: 100%; height: 100%; background: var(--navy); border-radius: 999px; transform-origin: left center; transform: scaleX(var(--pct, 0)); transition: transform var(--dur-panel) var(--ease-standard), background-color var(--dur-micro) var(--ease-standard); }
:is(.quota-topo-bar, .node-quota-bar, .quota-col-progress .bar) i { display: block; width: 100%; height: 100%; background: var(--navy); border-radius: 999px; transform-origin: left center; transform: scaleX(var(--pct, 0)); transition: transform var(--dur-panel) var(--ease-standard); }
:is(.quota-strip-bar i.is-warn, .quota-topo-bar.warn i, .node-quota-bar i.is-warn, .quota-col-progress .bar.warn i) { background: var(--amber); }
:is(.quota-strip-bar i.is-tripped, .quota-topo-bar.tripped i, .node-quota-bar i.is-tripped, .quota-col-progress .bar.tripped i) { background: var(--red); }
.quota-status-tag { font-size: 11px; padding: 1px 7px; }
.quota-bar-tick { position: absolute; top: -2.5px; bottom: -2.5px; width: 2px; border-radius: 1px; pointer-events: none; transform: translateX(-50%); }
.quota-tick-time { background: var(--ink-muted); opacity: 0.85; }
.quota-tick-breaker { background: var(--amber); opacity: 0.95; }
.quota-strip-usage { font: 400 13px var(--mono); font-variant-numeric: tabular-nums; white-space: nowrap; flex: none; }
.quota-strip-usage b { font-weight: 600; color: var(--ink); }
.quota-strip-chevron { flex: none; color: var(--ink-muted); transition: transform var(--dur-micro) var(--ease-standard), color var(--dur-micro) var(--ease-standard); }
.quota-strip-trigger[aria-expanded="true"] .quota-strip-chevron { transform: rotate(180deg); color: var(--navy); }
.quota-strip-alert { margin-top: 9px; padding-top: 8px; border-top: 1px dashed var(--line-light); font-size: 12.5px; font-weight: 500; font-variant-numeric: tabular-nums; line-height: 1.45; color: var(--ink-muted); }
.quota-inline-runway { display: flex; flex-wrap: wrap; align-items: center; gap: 4px 12px; margin-top: 8px; font-size: 12.5px; color: var(--ink-muted); font-variant-numeric: tabular-nums; }
.quota-inline-runway b { color: var(--ink); font-weight: 600; }
#tc-credential-fields[open] > summary { display: none; }
.quota-strip-alert.is-warn { color: var(--amber); }
.quota-strip-alert.is-bad { color: var(--red); }
.quota-stale-note { margin-top: 10px; padding-top: 8px; border-top: 1px dashed var(--line-light); font-size: 11.5px; color: var(--ink-muted); }

/* Shared Popover Surface (Quota Details + Node Drawer) */
:is(.quota-details-panel, .node-drawer)[popover] {
  display: none; opacity: 0; background: var(--paper-card); color: var(--ink); border: 1px solid var(--line); box-shadow: var(--shadow-popover);
  transition-property: opacity, transform, display, overlay; transition-duration: var(--dur-panel); transition-timing-function: var(--ease-standard); transition-behavior: allow-discrete;
}
.quota-details-panel[popover] { padding: 18px 20px; border-radius: 16px; }
.node-drawer[popover] { padding: 12px 14px; border-radius: 14px; gap: 10px; align-items: center; justify-content: space-between; flex-wrap: wrap; }
:is(.quota-details-panel, .node-drawer)[popover]::backdrop { background-color: rgba(15, 23, 42, 0); transition: background-color var(--dur-panel) var(--ease-standard), display var(--dur-panel) allow-discrete, overlay var(--dur-panel) allow-discrete; }
.quota-details-panel[popover]:is(:popover-open, .is-popover-open) { display: block; opacity: 1; }
.node-drawer[popover]:is(:popover-open, .is-popover-open) { display: flex; opacity: 1; }
.quota-details-panel[popover]:is(:popover-open, .is-popover-open)::backdrop { background-color: rgba(15, 23, 42, 0.14); }
.node-drawer[popover]:is(:popover-open, .is-popover-open)::backdrop { background-color: rgba(15, 23, 42, 0.09); }
@starting-style {
  :is(.quota-details-panel, .node-drawer)[popover]:is(:popover-open, .is-popover-open) { opacity: 0; }
  :is(.quota-details-panel, .node-drawer)[popover]:is(:popover-open, .is-popover-open)::backdrop { background-color: rgba(15, 23, 42, 0); }
}
@media (prefers-color-scheme: dark) {
  :is(.quota-details-panel, .node-drawer)[popover]:is(:popover-open, .is-popover-open)::backdrop { background-color: rgba(0, 0, 0, 0.38); }
}
@media (prefers-reduced-motion: no-preference) {
  :is(.quota-details-panel, .node-drawer)[popover] { transform: translateY(-4px) scale(0.99); }
  :is(.quota-details-panel, .node-drawer)[popover]:is(:popover-open, .is-popover-open) { transform: none; }
  @starting-style { :is(.quota-details-panel, .node-drawer)[popover]:is(:popover-open, .is-popover-open) { transform: translateY(-4px) scale(0.99); } }
}
@supports not selector(:popover-open) { :is(.quota-details-panel, .node-drawer)[popover] { z-index: 60; } .node-drawer[popover]:not(.is-popover-open) { display: none; } }
@supports (position-area: block-end) {
  :is(.quota-details-panel, .node-drawer)[popover] { position: fixed; inset: auto; margin: 6px 0 0; position-area: block-end span-inline-end; position-try-fallbacks: flip-block, flip-inline, flip-block flip-inline; inline-size: min(anchor-size(inline), calc(100vw - 32px)); max-inline-size: calc(100vw - 32px); }
  .quota-details-panel[popover] { position-anchor: --quota-hero-anchor; margin-top: 8px; max-block-size: min(72dvh, 540px); overflow-y: auto; overscroll-behavior: contain; }
}
@supports not (position-area: block-end) {
  :is(.quota-details-panel, .node-drawer)[popover] { position: fixed; inset: auto 16px 16px; margin: 0 auto; inline-size: min(760px, calc(100vw - 32px)); max-block-size: min(72dvh, 540px); overflow-y: auto; overscroll-behavior: contain; }
}

.quota-runway-bar { display: flex; flex-direction: column; gap: 10px; }
.quota-runway-head { display: flex; justify-content: flex-end; align-items: center; gap: 10px; flex-wrap: wrap; }
.quota-runway-metrics { display: grid; grid-template-columns: repeat(3, minmax(0, 1fr)); gap: 10px; }
.quota-runway-item { display: flex; flex-direction: column; gap: 2px; padding: 10px 12px; background: var(--paper-card-subtle); border: 1px solid var(--line-light); border-radius: 10px; min-width: 0; }
.quota-runway-lbl { font-size: 11.5px; font-weight: 500; color: var(--ink-muted); }
.quota-runway-val { color: var(--ink); font: 600 15.5px/1.3 var(--mono); font-variant-numeric: tabular-nums; }
.quota-runway-sub { font-size: 11px; font-variant-numeric: tabular-nums; color: var(--ink-muted); line-height: 1.35; }
.quiet-inline-link { background: transparent; border: none; padding: 3px 6px; font: 500 12.5px var(--font); color: var(--navy); cursor: pointer; display: inline-flex; align-items: center; gap: 5px; border-radius: 6px; transition: color var(--dur-micro) var(--ease-standard), background-color var(--dur-micro) var(--ease-standard); }
.quiet-inline-link:hover { color: var(--navy-hover); background: var(--navy-soft); }

.quota-chart-card { margin-top: 12px; padding: 12px 14px 10px; background: var(--paper-card-subtle); border: 1px solid var(--line-light); border-radius: 10px; }
.quota-chart-head { display: flex; justify-content: space-between; align-items: baseline; gap: 10px; flex-wrap: wrap; margin-bottom: 8px; }
.quota-chart-meta { display: inline-flex; align-items: baseline; gap: 10px; flex-wrap: wrap; }
.quota-chart-budget { font: 400 11.5px var(--mono); font-variant-numeric: tabular-nums; color: var(--ink-muted); }
.quota-chart-title, .quota-topo-title { font-size: 12px; font-weight: 600; color: var(--ink-muted); }
.quota-chart-readout { font: 500 12px var(--mono); font-variant-numeric: tabular-nums; color: var(--ink); }
.quota-chart-wrap { width: 100%; min-height: 0; }
.quota-chart-svg { width: 100%; height: auto; max-height: 92px; display: block; overflow: visible; }
.qbar-baseline { stroke: var(--line); stroke-width: 1; }
.qbar-col { cursor: pointer; outline: none; }
.qbar-hit { transition: fill var(--dur-micro) var(--ease-standard); }
.qbar-col:is(:hover, :focus-visible) .qbar-hit { fill: var(--navy-soft); }
.qbar { fill: var(--navy); opacity: 0.72; transition: opacity var(--dur-micro) var(--ease-standard), fill var(--dur-micro) var(--ease-standard); }
.qbar-today { fill: var(--navy); opacity: 1; }
.qbar-over { fill: var(--amber); opacity: 0.88; }
.qbar-missing { fill: var(--line); opacity: 0.7; }
.qbar-col:is(:hover, :focus-visible) .qbar { opacity: 1; fill: var(--navy-hover); }
.qbar-col:is(:hover, :focus-visible) .qbar-over { opacity: 1; }
.qbar-budget-line { stroke: var(--ink-subtle); stroke-width: 1; stroke-dasharray: 3 3; opacity: 0.72; pointer-events: none; }
.quota-chart-axis { display: flex; justify-content: space-between; align-items: center; margin-top: 6px; font: 400 11px var(--mono); font-variant-numeric: tabular-nums; color: var(--ink-subtle); }
.quota-chart-cold { font-size: 12.5px; color: var(--ink-muted); padding: 4px 0 2px; }
.quota-topology-list { margin-top: 12px; padding-top: 12px; border-top: 1px dashed var(--line-light); display: flex; flex-direction: column; gap: 8px; }
.quota-topo-row { display: grid; grid-template-columns: minmax(118px, 165px) minmax(110px, 1fr) minmax(148px, auto); align-items: center; gap: 8px 14px; font-size: 12.5px; }
.quota-topo-name { display: inline-flex; align-items: center; gap: 6px; font-weight: 500; color: var(--ink); min-width: 0; white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
.quota-topo-role { font-size: 11px; padding: 1px 6px; border-radius: 4px; background: var(--paper-card-secondary); color: var(--ink-muted); flex: none; }
.quota-topo-role.warn { background: rgba(180, 83, 9, 0.12); color: var(--amber); }
.quota-topo-bar { position: relative; height: 6px; background: var(--paper-card-secondary); border-radius: 999px; }
.quota-topo-tick { position: absolute; top: -1.5px; bottom: -1.5px; width: 1.5px; background: var(--amber); transform: translateX(-50%); opacity: 0.9; }
.quota-topo-stat { font: 400 12px var(--mono); font-variant-numeric: tabular-nums; color: var(--ink); white-space: nowrap; text-align: right; }

/* Action Pills, Account & Dialog Sheets */
.icon-btn-round { width: 36px; height: 36px; padding: 0; border-radius: 50%; border: 1px solid var(--line); background: transparent; color: var(--ink); display: inline-flex; align-items: center; justify-content: center; cursor: pointer; flex: none; overflow: hidden; white-space: nowrap; transition: background-color var(--dur-micro) var(--ease-standard), border-color var(--dur-micro) var(--ease-standard), color var(--dur-micro) var(--ease-standard), transform var(--dur-slow) var(--ease-spring); }
.action-pill-btn { width: auto; height: 34px; padding: 0 12px; border-radius: 999px; gap: 5px; font-size: 12.5px; font-weight: 500; color: var(--ink); white-space: nowrap; }
.action-btn-label { line-height: 1; }
.icon-btn-round:hover { background: var(--paper-card-subtle); border-color: var(--ink-muted); color: var(--ink); }

.account-card-header { display: flex; align-items: center; gap: 14px; padding: 12px 14px; background: var(--paper-card-subtle); border: 1px solid var(--line); border-radius: 10px; margin-bottom: 14px; }
.account-avatar-large { width: 42px; height: 42px; border-radius: 50%; background: var(--navy); color: var(--accent-fg); font-size: 19px; font-weight: 700; display: flex; align-items: center; justify-content: center; text-transform: uppercase; flex: none; }
.account-info-group { flex: 1; display: flex; flex-direction: column; gap: 2px; }
.account-name-row { display: flex; align-items: center; gap: 8px; }
.account-username-text { font: 700 15px var(--mono); color: var(--ink); }
.account-role-badge { font-size: 11px; font-weight: 600; padding: 1px 7px; border-radius: 999px; background: rgba(16, 185, 129, 0.12); color: var(--green); border: 1px solid rgba(16, 185, 129, 0.25); }
.password-input-wrap { position: relative; display: flex; align-items: center; width: 100%; }
.password-input-wrap input { width: 100%; padding-inline-end: 38px; }
.pwd-eye-btn { position: absolute; inset-inline-end: 6px; top: 50%; transform: translateY(-50%); background: transparent; border: none; cursor: pointer; color: var(--ink-muted); padding: 5px; display: flex; align-items: center; justify-content: center; border-radius: 4px; transition: color var(--dur-micro) var(--ease-standard); }
.pwd-eye-btn:hover { color: var(--ink); }
.pwd-strength-wrap { margin-top: 6px; }
.pwd-strength-bar { display: flex; gap: 4px; height: 4px; border-radius: 2px; overflow: hidden; margin-top: 6px; }
.pwd-strength-seg { flex: 1; height: 100%; background: var(--line); border-radius: 2px; transition: background-color var(--dur-panel) var(--ease-standard); }
.pwd-strength-meta { display: flex; align-items: center; margin-top: 4px; }
.pwd-strength-text, .pwd-match-text { font-size: 11.5px; }
.pwd-match-text { margin-top: 4px; }
.account-collapse { margin: 12px 0; }
.account-collapse summary { list-style: none; }
.account-collapse summary::-webkit-details-marker { display: none; }
.account-collapse-summary { font-size: 13px; font-weight: 600; color: var(--navy); cursor: pointer; padding: 6px 0; display: flex; align-items: center; gap: 6px; user-select: none; }
.account-collapse .details-arrow { transform: rotate(-90deg); transition: transform var(--dur-micro) var(--ease-standard); }
.account-collapse[open] .details-arrow { transform: rotate(0deg); }
.account-user-field { margin-top: 8px; padding-inline-start: 12px; border-inline-start: 2px solid var(--line-light); }
.label-split { display: flex; justify-content: space-between; align-items: baseline; gap: 6px; }
.success-icon-circle { width: 52px; height: 52px; border-radius: 50%; background: rgba(16, 185, 129, 0.12); display: flex; align-items: center; justify-content: center; margin: 0 auto; border: 2px solid rgba(16, 185, 129, 0.25); }

dialog:modal { overscroll-behavior: contain; }
.sheet, .apple-action-sheet { border: none; padding: 0; background: transparent; max-width: 100vw; max-height: 100vh; }
dialog:is(.sheet, .apple-action-sheet) { opacity: 0; transition-property: opacity, transform, display, overlay; transition-duration: var(--dur-panel); transition-timing-function: var(--ease-standard); transition-behavior: allow-discrete; }
dialog:is(.sheet, .apple-action-sheet)[open]:where(:not([data-closing])) { opacity: 1; }
@starting-style { dialog:is(.sheet, .apple-action-sheet)[open]:where(:not([data-closing])) { opacity: 0; } }
dialog:is(.sheet, .apple-action-sheet)::backdrop { overflow: hidden; overscroll-behavior: contain; background-color: rgba(15, 23, 42, 0); backdrop-filter: blur(4px); -webkit-backdrop-filter: blur(4px); transition: background-color var(--dur-panel) var(--ease-standard), display var(--dur-panel) allow-discrete, overlay var(--dur-panel) allow-discrete; }
dialog:is(.sheet, .apple-action-sheet)[open]:where(:not([data-closing]))::backdrop { background-color: rgba(15, 23, 42, 0.45); }
@starting-style { dialog:is(.sheet, .apple-action-sheet)[open]:where(:not([data-closing]))::backdrop { background-color: rgba(15, 23, 42, 0); } }
@media (prefers-reduced-motion: no-preference) {
  dialog:is(.sheet, .apple-action-sheet) { transform: translateY(6px) scale(0.985); }
  dialog:is(.sheet, .apple-action-sheet)[open]:where(:not([data-closing])) { transform: none; }
  @starting-style { dialog:is(.sheet, .apple-action-sheet)[open]:where(:not([data-closing])) { transform: translateY(6px) scale(0.985); } }
}
.sheet-inner, .apple-sheet-box { width: min(440px, calc(100vw - 32px)); max-height: 85vh; overflow-y: auto; padding: 20px 24px 24px; border-radius: 14px; background: var(--paper-card); border: 1px solid var(--line); box-shadow: var(--shadow-popover); color: var(--ink); position: relative; }
.sheet-inner-narrow { width: min(380px, calc(100vw - 32px)); }
.sheet-inner-md { width: min(410px, calc(100vw - 32px)); }
.sheet-inner h2 { margin: 0 0 10px; font-size: 18px; font-weight: 600; }
.sheet-inner p { margin: 0 0 16px; color: var(--ink-muted); font-size: 13.5px; line-height: 1.5; }
.sheet-inner .btn.btn-danger-text, .apple-sheet-box .btn.btn-danger-text { background: rgba(185, 28, 28, 0.08); color: var(--red); }
.apple-sheet-grabber { width: 36px; height: 4px; border-radius: 999px; background: var(--line); margin: -6px auto 14px; opacity: 0.85; }
@media (min-width: 601px) { .apple-sheet-grabber { display: none; } }
.apple-sheet-header { display: flex; justify-content: space-between; align-items: center; margin-bottom: 16px; padding-bottom: 12px; border-bottom: 1px solid var(--line-light); }
.apple-sheet-title { font-size: 17px; font-weight: 600; color: var(--ink); margin: 0; }
.sheet-title-with-ico { display: inline-flex; align-items: center; gap: 8px; }
.sheet-title-ico { color: var(--navy); }
.apple-sheet-close { width: 34px; height: 34px; border-radius: 50%; border: 0; background: var(--paper-card-secondary); color: var(--ink-muted); cursor: pointer; display: flex; align-items: center; justify-content: center; transition: background-color var(--dur-micro) var(--ease-standard), color var(--dur-micro) var(--ease-standard); }
.apple-sheet-close:hover { background: var(--line); color: var(--ink); }

/* Client Hub, Setup Stage & Dialog Utilities */
.apple-client-list { display: flex; flex-direction: column; gap: 10px; margin-bottom: 16px; }
.apple-client-item { display: flex; flex-direction: column; gap: 6px; }
.apple-client-row { display: flex; align-items: center; gap: 12px; padding: 12px 14px; border-radius: 8px; background: var(--paper-card); border: 1px solid var(--line); text-decoration: none; color: var(--ink); cursor: pointer; transition: background-color var(--dur-micro) var(--ease-standard), border-color var(--dur-micro) var(--ease-standard), transform var(--dur-micro) var(--ease-standard); }
.apple-client-row:hover { background: var(--paper-card-secondary); border-color: var(--navy); transform: translateY(-1px); }
.apple-client-row:active { transform: scale(0.985); }
.apple-client-row.primary { border-color: var(--navy); background: var(--navy-soft); }
.apple-client-icon-wrap { width: 36px; height: 36px; border-radius: 8px; display: flex; align-items: center; justify-content: center; flex: none; overflow: hidden; background: #ffffff; border: 1px solid var(--line); }
.apple-client-icon-wrap img { width: 26px; height: 26px; object-fit: contain; }
.apple-client-meta { flex: 1; min-width: 0; }
.apple-client-name { display: block; font-size: 15px; font-weight: 600; color: var(--ink); }
.apple-client-desc { display: block; font-size: 12px; color: var(--ink-muted); margin-top: 1px; }
.apple-client-action-pill { font-size: 12px; font-weight: 500; padding: 4px 12px; border-radius: 4px; background: var(--paper-card-secondary); color: var(--navy); border: 0; flex: none; }
.apple-client-action-pill.primary { background: var(--btn-primary-bg); color: var(--accent-fg); }
.client-assist-card { background: var(--paper-card-secondary); border: 1px solid var(--line); border-radius: 8px; padding: 10px 12px; margin-top: -2px; }
.assist-status-bar { display: flex; align-items: center; gap: 6px; font-size: 12px; font-weight: 500; color: var(--navy); margin-bottom: 6px; }
.assist-guidance { font-size: 12px; color: var(--ink-muted); }
.assist-prompt { display: block; margin-bottom: 6px; }
.assist-btn-group { display: flex; gap: 8px; flex-wrap: wrap; align-items: center; }
.assist-action-btn { font-size: 11.5px; padding: 3px 8px; border-radius: 5px; background: var(--paper-card); border: 0; color: var(--ink); cursor: pointer; display: inline-flex; align-items: center; gap: 4px; text-decoration: none; }
.assist-action-btn:hover { background: var(--navy-soft); color: var(--navy); }
.apple-id-callout { margin-top: 8px; padding: 8px 10px; background: var(--paper-card); border: 1px solid var(--line); border-radius: 6px; font-size: 12px; line-height: 1.45; }
.apple-id-callout a, .feedback-email-foot a { color: var(--navy); text-decoration: underline; }
.apple-id-text { margin: 0; }
.apple-id-fallback, .clash-ios-help { margin-top: 6px; }
.apple-id-fallback > summary { cursor: pointer; }
.apple-id-fallback-desc { margin: 4px 0 0; }
.hub-secondary-disclosure { margin: 4px 0 10px; border-top: 1px dashed var(--line); padding-top: 10px; }
.hub-secondary-disclosure > summary { list-style: none; cursor: pointer; display: flex; align-items: center; justify-content: center; gap: 6px; font-size: 12.5px; font-weight: 500; color: var(--ink-muted); padding: 6px 8px; border-radius: 6px; user-select: none; transition: color var(--dur-micro) var(--ease-standard), background-color var(--dur-micro) var(--ease-standard); }
:is(.hub-secondary-disclosure > summary, .hub-manual-summary, #domain-settings-box > summary, #view-setup details.inner > summary)::-webkit-details-marker { display: none; }
.hub-secondary-disclosure > summary:hover { color: var(--ink); background: var(--paper-card-secondary); }
.hub-secondary-disclosure[open] > summary { color: var(--ink); margin-bottom: 8px; }
.hub-manual-details { border: none; background: transparent; padding: 0; }
.hub-manual-summary { cursor: pointer; list-style: none; text-align: center; padding: 4px 0; }
.client-help-content { margin-top: 8px; }
.suburl-code { overflow-wrap: anywhere; display: block; padding: 8px 10px; background: var(--paper-card-secondary); border: 1px solid var(--line-light); border-radius: 8px; font: 400 12px var(--mono); cursor: pointer; }
.hub-manual-actions { display: flex; gap: 8px; margin-top: 8px; }

#nodes-section { margin-top: var(--section-gap); }
#nodes-section > .nodes-header { display: flex; align-items: center; justify-content: space-between; flex-wrap: wrap; gap: 8px; padding: 0 2px 12px; font-size: 15.5px; font-weight: 600; letter-spacing: -0.02em; }
#nodes { display: flex; flex-direction: column; border-block: 1px solid var(--line-light); }
.setup-stage-card { max-inline-size: 520px; margin-inline: auto; background: transparent; border: 0; box-shadow: none; padding: 12px 0 32px; }
.setup-stage-header { display: flex; justify-content: space-between; align-items: center; margin-bottom: 22px; padding-bottom: 14px; border-bottom: 1px solid var(--line-light); }
.setup-stage-title { font-size: 22px; font-weight: 600; margin: 0; letter-spacing: -0.025em; display: inline-flex; align-items: center; gap: 8px; }
.setup-seg { max-width: 100%; margin: 0 0 22px; }
.setup-seg .segbtn { display: inline-flex; align-items: center; justify-content: center; white-space: nowrap; gap: 5px; }
.ai-delegate-strip { margin-top: 16px; padding-top: 14px; border-top: 1px solid var(--line-light); display: flex; align-items: center; flex-wrap: wrap; gap: 10px; }
.ai-delegate-actions, .missing-item-actions, .install-task-actions, .delivery-inline-actions, .custom-domain-actions, .fp-confirm-actions, .install-confirm-actions { display: flex; align-items: center; flex-wrap: wrap; gap: 8px 12px; }
.missing-item-guide { margin-top: 14px; padding: 12px 14px; border-inline-start: 2px solid var(--amber); background: var(--paper-card-subtle); font-size: 13px; line-height: 1.55; }
.missing-item-guide b { display: block; font-weight: 600; margin-bottom: 4px; }
.missing-item-actions { margin-top: 8px; }
#view-setup details.inner { border-top: 1px solid var(--line-light); padding: 10px 0 4px; margin-top: 10px; }
#view-setup details.inner > summary { list-style: none; cursor: pointer; display: flex; align-items: center; justify-content: space-between; gap: 8px; font-size: 13.5px; font-weight: 500; color: var(--ink-muted); padding: 4px 0; transition: color var(--dur-micro) var(--ease-standard); }
#view-setup details.inner > summary::after { content: ""; width: 7px; height: 7px; border-right: 1.8px solid currentColor; border-bottom: 1.8px solid currentColor; transform: rotate(45deg); transition: transform var(--dur-micro) var(--ease-standard); margin-inline-end: 4px; flex: none; }
#view-setup details.inner[open] > summary { color: var(--ink); font-weight: 600; }
#view-setup details.inner[open] > summary::after { transform: rotate(-135deg); }
#view-setup details.inner > summary:hover { color: var(--ink); }
details::details-content { overflow: clip; contain: layout; }
details:not([open])::details-content { block-size: 0; }
@media (prefers-reduced-motion: no-preference) { details::details-content { transition: block-size var(--dur-panel) var(--ease-standard), content-visibility var(--dur-panel) allow-discrete, display var(--dur-panel) allow-discrete; } }
.sr-only { position: absolute; width: 1px; height: 1px; padding: 0; margin: -1px; overflow: hidden; clip: rect(0, 0, 0, 0); white-space: nowrap; border: 0; }
.ownline-toast { position: fixed; inset-inline: 0; bottom: 24px; display: flex; justify-content: center; pointer-events: none; z-index: 90; padding-inline: 16px; }
.ownline-toast-pill { padding: 8px 16px; border-radius: 999px; background: var(--ink); color: var(--paper-card); font-size: 13px; font-weight: 500; box-shadow: var(--shadow-popover); opacity: 0; transition: opacity var(--dur-micro) var(--ease-standard), transform var(--dur-micro) var(--ease-standard); }
.ownline-toast-pill.is-visible { opacity: 1; }
@media (prefers-reduced-motion: no-preference) { .ownline-toast-pill { transform: translateY(6px); } .ownline-toast-pill.is-visible { transform: none; } }
@supports not (view-transition-name: none) {
  #view-setup { opacity: 1; transition: opacity var(--dur-panel) var(--ease-standard), transform var(--dur-panel) var(--ease-standard); }
  @starting-style { #view-setup { opacity: 0; } }
  @media (prefers-reduced-motion: no-preference) { #view-setup { transform: none; } @starting-style { #view-setup { transform: translateY(6px); } } }
}

.install-task-banner { margin: 0 0 18px; }
.install-task-msg { margin: 4px 0 10px; }
.delivery-inline-card { margin-top: 10px; padding: 10px 12px; background: var(--paper-card-subtle); border: 1px solid var(--line-light); border-radius: 8px; font-size: 13px; line-height: 1.6; }
.delivery-inline-actions, .install-cmd-actions { margin-top: 8px; display: flex; align-items: center; gap: 8px; flex-wrap: wrap; }
.qr-sheet-header { justify-content: center; position: relative; }
.qr-close-abs { position: absolute; inset-inline-end: 0; top: 0; }
.qr-tip-row { margin-top: 10px; display: flex; align-items: center; justify-content: center; gap: 6px; }
.qr-copy-stack { margin-top: 14px; display: flex; flex-direction: column; gap: 8px; align-items: center; }
.qr-copy-btn { background: var(--paper-card-secondary); }
.qr-sub-url-text { font: 400 11px/1.35 var(--mono); color: var(--ink-muted); word-break: break-all; max-width: 270px; }
.settings-section-block { margin-bottom: 18px; }
.settings-version-head, .update-action-head, .reverse-join-card-head, .install-confirm-row, .autofix-row { display: flex; justify-content: space-between; align-items: center; gap: 8px; flex-wrap: wrap; }
.settings-version-head, .reverse-join-card-head { margin-bottom: 8px; }
.settings-section-lbl { font-size: 13px; font-weight: 600; color: var(--ink); }
.version-mono-tag { font: 400 11.5px var(--mono); font-variant-numeric: tabular-nums; }
.update-info-card { padding: 10px 12px; background: var(--paper-card-subtle); border-radius: 10px; border: 1px solid var(--line-light); display: flex; align-items: center; justify-content: space-between; gap: 10px; }
.update-info-copy { min-width: 0; flex: 1; }
.update-status-title { font-size: 12.5px; font-weight: 600; color: var(--ink); }
.update-status-desc { font-size: 11.5px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.update-action-box { margin-top: 10px; padding: 12px; background: var(--paper-card-secondary); border-radius: 10px; border: 1px solid var(--navy); }
.update-available-title { font-size: 12.5px; font-weight: 600; color: var(--navy); }
.update-changelog { max-height: 80px; overflow-y: auto; font-size: 11.5px; line-height: 1.45; margin: 6px 0 10px; white-space: pre-wrap; }
.update-action-foot, .dialog-footer-actions { display: flex; justify-content: flex-end; gap: 10px; }
.dialog-footer-actions { margin-top: 18px; }
.update-progress-box { margin-top: 10px; padding: 12px; background: var(--paper-card-secondary); border-radius: 10px; border: 1px solid var(--amber); text-align: center; }
.update-progress-title { font-size: 13px; font-weight: 600; color: var(--amber); margin-bottom: 4px; }
.update-progress-desc { font-size: 11.5px; line-height: 1.45; }
.domain-settings-box { margin-bottom: 2px; padding-top: 14px; border-top: 1px solid var(--line-light); }
.domain-settings-summary { list-style: none; font-size: 13px; font-weight: 600; cursor: pointer; display: flex; justify-content: space-between; align-items: center; gap: 8px; padding: 4px 0; }
#domain-settings-box[open] .quiet-toggle-chevron { transform: rotate(180deg); }
.domain-summary-right { display: inline-flex; align-items: center; gap: 6px; }
.domain-mono-tag { font: 400 11px var(--mono); }
.custom-domain-form { display: flex; flex-direction: column; gap: 8px; margin-top: 10px; }
.settings-status-line { margin: 14px 0 0; font-size: 13px; min-height: 1.4em; text-align: center; }
.backup-error-line, .reverse-join-err, .tc-warn-note, .agent-assist-row { margin: 8px 0 0; }
.dialog-success-card { text-align: center; padding: 20px 8px 10px; }
.dialog-success-title { margin: 12px 0 6px; font-size: 17px; font-weight: 600; }
.dialog-success-desc { margin: 0 0 18px; line-height: 1.55; }
.mono-strong { font-family: var(--mono); color: var(--ink); }

.feedback-textarea { resize: vertical; line-height: 1.45; background: var(--paper-card-subtle); }
.feedback-capsule-card { margin-bottom: 16px; background: var(--paper-card-subtle); border-radius: 10px; border: 1px solid var(--line-light); padding: 10px 12px; }
.feedback-diag-trigger { width: 100%; display: flex; justify-content: space-between; align-items: center; gap: 8px; background: transparent; border: none; padding: 0; font: inherit; text-align: left; cursor: pointer; }
.feedback-diag-trigger #feedback-diag-arrow { flex: none; transition: transform var(--dur-micro) var(--ease-standard); }
.feedback-diag-trigger[aria-expanded="true"] #feedback-diag-arrow { transform: rotate(180deg); }
.feedback-diag-left { display: inline-flex; align-items: center; gap: 8px; min-width: 0; }
.capsule-dot-live { width: 7px; height: 7px; border-radius: 50%; background: var(--green); flex: none; }
.feedback-diag-glance { font-size: 12px; font-weight: 500; color: var(--ink); }
.feedback-diag-details { margin-top: 8px; padding-block: 8px; border-top: 1px dashed var(--line); font: 400 11px/1.5 var(--mono); font-variant-numeric: tabular-nums; color: var(--ink-muted); max-height: 110px; overflow-y: auto; white-space: pre-wrap; -webkit-mask-image: linear-gradient(to bottom, transparent 0%, #000 8%, #000 92%, transparent 100%); mask-image: linear-gradient(to bottom, transparent 0%, #000 8%, #000 92%, transparent 100%); }
.feedback-status-line { margin-bottom: 12px; font-size: 12.5px; text-align: center; }
.feedback-action-stack { display: flex; flex-direction: column; gap: 10px; }
.feedback-submit-pill { width: 100%; min-height: 44px; border-radius: 999px; font-size: 14px; font-weight: 600; }
.feedback-fallback-body { display: flex; flex-direction: column; gap: 8px; padding-top: 4px; }
.feedback-fallback-row { display: flex; gap: 8px; margin-bottom: 6px; }
.feedback-email-foot { text-align: center; font-size: 11.5px; color: var(--ink-muted); }
.feedback-done-btn { margin-top: 6px; min-height: 40px; font-weight: 600; }

.tc-field-group, .tc-srv-section, .fp-confirm-box { margin-top: 12px; }
.tc-read-bar { display: flex; gap: 12px; align-items: center; flex-wrap: wrap; margin: 8px 0 12px; }
.tc-cred-grid { display: flex; gap: 10px; flex-wrap: wrap; }
.tc-cred-col { flex: 1 1 200px; min-width: 0; }
.guide-body { margin-top: 8px; line-height: 1.6; }
.guide-body p { margin: 4px 0; }
.guide-list { margin: 0 0 8px; padding-inline-start: 18px; }
.guide-footnote { margin-top: 6px; font-size: 12px; }
.install-cmd-code, .fp-confirm-code { display: block; padding: 8px 10px; background: var(--paper-card-subtle); border: 1px solid var(--line); border-radius: 8px; font: 400 12px var(--mono); word-break: break-all; margin-bottom: 10px; }
#tc-srvlist { display: flex; flex-direction: column; gap: 8px; }
.srvrow { width: 100%; display: flex; align-items: center; justify-content: space-between; gap: 12px; padding: 12px 14px; background: var(--paper-card-subtle); border: 1px solid var(--line); border-radius: 10px; color: var(--ink); font: inherit; text-align: left; cursor: pointer; transition: border-color var(--dur-micro) var(--ease-standard), background-color var(--dur-micro) var(--ease-standard); }
.srvrow:hover { border-color: var(--navy); background: var(--paper-card-secondary); }
.srvrow.sel { border-color: var(--navy); background: var(--navy-soft); }
.srvrow span { display: flex; flex-direction: column; gap: 2px; min-width: 0; }
.srvrow b { font-size: 14px; font-weight: 600; }
.srvrow small { font-size: 12px; color: var(--ink-muted); }
.srvrow .chk { width: 16px; height: 16px; border-radius: 50%; border: 1.5px solid var(--line-input); flex: none; }
.srvrow.sel .chk { border-color: var(--navy); background: var(--navy); }
.tc-active-panel { margin-top: 14px; border-top: 1px solid var(--line-light); padding-top: 14px; }
.reverse-join-bar { display: flex; gap: 10px; flex-wrap: wrap; align-items: center; margin-bottom: 12px; }
.reverse-join-card, .install-confirm-card { margin-top: 14px; padding: 14px 16px; background: var(--paper-card-subtle); border: 1px solid var(--line); border-radius: 12px; }
.reverse-join-lbl, .fp-confirm-title, .install-confirm-title { font-weight: 600; font-size: 14px; color: var(--ink); }
.fp-confirm-title { margin-bottom: 4px; }
.fp-confirm-desc { margin: 0 0 10px; line-height: 1.5; }
.reverse-join-pre { margin: 0; padding: 10px 12px; background: var(--paper-card); border: 1px solid var(--line); border-radius: 8px; font: 400 12px var(--mono); word-break: break-all; white-space: pre-wrap; user-select: all; }
.reverse-join-actions { margin-top: 10px; display: flex; gap: 10px; align-items: center; flex-wrap: wrap; }
.autofix-btn { color: var(--navy); font-weight: 600; }
:is(#reverse-join-countdown, #feedback-char-count, .install-task-msg, .billing-reconcile-result) { font-variant-numeric: tabular-nums; }
:is(.btn, .apple-hero-copy, .apple-hero-qr, .icon-btn-round, .more, .btn-ping, .awakening-btn, .adv-btn, .sbtn):active { transform: scale(0.975); transition: transform var(--dur-fast) ease-out; }
:where(.btn, .apple-hero-copy, .apple-hero-qr, .apple-client-row, .apple-sheet-close, .icon-btn-round, .user-pill-btn, .quiet-nav-btn, .quiet-inline-link, .quota-strip-trigger, .hub-secondary-disclosure > summary, .maintenance-summary):focus-visible { outline: 2px solid var(--navy); outline-offset: 2px; }

@media (max-width: 600px) {
  .hero-stage-card { padding-block: 36px; }
  .quota-hero-card { padding: 14px 0; }
  .quota-details-panel[popover] { padding: 14px; max-block-size: min(82dvh, 560px); }
  .quota-runway-metrics { grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 6px; }
  .quota-runway-item { padding: 7px 10px; }
  .quota-runway-item:first-child { grid-column: 1 / -1; }
  .quota-runway-val { font-size: 14.5px; }
  .quota-strip-trigger { flex-wrap: wrap; row-gap: 8px; }
  .quota-strip-left { order: 1; }
  .quota-strip-usage { order: 2; margin-inline-start: auto; }
  .quota-strip-chevron { order: 3; }
  .quota-strip-bar { order: 4; flex-basis: 100%; }
  .quota-topo-row { grid-template-columns: 1fr auto; gap: 5px 8px; }
  .quota-topo-bar { grid-column: 1 / -1; order: 3; }
  dialog.apple-action-sheet { margin-block-end: 0; margin-inline: auto; inline-size: 100%; max-inline-size: 100vw; }
  dialog.apple-action-sheet > :is(.sheet-inner, .apple-sheet-box) { width: 100%; max-height: 88dvh; border-radius: 20px 20px 0 0; border-bottom: none; padding: 16px 18px calc(22px + env(safe-area-inset-bottom, 0px)); }
}
@media (max-width: 560px) { .setup-stage-card { padding: 8px 0 24px; } .setup-seg { gap: 12px; } }
@media (max-width: 480px) {
  .apple-hero-bar { gap: 16px; }
  .apple-hero-connect, .unready-pill-box .btn.primary { min-height: 48px; padding: 10px 28px; font-size: 15.5px; gap: 8px; }
  .icon-btn-round { width: 38px; height: 38px; }
  .action-pill-btn { min-height: 38px; height: auto; padding: 0 11px; font-size: 12px; }
  .quota-topo-row { display: flex; flex-wrap: wrap; align-items: center; justify-content: space-between; }
  .quota-topo-bar { flex-basis: 100%; order: 3; }
}
@media (max-width: 360px) { .apple-device-pill { display: none; } }
@media (pointer: coarse) { :is(.apple-hero-copy, .apple-hero-qr, .apple-sheet-close, .icon-btn-round, .action-pill-btn, .pwd-eye-btn) { min-width: 44px; min-height: 44px; } }
@media (prefers-reduced-motion: reduce) {
  :is(.btn, .apple-hero-copy, .apple-hero-qr, .icon-btn-round, .apple-client-row, .more, .btn-ping, .awakening-btn, .adv-btn, .sbtn) { transition: background-color var(--dur-micro) var(--ease-standard), border-color var(--dur-micro) var(--ease-standard), color var(--dur-micro) var(--ease-standard); }
  :is(.btn, .apple-hero-copy, .apple-hero-qr, .icon-btn-round, .apple-client-row, .more, .btn-ping, .awakening-btn, .adv-btn, .sbtn):active { transform: none; transition: none; }
}
`;
