export const css: string = `/* L2 Node Rows, Advisories & Ping Pills */
.node { position: relative; display: flex; flex-direction: column; align-items: stretch; min-height: 64px; padding: 16px 4px; background: transparent; border-bottom: 1px solid var(--line-light); transition: background-color var(--dur-micro) var(--ease-standard); }
.node::after { content: ""; position: absolute; inset: 4px; border-radius: 12px; border: 2px solid var(--amber); opacity: 0; pointer-events: none; transition: opacity var(--dur-panel) var(--ease-standard); }
.node.is-issue-focus::after { opacity: 1; }
.node:last-child { border-bottom: none; }
.node:is(:hover, .active) { background: var(--paper-card-subtle); }
.node-main { display: flex; align-items: flex-start; gap: 16px; width: 100%; cursor: pointer; }
.node-main .dot { margin-top: 6px; }
.node-main .more { margin-top: -2px; }
.drawer-group { display: inline-flex; align-items: center; gap: 8px; flex-wrap: wrap; }
.drawer-group .btn.tiny.active, .node-drawer .btn.tiny.active { background: var(--navy-soft); border: 0; color: var(--navy); font-weight: 600; }

.dot { width: 8px; height: 8px; border-radius: 50%; background: var(--line); flex: none; transition: background-color var(--dur-panel) var(--ease-standard); }
.dot.ok { background: var(--green); }
.dot.bad { background: var(--red); }
.nmeta { flex: 1; min-width: 0; }
.nmeta b { display: flex; align-items: center; flex-wrap: wrap; gap: 8px; font-size: 15.5px; font-weight: 600; color: var(--ink); letter-spacing: -0.02em; }
.nmeta small { display: block; color: var(--ink-muted); font-size: 13px; font-variant-numeric: tabular-nums; margin-top: 5px; line-height: 1.5; }
.adv { margin-top: 12px; font-size: 13px; line-height: 1.5; }
.adv.error { display: flex; align-items: center; justify-content: space-between; gap: 12px; flex-wrap: wrap; padding: 11px 14px; border-radius: 10px; background: rgba(180, 83, 9, 0.05); border: 1px solid rgba(180, 83, 9, 0.22); border-inline-start: 3px solid var(--amber); color: var(--ink); }
@media (prefers-color-scheme: dark) { .adv.error { background: rgba(251, 191, 36, 0.07); border-color: rgba(251, 191, 36, 0.24); } }
.adv-text { flex: 1 1 150px; min-width: 0; }
.adv-title { font-weight: 600; display: flex; align-items: center; gap: 5px; font-size: 13px; color: var(--amber); }
.adv.error span { display: block; margin-top: 2px; color: var(--ink-muted); font-size: 12px; }
.adv-actions { display: inline-flex; align-items: center; gap: 6px; flex-wrap: wrap; }
.adv-btn { display: inline-flex; align-items: center; gap: 4px; padding: 3px 8px; font-size: 11.5px; font-weight: 500; border-radius: 5px; border: 0; background: var(--paper-card); color: var(--ink); cursor: pointer; text-decoration: none; line-height: 1.4; transition: background-color var(--dur-micro) var(--ease-standard), color var(--dur-micro) var(--ease-standard), transform var(--dur-slow) var(--ease-spring); }
.adv-btn:hover { background: var(--paper-card-secondary); color: var(--navy); }
.adv-btn.primary { background: var(--btn-primary-bg); color: var(--accent-fg); }
.adv-btn.primary:hover { background: var(--btn-primary-hover); color: var(--accent-fg); }

.relay-pipeline { display: inline-flex; align-items: center; gap: 6px; font-size: 12.5px; color: var(--ink-muted); padding: 2px 0; margin-top: 2px; flex-wrap: wrap; }
.relay-tail { display: inline-flex; align-items: center; gap: 6px; flex-wrap: wrap; font-variant-numeric: tabular-nums; }
.relay-tail::before { content: "·"; color: var(--ink-subtle); }
.pipeline-hop { display: inline-flex; align-items: center; gap: 4px; font-weight: 500; color: var(--ink); }
.pipeline-hop b { font-weight: 600; }
.pipeline-arrow { display: inline-flex; align-items: center; gap: 3px; color: var(--ink-subtle); font-size: 11px; padding: 1px 6px; border-radius: 4px; background: var(--paper-card-secondary); border: 1px solid var(--line-light); }
.node-quota-row { margin-top: 8px; display: flex; align-items: center; flex-wrap: wrap; gap: 10px; font-size: 12.5px; color: var(--ink-muted); }
.node-quota-bar { flex: 0 0 112px; height: 6px; background: var(--paper-card-secondary); border-radius: 999px; overflow: hidden; }
.node-quota-text { font: 400 11.5px var(--mono); font-variant-numeric: tabular-nums; white-space: nowrap; }
.node-quota-text strong { font-weight: 600; color: var(--ink); }

.tag { display: inline-flex; align-items: center; font-size: 12px; font-weight: 500; font-variant-numeric: tabular-nums; padding: 3px 9px; border-radius: 6px; background: var(--paper-card-secondary); color: var(--ink-muted); border: 1px solid var(--line-light); }
.tag.ok { background: rgba(46, 125, 50, 0.08); color: var(--green); border-color: rgba(46, 125, 50, 0.22); }
.tag.warn { background: rgba(180, 83, 9, 0.08); color: var(--amber); border-color: rgba(180, 83, 9, 0.22); }
.tag.bad { background: rgba(194, 65, 12, 0.08); color: var(--red); border-color: rgba(194, 65, 12, 0.22); }
.tag-clickable { cursor: pointer; }
.tag-clickable:hover { border-color: var(--navy); }
.tag-inline { margin-inline-start: 4px; }
.tag-compact { font-size: 11px; padding: 2px 7px; }

.more, .btn-ping { display: inline-flex; align-items: center; justify-content: center; width: 36px; height: 36px; flex: none; padding: 0; color: var(--ink-muted); cursor: pointer; transition: background-color var(--dur-micro) var(--ease-standard), border-color var(--dur-micro) var(--ease-standard), color var(--dur-micro) var(--ease-standard), transform var(--dur-slow) var(--ease-spring); }
.more { border-radius: 8px; border: 1px solid transparent; background: transparent; }
.more:hover { background: var(--paper-card-secondary); color: var(--ink); border-color: var(--line); }
.btn-ping { border-radius: 50%; font-size: 12px; background: var(--paper-card); border: 1px solid var(--line); }
.btn-ping:hover { background: var(--paper-card-secondary); border-color: var(--ink-muted); color: var(--navy); }
.btn-ping.action-pill-btn { width: auto; height: 34px; padding: 0 12px; border-radius: 999px; gap: 5px; font-size: 12.5px; font-weight: 500; color: var(--ink); white-space: nowrap; }
.node-chevron, .quiet-toggle-chevron { transition: transform var(--dur-micro) var(--ease-standard), color var(--dur-micro) var(--ease-standard); color: var(--ink-muted); }
.node.active .node-chevron { transform: rotate(180deg); color: var(--navy); }

@keyframes spin { 100% { transform: rotate(360deg); } }
@keyframes pulse-probing { 0% { opacity: 0.6; } 100% { opacity: 1; } }
@keyframes awakeningSlideDown { from { opacity: 0; transform: translateY(-4px); } to { opacity: 1; transform: translateY(0); } }
@media (prefers-reduced-motion: no-preference) {
  .btn-ping.refreshing svg, .adv-btn.refreshing svg, .btn[aria-busy="true"] svg { animation: spin 720ms linear infinite; }
  .ping-pill.probing { animation: pulse-probing 1.2s ease-in-out infinite alternate; }
  .awakening-container { animation: awakeningSlideDown var(--dur-panel) var(--ease-standard); }
}
.ping-pill { display: inline-block; font: 600 11.5px var(--mono); font-variant-numeric: tabular-nums; padding: 1px 6px; border-radius: 4px; }
.ping-pill.local-ping { margin-inline-end: 4px; }
.ping-pill.probing { color: var(--navy); background: var(--navy-soft); border: 1px dashed var(--navy); }
.ping-pill.fast { color: var(--green); background: rgba(46, 125, 50, 0.08); border: 1px solid rgba(46, 125, 50, 0.2); }
.ping-pill.medium { color: var(--amber); background: rgba(180, 83, 9, 0.08); border: 1px solid rgba(180, 83, 9, 0.2); }
.ping-pill.slow { color: var(--red); background: rgba(194, 65, 12, 0.08); border: 1px solid rgba(194, 65, 12, 0.2); }

/* L3 Maintenance Band, Logs & Quota Table */
.maintenance-band { margin-top: var(--section-gap); margin-bottom: 8px; border-block: 1px solid var(--line-light); }
.maintenance-row { border-top: 1px solid var(--line-light); padding: 12px 2px; transition: background-color var(--dur-micro) var(--ease-standard); }
.maintenance-row:first-child { border-top: none; }
.maintenance-row:hover { background: var(--paper-card-subtle); }
.maintenance-row[open]:hover { background: transparent; }
.maintenance-summary { list-style: none; cursor: pointer; display: flex; align-items: center; justify-content: space-between; gap: 10px; min-height: 40px; font-size: 13.5px; font-weight: 500; color: var(--ink-muted); padding: 4px 0; transition: color var(--dur-micro) var(--ease-standard); }
.maintenance-label { display: inline-flex; align-items: center; gap: 8px; }
.maintenance-summary::-webkit-details-marker { display: none; }
.maintenance-summary:hover { color: var(--ink); }
.maintenance-row[open] > .maintenance-summary { color: var(--ink); font-weight: 600; margin-bottom: 12px; }
.maintenance-row[open] > .maintenance-summary .quiet-toggle-chevron { transform: rotate(180deg); }
.backup-drawer { display: flex; align-items: center; justify-content: space-between; margin: 12px 0 2px; padding: 12px 16px; background: var(--paper-card-subtle); border: 1px solid var(--line-light); border-radius: 12px; flex-wrap: wrap; gap: 10px 14px; opacity: 1; transform: none; transition: opacity var(--dur-panel) var(--ease-standard), transform var(--dur-panel) var(--ease-standard); }
@starting-style { .backup-drawer:not([hidden]) { opacity: 0; transform: translateY(-4px); } }
.backup-drawer:has(#backup-note:empty) { justify-content: flex-start; }
:is(#backup-note, .billing-reconcile-result):empty { display: none; }
.backup-btn-group, .log-head-actions { display: flex; gap: 8px; align-items: center; flex-wrap: wrap; }

#quota-list-container { margin-top: 20px; }
.quota-heading { font-size: 13px; font-weight: 600; color: var(--ink-muted); text-transform: uppercase; letter-spacing: 0.04em; margin: 24px 0 10px 2px; }
.quota-list-head { display: flex; justify-content: space-between; align-items: baseline; margin: 18px 0 10px; }
.quota-list-head .quota-heading { margin: 0; }
.quota-table-head, .quota-table-row { display: grid; grid-template-columns: minmax(140px, 1.2fr) minmax(140px, 1.6fr) minmax(120px, 1fr); gap: 12px; }
.quota-table-head { font-size: 12px; font-weight: 600; color: var(--ink-muted); text-transform: uppercase; letter-spacing: 0.04em; padding: 0 16px 8px; }
.quota-table-body { border-top: 1px solid var(--line-light); overflow: hidden; }
.quota-table-row { align-items: center; padding: 12px 0; border-bottom: 1px solid var(--line-light); font-size: 13.5px; }
.quota-table-row:last-child { border-bottom: none; }
.quota-col-name { display: flex; align-items: center; gap: 8px; font-weight: 500; color: var(--ink); }
.q-dot { width: 7px; height: 7px; border-radius: 50%; background: var(--green); flex: none; }
.q-dot.warn { background: var(--amber); }
.q-dot.tripped { background: var(--red); }
.quota-col-progress { display: flex; align-items: center; }
.quota-col-progress .bar { flex: 1; height: 6px; background: var(--paper-card-secondary); border-radius: 999px; overflow: hidden; }
.quota-col-stat, .quota-col-right { text-align: right; }
.quota-col-stat { color: var(--ink-muted); font: 500 12.5px var(--mono); font-variant-numeric: tabular-nums; }
.quota-ops-grid { display: grid; grid-template-columns: repeat(auto-fit, minmax(260px, 1fr)); gap: 12px; margin-top: 4px; }
.quota-ops-card { padding: 14px 16px; background: var(--paper-card-subtle); border-radius: 12px; border: 1px solid var(--line-light); }
.quota-inline-form { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; }
.quota-ops-label, .quota-ops-title { flex-basis: 100%; font-size: 12.5px; font-weight: 600; color: var(--ink); margin: 0 0 6px; }
.quota-ops-card input.quota-threshold-input { width: 78px; padding: 6px 8px; }
.quota-ops-card input.billing-gb-input { width: 132px; padding: 6px 8px; }
.quota-ops-card input.billing-day-input { width: 112px; padding: 6px 8px; }
.billing-reconcile-result { margin-top: 8px; }

#section-logs[open] > .maintenance-log-body { background: var(--paper-card-subtle); border: 1px solid var(--line-light); border-radius: 12px; padding: 16px 18px; }
.log-section-head { display: flex; justify-content: space-between; align-items: center; flex-wrap: wrap; gap: 10px 12px; margin-bottom: 12px; }
.log-head-end { justify-content: flex-end; }
.logbox, #log-list { color: var(--ink); font-size: 13px; max-height: 260px; overflow-y: auto; line-height: 1.55; padding-block: 10px; -webkit-mask-image: linear-gradient(to bottom, transparent 0%, #000 7%, #000 93%, transparent 100%); mask-image: linear-gradient(to bottom, transparent 0%, #000 7%, #000 93%, transparent 100%); }
.log-row { display: grid; grid-template-columns: 140px 1fr 64px; gap: 12px; align-items: center; padding: 9px 0; border-bottom: 1px solid var(--line-light); font-size: 13px; }
.log-time { color: var(--ink-muted); font: 400 12px var(--mono); font-variant-numeric: tabular-nums; }
.log-msg { display: flex; align-items: center; gap: 9px; overflow-wrap: anywhere; }
.log-dot { width: 6px; height: 6px; border-radius: 50%; flex: none; }
.log-dot-ok { background: var(--green); }
.log-dot-warn { background: var(--amber); }
.log-dot-bad { background: var(--red); }
.log-tag-col { text-align: right; }
.log-tag { display: inline-block; padding: 1px 6px; border-radius: 4px; font: 400 11px var(--mono); border: 1px solid var(--line); }
.log-tag-info { background: var(--navy-soft); color: var(--navy); border-color: rgba(27, 54, 93, 0.2); }
.log-tag-warn { background: rgba(180, 83, 9, 0.08); color: var(--amber); border-color: rgba(180, 83, 9, 0.2); }
.log-tag-err { background: rgba(194, 65, 12, 0.08); color: var(--red); border-color: rgba(194, 65, 12, 0.2); }
.logs-empty-state { padding: 14px 0; }
.health-loading { padding: 8px 0; }
.health-summary { margin: 10px 0 6px; font-weight: 600; }
.health-summary.is-ok { color: var(--green); }
.health-summary.is-bad { color: var(--red); }
.hitem { padding: 10px 0; border-bottom: 1px solid var(--line-light); font-size: 13.5px; }
.hitem:last-child { border-bottom: 0; }
.hitem.ok b { color: var(--green); font-weight: 500; }
.hitem.bad b { color: var(--red); font-weight: 500; }
.hitem i { display: block; margin-top: 3px; color: var(--ink-muted); font-size: 12px; font-style: normal; }

/* Action Sheets, QR, Awakening, ISP & Relay */
.sheetbtns { display: flex; flex-direction: column; gap: 8px; }
.sheetbtns-row { margin-top: 12px; flex-direction: row; flex-wrap: wrap; }
.sheetbtns-row .sbtn { flex: 1 1 90px; }
.sheet-actions-spaced { margin-top: 14px; }
.sbtn { min-height: 40px; padding: 8px 14px; border: 0; background: var(--paper-card-secondary); color: var(--ink); font-size: 14px; font-weight: 500; border-radius: 6px; cursor: pointer; text-align: center; transition: background-color var(--dur-micro) var(--ease-standard), color var(--dur-micro) var(--ease-standard), transform var(--dur-slow) var(--ease-spring); }
.sbtn:hover { background: var(--line-light); }
.sbtn.ok { background: var(--btn-primary-bg); color: var(--accent-fg); }
.sbtn.ok:hover { background: var(--btn-primary-hover); }
.sbtn.danger { border: 1px solid var(--red); background: transparent; color: var(--red); }
.sbtn.cancel { background: transparent; color: var(--ink-muted); }
.check-result-box { padding: 14px; border: 1px solid var(--line); border-radius: 8px; background: var(--paper-card); margin-top: 10px; font-size: 13px; opacity: 1; transition: opacity var(--dur-micro) var(--ease-standard), transform var(--dur-micro) var(--ease-standard); }
@starting-style { :is(.check-result-box, .client-assist-card, #node-install-confirm-box) { opacity: 0; } }
@media (prefers-reduced-motion: no-preference) {
  .client-assist-card, #node-install-confirm-box { transition: opacity var(--dur-micro) var(--ease-standard), transform var(--dur-micro) var(--ease-standard); }
  @starting-style { :is(.check-result-box, .client-assist-card, #node-install-confirm-box) { transform: translateY(-4px); } }
}
.qr-modal-box { width: min(320px, calc(100vw - 32px)); padding: 22px; border-radius: 12px; background: var(--paper-card); border: 1px solid var(--line); text-align: center; }
.qr-img-wrap { width: 190px; height: 190px; margin: 14px auto 10px; padding: 10px; background: #ffffff; border-radius: 12px; border: 1px solid var(--line); display: flex; align-items: center; justify-content: center; }
.qr-img-wrap img { width: 100%; height: 100%; object-fit: contain; image-rendering: pixelated; }

.awakening-container { margin: 0 0 12px; }
.awakening-capsule { display: flex; align-items: center; justify-content: space-between; gap: 12px; padding: 10px 16px; border-radius: 12px; background: var(--paper-card); border: 1px solid var(--line); }
.awakening-content { display: flex; align-items: center; gap: 10px; font-size: 13px; color: var(--ink-muted); line-height: 1.45; flex: 1; min-width: 0; }
.awakening-icon { color: var(--navy); display: inline-flex; align-items: center; flex: none; }
.awakening-text b { font-weight: 600; color: var(--ink); }
.awakening-actions { display: flex; align-items: center; gap: 6px; flex: none; }
.awakening-btn { display: inline-flex; align-items: center; gap: 5px; min-height: 32px; padding: 5px 12px; font-size: 12.5px; font-weight: 500; border-radius: 999px; border: 0; background: var(--paper-card-secondary); color: var(--ink); cursor: pointer; white-space: nowrap; transition: background-color var(--dur-micro) var(--ease-standard), color var(--dur-micro) var(--ease-standard), transform var(--dur-slow) var(--ease-spring); }
.awakening-btn:hover { background: var(--navy-soft); color: var(--navy); }
.awakening-dismiss { background: transparent; border: none; color: var(--ink-muted); cursor: pointer; width: 32px; height: 32px; border-radius: 50%; display: inline-flex; align-items: center; justify-content: center; transition: color var(--dur-micro) var(--ease-standard), background-color var(--dur-micro) var(--ease-standard); }
.awakening-dismiss:hover { color: var(--ink); background: var(--paper-card-secondary); }
.nodes-header-left { display: inline-flex; align-items: center; flex-wrap: wrap; gap: 4px 8px; min-width: 0; }
.nodes-count-badge { font-weight: 400; font-variant-numeric: tabular-nums; white-space: nowrap; }
.nodes-header-actions { display: inline-flex; align-items: center; gap: 8px; flex: none; }
.nodes-loading-placeholder, .nodes-empty-state { padding: 18px 22px; }
.nodes-empty-btn { margin-inline-start: 10px; }

.isp-sheet-head { margin-bottom: 12px; }
.isp-sheet-title { margin: 0 0 6px; font-size: 18px; font-weight: 600; }
.isp-badge-row { display: flex; align-items: center; gap: 6px; flex-wrap: wrap; margin-bottom: 8px; }
.isp-adapt-badge { display: inline-block; font-size: 11px; font-weight: 600; padding: 2px 7px; border-radius: 4px; background: var(--navy-soft); color: var(--navy); }
.isp-rule-callout { padding: 8px 10px; background: var(--paper-card-subtle); border: 1px solid var(--line); border-radius: 8px; font-size: 12px; line-height: 1.5; }
.isp-active-card { background: var(--navy-soft); border: 1px solid var(--line); border-radius: 8px; padding: 8px 10px; margin-bottom: 10px; font-size: 12px; }
.isp-active-head { display: flex; justify-content: space-between; margin-bottom: 2px; }
.isp-proto-tag { font-weight: 600; color: var(--navy); }
.isp-active-uri { font: 400 11.5px var(--mono); color: var(--navy); word-break: break-all; }
.isp-field-block { margin-bottom: 10px; }
.isp-field-head { display: flex; justify-content: space-between; align-items: baseline; flex-wrap: wrap; gap: 6px; margin-bottom: 6px; }
.isp-field-head label { margin: 0; font-size: 12.5px; font-weight: 600; }
.isp-ext-link { font-size: 11.5px; color: var(--navy); text-decoration: underline; }
.isp-smart-textarea { font: 400 12px/1.45 var(--mono); resize: vertical; }
.isp-parse-chip { margin-top: 6px; padding: 6px 10px; border-radius: 6px; font-size: 11.5px; line-height: 1.4; border: 1px solid var(--line); }
.isp-parse-chip.is-ok { background: rgba(22, 101, 52, 0.09); border-color: rgba(22, 101, 52, 0.28); color: var(--green); }
.isp-parse-chip.is-warn { background: rgba(146, 64, 14, 0.09); border-color: rgba(146, 64, 14, 0.28); color: var(--amber); }
.isp-err-msg { color: var(--red); margin-bottom: 8px; }
.relay-targets-list { display: flex; flex-direction: column; gap: 8px; }
.relay-empty-msg { padding: 10px 0; }
.relay-target-btn { text-align: left; display: flex; justify-content: space-between; align-items: center; padding: 10px 14px; border-radius: 12px; border: 1px solid var(--line); background: var(--paper-card); width: 100%; }
.relay-target-name { font-weight: 600; font-size: 13.5px; }
.relay-target-sub { font-size: 11.5px; font-variant-numeric: tabular-nums; }
.relay-target-btn .tag { border: 0; }

@media (max-width: 680px) {
  .node { padding: 16px 8px; }
  #section-logs[open] > .maintenance-log-body { padding: 14px 16px; }
  .quota-table-head { display: none; }
  .quota-table-row { grid-template-columns: 1fr auto; gap: 6px; }
  .quota-col-progress, .log-time { grid-column: 1 / -1; }
  .log-row { grid-template-columns: 1fr auto; }
}
@media (max-width: 560px) { .awakening-capsule { flex-direction: column; align-items: stretch; } .awakening-actions { justify-content: flex-end; } }
@media (max-width: 480px) {
  .node-main { gap: 12px; }
  .node-quota-text { white-space: normal; }
  .more, .btn-ping { min-width: 38px; min-height: 38px; }
  .btn-ping.action-pill-btn { width: auto; height: 38px; padding: 0 11px; font-size: 12px; }
  .relay-pipeline { gap: 4px 5px; font-size: 12px; }
  .pipeline-hop { white-space: nowrap; }
  .pipeline-arrow { padding: 1px 4px; }
  .relay-tail { flex-basis: 100%; }
  .relay-tail::before { content: none; }
}
@media (pointer: coarse) { :is(.more, .btn-ping, .awakening-dismiss, .maintenance-summary) { min-width: 44px; min-height: 44px; } }
:is(.more, .btn-ping, .awakening-btn, .adv-btn, .sbtn):active { transform: scale(0.975); transition: transform var(--dur-fast) ease-out; }
@media (prefers-reduced-motion: reduce) {
  :is(.more, .btn-ping, .awakening-btn, .adv-btn, .sbtn):active { transform: none; transition: none; }
}
`;
