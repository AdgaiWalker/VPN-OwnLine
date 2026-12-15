  const _ssEl = (id) => typeof document !== "undefined" ? document.getElementById?.(id) : null, _ssZh = () => typeof isZh === "function" ? isZh() : true, _ssT = (z, e) => _ssZh() ? z : e, _ssState = () => (typeof STATE !== "undefined" && STATE) ? STATE : null;
  const _ssUx = (fn: string, arg?: any) => { if (typeof OwnlineUxTracker !== "undefined" && OwnlineUxTracker?.[fn]) OwnlineUxTracker[fn](arg); };
  const _ssCanWrite = (el) => typeof OwnlineInputPin !== "undefined" && OwnlineInputPin ? OwnlineInputPin.canSystemWrite(el, document) : (document.activeElement !== el);
  const _ssText = (id, txt) => { const el = _ssEl(id); if (el && el.textContent !== txt) el.textContent = txt; return el; };
  const _ssHide = (id, hide) => { const el = _ssEl(id); if (el && el.hidden !== hide) el.hidden = hide; return el; };
  function _ssTick(id, pct, min, max, title) { const el = _ssEl(id); if (!el) return; if (typeof pct === "number" && pct > 0 && pct <= max) { el.hidden = false; el.style.left = Math.max(min, Math.min(98, pct)) + "%"; el.title = title; } else el.hidden = true; }
  function getQuotaThreshold(quota?: any, st?: any) {
    const t = quota?.watermarks?.tripped ?? st?.quota?.watermarks?.tripped ?? st?.trafficReport?.total?.runway?.breaker_pct;
    return typeof t === "number" && Number.isFinite(t) && t >= 1 && t <= 100 ? Math.round(t) : 85;
  }
  function jsonRequest(path: string, options: RequestInit = { cache: "no-store" }) {
    if (!options.credentials) options.credentials = "same-origin";
    return fetch(safeUrl(path), options).then((r: any) => {
      const read = typeof r?.text === "function" ? r.text().then((txt) => { if (!txt) return null; try { return JSON.parse(txt); } catch (_) { return null; } }) : r.json();
      return read.then((data) => {
        if (!r.ok) { const err: any = new Error(data?.error || data?.message || ("HTTP " + r.status)); err.status = r.status; err.data = data; throw err; }
        if (data === null) throw new Error("Invalid JSON response (HTTP " + r.status + ")");
        return data;
      });
    });
  }
  function setVisible(el: any, show: boolean, disp?: string) { if (!el) return; const h = !show, d = show ? (disp || "") : "none"; if (el.hidden !== h) el.hidden = h; if (el.style && el.style.display !== d) el.style.display = d; }
  function syncDashboardStateMachine() {
    const byId = (id) => typeof document !== "undefined" ? document.getElementById?.(id) : null, tr = (z, e) => (typeof isZh === "function" ? isZh() : true) ? z : e;
    const card = byId("card-serving"), it = byId("install-task"), run = Boolean(it && !it.hidden && (!it.style || it.style.display !== "none")), mut = run || Boolean(typeof window !== "undefined" && (window.isTogglingHy2 || window.isRelayMutating));
    const nodes = typeof NODES !== "undefined" && Array.isArray(NODES) ? NODES : [], sm = (typeof STATUS !== "undefined" && STATUS) || {};
    const bad = nodes.some((n) => { if (!n || n.enabled === false) return false; const s = sm[n.name] || {}; return (n.health && n.health !== "ok" && n.health !== "unknown") || s.ok === false || s.cn_ok === false; });
    const st = (typeof STATE !== "undefined" && STATE) ? STATE : {}, next = mut ? "mutating" : (!nodes.length ? "onboarding" : (bad || st.heroAnyTripped || st.quotaActionableWarn ? "attention" : "calm"));
    st.sceneState = next; if (card?.dataset && card.dataset.sceneState !== next) card.dataset.sceneState = next;
    const eb = byId("stage-eyebrow"); if (eb) { const t = next === "mutating" ? tr("正在后台同步服务器配置...", "Syncing server configuration…") : ""; if (eb.textContent !== t) eb.textContent = t; if (eb.hidden !== (next !== "mutating")) eb.hidden = next !== "mutating"; }
    const ab = byId("stage-attention-bar");
    if (ab) { if (next === "attention") { const at = byId("stage-attention-text"), m = bad ? tr("检测到节点连接异常 · 点此查看并处理", "Server node needs attention · View & fix") : tr("流量接近保护熔断线 · 点此查看账单与额度", "Approaching quota circuit breaker · View billing"); if (at && at.textContent !== m) at.textContent = m; setVisible(ab, true, "block"); } else setVisible(ab, false); }
    return next;
  }
  function setOpsWorkspaceOpen(open) {
    const ops = _ssEl("ops-workspace"); if (!ops) return;
    const vd = _ssEl("view-dashboard"), vs = _ssEl("view-setup");
    if (open && vs && !vs.hidden && typeof window !== "undefined" && typeof window.switchScene === "function") { setVisible(vs, false); setVisible(vd, true, "block"); }
    setVisible(ops, Boolean(open), "block");
  }
  if (typeof window !== "undefined") Object.assign(window, {
    ownlineSyncSceneState: syncDashboardStateMachine,
    ownlineOpenOpsWorkspace: (sc) => { _ssUx("markOpsOpened"); setOpsWorkspaceOpen(true); if (sc && typeof window.ownlineScrollToIssue === "function") setTimeout(() => window.ownlineScrollToIssue(), 60); },
    ownlineCloseOpsWorkspace: () => { setOpsWorkspaceOpen(false); _ssUx("finishEpisode", "completed"); },
    ownlineToggleOpsWorkspace: () => { const o = _ssEl("ops-workspace"), isO = Boolean(o && !o.hidden); if (!isO) _ssUx("markOpsOpened"); setOpsWorkspaceOpen(!isO); if (isO) _ssUx("finishEpisode", "completed"); },
  });
  function syncHeroQuotaSummary() {
    const byId = (id) => typeof document !== "undefined" ? document.getElementById?.(id) : null, zh = typeof isZh === "function" ? isZh() : true, tr = (z, e) => zh ? z : e, st = (typeof STATE !== "undefined" && STATE) ? STATE : {};
    const overallPct = typeof st.heroOverallPct === "number" ? st.heroOverallPct : 0, anyTripped = !!st.heroAnyTripped, bn = st.relayBottleneck || null, tot = st.trafficReport?.total || null, rw = tot?.runway || null, cy = tot?.cycle || null, bN = rw?.bottleneck_node || null;
    const isRB = !!(bn?.is_relay_bottleneck) || !!(bN?.role === "relay" && rw?.topology?.length > 1), bPct = typeof getQuotaThreshold === "function" ? getQuotaThreshold(st.quota, st) : (rw?.breaker_pct != null ? Math.round(rw.breaker_pct) : 85), rPct = bN?.used_pct != null ? Number(bN.used_pct) : 0;
    const safeB = rw?.safe_before_breaker_gb != null ? Number(rw.safe_before_breaker_gb) : null, willHit = Boolean(rw?.will_hit_breaker);
    const actRB = isRB && (willHit || rPct >= Math.max(60, bPct - 20) || (safeB != null && safeB <= 50)), tripped = anyTripped || (safeB != null && safeB <= 0) || overallPct >= bPct, hi = overallPct >= Math.max(50, bPct - 10), stale = st.usageFresh === false;
    st.quotaActionableWarn = Boolean(tripped || actRB || willHit || hi);
    const elStale = byId("quota-stale-note"); if (elStale) { const t = stale ? tr("流量采样超过 30 分钟未刷新，当前展示最近快照", "Sample older than 30m · showing latest snapshot") : ""; if (elStale.hidden !== !stale) elStale.hidden = !stale; if (elStale.textContent !== t) elStale.textContent = t; }
    const elSt = byId("quota-hero-status");
    if (elSt) { const [c, z, e] = tripped ? ["bad", "已熔断", "Tripped"] : actRB ? ["warn", "跳板预警", "Relay Cap"] : (willHit || hi) ? ["warn", "预警", "Warning"] : ["ok", "充足", "Healthy"], nt = zh ? z : e, nc = "tag quota-status-tag " + c, nti = stale ? tr("采样快照待刷新", "Snapshot awaiting refresh") : ""; if (elSt.textContent !== nt) elSt.textContent = nt; if (elSt.className !== nc) elSt.className = nc; if (elSt.title !== nti) elSt.title = nti; }
    const elSafe = byId("quota-hero-nodes-safe");
    if (elSafe) {
      const dr = cy?.days_remaining ?? null, ss = stale ? tr(" · 快照待刷新", " · stale snapshot") : ""; let nt = "", nc = "quota-strip-alert", sh = false;
      if (tripped) { nt = tr("节点流量已达保护熔断线", "Traffic reached protection circuit breaker") + ss; nc += " is-bad"; sh = true; }
      else if (actRB) { const rn = bn?.relay_name || bN?.name || "relay", sr = Math.round((safeB ?? Number(bn?.relay_remaining_gb || 0)) * 10) / 10, rs = dr != null ? (dr === 0 ? tr(" · 今日重置", " · resets today") : (zh ? ` · ${dr} 天后重置` : ` · resets in ${dr}d`)) : ""; nt = (zh ? `短板 ${rn} · 距 ${bPct}% 熔断余 ${sr} GB${rs}` : `Bottleneck ${rn} · ${sr} GB to ${bPct}% cap${rs}`) + ss; nc += " is-warn"; sh = true; }
      else if (willHit && rw?.projected_days_to_breaker != null) { nt = (zh ? `按近 7 日消耗速度，预计 ${rw.projected_days_to_breaker} 天后触达 ${bPct}% 熔断线` : `At 7d pace, estimated ${rw.projected_days_to_breaker}d until ${bPct}% cap`) + ss; nc += " is-warn"; sh = true; }
      if (elSafe.textContent !== nt) elSafe.textContent = nt; if (elSafe.className !== nc) elSafe.className = nc; setVisible(elSafe, sh, sh ? "block" : "");
    }
    syncDashboardStateMachine();
  }
  function renderTrafficBreakdown(report) {
    if (!report) return;
    const st = _ssState(), zh = _ssZh(), tot = report.total || {}, guide = tot.guidance || {}, rw = tot.runway || null, cy = tot.cycle || null, meta = tot.data_meta || {}, series = Array.isArray(tot.daily_series) ? tot.daily_series : [];
    if (st) { st.trafficReport = report; st.relayBottleneck = guide.bottleneck?.is_relay_bottleneck ? guide.bottleneck : null; }
    _ssTick("quota-time-tick", cy?.elapsed_pct ?? null, 2, 100, zh ? `周期时间已过 ${cy?.elapsed_pct}%` : `Billing cycle ${cy?.elapsed_pct}% elapsed`);
    const bPct = typeof rw?.breaker_pct === "number" ? rw.breaker_pct : null;
    _ssTick("quota-breaker-tick", bPct, 4, 99.999, zh ? `保护熔断阈值 ${bPct}%` : `Circuit breaker threshold ${bPct}%`);
    const bLbl = rw?.breaker_pct != null ? Math.round(rw.breaker_pct) : 85, safeVal = rw?.safe_before_breaker_gb ?? guide.remaining_gb, avg7 = rw?.avg_7d_gb ?? tot.today_gb, dRem = cy?.days_remaining ?? guide.days_remaining;
    _ssText("quota-cycle-lbl", _ssT("周期重置", "Cycle Reset")); _ssText("quota-hero-rem", (safeVal != null ? safeVal : "--") + " GB");
    _ssText("quota-runway-sub", rw?.safe_before_breaker_gb <= 0 ? _ssT("已触发熔断", "Breaker tripped") : (rw?.effective_remaining_gb != null ? (zh ? `(距 ${bLbl}% 熔断 · 账单余 ${rw.effective_remaining_gb}G)` : `(to ${bLbl}% cap · ${rw.effective_remaining_gb}G bill)`) : ""));
    _ssText("quota-avg-7d", avg7 != null ? avg7 + _ssT(" GB/天", " GB/d") : "--");
    _ssText("quota-cycle-rem", dRem != null ? (dRem === 0 ? _ssT("今日重置", "Resets today") : (zh ? `${dRem} 天后重置` : `Resets in ${dRem}d`)) : "--");
    _ssText("quota-cycle-pct", cy?.elapsed_pct != null ? (zh ? `周期已过 ${cy.elapsed_pct}%` : `${cy.elapsed_pct}% elapsed`) : "");
    const inlineRw = _ssEl("quota-inline-runway");
    if (inlineRw) {
      const segs = [];
      if (safeVal != null) segs.push((zh ? "安全可用 " : "Safe ") + `<b>${esc(String(safeVal))} GB</b>`);
      if (avg7 != null) segs.push((zh ? "近 7 日日均 " : "7d avg ") + `<b>${esc(String(avg7))} GB</b>`);
      if (dRem != null) segs.push(dRem === 0 ? _ssT("今日重置", "Resets today") : (zh ? `${dRem} 天后重置` : `Resets in ${dRem}d`));
      const html = segs.join(" · ");
      if (inlineRw.dataset?.sig !== html) { inlineRw.innerHTML = html; if (inlineRw.dataset) inlineRw.dataset.sig = html; }
      inlineRw.hidden = !segs.length;
    }
    const chartWrap = _ssEl("quota-chart-wrap"), chartSvg = _ssEl("quota-chart-svg"), chartCold = _ssEl("quota-chart-cold"), chartAxis = _ssEl("quota-chart-axis"), todayVal = tot.today_gb ?? 0, yestVal = tot.yesterday_gb ?? 0;
    const defRead = zh ? `今日 ${todayVal} · 昨日 ${yestVal} GB` : `Today ${todayVal} · Yest ${yestVal} GB`;
    _ssText("quota-chart-readout", defRead);
    const histDays = typeof meta.history_days === "number" ? meta.history_days : series.filter((s) => !s.missing).length;
    if (series.length && histDays > 1 && chartSvg && chartWrap) {
      chartWrap.hidden = false; if (chartCold) chartCold.hidden = true; if (chartAxis) chartAxis.hidden = false;
      const bud = rw?.daily_budget_gb > 0 ? rw.daily_budget_gb : 0; let maxGb = Math.max(0.5, ...series.map((it) => it.missing ? 0 : it.gb));
      if (bud > 0 && bud <= maxGb * 1.4 && bud > maxGb) maxGb = bud * 1.1;
      const svgW = 560, svgH = 72, padTop = 8, padBottom = 6, plotH = svgH - padTop - padBottom, stepW = svgW / series.length, barW = Math.max(10, Math.floor(stepW * 0.42));
      const parts = [`<line class="qbar-baseline" x1="0" y1="${svgH - padBottom}" x2="${svgW}" y2="${svgH - padBottom}"></line>`];
      if (bud > 0 && bud <= maxGb) parts.push(`<line class="qbar-budget-line" x1="0" y1="${Math.round((padTop + plotH - (bud / maxGb) * plotH) * 10) / 10}" x2="${svgW}" y2="${Math.round((padTop + plotH - (bud / maxGb) * plotH) * 10) / 10}"></line>`);
      series.forEach((it, idx) => {
        const colX = Math.round(idx * stepW * 10) / 10, rx = Math.round((colX + (stepW - barW) / 2) * 10) / 10, h = it.missing ? 3 : Math.max(4, Math.round((it.gb / maxGb) * plotH * 10) / 10), y = Math.round((svgH - padBottom - h) * 10) / 10;
        const cls = it.missing ? "qbar qbar-missing" : (idx === series.length - 1 ? "qbar qbar-today" : (bud > 0 && it.gb > bud ? "qbar qbar-over" : "qbar"));
        parts.push(`<g class="qbar-col" tabindex="0" role="listitem" aria-label="${esc(`${it.label}: ${it.missing ? _ssT("无采样", "no sample") : it.gb + " GB"}`)}" data-label="${esc(it.label)}" data-gb="${esc(String(it.gb))}" data-missing="${it.missing ? "1" : "0"}"><rect class="qbar-hit" x="${colX}" y="0" width="${stepW}" height="${svgH}" rx="4" fill="transparent"></rect><rect class="${cls}" x="${rx}" y="${y}" width="${barW}" height="${h}" rx="3"></rect></g>`);
      });
      const svgHtml = parts.join("");
      if (!chartSvg.dataset || chartSvg.dataset.chartSig !== svgHtml) { chartSvg.innerHTML = svgHtml; if (chartSvg.dataset) chartSvg.dataset.chartSig = svgHtml; }
      if (!chartSvg.dataset.boundReadout) {
        chartSvg.dataset.boundReadout = "1";
        const showC = (ev) => { const c = ev.target?.closest?.(".qbar-col"); if (c) _ssText("quota-chart-readout", `${c.getAttribute("data-label") || ""} · ${c.getAttribute("data-missing") === "1" ? _ssT("无采样", "No sample") : (c.getAttribute("data-gb") || "0") + " GB"}`); };
        const rstC = () => { if (chartSvg.dataset.defaultReadout) _ssText("quota-chart-readout", chartSvg.dataset.defaultReadout); };
        ["mouseover", "focusin", "click"].forEach((ev) => chartSvg.addEventListener(ev, showC)); ["mouseleave", "focusout"].forEach((ev) => chartSvg.addEventListener(ev, rstC));
      }
      chartSvg.dataset.defaultReadout = defRead;
      const bEl = _ssEl("quota-chart-budget"); if (bEl) { bEl.hidden = !(bud > 0); bEl.textContent = bud > 0 ? _ssT("日均预算 ", "Budget ") + bud + "G" : ""; }
      _ssText("quota-axis-start", series[0].label); _ssText("quota-axis-mid", series[Math.floor(series.length / 2)].label); _ssText("quota-axis-end", _ssT("今天", "Today"));
    } else if (chartWrap && chartCold) { chartWrap.hidden = true; if (chartAxis) chartAxis.hidden = true; chartCold.hidden = false; chartCold.textContent = zh ? `今日已用 ${todayVal} GB · 采样积累中，连续运行后自动呈现 14 日趋势` : `Today ${todayVal} GB · Collecting samples for 14-day trend`; }
    const topoEl = _ssEl("quota-topology-list"), topo = Array.isArray(rw?.topology) ? rw.topology : [];
    if (topoEl) {
      if (topo.length > 1) {
        topoEl.hidden = false;
        const th = `<div class="quota-topo-title">${_ssT("链路木桶分布", "Path Bottleneck")}</div>` + topo.map((it, idx) => {
          const isB = idx === 0 && rw?.bottleneck_node?.host === it.host, role = it.role === "relay" ? _ssT("中转", "Relay") : _ssT("出口", "Exit"), tag = isB ? `${role} · ${_ssT("瓶颈", "Cap")}` : role;
          const fc = it.tripped ? "quota-topo-bar tripped" : (it.used_pct >= bLbl - 10 ? "quota-topo-bar warn" : "quota-topo-bar"), tail = isB ? (zh ? ` · 距熔断 ${esc(String(it.safe_before_breaker_gb))}G` : ` · ${esc(String(it.safe_before_breaker_gb))}G safe`) : "";
          return `<div class="quota-topo-row"><span class="quota-topo-name">${esc(it.name)} <span class="quota-topo-role${isB ? " warn" : ""}">${esc(tag)}</span></span><span class="${fc}" aria-hidden="true"><i style="--pct:${Math.max(0, Math.min(1, Number(it.used_pct || 0) / 100))}"></i>${bLbl > 0 && bLbl < 100 ? `<span class="quota-topo-tick" style="left:${bLbl}%"></span>` : ""}</span><span class="quota-topo-stat">${Math.round(Number(it.used_gb || 0) * 10) / 10} / ${Math.round(it.total_gb)} GB <span class="muted">(${Math.round(it.used_pct)}%${tail})</span></span></div>`;
        }).join("");
        if (!topoEl.dataset || topoEl.dataset.topoSig !== th) { topoEl.innerHTML = th; if (topoEl.dataset) topoEl.dataset.topoSig = th; }
      } else { topoEl.hidden = true; if (topoEl.innerHTML) { topoEl.innerHTML = ""; if (topoEl.dataset) topoEl.dataset.topoSig = ""; } }
    }
    if (!st?._batchSync) syncHeroQuotaSummary();
  }
  function setQuotaMessage(box, msg) { const h = `<h2 class="quota-heading">服务器流量</h2><div class="small muted">${esc(msg)}</div>`; if (box && (!box.dataset || box.dataset.quotaSig !== h)) { box.innerHTML = h; if (box.dataset) box.dataset.quotaSig = h; } }
  function renderQuotaList(nodes, quota) {
    const box = _ssEl("quota-list-container"); if (!box) return;
    const st = _ssState(); if (st) st.usageFresh = typeof quota?.usage_fresh === "boolean" ? quota.usage_fresh : true;
    let groups = Array.isArray(quota?.guards) ? quota.guards : null;
    if (!groups) { const seen = {}; groups = (nodes || []).filter((n) => { const h = n.host || n.ip; if (!h || seen[h]) return false; seen[h] = true; return true; }).map((n) => ({ ip: n.host || n.ip, name: n.name, used_gb: n.used_gb ?? null, total_gb: n.total_gb ?? null, percent: n.percent ?? null, status: n.quota_status || "unknown", control_supported: n.quota_control_managed === true, reset_day: n.reset_day ?? null })); }
    if (!groups.length) return setQuotaMessage(box, nodes?.length ? "暂无流量统计" : "暂无服务器流量数据");
    let tu = 0, tc = 0, eu = 0, ec = 0;
    groups.forEach((g) => { const m = (nodes || []).find((n) => n.host === g.ip || n.ip === g.ip), u = Number(g.used_gb || 0), t = Number(g.total_gb || 0); tu += u; tc += t; if (!(m && (m.role === "relay" || m.role === "standalone"))) { eu += u; ec += t; } });
    if (ec <= 0) { eu = tu; ec = tc; }
    const el = _ssEl("quota-hero-banner");
    if (el) {
      if (ec > 0) {
        const pct = Math.min(100, Math.round((eu / ec) * 100));
        _ssText("quota-hero-used", String(Math.round(eu * 10) / 10)); _ssText("quota-hero-total", Math.round(ec) + " GB"); _ssText("quota-hero-percent", `(${pct}%)`);
        if (!st?.trafficReport?.total?.runway) _ssText("quota-hero-rem", Math.max(0, Math.round((ec - eu) * 100) / 100) + " GB");
        const bPct = typeof getQuotaThreshold === "function" ? getQuotaThreshold(quota, st) : (quota?.watermarks?.tripped ?? 85), wPct = Math.max(1, bPct - 10);
        const fill = _ssEl("quota-hero-fill");
        if (fill) { const ps = String(Math.max(0, Math.min(1, pct / 100))), c = pct >= bPct ? "is-tripped" : (pct >= wPct ? "is-warn" : ""); if (fill.dataset?.pct !== ps) { fill.style.setProperty("--pct", ps); if (fill.dataset) fill.dataset.pct = ps; } if (fill.className !== c) fill.className = c; }
        if (st) { st.heroOverallPct = pct; st.heroAnyTripped = groups.some((g) => g.status === "tripped" || (g.percent != null && g.percent >= bPct)); }
        if (!st?._batchSync) syncHeroQuotaSummary(); setVisible(el, true, "block");
      } else setVisible(el, false);
    }
    const hn = nodes || [], rows = groups.map((g) => {
      const rel = hn.find((n) => (n.host || n.ip) === g.ip), valid = g.used_gb != null && g.total_gb != null && Number.isFinite(Number(g.used_gb)) && Number.isFinite(Number(g.total_gb)) && Number(g.total_gb) > 0;
      const usage = valid ? `${Math.round(Number(g.used_gb))} / ${Math.round(Number(g.total_gb))} GB` : (g.used_gb != null ? `已统计 ${Math.round(Number(g.used_gb) * 10) / 10} GB（未设上限）` : "暂无流量统计");
      const pct = Number.isFinite(Number(g.percent)) ? Math.max(0, Math.min(100, Number(g.percent))) : (valid ? Math.round((Number(g.used_gb) / Number(g.total_gb)) * 100) : null);
      const bPct = typeof getQuotaThreshold === "function" ? getQuotaThreshold(quota, st) : (quota?.watermarks?.tripped ?? 85), wPct = Math.max(1, bPct - 10);
      const name = g.name && g.name !== g.ip ? g.name : (rel?.name || g.ip || "服务器"), tone = g.status === "tripped" || (pct != null && pct >= bPct) ? " tripped" : (pct != null && pct >= wPct ? " warn" : ""), barW = pct != null ? pct : 0;
      return `<div class="quota-table-row"><div class="quota-col-name"><span class="q-dot${tone}"></span><b>${esc(name)}</b>${g.control_supported === false ? ' <span class="tag tag-compact">仅告警</span>' : ""}</div><div class="quota-col-progress"><div class="bar${tone}" role="progressbar" aria-label="${esc(name)} 流量使用进度" aria-valuemin="0" aria-valuemax="100" aria-valuenow="${barW}"><i style="--pct:${barW / 100}"></i></div></div><div class="quota-col-stat">${esc(usage)}${pct != null ? ` <span class="small muted">(${Math.round(pct)}%)</span>` : ""}</div></div>`;
    }).join("");
    const nh = `<div class="quota-list-head"><h2 class="quota-heading">服务器流量</h2></div><div class="quota-table-head"><span>服务器</span><span>配额进度</span><span class="quota-col-right">已用 / 总额</span></div><div class="quota-table-body">${rows}</div>`;
    if (!box.dataset || box.dataset.quotaSig !== nh) { box.innerHTML = nh; if (box.dataset) box.dataset.quotaSig = nh; }
  }
  function setAvailability(t, d) { _ssText("unready-title", t); _ssText("unready-note", d); }
  var refreshStateAbortController = null;
  function _saveSwrSnapshot(nodes, status, quota, traffic) {
    if (typeof sessionStorage === "undefined" || !Array.isArray(nodes)) return;
    try {
      const safeNodes = nodes.map((n) => ({ name: n.name, host: n.host, ip: n.ip, port: n.port, role: n.role, type: n.type, country: n.country, exit_country: n.exit_country, exit_ip: n.exit_ip, enabled: n.enabled, health: n.health, cleanup_pending: n.cleanup_pending, source: n.source, hy2_enabled: n.hy2_enabled, warp_enabled: n.warp_enabled, expire_at: n.expire_at, lifecycle: n.lifecycle, capability: n.capability, reset_day: n.reset_day, used_gb: n.used_gb, total_gb: n.total_gb, percent: n.percent, quota_status: n.quota_status, isp: n.isp ? { type: n.isp.type, server: n.isp.server, server_port: n.isp.server_port } : undefined, landing: n.landing ? { name: n.landing.name, host: n.landing.host } : undefined }));
      sessionStorage.setItem("ownline_swr_v1", JSON.stringify({ ts: Date.now(), nodes: safeNodes, status: status || {}, quota: quota || null, traffic: traffic || null }));
    } catch (_) {}
  }
  function hydrateSwrSnapshot() {
    if (typeof sessionStorage === "undefined" || (typeof location !== "undefined" && location.protocol === "file:")) return false;
    try {
      const raw = sessionStorage.getItem("ownline_swr_v1"); if (!raw) return false;
      const snap = JSON.parse(raw); if (!snap || !Array.isArray(snap.nodes) || (Date.now() - (snap.ts || 0)) > 300000) return false;
      NODES = snap.nodes; if (typeof window !== "undefined") window.NODES = NODES;
      STATUS = snap.status || {}; STATE.quota = snap.quota || null; STATE._batchSync = true;
      try {
        if (snap.quota) renderQuotaList(NODES, snap.quota);
        if (snap.traffic) renderTrafficBreakdown(snap.traffic);
        renderNodes(NODES, STATUS, snap.quota);
        updateServerCountBadges();
      } finally { STATE._batchSync = false; }
      syncHeroQuotaSummary();
      return true;
    } catch (_) { return false; }
  }
  function refreshState() {
    if (typeof window !== "undefined" && (window.isTogglingHy2 || window.isRelayMutating)) return;
    const _ssEl = (id) => typeof document !== "undefined" ? document.getElementById?.(id) : null, _ssText = (id, t) => { const e = _ssEl(id); if (e && e.textContent !== t) e.textContent = t; return e; }, _ssHide = (id, h) => { const e = _ssEl(id); if (e && e.hidden !== h) e.hidden = h; return e; }, _ssT = (z, e) => (typeof isZh === "function" ? isZh() : true) ? z : e, _ssCanWrite = (el) => typeof OwnlineInputPin !== "undefined" && OwnlineInputPin?.canSystemWrite ? OwnlineInputPin.canSystemWrite(el) : (typeof document === "undefined" || document.activeElement !== el);
    if (refreshStateAbortController) { try { refreshStateAbortController.abort(); } catch (_) {} }
    refreshStateAbortController = typeof AbortController !== "undefined" ? new AbortController() : null;
    const signal = refreshStateAbortController?.signal, pill = _ssEl("status-pill"), pillText = _ssEl("status-text"), readyBox = _ssEl("client-ready-box"), unready = _ssEl("client-unready-box"), qSet = _ssEl("quota-settings"), qBox = _ssEl("quota-list-container"), btn = _ssEl("btn-enter-setup");
    if (location.protocol === "file:") {
      pillText.textContent = "本地预览"; _ssText("status-dot", "");
      const sInit = _ssEl("serving-node-ip"); if (sInit) { setVisible(sInit, true); sInit.textContent = "离线演示环境"; }
      setAvailability("连接就绪 · 演示模式", "运行于离线预览环境，展示模拟连接数据。"); setVisible(readyBox, true, "block"); setVisible(unready, false); setVisible(qSet, false);
      BASE_SUB_URL = "https://vpn.example.com/s/demotoken123"; wireLinks(true);
      NODES = [{ name: "香港 · HK01", host: "203.0.113.10", port: 443, role: "relay", enabled: true, exit_ip: "203.0.113.10", exit_country: "HK", health: "ok", used_gb: 20, total_gb: 500, percent: 4 }, { name: "日本 · JP01", host: "198.51.100.15", port: 443, role: "exit", enabled: true, exit_ip: "198.51.100.15", exit_country: "JP", health: "ok", used_gb: 120, total_gb: 500, percent: 24, isp: { type: "socks", server: "198.51.100.88", server_port: 10808, username: "res_user" } }, { name: "新加坡 · SG01", host: "203.0.113.20", port: 8443, role: "exit", enabled: true, exit_ip: "203.0.113.20", exit_country: "SG", health: "ok", used_gb: 60, total_gb: 500, percent: 12 }, { name: "美西 · US01", host: "198.51.100.30", port: 443, role: "exit", enabled: true, exit_ip: "198.51.100.30", exit_country: "US", health: "ok", used_gb: 200, total_gb: 500, percent: 40 }];
      STATUS = { "香港 · HK01": { ok: true, cn_ok: true, latency: 28, cn_latency: 24 }, "日本 · JP01": { ok: true, cn_ok: true, latency: 65, cn_latency: 58 }, "新加坡 · SG01": { ok: true, cn_ok: true, latency: 85, cn_latency: 72 }, "美西 · US01": { ok: true, cn_ok: true, latency: 145, cn_latency: 160 } };
      const mq = { guards: NODES.map((n) => ({ ip: n.host, name: n.name, used_gb: n.used_gb, total_gb: n.total_gb, percent: n.percent, status: "normal", control_supported: true })) };
      STATE.quota = mq; renderNodes(NODES, STATUS, mq); renderQuotaList(NODES, mq);
      STATE.allLogs = [{ ts: "2026-11-02 10:24:11", level: "INFO", source: "SUB", message: "订阅配置已同步更新（共 4 个节点）。" }, { ts: "2026-11-02 09:17:36", level: "INFO", source: "SYS", message: "服务器 HK01 流量统计已更新：20 / 500 GB (4%)。" }, { ts: "2026-11-02 08:03:22", level: "WARN", source: "SYS", message: "本地预览模式未连接管理后端。" }];
      STATE.logStatus = "ready"; renderLogs(); return;
    }
    const fetchState = () => jsonRequest("/api/bootstrap", { signal }).then((b) => {
      if (b?.ok === true && Array.isArray(b.nodes)) return { settings: b.settings || null, nodes: b.nodes, quota: b.quota?.ok === true ? b.quota : null, statusVal: b.status || { _unavailable: true }, traffic: b.traffic || null, userInfo: b.user || null, pwState: true };
      throw new Error("bootstrap_fallback");
    }).catch(() => signal?.aborted ? null : Promise.allSettled([jsonRequest("/api/settings", { signal }), jsonRequest("/api/nodes", { signal }), jsonRequest("/api/quota/guard", { signal }), jsonRequest("/api/status.json?_t=" + Date.now(), { signal })]).then((res) => ({
      settings: res[0].status === "fulfilled" ? res[0].value : null,
      nodes: res[1].status === "fulfilled" && Array.isArray(res[1].value) ? res[1].value : null,
      quota: res[2].status === "fulfilled" && res[2].value?.ok === true ? res[2].value : null,
      statusVal: res[3].status === "fulfilled" && res[3].value ? res[3].value : { _unavailable: true },
      traffic: undefined, userInfo: null, pwState: undefined,
    })));
    fetchState().then((d) => {
      if (!d) return;
      const { settings, nodes, quota, statusVal, traffic, userInfo, pwState } = d;
      if (signal?.aborted || (typeof window !== "undefined" && (window.isTogglingHy2 || window.isRelayMutating))) return;
      if (userInfo?.username && typeof updateUserInfo === "function") updateUserInfo(userInfo.username);
      STATUS = statusVal || { _unavailable: true };
      const mh = _ssEl("management-help"), modern = Boolean(settings && Number.isInteger(settings.quota_threshold)), canRestore = settings?.backup_restore_supported === true;
      if (mh) mh.style.display = settings?.ok === true ? "" : "none";
      if (_ssEl("backup-restore")) _ssEl("backup-restore").disabled = !canRestore;
      if (settings?.ok === true && !canRestore) _ssText("backup-note", _ssT("当前服务器后端不支持备份恢复。", "Backup restore is not supported by current server backend."));
      if (settings?.ok === true) {
        if (settings.domain) _ssText("current-domain-tag", settings.domain);
        if (settings.version && typeof window !== "undefined") window.ownlineUpdateVersionBadges?.(settings.version);
        if (pwState !== undefined) { if (_ssEl("change-password-link")) _ssEl("change-password-link").style.display = pwState ? "" : "none"; }
        else jsonRequest("/api/password/state", { signal }).then((r) => { if (!signal?.aborted && _ssEl("change-password-link")) _ssEl("change-password-link").style.display = r.ok === true ? "" : "none"; }).catch(() => { if (_ssEl("change-password-link")) _ssEl("change-password-link").style.display = "none"; });
      }
      STATE.csrfToken = ""; STATE.tencentConfigured = settings?.tencent_configured === true;
      const canDiscover = Boolean(STATE.csrfToken || settings?.tencent_discovery === true || STATE.tencentConfigured);
      STATE.nodeCheckAvailable = settings?.node_check_supported === true; setOtherCheckBusy(!!otherCheckController);
      const os = _ssEl("other-connect-status");
      if (os) { if (!STATE.nodeCheckAvailable) { os.textContent = _ssT("网页连接检测暂不可用，可使用免密终端接入。", "Web connection check unavailable; use Terminal Join."); if (os.dataset) os.dataset.unavail = "1"; } else if (os.dataset?.unavail === "1") { os.textContent = ""; delete os.dataset.unavail; } }
      const tcSid = _ssEl("tc-sid"), tcSkey = _ssEl("tc-skey"), tcF = _ssEl("tc-credential-fields"), tcSt = _ssEl("tc-read-status"), tcBusy = Boolean(STATE.tcLookupBusy || (tcSid && !_ssCanWrite(tcSid)) || (tcSkey && !_ssCanWrite(tcSkey)));
      if (!tcBusy) [tcSid, tcSkey, _ssEl("btn-tc-read")].forEach((e) => { if (e) e.disabled = !canDiscover; });
      setVisible(tcF, true);
      if (STATE.tencentConfigured && !tcBusy) { if (tcF) tcF.open = false; if (tcSt) { tcSt.className = "small text-ok"; tcSt.textContent = _ssT("已绑定服务器默认腾讯云账号", "Server default credentials linked"); } }
      else if (tcSt && !tcBusy && !(tcSt.className && tcSt.className.includes("text-bad"))) { tcSt.className = "small muted"; tcSt.textContent = canDiscover ? "" : _ssT("当前后端未开启腾讯云 API 自动发现。", "Tencent Cloud API auto-discovery is disabled."); }
      NODES = nodes || []; if (typeof window !== "undefined") window.NODES = NODES;
      const sEl = _ssEl("serving-node-ip"), nSec = _ssEl("nodes-section");
      if (nodes) { _ssText("serving-node-title", _ssT("连接本机", "Connect This Device")); if (sEl) { setVisible(sEl, false); sEl.textContent = ""; } if (nSec) nSec.hidden = !nodes.length; }
      else { if (sEl) { setVisible(sEl, true); sEl.textContent = _ssT("无法获取服务器状态", "Unable to reach server"); } if (nSec) nSec.hidden = false; }
      if (btn) { const t = _ssT("添加节点", "Add Node"); btn.title = t; btn.setAttribute("aria-label", t); }
      setVisible(_ssEl("btn-manage-servers"), false);
      if (pill && pillText && !NODES.length) { pill.className = "pill-preview"; pillText.textContent = location.protocol === "file:" ? _ssT("本地预览", "Local Preview") : _ssT("未连接节点", "No Nodes Connected"); }
      let url = typeof settings?.sub_url === "string" ? settings.sub_url : "";
      try { const p = new URL(url); if ((p.protocol !== "https:" && p.protocol !== "http:") || !p.host) url = ""; } catch (_) { url = ""; }
      BASE_SUB_URL = url.replace(/\/$/, "");
      if (BASE_SUB_URL) {
        wireLinks(!!nodes && nodes.some((n) => { const lc = n.lifecycle || {}, h = n.health || "unknown"; return n.enabled !== false && !n.cleanup_pending && lc.state !== "disabled" && lc.state !== "expired" && (h === "ok" || h === "unknown"); }));
        setVisible(unready, false); setVisible(readyBox, true, "flex"); _ssHide("btn-retry-state", true); _ssHide("btn-onboarding-setup", true);
        setVisible(_ssEl("ops-workspace"), true, "block");
      } else {
        setVisible(readyBox, false); setVisible(unready, true, "flex"); const z = Boolean(nodes && !nodes.length);
        _ssHide("unready-copy-wrap", z); _ssHide("unready-quiet-actions", !z); _ssHide("btn-retry-state", z); _ssHide("btn-onboarding-setup", !z);
        setVisible(_ssEl("ops-workspace"), !z && Boolean(nodes?.length), "block");
        if (z) setAvailability("", ""); else if (settings?.ok) setAvailability(_ssT("订阅链接暂不可用", "Subscription link unavailable"), _ssT("请检查服务器管理端配置。", "Please check server management settings.")); else setAvailability(_ssT("未连接到管理后端", "Not connected to management backend"), _ssT("请通过受保护的管理后台地址访问，当前无法校验服务器状态。", "Please access via protected admin portal."));
      }
      const rc = _ssEl("billing-reconcile-card");
      STATE._batchSync = true;
      try {
        if (quota) {
          STATE.quota = quota; const th = quota.watermarks?.tripped, sq = modern && Number.isInteger(th) && th >= 1 && th <= 100;
          setVisible(qSet, sq, "block"); setVisible(rc, modern, "block");
          const qi = _ssEl("quota-threshold"); if (sq && qi && _ssCanWrite(qi)) qi.value = th;
          renderQuotaList(NODES, quota);
        } else { STATE.quota = null; setVisible(qSet, false); setVisible(rc, false); if (nodes?.length) renderQuotaList(nodes, null); else setQuotaMessage(qBox, "暂无流量统计"); }
        if (traffic) renderTrafficBreakdown(traffic);
        else if (traffic === undefined) jsonRequest("/api/traffic/stats", { signal }).then((ts) => { if (!signal?.aborted) renderTrafficBreakdown(ts); }).catch(() => {});
        renderNodes(NODES, STATUS, quota);
        if (!NODES?.length && typeof paintStatus === "function") paintStatus();
        updateServerCountBadges();
      } finally { STATE._batchSync = false; }
      if (typeof syncHeroQuotaSummary === "function") syncHeroQuotaSummary(); else if (typeof syncDashboardStateMachine === "function") syncDashboardStateMachine();
      if (nodes && typeof _saveSwrSnapshot === "function") _saveSwrSnapshot(NODES, STATUS, quota, traffic || STATE.trafficReport || null);
    });
  }
  function updateServerCountBadges() {
    const zh = _ssZh(), nodes = typeof NODES !== "undefined" && Array.isArray(NODES) ? NODES : [], hosts = {};
    nodes.forEach((n) => { const h = n.host || n.ip; if (h) hosts[h] = true; });
    const c = Object.keys(hosts).length || nodes.length;
    _ssText("nodes-count-badge", c ? (zh ? `${c} 台服务器` : `${c} ${c > 1 ? "servers" : "server"}`) : "");
    const sip = _ssEl("serving-node-ip"); if (sip) { setVisible(sip, !c); sip.textContent = c ? "" : _ssT("暂无节点连接", "No nodes connected"); }
    if (!_ssState()?._batchSync) syncHeroQuotaSummary();
  }
  if (typeof window !== "undefined") Object.assign(window, { ownlineUpdateServerCountBadges: updateServerCountBadges, ownlineRenderTrafficBreakdown: renderTrafficBreakdown, ownlineRenderQuotaList: renderQuotaList, ownlineRetryState: () => { refreshState(); if (typeof fetchLogs === "function") fetchLogs(); } });
  function initQuotaSettings() {
    const _ssEl = (id) => typeof document !== "undefined" ? document.getElementById?.(id) : null, _ssZh = () => typeof isZh === "function" ? isZh() : true, _ssT = (z, e) => _ssZh() ? z : e, _ssText = (id, t) => { const e = _ssEl(id); if (e && e.textContent !== t) e.textContent = t; return e; };
    _ssEl("quota-form").onsubmit = (e) => {
      e.preventDefault(); const inp = _ssEl("quota-threshold"), note = _ssEl("quota-note"), v = Number(inp.value);
      if (!Number.isInteger(v) || v < 1 || v > 100) { note.textContent = "请输入 1 至 100 之间的整数"; return; }
      note.textContent = "正在保存...";
      jsonRequest("/api/quota/settings", { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ threshold: v }) }).then((r) => { if (!r.ok) throw new Error("Save failed"); if (typeof OwnlineInputPin !== "undefined") OwnlineInputPin?.clearDirty(inp); note.textContent = "阈值已保存，节点保护状态已刷新。"; refreshState(); }).catch(() => { note.textContent = "保存失败，请稍后重试"; });
    };
    const rf = _ssEl("billing-reconcile-form"); if (!rf) return;
    const clr = () => _ssText("billing-reconcile-result", "");
    if (typeof rf.addEventListener === "function") { rf.addEventListener("input", clr); rf.addEventListener("invalid", clr, true); }
    rf.onsubmit = (e) => {
      e.preventDefault(); const zh = _ssZh(), oi = _ssEl("billing-official-gb"), ri = _ssEl("billing-reset-day"), rb = _ssEl("billing-reconcile-result"), btn = _ssEl("btn-billing-reconcile"), gb = Number(oi ? oi.value : "");
      if (!Number.isFinite(gb) || gb < 0 || (oi && oi.value.trim() === "")) { if (rb) rb.textContent = _ssT("请输入有效的云控制台已用流量（GB）。", "Enter valid cloud billing GB."); return; }
      if (btn) btn.disabled = true; if (rb) rb.textContent = _ssT("正在核对...", "Reconciling...");
      fetch(safeUrl("/api/quota/reconcile"), { method: "POST", credentials: "same-origin", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ official_gb: gb, ...(ri?.value.trim() ? { official_reset_day: Number(ri.value) } : {}) }) }).then((r: any) => typeof r.text === "function" ? r.text().then((t) => { try { return t ? JSON.parse(t) : {}; } catch (_) { return {}; } }) : r.json()).then((d) => {
        if (!d?.ok) { if (rb) rb.textContent = d?.error || _ssT("核对未完成。", "Reconcile failed."); return; }
        const v = d.status === "aligned" ? _ssT("已对齐", "Aligned") : (d.status === "minor_drift" ? _ssT("轻微偏差", "Minor drift") : _ssT("差异偏大", "Discrepancy")), det = d.panel_reset_day && d.official_reset_day ? (zh ? `（面板每月 ${d.panel_reset_day} 号 vs 账单每月 ${d.official_reset_day} 号）` : ` (panel ${d.panel_reset_day} vs official ${d.official_reset_day})`) : "";
        const rt = d.reset_day_match === true ? _ssT(" · 重置日一致", " · Reset day matches") : (d.reset_day_match === false ? _ssT(" · 重置日不一致", " · Reset day mismatch") + det : "");
        if (rb) rb.textContent = `${v}：面板 ${d.panel_gb} GB / 云账单 ${d.official_gb} GB（差 ${Number(d.delta_gb) >= 0 ? "+" : ""}${d.delta_gb} GB，${d.delta_pct}%）${rt}`;
      }).catch(() => { if (rb) rb.textContent = _ssT("账单核对失败，请稍后重试。", "Failed to reconcile billing."); }).finally(() => { if (btn) btn.disabled = false; });
    };
  }
