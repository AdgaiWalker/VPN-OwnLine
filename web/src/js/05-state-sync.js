  function _ssEl(id) { return typeof document !== "undefined" && document.getElementById ? document.getElementById(id) : null; }
  function _ssZh() { return typeof isZh === "function" ? isZh() : true; }
  function _ssT(zhStr, enStr) { return _ssZh() ? zhStr : enStr; }
  function _ssState() { return typeof STATE !== "undefined" && STATE ? STATE : null; }
  function _ssUx(fn, arg) { if (typeof OwnlineUxTracker !== "undefined" && OwnlineUxTracker && OwnlineUxTracker[fn]) OwnlineUxTracker[fn](arg); }
  function _ssCanWrite(el) { return typeof OwnlineInputPin !== "undefined" && OwnlineInputPin ? OwnlineInputPin.canSystemWrite(el, document) : (document.activeElement !== el); }
  function _ssText(id, txt) { var el = _ssEl(id); if (el) el.textContent = txt; return el; }
  function _ssHide(id, hide) { var el = _ssEl(id); if (el) el.hidden = hide; return el; }
  function _ssTick(id, pct, min, max, title) {
    var el = _ssEl(id);
    if (!el) return;
    if (typeof pct === "number" && pct > 0 && pct <= max) { el.hidden = false; el.style.left = Math.max(min, Math.min(98, pct)) + "%"; el.title = title; }
    else el.hidden = true;
  }

  function jsonRequest(path, options) {
    options = options || { cache: "no-store" };
    if (!options.credentials) options.credentials = "same-origin";
    return fetch(safeUrl(path), options).then(function (r) { if (!r.ok) throw new Error("HTTP " + r.status); return r.json(); });
  }
  function setVisible(el, show, displayMode) { if (!el) return; el.hidden = !show; if (el.style) el.style.display = show ? (displayMode || "") : "none"; }

  function syncDashboardStateMachine() {
    const _ssEl = (id) => typeof document !== "undefined" && document.getElementById ? document.getElementById(id) : null;
    const _ssText = (id, txt) => { const el = _ssEl(id); if (el) el.textContent = txt; return el; };
    const _ssT = (z, e) => (typeof isZh === "function" ? isZh() : true) ? z : e;
    const _ssState = () => (typeof STATE !== "undefined" && STATE) ? STATE : {};
    var card = _ssEl("card-serving"), installTask = _ssEl("install-task");
    var installRunning = Boolean(installTask && !installTask.hidden && (!installTask.style || installTask.style.display !== "none"));
    var mutating = installRunning || Boolean(typeof window !== "undefined" && (window.isTogglingHy2 || window.isRelayMutating));
    var nodes = typeof NODES !== "undefined" && Array.isArray(NODES) ? NODES : [], statusMap = typeof STATUS !== "undefined" && STATUS ? STATUS : {};
    var hasDegradedNode = nodes.some(function (n) {
      if (!n || n.enabled === false) return false;
      var st = statusMap[n.name] || {};
      return (n.health && n.health !== "ok" && n.health !== "unknown") || st.ok === false || st.cn_ok === false;
    });
    var st = _ssState(), hasQuotaRisk = Boolean(st && (st.heroAnyTripped || st.quotaActionableWarn));
    var nextState = mutating ? "mutating" : (!nodes.length ? "onboarding" : (hasDegradedNode || hasQuotaRisk ? "attention" : "calm"));
    if (st) st.sceneState = nextState;
    if (card && card.dataset) card.dataset.sceneState = nextState;
    var eyebrow = _ssEl("stage-eyebrow");
    if (eyebrow) { eyebrow.textContent = nextState === "mutating" ? _ssT("正在后台同步服务器配置...", "Syncing server configuration…") : ""; eyebrow.hidden = nextState !== "mutating"; }
    var attBar = _ssEl("stage-attention-bar");
    if (attBar) {
      if (nextState === "attention") {
        _ssText("stage-attention-text", hasDegradedNode ? _ssT("检测到节点连接异常 · 点此查看并处理", "Server node needs attention · View & fix") : _ssT("流量接近保护熔断线 · 点此查看账单与额度", "Approaching quota circuit breaker · View billing"));
        setVisible(attBar, true, "block");
      } else setVisible(attBar, false);
    }
    return nextState;
  }
  function setOpsWorkspaceOpen(open) {
    var heroStage = _ssEl("hero-focus-stage"), opsWs = _ssEl("ops-workspace");
    if (!heroStage || !opsWs) return;
    function apply() {
      var vDash = _ssEl("view-dashboard"), vSetup = _ssEl("view-setup");
      if (open && vSetup && !vSetup.hidden && typeof window !== "undefined" && typeof window.switchScene === "function") { setVisible(vSetup, false); setVisible(vDash, true, "block"); }
      setVisible(heroStage, !open, "flex"); setVisible(opsWs, Boolean(open), "block");
      var card = _ssEl("card-serving"), toggleBtn = _ssEl("btn-toggle-ops");
      if (card) { if (open) card.setAttribute("data-ops-open", "true"); else if (typeof card.removeAttribute === "function") card.removeAttribute("data-ops-open"); }
      if (toggleBtn && typeof toggleBtn.setAttribute === "function") toggleBtn.setAttribute("aria-expanded", String(Boolean(open)));
      _ssText("ops-nav-label", open ? _ssT("返回连接", "Connect") : _ssT("管理与账单", "Manage & Billing"));
    }
    var reduceMotion = typeof window !== "undefined" && window.matchMedia && window.matchMedia("(prefers-reduced-motion: reduce)").matches;
    if (typeof document !== "undefined" && typeof document.startViewTransition === "function" && !reduceMotion) {
      try { document.startViewTransition({ update: apply, types: [open ? "forward" : "backward"] }); } catch (_) { apply(); }
    } else apply();
  }

  if (typeof window !== "undefined") {
    window.ownlineSyncSceneState = syncDashboardStateMachine;
    window.ownlineOpenOpsWorkspace = function (scrollIssue) { _ssUx("markOpsOpened"); setOpsWorkspaceOpen(true); if (scrollIssue && typeof window.ownlineScrollToIssue === "function") setTimeout(function () { window.ownlineScrollToIssue(); }, 60); };
    window.ownlineCloseOpsWorkspace = function () { setOpsWorkspaceOpen(false); _ssUx("finishEpisode", "completed"); };
    window.ownlineToggleOpsWorkspace = function () { var opsWs = _ssEl("ops-workspace"), isOpen = Boolean(opsWs && !opsWs.hidden); if (!isOpen) _ssUx("markOpsOpened"); setOpsWorkspaceOpen(!isOpen); if (isOpen) _ssUx("finishEpisode", "completed"); };
  }

  function syncHeroQuotaSummary() {
    const _ssEl = (id) => typeof document !== "undefined" && document.getElementById ? document.getElementById(id) : null;
    const _ssText = (id, txt) => { const el = _ssEl(id); if (el) el.textContent = txt; return el; };
    const _ssHide = (id, hide) => { const el = _ssEl(id); if (el) el.hidden = hide; return el; };
    const _ssT = (z, e) => (typeof isZh === "function" ? isZh() : true) ? z : e;
    var zh = typeof isZh === "function" ? isZh() : true, st = (typeof STATE !== "undefined" && STATE) ? STATE : {};
    var overallPct = st && typeof st.heroOverallPct === "number" ? st.heroOverallPct : 0;
    var anyTripped = !!(st && st.heroAnyTripped), bottleneck = st ? st.relayBottleneck : null;
    var tot = st && st.trafficReport ? st.trafficReport.total : null;
    var runway = tot ? tot.runway : null, cycle = tot ? tot.cycle : null, bNode = runway ? runway.bottleneck_node : null;
    var isRelayBottle = !!(bottleneck && bottleneck.is_relay_bottleneck) || !!(bNode && bNode.role === "relay" && runway.topology && runway.topology.length > 1);
    var breakerPct = runway && runway.breaker_pct != null ? Math.round(runway.breaker_pct) : 85;
    var relayUsedPct = bNode && bNode.used_pct != null ? Number(bNode.used_pct) : 0;
    var safeBeforeBreaker = runway && runway.safe_before_breaker_gb != null ? Number(runway.safe_before_breaker_gb) : null;
    var willHitBreaker = Boolean(runway && runway.will_hit_breaker);
    var isActionableRelayBottle = isRelayBottle && (willHitBreaker || relayUsedPct >= Math.max(60, breakerPct - 20) || (safeBeforeBreaker != null && safeBeforeBreaker <= 50));
    var isTrippedNow = anyTripped || (safeBeforeBreaker != null && safeBeforeBreaker <= 0) || overallPct >= breakerPct;
    var isHighOverall = overallPct >= Math.max(50, breakerPct - 10), isStale = !!(st && st.usageFresh === false);
    if (st) st.quotaActionableWarn = Boolean(isTrippedNow || isActionableRelayBottle || willHitBreaker || isHighOverall);

    var elStale = _ssEl("quota-stale-note");
    if (elStale) { elStale.hidden = !isStale; elStale.textContent = isStale ? _ssT("流量采样超过 30 分钟未刷新，当前展示最近快照", "Sample older than 30m · showing latest snapshot") : ""; }
    var elStatus = _ssEl("quota-hero-status");
    if (elStatus) {
      var sMeta = isTrippedNow ? ["bad", "已熔断", "Tripped"] : isActionableRelayBottle ? ["warn", "跳板预警", "Relay Cap"] : (willHitBreaker || isHighOverall) ? ["warn", "预警", "Warning"] : ["ok", "充足", "Healthy"];
      elStatus.textContent = zh ? sMeta[1] : sMeta[2]; elStatus.className = "tag quota-status-tag " + sMeta[0];
      elStatus.title = isStale ? _ssT("采样快照待刷新", "Snapshot awaiting refresh") : "";
    }
    var elSafe = _ssEl("quota-hero-nodes-safe");
    if (elSafe) {
      var daysRem = cycle && cycle.days_remaining != null ? cycle.days_remaining : null, staleSuffix = isStale ? _ssT(" · 快照待刷新", " · stale snapshot") : "";
      if (isTrippedNow) {
        elSafe.textContent = _ssT("节点流量已达保护熔断线", "Traffic reached protection circuit breaker") + staleSuffix; elSafe.className = "quota-strip-alert is-bad"; setVisible(elSafe, true, "block");
      } else if (isActionableRelayBottle) {
        var rName = (bottleneck && bottleneck.relay_name) || (bNode && bNode.name) || "relay";
        var safeRem = safeBeforeBreaker != null ? Math.round(safeBeforeBreaker * 10) / 10 : (bottleneck ? Math.round(Number(bottleneck.relay_remaining_gb) * 10) / 10 : 0);
        var resetSuffix = daysRem != null ? (daysRem === 0 ? _ssT(" · 今日重置", " · resets today") : (zh ? " · " + daysRem + " 天后重置" : " · resets in " + daysRem + "d")) : "";
        elSafe.textContent = (zh ? "短板 " + rName + " · 距 " + breakerPct + "% 熔断余 " + safeRem + " GB" + resetSuffix : "Bottleneck " + rName + " · " + safeRem + " GB to " + breakerPct + "% cap" + resetSuffix) + staleSuffix;
        elSafe.className = "quota-strip-alert is-warn"; setVisible(elSafe, true, "block");
      } else if (willHitBreaker && runway && runway.projected_days_to_breaker != null) {
        elSafe.textContent = (zh ? "按近 7 日消耗速度，预计 " + runway.projected_days_to_breaker + " 天后触达 " + breakerPct + "% 熔断线" : "At 7d pace, estimated " + runway.projected_days_to_breaker + "d until " + breakerPct + "% cap") + staleSuffix;
        elSafe.className = "quota-strip-alert is-warn"; setVisible(elSafe, true, "block");
      } else { elSafe.textContent = ""; elSafe.className = "quota-strip-alert"; setVisible(elSafe, false); }
    }
    syncDashboardStateMachine();
  }
  function renderTrafficBreakdown(report) {
    if (!report) return;
    var st = _ssState(), zh = _ssZh(), tot = report.total || {}, guide = tot.guidance || {}, runway = tot.runway || null, cycle = tot.cycle || null, meta = tot.data_meta || {};
    var series = Array.isArray(tot.daily_series) ? tot.daily_series : [];
    if (st) { st.trafficReport = report; st.relayBottleneck = guide.bottleneck && guide.bottleneck.is_relay_bottleneck ? guide.bottleneck : null; }

    _ssTick("quota-time-tick", cycle ? cycle.elapsed_pct : null, 2, 100, zh ? "周期时间已过 " + (cycle && cycle.elapsed_pct) + "%" : "Billing cycle " + (cycle && cycle.elapsed_pct) + "% elapsed");
    var bPct = runway && typeof runway.breaker_pct === "number" ? runway.breaker_pct : null;
    _ssTick("quota-breaker-tick", bPct, 4, 99.999, zh ? "保护熔断阈值 " + bPct + "%" : "Circuit breaker threshold " + bPct + "%");

    var breakerPctLbl = runway && runway.breaker_pct != null ? Math.round(runway.breaker_pct) : 85;
    _ssText("quota-cycle-lbl", _ssT("周期重置", "Cycle Reset"));
    var safeVal = runway && runway.safe_before_breaker_gb != null ? runway.safe_before_breaker_gb : guide.remaining_gb;
    _ssText("quota-hero-rem", (safeVal != null ? safeVal : "--") + " GB");
    _ssText("quota-runway-sub", runway && runway.safe_before_breaker_gb <= 0 ? _ssT("已触发熔断", "Breaker tripped")
      : (runway && runway.effective_remaining_gb != null ? (zh ? "(距 " + breakerPctLbl + "% 熔断 · 账单余 " + runway.effective_remaining_gb + "G)" : "(to " + breakerPctLbl + "% cap · " + runway.effective_remaining_gb + "G bill)") : ""));
    var avg7 = runway && runway.avg_7d_gb != null ? runway.avg_7d_gb : tot.today_gb;
    _ssText("quota-avg-7d", avg7 != null ? avg7 + _ssT(" GB/天", " GB/d") : "--");
    var dRem = cycle && cycle.days_remaining != null ? cycle.days_remaining : guide.days_remaining;
    _ssText("quota-cycle-rem", dRem != null ? (dRem === 0 ? _ssT("今日重置", "Resets today") : (zh ? dRem + " 天后重置" : "Resets in " + dRem + "d")) : "--");
    _ssText("quota-cycle-pct", cycle && cycle.elapsed_pct != null ? (zh ? "周期已过 " + cycle.elapsed_pct + "%" : cycle.elapsed_pct + "% elapsed") : "");

    var chartWrap = _ssEl("quota-chart-wrap"), chartSvg = _ssEl("quota-chart-svg"), chartCold = _ssEl("quota-chart-cold"), chartAxis = _ssEl("quota-chart-axis");
    var todayVal = tot.today_gb != null ? tot.today_gb : 0, yestVal = tot.yesterday_gb != null ? tot.yesterday_gb : 0;
    var defaultReadout = zh ? "今日 " + todayVal + " · 昨日 " + yestVal + " GB" : "Today " + todayVal + " · Yest " + yestVal + " GB";
    _ssText("quota-chart-readout", defaultReadout);

    var histDays = typeof meta.history_days === "number" ? meta.history_days : series.filter(function (s) { return !s.missing; }).length;
    if (series.length && histDays > 1 && chartSvg && chartWrap) {
      chartWrap.hidden = false; if (chartCold) chartCold.hidden = true; if (chartAxis) chartAxis.hidden = false;
      var dailyBudget = runway && runway.daily_budget_gb > 0 ? runway.daily_budget_gb : 0, maxGb = 0.5;
      series.forEach(function (it) { if (!it.missing && it.gb > maxGb) maxGb = it.gb; });
      if (dailyBudget > 0 && dailyBudget <= maxGb * 1.4 && dailyBudget > maxGb) maxGb = dailyBudget * 1.1;

      var svgW = 560, svgH = 72, padTop = 8, padBottom = 6, plotH = svgH - padTop - padBottom, stepW = svgW / series.length, barW = Math.max(10, Math.floor(stepW * 0.42));
      var parts = ['<line class="qbar-baseline" x1="0" y1="' + (svgH - padBottom) + '" x2="' + svgW + '" y2="' + (svgH - padBottom) + '"></line>'];
      if (dailyBudget > 0 && dailyBudget <= maxGb) {
        var budY = Math.round((padTop + plotH - (dailyBudget / maxGb) * plotH) * 10) / 10;
        parts.push('<line class="qbar-budget-line" x1="0" y1="' + budY + '" x2="' + svgW + '" y2="' + budY + '"></line>');
      }
      series.forEach(function (item, idx) {
        var colX = Math.round(idx * stepW * 10) / 10, rectX = Math.round((colX + (stepW - barW) / 2) * 10) / 10;
        var h = item.missing ? 3 : Math.max(4, Math.round((item.gb / maxGb) * plotH * 10) / 10), y = Math.round((svgH - padBottom - h) * 10) / 10;
        var cls = item.missing ? "qbar qbar-missing" : (idx === series.length - 1 ? "qbar qbar-today" : (dailyBudget > 0 && item.gb > dailyBudget ? "qbar qbar-over" : "qbar"));
        var ariaLbl = item.label + ": " + (item.missing ? _ssT("无采样", "no sample") : item.gb + " GB");
        parts.push('<g class="qbar-col" tabindex="0" role="listitem" aria-label="' + esc(ariaLbl) + '" data-label="' + esc(item.label) + '" data-gb="' + esc(String(item.gb)) + '" data-missing="' + (item.missing ? "1" : "0") + '"><rect class="qbar-hit" x="' + colX + '" y="0" width="' + stepW + '" height="' + svgH + '" rx="4" fill="transparent"></rect><rect class="' + cls + '" x="' + rectX + '" y="' + y + '" width="' + barW + '" height="' + h + '" rx="3"></rect></g>');
      });
      chartSvg.innerHTML = parts.join("");
      if (!chartSvg.dataset.boundReadout) {
        chartSvg.dataset.boundReadout = "1";
        var showCol = function (ev) {
          var col = ev.target && ev.target.closest ? ev.target.closest(".qbar-col") : null;
          if (col) _ssText("quota-chart-readout", (col.getAttribute("data-label") || "") + " · " + (col.getAttribute("data-missing") === "1" ? _ssT("无采样", "No sample") : (col.getAttribute("data-gb") || "0") + " GB"));
        };
        var resetCol = function () { if (chartSvg.dataset.defaultReadout) _ssText("quota-chart-readout", chartSvg.dataset.defaultReadout); };
        ["mouseover", "focusin", "click"].forEach(function (ev) { chartSvg.addEventListener(ev, showCol); });
        ["mouseleave", "focusout"].forEach(function (ev) { chartSvg.addEventListener(ev, resetCol); });
      }
      chartSvg.dataset.defaultReadout = defaultReadout;
      var budgetEl = _ssEl("quota-chart-budget");
      if (budgetEl) { budgetEl.hidden = !(dailyBudget > 0); budgetEl.textContent = dailyBudget > 0 ? _ssT("日均预算 ", "Budget ") + dailyBudget + "G" : ""; }
      _ssText("quota-axis-start", series[0].label); _ssText("quota-axis-mid", series[Math.floor(series.length / 2)].label); _ssText("quota-axis-end", _ssT("今天", "Today"));
    } else if (chartWrap && chartCold) {
      chartWrap.hidden = true; if (chartAxis) chartAxis.hidden = true; chartCold.hidden = false;
      chartCold.textContent = zh ? "今日已用 " + todayVal + " GB · 采样积累中，连续运行后自动呈现 14 日趋势" : "Today " + todayVal + " GB · Collecting samples for 14-day trend";
    }

    var topoEl = _ssEl("quota-topology-list"), topo = runway && Array.isArray(runway.topology) ? runway.topology : [];
    if (topoEl) {
      if (topo.length > 1) {
        topoEl.hidden = false;
        topoEl.innerHTML = '<div class="quota-topo-title">' + _ssT("链路木桶分布", "Path Bottleneck") + "</div>" + topo.map(function (item, idx) {
          var isB = idx === 0 && runway && runway.bottleneck_node && runway.bottleneck_node.host === item.host;
          var role = item.role === "relay" ? _ssT("中转", "Relay") : _ssT("出口", "Exit");
          var tag = isB ? role + " · " + _ssT("瓶颈", "Cap") : role;
          var pctRatio = Math.max(0, Math.min(1, Number(item.used_pct || 0) / 100));
          var fillCls = item.tripped ? "quota-topo-bar tripped" : (item.used_pct >= breakerPctLbl - 10 ? "quota-topo-bar warn" : "quota-topo-bar");
          var tail = isB ? (zh ? " · 距熔断 " + item.safe_before_breaker_gb + "G" : " · " + item.safe_before_breaker_gb + "G safe") : "";
          return '<div class="quota-topo-row"><span class="quota-topo-name">' + esc(item.name) + ' <span class="quota-topo-role' + (isB ? " warn" : "") + '">' + esc(tag) + '</span></span><span class="' + fillCls + '" aria-hidden="true"><i style="--pct:' + pctRatio + '"></i>' + (breakerPctLbl > 0 && breakerPctLbl < 100 ? '<span class="quota-topo-tick" style="left:' + breakerPctLbl + '%"></span>' : "") + '</span><span class="quota-topo-stat">' + (Math.round(Number(item.used_gb || 0) * 10) / 10) + " / " + Math.round(item.total_gb) + ' GB <span class="muted">(' + Math.round(item.used_pct) + "%" + tail + ")</span></span></div>";
        }).join("");
      } else { topoEl.hidden = true; topoEl.innerHTML = ""; }
    }
    syncHeroQuotaSummary();
  }

  function setQuotaMessage(box, message) { box.innerHTML = '<h2 class="quota-heading">服务器流量</h2><div class="small muted">' + esc(message) + "</div>"; }
  function renderQuotaList(nodes, quota) {
    var box = _ssEl("quota-list-container");
    if (!box) return;
    var st = _ssState();
    if (st) st.usageFresh = quota && typeof quota.usage_fresh === "boolean" ? quota.usage_fresh : true;
    var groups = quota && Array.isArray(quota.guards) ? quota.guards : null;
    if (!groups) {
      var seen = {};
      groups = (nodes || []).filter(function (n) { var h = n.host || n.ip; if (!h || seen[h]) return false; seen[h] = true; return true; }).map(function (n) {
        return { ip: n.host || n.ip, name: n.name, used_gb: n.used_gb != null ? n.used_gb : null, total_gb: n.total_gb != null ? n.total_gb : null, percent: n.percent != null ? n.percent : null, status: n.quota_status || "unknown", control_supported: n.quota_control_managed === true, reset_day: n.reset_day != null ? n.reset_day : null };
      });
    }
    if (!groups.length) { setQuotaMessage(box, nodes && nodes.length ? "暂无流量统计" : "暂无服务器流量数据"); return; }

    var totalUsed = 0, totalCap = 0, egressUsed = 0, egressCap = 0;
    groups.forEach(function (g) {
      var match = (nodes || []).find(function (n) { return n.host === g.ip || n.ip === g.ip; });
      var u = g.used_gb != null ? Number(g.used_gb) : 0, t = g.total_gb != null ? Number(g.total_gb) : 0;
      totalUsed += u; totalCap += t;
      if (!(match && (match.role === "relay" || match.role === "standalone"))) { egressUsed += u; egressCap += t; }
    });
    if (egressCap <= 0) { egressUsed = totalUsed; egressCap = totalCap; }

      var el = _ssEl("quota-hero-banner");
      if (el) {
        if (egressCap > 0) {
          var overallPct = Math.min(100, Math.round((egressUsed / egressCap) * 100));
          _ssText("quota-hero-used", String(Math.round(egressUsed * 10) / 10)); _ssText("quota-hero-total", Math.round(egressCap) + " GB"); _ssText("quota-hero-percent", "(" + overallPct + "%)");
          if (!(st && st.trafficReport && st.trafficReport.total && st.trafficReport.total.runway)) _ssText("quota-hero-rem", Math.max(0, Math.round((egressCap - egressUsed) * 100) / 100) + " GB");
          var elFill = _ssEl("quota-hero-fill");
          if (elFill) { elFill.style.setProperty("--pct", String(Math.max(0, Math.min(1, overallPct / 100)))); elFill.className = overallPct >= 85 ? "is-tripped" : (overallPct >= 75 ? "is-warn" : ""); }
          if (st) { st.heroOverallPct = overallPct; st.heroAnyTripped = groups.some(function (g) { return g.status === "tripped" || (g.percent && g.percent >= 85); }); }
          syncHeroQuotaSummary(); setVisible(el, true, "block");
        } else setVisible(el, false);
      }

    var hostNodes = nodes || [];
    var rowsHtml = groups.map(function (g) {
      var related = hostNodes.filter(function (n) { return (n.host || n.ip) === g.ip; });
      var valid = g.used_gb != null && g.total_gb != null && Number.isFinite(Number(g.used_gb)) && Number.isFinite(Number(g.total_gb)) && Number(g.total_gb) > 0;
      var usage = valid ? Math.round(Number(g.used_gb)) + " / " + Math.round(Number(g.total_gb)) + " GB" : (g.used_gb != null ? "已统计 " + (Math.round(Number(g.used_gb) * 10) / 10) + " GB（未设上限）" : "暂无流量统计");
      var pct = Number.isFinite(Number(g.percent)) ? Math.max(0, Math.min(100, Number(g.percent))) : (valid ? Math.round((Number(g.used_gb) / Number(g.total_gb)) * 100) : null);
      var name = g.name && g.name !== g.ip ? g.name : (related[0] && related[0].name) || g.ip || "服务器";
      var tone = g.status === "tripped" ? " tripped" : (pct != null && pct >= 80 ? " warn" : ""), barW = pct != null ? pct : 0;
      return '<div class="quota-table-row"><div class="quota-col-name"><span class="q-dot' + tone + '"></span><b>' + esc(name) + "</b>" + (g.control_supported === false ? ' <span class="tag tag-compact">仅告警</span>' : "") + '</div><div class="quota-col-progress"><div class="bar' + tone + '" role="progressbar" aria-label="' + esc(name) + ' 流量使用进度" aria-valuemin="0" aria-valuemax="100" aria-valuenow="' + barW + '"><i style="--pct:' + (barW / 100) + '"></i></div></div><div class="quota-col-stat">' + esc(usage) + (pct != null ? ' <span class="small muted">(' + Math.round(pct) + "%)</span>" : "") + "</div></div>";
    }).join("");
    box.innerHTML = '<div class="quota-list-head"><h2 class="quota-heading">服务器流量</h2></div><div class="quota-table-head"><span>服务器</span><span>配额进度</span><span class="quota-col-right">已用 / 总额</span></div><div class="quota-table-body">' + rowsHtml + "</div>";
  }

  function setAvailability(text, detail) { _ssText("unready-title", text); _ssText("unready-note", detail); }
  var refreshStateAbortController = null;
  function refreshState() {
    if (typeof window !== "undefined" && (window.isTogglingHy2 || window.isRelayMutating)) return;
    const _ssEl = (id) => typeof document !== "undefined" && document.getElementById ? document.getElementById(id) : null;
    const _ssText = (id, txt) => { const el = _ssEl(id); if (el) el.textContent = txt; return el; };
    const _ssHide = (id, hide) => { const el = _ssEl(id); if (el) el.hidden = hide; return el; };
    const _ssT = (z, e) => (typeof isZh === "function" ? isZh() : true) ? z : e;
    const _ssCanWrite = (el) => typeof OwnlineInputPin !== "undefined" && OwnlineInputPin && OwnlineInputPin.canSystemWrite ? OwnlineInputPin.canSystemWrite(el) : (typeof document === "undefined" || document.activeElement !== el);
    if (refreshStateAbortController) { try { refreshStateAbortController.abort(); } catch (_) {} }
    refreshStateAbortController = typeof AbortController !== "undefined" ? new AbortController() : null;
    var signal = refreshStateAbortController ? refreshStateAbortController.signal : undefined;
    var pill = _ssEl("status-pill"), pillText = _ssEl("status-text"), readyBox = _ssEl("client-ready-box"), unready = _ssEl("client-unready-box");
    var quotaSettings = _ssEl("quota-settings"), quotaBox = _ssEl("quota-list-container"), btn = _ssEl("btn-enter-setup");

    if (location.protocol === "file:") {
      pillText.textContent = "本地预览"; _ssText("status-dot", "");
      var sInit = _ssEl("serving-node-ip"); if (sInit) { setVisible(sInit, true); sInit.textContent = "离线演示环境"; }
      setAvailability("连接就绪 · 演示模式", "运行于离线预览环境，展示模拟连接数据。");
      setVisible(readyBox, true, "block"); setVisible(unready, false); setVisible(quotaSettings, false);
      BASE_SUB_URL = "https://vpn.example.com/s/demotoken123"; wireLinks(true);
      NODES = [
        { name: "香港 · HK01", host: "203.0.113.10", port: 443, role: "relay", enabled: true, exit_ip: "203.0.113.10", exit_country: "HK", health: "ok", used_gb: 20, total_gb: 500, percent: 4 },
        { name: "日本 · JP01", host: "198.51.100.15", port: 443, role: "exit", enabled: true, exit_ip: "198.51.100.15", exit_country: "JP", health: "ok", used_gb: 120, total_gb: 500, percent: 24, isp: { type: "socks", server: "198.51.100.88", server_port: 10808, username: "res_user" } },
        { name: "新加坡 · SG01", host: "203.0.113.20", port: 8443, role: "exit", enabled: true, exit_ip: "203.0.113.20", exit_country: "SG", health: "ok", used_gb: 60, total_gb: 500, percent: 12 },
        { name: "美西 · US01", host: "198.51.100.30", port: 443, role: "exit", enabled: true, exit_ip: "198.51.100.30", exit_country: "US", health: "ok", used_gb: 200, total_gb: 500, percent: 40 }
      ];
      STATUS = { "香港 · HK01": { ok: true, cn_ok: true, latency: 28, cn_latency: 24 }, "日本 · JP01": { ok: true, cn_ok: true, latency: 65, cn_latency: 58 }, "新加坡 · SG01": { ok: true, cn_ok: true, latency: 85, cn_latency: 72 }, "美西 · US01": { ok: true, cn_ok: true, latency: 145, cn_latency: 160 } };
      var mockQuota = { guards: NODES.map(function (n) { return { ip: n.host, name: n.name, used_gb: n.used_gb, total_gb: n.total_gb, percent: n.percent, status: "normal", control_supported: true }; }) };
      STATE.quota = mockQuota; renderNodes(NODES, STATUS, mockQuota); renderQuotaList(NODES, mockQuota);
      STATE.allLogs = [
        { ts: "2026-11-02 10:24:11", level: "INFO", source: "SUB", message: "订阅配置已同步更新（共 4 个节点）。" },
        { ts: "2026-11-02 09:17:36", level: "INFO", source: "SYS", message: "服务器 HK01 流量统计已更新：20 / 500 GB (4%)。" },
        { ts: "2026-11-02 08:03:22", level: "WARN", source: "SYS", message: "本地预览模式未连接管理后端。" }
      ];
      STATE.logStatus = "ready"; renderLogs(); return;
    }

    Promise.allSettled([
      jsonRequest("/api/settings", { signal: signal }), jsonRequest("/api/nodes", { signal: signal }),
      jsonRequest("/api/quota/guard", { signal: signal }), jsonRequest("/api/status.json?_t=" + Date.now(), { signal: signal })
    ]).then(function (res) {
      if ((signal && signal.aborted) || (typeof window !== "undefined" && (window.isTogglingHy2 || window.isRelayMutating))) return;
      var settings = res[0].status === "fulfilled" ? res[0].value : null, nodes = res[1].status === "fulfilled" && Array.isArray(res[1].value) ? res[1].value : null;
      var quota = res[2].status === "fulfilled" && res[2].value && res[2].value.ok === true ? res[2].value : null;
      STATUS = res[3].status === "fulfilled" && res[3].value ? res[3].value : { _unavailable: true };
      var mh = _ssEl("management-help"), modernBackend = !!(settings && Number.isInteger(settings.quota_threshold)), canRestore = !!(settings && settings.backup_restore_supported === true);
      if (mh) mh.style.display = settings && settings.ok === true ? "" : "none";
      var restoreBtn = _ssEl("backup-restore"); if (restoreBtn) restoreBtn.disabled = !canRestore;
      if (settings && settings.ok === true && !canRestore) _ssText("backup-note", _ssT("当前服务器后端不支持备份恢复。", "Backup restore is not supported by current server backend."));
      if (settings && settings.ok === true) {
        if (settings.domain) _ssText("current-domain-tag", settings.domain);
        if (settings.version && typeof window.ownlineUpdateVersionBadges === "function") window.ownlineUpdateVersionBadges(settings.version);
        jsonRequest("/api/password/state", { signal: signal }).then(function (r) { if (!signal || !signal.aborted) { var cp = _ssEl("change-password-link"); if (cp) cp.style.display = r.ok === true ? "" : "none"; } }).catch(function () { var cp = _ssEl("change-password-link"); if (cp) cp.style.display = "none"; });
      }
      jsonRequest("/api/traffic/stats", { signal: signal }).then(function (ts) { if (!signal || !signal.aborted) renderTrafficBreakdown(ts); }).catch(function () {});

      STATE.csrfToken = ""; STATE.tencentConfigured = !!(settings && settings.tencent_configured === true);
      var canDiscover = !!STATE.csrfToken || !!(settings && settings.tencent_discovery === true) || STATE.tencentConfigured;
      STATE.nodeCheckAvailable = !!(settings && settings.node_check_supported === true);
      setOtherCheckBusy(!!otherCheckController);
      var otherStatusEl = _ssEl("other-connect-status");
      if (otherStatusEl) {
        if (!STATE.nodeCheckAvailable) { otherStatusEl.textContent = _ssT("网页连接检测暂不可用，可使用免密终端接入。", "Web connection check unavailable; use Terminal Join."); if (otherStatusEl.dataset) otherStatusEl.dataset.unavail = "1"; }
        else if (otherStatusEl.dataset && otherStatusEl.dataset.unavail === "1") { otherStatusEl.textContent = ""; delete otherStatusEl.dataset.unavail; }
      }
      var tcSidEl = _ssEl("tc-sid"), tcSkeyEl = _ssEl("tc-skey"), tcFieldsEl = _ssEl("tc-credential-fields"), tcStatusEl = _ssEl("tc-read-status");
      var tcBusy = Boolean(STATE.tcLookupBusy || (tcSidEl && !_ssCanWrite(tcSidEl)) || (tcSkeyEl && !_ssCanWrite(tcSkeyEl)));
      if (!tcBusy) [tcSidEl, tcSkeyEl, _ssEl("btn-tc-read")].forEach(function (el) { if (el) el.disabled = !canDiscover; });
      setVisible(tcFieldsEl, true);
      if (STATE.tencentConfigured && !tcBusy) {
        if (tcFieldsEl) tcFieldsEl.open = false;
        if (tcStatusEl) { tcStatusEl.className = "small text-ok"; tcStatusEl.textContent = _ssT("已绑定服务器默认腾讯云账号", "Server default credentials linked"); }
      } else if (tcStatusEl && !tcBusy && !(tcStatusEl.className && tcStatusEl.className.indexOf("text-bad") >= 0)) {
        tcStatusEl.className = "small muted"; tcStatusEl.textContent = canDiscover ? "" : _ssT("当前后端未开启腾讯云 API 自动发现。", "Tencent Cloud API auto-discovery is disabled.");
      }

      NODES = nodes || []; if (typeof window !== "undefined") window.NODES = NODES;
      var servingEl = _ssEl("serving-node-ip"), nodesSec = _ssEl("nodes-section");
      if (nodes) { _ssText("serving-node-title", _ssT("连接本机", "Connect This Device")); if (servingEl) { setVisible(servingEl, false); servingEl.textContent = ""; } if (nodesSec) nodesSec.hidden = nodes.length === 0; }
      else { if (servingEl) { setVisible(servingEl, true); servingEl.textContent = _ssT("无法获取服务器状态", "Unable to reach server"); } if (nodesSec) nodesSec.hidden = false; }
      if (btn) { var aText = _ssT("添加节点", "Add Node"); btn.title = aText; btn.setAttribute("aria-label", aText); }
      setVisible(_ssEl("btn-manage-servers"), false);
      pill.className = "pill-preview";
      pillText.textContent = location.protocol === "file:" ? _ssT("本地预览", "Local Preview") : (nodes && nodes.length ? _ssT("检测中...", "Checking…") : _ssT("未连接节点", "No Nodes Connected"));

      var url = settings && typeof settings.sub_url === "string" ? settings.sub_url : "";
      try { var p = new URL(url); if ((p.protocol !== "https:" && p.protocol !== "http:") || !p.host) url = ""; } catch (_) { url = ""; }
      BASE_SUB_URL = url.replace(/\/$/, "");
      if (BASE_SUB_URL) {
        var eligible = !!nodes && nodes.some(function (n) { var lc = n.lifecycle || {}, h = n.health || "unknown"; return n.enabled !== false && !n.cleanup_pending && lc.state !== "disabled" && lc.state !== "expired" && (h === "ok" || h === "unknown"); });
        wireLinks(eligible); setVisible(unready, false); setVisible(readyBox, true, "block");
        _ssHide("btn-retry-state", true); _ssHide("btn-onboarding-setup", true);
      } else {
        setVisible(readyBox, false); setVisible(unready, true, "flex");
        var isZero = Boolean(nodes && !nodes.length);
        _ssHide("unready-copy-wrap", isZero); _ssHide("unready-quiet-actions", !isZero); _ssHide("btn-retry-state", isZero); _ssHide("btn-onboarding-setup", !isZero);
        if (isZero) setAvailability("", "");
        else if (settings && settings.ok) setAvailability(_ssT("订阅链接暂不可用", "Subscription link unavailable"), _ssT("请检查服务器管理端配置。", "Please check server management settings."));
        else setAvailability(_ssT("未连接到管理后端", "Not connected to management backend"), _ssT("请通过受保护的管理后台地址访问，当前无法校验服务器状态。", "Please access via protected admin portal."));
      }

      var recCard = _ssEl("billing-reconcile-card");
      if (quota) {
        STATE.quota = quota;
        var threshold = quota.watermarks && quota.watermarks.tripped, showQSet = modernBackend && Number.isInteger(threshold) && threshold >= 1 && threshold <= 100;
        setVisible(quotaSettings, showQSet, "block"); setVisible(recCard, modernBackend, "block");
        var qInput = _ssEl("quota-threshold"); if (showQSet && qInput && _ssCanWrite(qInput)) qInput.value = threshold;
        renderQuotaList(NODES, quota);
      } else {
        STATE.quota = null; setVisible(quotaSettings, false); setVisible(recCard, false);
        if (nodes && nodes.length) renderQuotaList(nodes, null); else setQuotaMessage(quotaBox, "暂无流量统计");
      }
      renderNodes(NODES, STATUS, quota);
      if ((!NODES || !NODES.length) && typeof paintStatus === "function") paintStatus();
      if (NODES && NODES.length) {
        var probe = typeof ownlineProbeLocalPing === "function" ? ownlineProbeLocalPing : (typeof window !== "undefined" ? window.ownlineProbeLocalPing : null);
        if (typeof probe === "function") setTimeout(function () { probe(); }, 150);
      }
      updateServerCountBadges(); syncDashboardStateMachine();
    });
  }

  function updateServerCountBadges() {
    var zh = _ssZh(), nodes = typeof NODES !== "undefined" && Array.isArray(NODES) ? NODES : [], hosts = {};
    nodes.forEach(function (n) { var h = n.host || n.ip; if (h) hosts[h] = true; });
    var count = Object.keys(hosts).length || nodes.length;
    _ssText("nodes-count-badge", count ? (zh ? count + " 台服务器" : count + (count > 1 ? " servers" : " server")) : "");
    var servingIp = _ssEl("serving-node-ip");
    if (servingIp) { setVisible(servingIp, !count); servingIp.textContent = count ? "" : _ssT("暂无节点连接", "No nodes connected"); }
    syncHeroQuotaSummary();
  }
  if (typeof window !== "undefined") {
    window.ownlineUpdateServerCountBadges = updateServerCountBadges; window.ownlineRenderTrafficBreakdown = renderTrafficBreakdown;
    window.ownlineRenderQuotaList = renderQuotaList; window.ownlineRetryState = function () { refreshState(); if (typeof fetchLogs === "function") fetchLogs(); };
  }

  function initQuotaSettings() {
    const _ssEl = (id) => typeof document !== "undefined" && document.getElementById ? document.getElementById(id) : null;
    const _ssZh = () => typeof isZh === "function" ? isZh() : true;
    const _ssT = (z, e) => _ssZh() ? z : e;
    _ssEl("quota-form").onsubmit = function (event) {
      event.preventDefault();
      var input = _ssEl("quota-threshold"), note = _ssEl("quota-note"), value = Number(input.value);
      if (!Number.isInteger(value) || value < 1 || value > 100) { note.textContent = "请输入 1 至 100 之间的整数"; return; }
      note.textContent = "正在保存...";
      jsonRequest("/api/quota/settings", { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ threshold: value }) })
        .then(function (r) { if (!r.ok) throw new Error("Save failed"); if (typeof OwnlineInputPin !== "undefined" && OwnlineInputPin) OwnlineInputPin.clearDirty(input); note.textContent = "阈值已保存，节点保护状态已刷新。"; refreshState(); })
        .catch(function () { note.textContent = "保存失败，请稍后重试"; });
    };
    var recForm = _ssEl("billing-reconcile-form");
    if (!recForm) return;
    var clearRec = function () { _ssText("billing-reconcile-result", ""); };
    if (typeof recForm.addEventListener === "function") { recForm.addEventListener("input", clearRec); recForm.addEventListener("invalid", clearRec, true); }
    recForm.onsubmit = function (event) {
      event.preventDefault();
      var zh = _ssZh(), offInput = _ssEl("billing-official-gb"), rdayInput = _ssEl("billing-reset-day"), resBox = _ssEl("billing-reconcile-result"), btn = _ssEl("btn-billing-reconcile");
      var officialGb = Number(offInput ? offInput.value : "");
      if (!Number.isFinite(officialGb) || officialGb < 0 || (offInput && offInput.value.trim() === "")) { if (resBox) resBox.textContent = _ssT("请输入有效的云控制台已用流量（GB）。", "Enter valid cloud billing GB."); return; }
      var payload = { official_gb: officialGb };
      if (rdayInput && rdayInput.value.trim() !== "") payload.official_reset_day = Number(rdayInput.value);
      if (btn) btn.disabled = true;
      if (resBox) resBox.textContent = _ssT("正在核对...", "Reconciling...");
      fetch(safeUrl("/api/quota/reconcile"), { method: "POST", credentials: "same-origin", headers: { "Content-Type": "application/json" }, body: JSON.stringify(payload) })
        .then(function (r) { return r.json(); })
        .then(function (d) {
          if (!d || !d.ok) { if (resBox) resBox.textContent = (d && d.error) || _ssT("核对未完成。", "Reconcile failed."); return; }
          var verdict = d.status === "aligned" ? _ssT("已对齐", "Aligned") : (d.status === "minor_drift" ? _ssT("轻微偏差", "Minor drift") : _ssT("差异偏大", "Discrepancy"));
          var detail = d.panel_reset_day && d.official_reset_day ? (zh ? "（面板每月 " + d.panel_reset_day + " 号 vs 账单每月 " + d.official_reset_day + " 号）" : " (panel " + d.panel_reset_day + " vs official " + d.official_reset_day + ")") : "";
          var resetText = d.reset_day_match === true ? _ssT(" · 重置日一致", " · Reset day matches") : (d.reset_day_match === false ? _ssT(" · 重置日不一致", " · Reset day mismatch") + detail : "");
          if (resBox) resBox.textContent = verdict + "：面板 " + d.panel_gb + " GB / 云账单 " + d.official_gb + " GB（差 " + (Number(d.delta_gb) >= 0 ? "+" : "") + d.delta_gb + " GB，" + d.delta_pct + "%）" + resetText;
        })
        .catch(function () { if (resBox) resBox.textContent = _ssT("账单核对失败，请稍后重试。", "Failed to reconcile billing."); })
        .finally(function () { if (btn) btn.disabled = false; });
    };
  }
