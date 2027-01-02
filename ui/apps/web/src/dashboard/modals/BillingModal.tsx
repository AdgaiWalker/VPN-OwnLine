import { useEffect, useRef, useState } from "preact/hooks";
import { useAsyncAction } from "../../kit";
import { dashboardApi } from "../api";
import type { BillingCycleMode, BillingDirection, BillingMode, HostBillingRule } from "../api";
import {
  CURRENCY_OPTIONS,
  formatMoney,
  inferFormLimit,
  inferFormMode,
  parseOptionalNumber,
  resolveMeterKind,
} from "../billingFormat";
import { billing, findBillingHost, notify, refreshBilling, refreshBootstrap } from "../state";

export function BillingBody({ host, nodeName, onClose }: { host: string; nodeName?: string; onClose: () => void }) {
  void billing.value;
  const entry = findBillingHost(host);
  const currentRule = entry?.rule;
  const currentMode: BillingMode = currentRule?.mode || "unlimited";
  const meterKind = entry ? resolveMeterKind(entry) : "unmetered";
  const isProviderMeter = meterKind === "provider_meter";

  const [tab, setTab] = useState<"rule" | "actions">("rule");
  const [mode, setMode] = useState<BillingMode>(inferFormMode(entry));
  const [direction, setDirection] = useState<BillingDirection>(currentRule?.direction || "tx_only");
  const [currency, setCurrency] = useState((currentRule?.currency || "USD").toUpperCase());
  const [cycleMode, setCycleMode] = useState<BillingCycleMode>(currentRule?.cycle?.mode || "monthly");
  const [resetDay, setResetDay] = useState(String(currentRule?.cycle?.reset_day || 1));
  const [intervalDays, setIntervalDays] = useState(String(currentRule?.cycle?.interval_days || 30));
  const [anchorDate, setAnchorDate] = useState(
    currentRule?.cycle?.anchor_at ? String(currentRule.cycle.anchor_at).slice(0, 10) : new Date().toISOString().slice(0, 10),
  );
  const [packageLimitGB, setPackageLimitGB] = useState(inferFormLimit(entry));
  const [monthlyFee, setMonthlyFee] = useState(
    currentRule?.monthly_fee ? String(currentRule.monthly_fee) : "",
  );
  const [warnPct, setWarnPct] = useState(String(currentRule?.warn_pct || 75));
  const [tripPct, setTripPct] = useState(String(currentRule?.trip_pct || 85));
  const [balanceAmount, setBalanceAmount] = useState(
    currentRule?.balance_anchor?.amount != null ? String(currentRule.balance_anchor.amount) : "",
  );
  const [unitPrice, setUnitPrice] = useState(
    currentRule?.unit_price_per_gb ? String(currentRule.unit_price_per_gb) : "",
  );
  const [freeTierGB, setFreeTierGB] = useState(
    currentRule?.free_tier_gb ? String(currentRule.free_tier_gb) : "",
  );
  const [minBalanceStop, setMinBalanceStop] = useState(
    currentRule?.min_balance_stop != null ? String(currentRule.min_balance_stop) : "1",
  );
  const [monthlyBudgetCap, setMonthlyBudgetCap] = useState(
    currentRule?.monthly_budget_cap ? String(currentRule.monthly_budget_cap) : "",
  );
  const [autoPause, setAutoPause] = useState(currentRule?.auto_pause ?? true);

  const [topupAmount, setTopupAmount] = useState("");
  const [topupNote, setTopupNote] = useState("");
  const [calTotalGB, setCalTotalGB] = useState("");
  const [calRxGB, setCalRxGB] = useState("");
  const [calTxGB, setCalTxGB] = useState("");
  const [calBalance, setCalBalance] = useState("");
  const [calNote, setCalNote] = useState("");

  const [errMsg, setErrMsg] = useState("");
  const [invalidField, setInvalidField] = useState("");
  const dirtyRef = useRef(false);
  const syncedSigRef = useRef(entry ? `${host}:${entry.rule.updated_at || ""}` : "");
  const { busy, run } = useAsyncAction();

  const failField = (fieldId: string, msg: string) => {
    setInvalidField(fieldId);
    setErrMsg(msg);
    const el = typeof document !== "undefined" ? document.getElementById(fieldId) : null;
    el?.focus();
  };

  useEffect(() => {
    if (!entry) {
      void refreshBilling();
      return;
    }
    const sig = `${host}:${entry.rule.updated_at || ""}`;
    if (!dirtyRef.current && syncedSigRef.current !== sig) {
      syncedSigRef.current = sig;
      const r = entry.rule;
      setMode(inferFormMode(entry));
      setDirection(r.direction || "tx_only");
      setCurrency((r.currency || "USD").toUpperCase());
      setCycleMode(r.cycle?.mode || "monthly");
      setResetDay(String(r.cycle?.reset_day || 1));
      setIntervalDays(String(r.cycle?.interval_days || 30));
      setAnchorDate(r.cycle?.anchor_at ? String(r.cycle.anchor_at).slice(0, 10) : new Date().toISOString().slice(0, 10));
      setPackageLimitGB(inferFormLimit(entry));
      setMonthlyFee(r.monthly_fee ? String(r.monthly_fee) : "");
      setWarnPct(String(r.warn_pct || 75));
      setTripPct(String(r.trip_pct || 85));
      setBalanceAmount(r.balance_anchor?.amount != null ? String(r.balance_anchor.amount) : "");
      setUnitPrice(r.unit_price_per_gb ? String(r.unit_price_per_gb) : "");
      setFreeTierGB(r.free_tier_gb ? String(r.free_tier_gb) : "");
      setMinBalanceStop(r.min_balance_stop != null ? String(r.min_balance_stop) : "1");
      setMonthlyBudgetCap(r.monthly_budget_cap ? String(r.monthly_budget_cap) : "");
      setAutoPause(r.auto_pause ?? true);
    }
  }, [entry, host]);

  const markDirty = () => {
    dirtyRef.current = true;
    setErrMsg("");
    setInvalidField("");
  };

  const refreshAll = async () => {
    await Promise.all([refreshBilling(), refreshBootstrap()]);
  };

  const currencyList = CURRENCY_OPTIONS.includes(currency) ? CURRENCY_OPTIONS : [currency, ...CURRENCY_OPTIONS];
  const st = entry?.status;
  const isPaused = Boolean(entry?.manual_paused || entry?.quota_paused || st?.state === "tripped");

  const saveRule = (e: Event) => {
    e.preventDefault();
    setErrMsg("");
    setInvalidField("");
    const parsedResetDay = Number(resetDay);
    const parsedIntervalDays = Number(intervalDays);
    if (cycleMode === "monthly" && (!Number.isInteger(parsedResetDay) || parsedResetDay < 1 || parsedResetDay > 31)) {
      return failField("billing-reset-day", "重置日需为 1 至 31 的整数");
    }
    if (cycleMode === "fixed_days") {
      if (!Number.isInteger(parsedIntervalDays) || parsedIntervalDays < 1) {
        return failField("billing-interval-days", "周期天数需为大于 0 的整数");
      }
      if (!/^\d{4}-\d{2}-\d{2}$/.test(anchorDate)) {
        return failField("billing-anchor-date", "请选择有效的账期起始日期");
      }
    }

    const rulePayload: Partial<HostBillingRule> = {
      mode,
      direction,
      currency: currency.trim().toUpperCase() || "USD",
      cycle: {
        mode: cycleMode,
        reset_day: cycleMode === "monthly" ? parsedResetDay : (currentRule?.cycle?.reset_day || 1),
        ...(cycleMode === "fixed_days"
          ? { interval_days: parsedIntervalDays, anchor_at: `${anchorDate}T00:00:00Z` }
          : {}),
      },
      auto_pause: autoPause,
    };

    if (mode === "package") {
      const limit = Number(packageLimitGB);
      const fee = monthlyFee.trim() ? Number(monthlyFee) : 0;
      const warn = Number(warnPct);
      const trip = Number(tripPct);
      if (!Number.isFinite(limit) || limit <= 0) return failField("billing-limit-gb", "请填写大于 0 的月包上限 (GB)");
      if (!Number.isFinite(fee) || fee < 0) return failField("billing-monthly-fee", "固定月费不能为负数");
      if (!Number.isFinite(warn) || !Number.isFinite(trip) || warn < 0 || trip > 100 || warn > trip) {
        return failField("billing-warn-pct", "预警与熔断阈值需在 0–100 之间且预警不高于熔断");
      }
      rulePayload.package_limit_gb = limit;
      rulePayload.monthly_fee = fee;
      rulePayload.warn_pct = warn;
      rulePayload.trip_pct = trip;
    } else if (mode === "prepaid") {
      const price = Number(unitPrice);
      const bal = balanceAmount.trim() ? Number(balanceAmount) : 0;
      const free = freeTierGB.trim() ? Number(freeTierGB) : 0;
      const minStop = minBalanceStop.trim() ? Number(minBalanceStop) : 0;
      const cap = monthlyBudgetCap.trim() ? Number(monthlyBudgetCap) : 0;
      if (!Number.isFinite(price) || price <= 0) return failField("billing-unit-price", "请填写大于 0 的流量单价");
      if (!Number.isFinite(bal) || !Number.isFinite(minStop)) return failField("billing-balance", "余额字段需为有效数字");
      if (!Number.isFinite(free) || free < 0 || !Number.isFinite(cap) || cap < 0) {
        return failField(free < 0 || !Number.isFinite(free) ? "billing-free-tier" : "billing-budget-cap", "免费额度与预算封顶不能为负数");
      }
      rulePayload.unit_price_per_gb = price;
      rulePayload.free_tier_gb = free;
      rulePayload.min_balance_stop = minStop;
      rulePayload.monthly_budget_cap = cap;
      rulePayload.balance_anchor = {
        amount: bal,
        cost_at_anchor: currentRule?.balance_anchor?.cost_at_anchor ?? 0,
      };
    } else {
      const fee = monthlyFee.trim() ? Number(monthlyFee) : 0;
      if (!Number.isFinite(fee) || fee < 0) return failField("billing-unlimited-fee", "固定月费不能为负数");
      rulePayload.monthly_fee = fee;
    }

    void run(async () => {
      try {
        await dashboardApi.postBillingRule({ host, rule: rulePayload });
        notify(`已保存 ${nodeName || host} 计费规则`);
        await refreshAll();
        onClose();
      } catch (err) {
        setErrMsg(`保存失败：${err instanceof Error ? err.message : String(err)}`);
      }
    });
  };

  const submitTopup = (e: Event) => {
    e.preventDefault();
    setErrMsg("");
    setInvalidField("");
    const amt = Number(topupAmount);
    if (!Number.isFinite(amt) || amt <= 0) return failField("billing-topup-amount", "充值金额需大于 0");
    void run(async () => {
      try {
        await dashboardApi.postBillingTopup({ host, amount: amt, note: topupNote.trim() });
        setTopupAmount("");
        setTopupNote("");
        notify(`已记录充值 ${formatMoney(currentRule?.currency || currency, amt)}`);
        await refreshAll();
      } catch (err) {
        setErrMsg(`充值失败：${err instanceof Error ? err.message : String(err)}`);
      }
    });
  };

  const submitCalibrate = (e: Event) => {
    e.preventDefault();
    setErrMsg("");
    setInvalidField("");
    const rx = parseOptionalNumber(calRxGB);
    const tx = parseOptionalNumber(calTxGB);
    const tot = parseOptionalNumber(calTotalGB);
    const bal = currentMode === "prepaid" ? parseOptionalNumber(calBalance) : undefined;
    if (rx === undefined && tx === undefined && tot === undefined && bal === undefined) {
      return failField("billing-cal-total", "请至少填写一项校准值");
    }
    if ((rx !== undefined && (!Number.isFinite(rx) || rx < 0)) ||
        (tx !== undefined && (!Number.isFinite(tx) || tx < 0)) ||
        (tot !== undefined && (!Number.isFinite(tot) || tot < 0)) ||
        (bal !== undefined && !Number.isFinite(bal))) {
      return failField("billing-cal-total", "校准值需为有效数字且流量不能为负数");
    }
    const payload: {
      host: string;
      target_rx_gb?: number;
      target_tx_gb?: number;
      target_total_gb?: number;
      actual_balance?: number;
      note?: string;
    } = { host };
    if (tot !== undefined) payload.target_total_gb = tot;
    if (rx !== undefined) payload.target_rx_gb = rx;
    if (tx !== undefined) payload.target_tx_gb = tx;
    if (bal !== undefined) payload.actual_balance = bal;
    if (calNote.trim()) payload.note = calNote.trim();

    void run(async () => {
      try {
        await dashboardApi.postBillingCalibrate(payload);
        setCalTotalGB("");
        setCalRxGB("");
        setCalTxGB("");
        setCalBalance("");
        setCalNote("");
        notify("账单校准已生效");
        await refreshAll();
      } catch (err) {
        setErrMsg(`校准失败：${err instanceof Error ? err.message : String(err)}`);
      }
    });
  };

  const togglePause = (paused: boolean) => {
    setErrMsg("");
    void run(async () => {
      try {
        await dashboardApi.postBillingResume({ host, paused });
        notify(paused ? `已暂停 ${nodeName || host} 代理服务` : `已恢复 ${nodeName || host} 代理服务`);
        await refreshAll();
      } catch (err) {
        setErrMsg(`操作失败：${err instanceof Error ? err.message : String(err)}`);
      }
    });
  };

  const recentTopups = currentRule?.topups ? [...currentRule.topups].slice(-5).reverse() : [];

  const meterOnline = entry?.meter_online ?? entry?.agent_online ?? false;

  return (
    <>
      {entry && st && (
        <div class="card-subtle billing-status-strip small mono num">
          {meterKind === "provider_meter" ? (
            <span>{meterOnline ? "云商计量" : "云商待刷新"} · 官方口径 {Number(st.billed_gb ?? 0).toFixed(1)} GB（无分向）</span>
          ) : meterKind === "unmetered" ? (
            <span>未开启流量统计（不影响代理连通）</span>
          ) : (
            <span>{meterOnline ? "计量在线" : "计量离线"} · 入 {Number(st.effective_rx_gb ?? 0).toFixed(1)} / 出 {Number(st.effective_tx_gb ?? 0).toFixed(1)} GB · 计费 {Number(st.billed_gb ?? 0).toFixed(1)} GB</span>
          )}
          {st.mode === "prepaid" ? (
            <span>余额 {formatMoney(st.currency, Number(st.remaining_balance ?? 0))} · 本期 {formatMoney(st.currency, Number(st.cycle_cost ?? 0))}</span>
          ) : st.mode === "package" && Number(st.limit_gb ?? 0) > 0 ? (
            <span>限额 {Number(st.limit_gb).toFixed(0)} GB ({Number(st.percent ?? 0).toFixed(1)}%)</span>
          ) : null}
        </div>
      )}

      <div class="tabs" role="tablist" aria-label="计费设置标签">
        <button
          class={`tab-btn${tab === "rule" ? " active" : ""}`}
          type="button"
          role="tab"
          aria-selected={tab === "rule"}
          onClick={() => { setTab("rule"); setErrMsg(""); }}
        >
          计费规则
        </button>
        <button
          class={`tab-btn${tab === "actions" ? " active" : ""}`}
          type="button"
          role="tab"
          aria-selected={tab === "actions"}
          onClick={() => { setTab("actions"); setErrMsg(""); }}
        >
          账务操作
        </button>
      </div>

      {errMsg && <div class="small text-bad" id="billing-err" role="status">{errMsg}</div>}

      {tab === "rule" ? (
        <form id="billing-rule-form" noValidate onSubmit={saveRule}>
          {entry && !entry.rule_configured && meterKind === "provider_meter" && Number(st?.billed_gb ?? 0) > 0 && (
            <div class="card-subtle small muted" style="margin-bottom:10px">
              保存自定义规则时，系统将自动以当前云商读数（{Number(st!.billed_gb).toFixed(1)} GB）作为初始校准锚点，不会清零已用流量。
            </div>
          )}
          <div class="field-row">
            <div class="field">
              <label for="billing-mode">计费模式</label>
              <select id="billing-mode" value={mode} onChange={(e) => {
                markDirty();
                const nextMode = (e.target as HTMLSelectElement).value as BillingMode;
                if (mode === "unlimited" && nextMode !== "unlimited") {
                  setAutoPause(true);
                }
                setMode(nextMode);
              }}>
                <option value="package">固定月包</option>
                <option value="prepaid">充值余额按量</option>
                <option value="unlimited">不限流量</option>
              </select>
            </div>
            <div class="field">
              <label for="billing-currency">币种</label>
              <select id="billing-currency" value={currency} onChange={(e) => { markDirty(); setCurrency((e.target as HTMLSelectElement).value); }}>
                {currencyList.map((cur) => <option key={cur} value={cur}>{cur}</option>)}
              </select>
            </div>
          </div>

          <div class="field-row">
            {!isProviderMeter && (
              <div class="field">
                <label for="billing-direction">计费方向</label>
                <select id="billing-direction" value={direction} onChange={(e) => { markDirty(); setDirection((e.target as HTMLSelectElement).value as BillingDirection); }}>
                  <option value="tx_only">仅出站</option>
                  <option value="rx_only">仅入站</option>
                  <option value="rx_plus_tx">双向相加</option>
                  <option value="max_rx_tx">取大值</option>
                  <option value="min_rx_tx">取小值</option>
                </select>
              </div>
            )}
            <div class="field">
              <label for="billing-cycle-mode">账期方式</label>
              <select id="billing-cycle-mode" value={cycleMode} onChange={(e) => { markDirty(); setCycleMode((e.target as HTMLSelectElement).value as BillingCycleMode); }}>
                <option value="monthly">按月固定日</option>
                <option value="fixed_days">每 N 天</option>
                <option value="manual">手动重置</option>
              </select>
            </div>
            {cycleMode === "monthly" && (
              <div class="field">
                <label for="billing-reset-day">每月重置日</label>
                <input id="billing-reset-day" type="number" min={1} max={31} value={resetDay} onInput={(e) => { markDirty(); setResetDay((e.target as HTMLInputElement).value); }} />
              </div>
            )}
            {cycleMode === "fixed_days" && (
              <>
                <div class="field">
                  <label for="billing-interval-days">周期天数</label>
                  <input id="billing-interval-days" type="number" min={1} value={intervalDays} onInput={(e) => { markDirty(); setIntervalDays((e.target as HTMLInputElement).value); }} />
                </div>
                <div class="field">
                  <label for="billing-anchor-date">起始日期</label>
                  <input id="billing-anchor-date" type="date" value={anchorDate} onInput={(e) => { markDirty(); setAnchorDate((e.target as HTMLInputElement).value); }} />
                </div>
              </>
            )}
          </div>

          {mode === "package" && (
            <div class="field-row">
              <div class="field">
                <label for="billing-limit-gb">月包上限 (GB)</label>
                <input id="billing-limit-gb" type="number" step="any" min={0} placeholder="500" aria-invalid={invalidField === "billing-limit-gb" || undefined} aria-describedby={invalidField === "billing-limit-gb" ? "billing-err" : undefined} value={packageLimitGB} onInput={(e) => { markDirty(); setPackageLimitGB((e.target as HTMLInputElement).value); }} />
              </div>
              <div class="field">
                <label for="billing-monthly-fee">固定月费（选填）</label>
                <input id="billing-monthly-fee" type="number" step="any" min={0} placeholder="0" value={monthlyFee} onInput={(e) => { markDirty(); setMonthlyFee((e.target as HTMLInputElement).value); }} />
              </div>
              <div class="field">
                <label for="billing-warn-pct">预警阈值 (%)</label>
                <input id="billing-warn-pct" type="number" min={0} max={100} value={warnPct} onInput={(e) => { markDirty(); setWarnPct((e.target as HTMLInputElement).value); }} />
              </div>
              <div class="field">
                <label for="billing-trip-pct">熔断阈值 (%)</label>
                <input id="billing-trip-pct" type="number" min={0} max={100} value={tripPct} onInput={(e) => { markDirty(); setTripPct((e.target as HTMLInputElement).value); }} />
              </div>
            </div>
          )}

          {mode === "prepaid" && (
            <div class="field-row">
              <div class="field">
                <label for="billing-balance">当前余额锚点</label>
                <input id="billing-balance" type="number" step="any" placeholder="10" value={balanceAmount} onInput={(e) => { markDirty(); setBalanceAmount((e.target as HTMLInputElement).value); }} />
              </div>
              <div class="field">
                <label for="billing-unit-price">超出单价 (/GB)</label>
                <input id="billing-unit-price" type="number" step="any" min={0} placeholder="0.12" aria-invalid={invalidField === "billing-unit-price" || undefined} aria-describedby={invalidField === "billing-unit-price" ? "billing-err" : undefined} value={unitPrice} onInput={(e) => { markDirty(); setUnitPrice((e.target as HTMLInputElement).value); }} />
              </div>
              <div class="field">
                <label for="billing-free-tier">免费额度 (GB)</label>
                <input id="billing-free-tier" type="number" step="any" min={0} placeholder="1" value={freeTierGB} onInput={(e) => { markDirty(); setFreeTierGB((e.target as HTMLInputElement).value); }} />
              </div>
              <div class="field">
                <label for="billing-min-balance">保底停机余额</label>
                <input id="billing-min-balance" type="number" step="any" placeholder="1" value={minBalanceStop} onInput={(e) => { markDirty(); setMinBalanceStop((e.target as HTMLInputElement).value); }} />
              </div>
              <div class="field">
                <label for="billing-budget-cap">月花销封顶（0 不限）</label>
                <input id="billing-budget-cap" type="number" step="any" min={0} placeholder="0" value={monthlyBudgetCap} onInput={(e) => { markDirty(); setMonthlyBudgetCap((e.target as HTMLInputElement).value); }} />
              </div>
            </div>
          )}

          {mode === "unlimited" && (
            <div class="field">
              <label for="billing-unlimited-fee">固定月费（选填）</label>
              <input id="billing-unlimited-fee" type="number" step="any" min={0} placeholder="0" value={monthlyFee} onInput={(e) => { markDirty(); setMonthlyFee((e.target as HTMLInputElement).value); }} />
            </div>
          )}

          {mode !== "unlimited" && (
            <label class="billing-toggle-row" for="billing-auto-pause">
              <input
                id="billing-auto-pause"
                type="checkbox"
                checked={autoPause}
                onChange={(e) => { markDirty(); setAutoPause((e.target as HTMLInputElement).checked); }}
              />
              <span>超限自动熔断停服 sing-box（保留 SSH）</span>
            </label>
          )}

          <div class="dialog-actions">
            <button class="btn tiny" type="button" onClick={onClose}>取消</button>
            <button class="btn tiny primary" type="submit" disabled={busy}>{busy ? "保存中..." : "保存规则"}</button>
          </div>
        </form>
      ) : (
        <div class="billing-actions-panel">
          {currentMode === "prepaid" && (
            <form class="card-subtle billing-section" id="billing-topup-form" noValidate onSubmit={submitTopup}>
              <div class="subhead">记录充值</div>
              <div class="field-row">
                <div class="field" style="margin-bottom:0">
                  <label for="billing-topup-amount">充值金额 ({currentRule?.currency || currency})</label>
                  <input id="billing-topup-amount" type="number" step="any" min={0} placeholder="10" aria-invalid={invalidField === "billing-topup-amount" || undefined} aria-describedby={invalidField === "billing-topup-amount" ? "billing-err" : undefined} value={topupAmount} onInput={(e) => { setInvalidField(""); setErrMsg(""); setTopupAmount((e.target as HTMLInputElement).value); }} />
                </div>
                <div class="field" style="margin-bottom:0">
                  <label for="billing-topup-note">备注（选填）</label>
                  <input id="billing-topup-note" type="text" placeholder="如：续费充值" value={topupNote} onInput={(e) => setTopupNote((e.target as HTMLInputElement).value)} />
                </div>
              </div>
              <div class="dialog-actions">
                <button class="btn tiny primary" type="submit" disabled={busy}>记录充值</button>
              </div>
              {recentTopups.length > 0 && (
                <details class="small muted">
                  <summary style="cursor:pointer">最近 {recentTopups.length} 笔充值记录</summary>
                  <ul class="billing-topup-list mono num">
                    {recentTopups.map((t, i) => (
                      <li key={`${t.at}-${i}`}>
                        <span>{t.at.slice(0, 10)}</span>
                        <span>+{formatMoney(currentRule?.currency || currency, t.amount)}</span>
                        {t.note && <span class="muted">{t.note}</span>}
                      </li>
                    ))}
                  </ul>
                </details>
              )}
            </form>
          )}

          <form class="card-subtle billing-section" id="billing-calibrate-form" noValidate onSubmit={submitCalibrate}>
            <div class="subhead">校准账单</div>
            <p class="small muted" style="margin:0">仅调整校准偏移量，不改动内核原始计数；选填需要校准的字段。</p>
            <div class="field-row">
              <div class="field" style="margin-bottom:0">
                <label for="billing-cal-total">目标总计费 (GB)</label>
                <input id="billing-cal-total" type="number" step="any" min={0} aria-invalid={invalidField === "billing-cal-total" || undefined} aria-describedby={invalidField === "billing-cal-total" ? "billing-err" : undefined} value={calTotalGB} onInput={(e) => { setInvalidField(""); setErrMsg(""); setCalTotalGB((e.target as HTMLInputElement).value); }} />
              </div>
              <div class="field" style="margin-bottom:0">
                <label for="billing-cal-rx">目标入站 (GB)</label>
                <input id="billing-cal-rx" type="number" step="any" min={0} value={calRxGB} onInput={(e) => setCalRxGB((e.target as HTMLInputElement).value)} />
              </div>
              <div class="field" style="margin-bottom:0">
                <label for="billing-cal-tx">目标出站 (GB)</label>
                <input id="billing-cal-tx" type="number" step="any" min={0} value={calTxGB} onInput={(e) => setCalTxGB((e.target as HTMLInputElement).value)} />
              </div>
              {currentMode === "prepaid" && (
                <div class="field" style="margin-bottom:0">
                  <label for="billing-cal-balance">真实余额 ({currentRule?.currency || currency})</label>
                  <input id="billing-cal-balance" type="number" step="any" value={calBalance} onInput={(e) => setCalBalance((e.target as HTMLInputElement).value)} />
                </div>
              )}
            </div>
            <div class="field" style="margin-bottom:0">
              <label for="billing-cal-note">备注（选填）</label>
              <input id="billing-cal-note" type="text" placeholder="如：对照云控制台账单" value={calNote} onInput={(e) => setCalNote((e.target as HTMLInputElement).value)} />
            </div>
            <div class="dialog-actions">
              <button class="btn tiny primary" type="submit" disabled={busy}>校准账单</button>
            </div>
          </form>

          <div class="card-subtle billing-section">
            <div class="banner-row">
              <div>
                <div class="subhead">服务状态控制</div>
                <p class="small muted" style="margin:4px 0 0">
                  {entry?.manual_paused
                    ? "当前已手动暂停，节点下次心跳将停止 sing-box（保留 SSH）。"
                    : entry?.quota_paused || st?.state === "tripped"
                      ? "当前已触发熔断，恢复前请确认余额或额度充足。"
                      : "手动暂停仅停止代理服务，不影响 SSH 连接。"}
                </p>
              </div>
              {isPaused ? (
                <button class="btn tiny primary" type="button" disabled={busy} onClick={() => togglePause(false)}>
                  恢复服务
                </button>
              ) : (
                <button class="btn tiny danger" type="button" disabled={busy} onClick={() => togglePause(true)}>
                  暂停服务
                </button>
              )}
            </div>
          </div>

          <div class="dialog-actions">
            <button class="btn tiny" type="button" onClick={onClose}>完成</button>
          </div>
        </div>
      )}
    </>
  );
}
