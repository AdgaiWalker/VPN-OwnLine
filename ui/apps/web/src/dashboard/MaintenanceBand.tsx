import { useEffect, useRef, useState } from "preact/hooks";
import { Icon } from "@ownline/ui-kit";
import { getQuotaThreshold, redactLog } from "@ownline/core-sdk";
import { custom_domain, ios_apple_id } from "@ownline/core-sdk/src/generated/onboarding.json";
import { copyText, dashboardApi } from "./api";
import {
  activeModal,
  buildDiagnosticSummaryHeader,
  fetchLogsLazy,
  logLevelFilter,
  logSrcFilter,
  logsLoading,
  logsText,
  notify,
  opsOpen,
  probeLocalLatency,
  quota,
  refreshBootstrap,
  serverViews,
  settings,
} from "./state";

export function MaintenanceBand() {
  const [threshold, setThreshold] = useState(getQuotaThreshold(quota.value, settings.value.quota_threshold));
  const [officialGb, setOfficialGb] = useState("");
  const [resetDay, setResetDay] = useState("");
  const [reconcileNote, setReconcileNote] = useState("");
  const [busy, setBusy] = useState("");
  const logRef = useRef<HTMLPreElement>(null);
  const fileRef = useRef<HTMLInputElement>(null);
  const followBottomRef = useRef(true);

  useEffect(() => {
    setThreshold(getQuotaThreshold(quota.value, settings.value.quota_threshold));
  }, [quota.value, settings.value.quota_threshold]);

  useEffect(() => {
    if (opsOpen.value && !logsText.value && !logsLoading.value) {
      void fetchLogsLazy();
    }
  }, [opsOpen.value]);

  useEffect(() => {
    const el = logRef.current;
    if (!el || !followBottomRef.current) return;
    el.scrollTop = el.scrollHeight;
  }, [logsText.value]);

  async function runOp(key: string, failPrefix: string, fn: () => Promise<string>) {
    setBusy(key);
    try {
      notify(await fn());
    } catch (err) {
      notify(`${failPrefix}：${err instanceof Error ? err.message : String(err)}`);
    } finally {
      setBusy("");
    }
  }

  function saveThreshold(e: Event) {
    e.preventDefault();
    const val = Math.round(Number(threshold));
    if (!Number.isFinite(val) || val < 1 || val > 100) {
      notify("熔断比例须为 1–100 的整数");
      return;
    }
    void runOp("quota", "保存失败", async () => {
      await dashboardApi.postQuotaSettings(val);
      await refreshBootstrap();
      return `流量熔断阈值已保存为 ${val}%`;
    });
  }

  function runReconcile(e: Event) {
    e.preventDefault();
    const gb = Number(officialGb);
    if (!officialGb.trim() || !Number.isFinite(gb) || gb < 0) {
      notify("请输入有效的云后台已用流量 (GB)");
      return;
    }
    const body: { official_gb: number; official_reset_day?: number } = { official_gb: gb };
    if (resetDay.trim()) {
      const rd = Math.round(Number(resetDay));
      if (!Number.isFinite(rd) || rd < 1 || rd > 31) {
        notify("账单重置日须为 1–31 的整数");
        return;
      }
      body.official_reset_day = rd;
    }
    void runOp("reconcile", "核对失败", async () => {
      const res = await dashboardApi.postQuotaReconcile(body);
      const summary =
        res.panel_gb != null && res.official_gb != null && res.diff_gb != null
          ? `面板统计 ${res.panel_gb} GB · 云后台 ${res.official_gb} GB · 差值 ${res.diff_gb >= 0 ? "+" : ""}${res.diff_gb} GB`
          : res.message || "已完成账单核对";
      setReconcileNote(summary);
      await refreshBootstrap();
      return summary;
    });
  }

  const runVerify = () => runOp("verify", "自检失败", async () => {
    const targets = serverViews.value.filter((s) => s.primary.source !== "external");
    if (targets.length === 0) return "暂无可自检的受管服务器";
    await probeLocalLatency(true);
    let okCount = 0;
    const failedNames: string[] = [];
    for (const s of targets) {
      const res = await dashboardApi.postVerify(s.primary.name);
      if (res.result?.health === "ok" || (!res.result && res.ok)) okCount += 1;
      else failedNames.push(s.primary.name);
    }
    await refreshBootstrap();
    await fetchLogsLazy();
    return failedNames.length === 0
      ? `健康自检通过：${okCount} 台服务器全部连通`
      : `自检完成：${okCount} 台正常，${failedNames.join("、")} 存在异常`;
  });

  const runRepair = () => runOp("repair", "修复失败", async () => {
    const servers = serverViews.value;
    const hasBad = servers.some((s) => !s.healthy);
    const localPrimary = servers.find((s) => s.primary.local)?.primary || servers[0]?.primary;
    const payload = hasBad
      ? { all_bad: true }
      : localPrimary
        ? { name: localPrimary.name }
        : { all_bad: true };
    const res = await dashboardApi.postRepair(payload);
    await refreshBootstrap();
    await fetchLogsLazy();
    if (Array.isArray(res.results) && res.results.length > 0) {
      const okN = res.results.filter((r) => r.ok).length;
      return `修复重载完成：${okN}/${res.results.length} 正常`;
    }
    return res.message || "已触发服务修复并重载";
  });

  async function copyRedactedLogs() {
    const header = buildDiagnosticSummaryHeader();
    const text = redactLog(`${header}\n${logsText.value || "(暂无日志)"}`);
    const ok = await copyText(text);
    notify(ok ? "已复制脱敏诊断日志" : "复制失败，请手动选中复制");
  }

  function handleRestoreFile(e: Event) {
    const input = e.target as HTMLInputElement;
    const file = input.files?.[0];
    if (!file) return;
    const reader = new FileReader();
    reader.onload = () => {
      const text = typeof reader.result === "string" ? reader.result : "";
      activeModal.value = { kind: "backup", mode: "import", fileText: text };
      input.value = "";
    };
    reader.readAsText(file);
  }

  return (
    <details
      class="ops-band"
      id="ops-workspace"
      open={opsOpen.value}
      onToggle={(e) => {
        opsOpen.value = (e.currentTarget as HTMLDetailsElement).open;
      }}
    >
      <summary class="ops-summary">
        <span class="section-title">
          <Icon name="shield" size={16} />
          <span>运维与诊断</span>
        </span>
        <Icon name="chevron-right" size={16} className="ops-chevron" />
      </summary>

      <div class="ops-body">
        <div class="maint-grid">
          <div class="ops-block">
            <div class="subhead">加密备份</div>
            <div class="node-actions ops-actions">
              <button
                class="btn tiny"
                type="button"
                id="btn-backup-export"
                onClick={() => {
                  activeModal.value = { kind: "backup", mode: "export" };
                }}
              >
                <Icon name="download" size={13} />
                <span>导出加密备份</span>
              </button>
              <button
                class="btn tiny"
                type="button"
                id="btn-backup-import"
                onClick={() => fileRef.current?.click()}
              >
                <Icon name="upload" size={13} />
                <span>恢复备份</span>
              </button>
              <input
                ref={fileRef}
                type="file"
                accept=".json,application/json"
                hidden
                onChange={handleRestoreFile}
              />
            </div>
          </div>

          <div class="ops-block">
            <form id="quota-form" noValidate onSubmit={saveThreshold}>
              <div class="subhead">流量与账单</div>
              <div class="field" style="margin-bottom:8px">
                <label for="quota-threshold-input">
                  <span>熔断阈值</span>
                  <span class="mono num">{threshold}%</span>
                </label>
                <div class="inline-form-row">
                  <input
                    id="quota-threshold-input"
                    type="number"
                    min={1}
                    max={100}
                    value={threshold}
                    onInput={(e) => setThreshold(Number((e.target as HTMLInputElement).value))}
                  />
                  <button class="btn tiny primary" type="submit" disabled={busy === "quota"}>
                    保存阈值
                  </button>
                </div>
              </div>
            </form>
            <form id="billing-reconcile-form" noValidate onSubmit={runReconcile} class="subform">
              <div class="small muted sublabel">账单核对</div>
              <div class="inline-form-row">
                <input
                  id="reconcile-official-gb"
                  type="number"
                  step="0.1"
                  min={0}
                  value={officialGb}
                  placeholder="云后台已用 GB"
                  aria-label="云后台已用流量 GB"
                  onInput={(e) => setOfficialGb((e.target as HTMLInputElement).value)}
                />
                <input
                  id="reconcile-reset-day"
                  type="number"
                  min={1}
                  max={31}
                  value={resetDay}
                  placeholder="重置日(选填)"
                  aria-label="账单重置日 1-31"
                  onInput={(e) => setResetDay((e.target as HTMLInputElement).value)}
                />
                <button class="btn tiny" type="submit" disabled={busy === "reconcile"}>
                  核对账单
                </button>
              </div>
              {reconcileNote && (
                <div class="small muted mono" style="margin-top:6px" role="status">
                  {reconcileNote}
                </div>
              )}
            </form>
          </div>
        </div>

        <div class="ops-block">
          <div class="section-head ops-log-head">
            <strong class="subhead">诊断日志</strong>
            <div class="node-actions ops-actions">
              <button class="btn tiny" type="button" disabled={busy === "verify"} onClick={() => void runVerify()}>
                <Icon name="activity" size={14} />
                <span>健康自检</span>
              </button>
              <button class="btn tiny" type="button" disabled={busy === "repair"} onClick={() => void runRepair()}>
                <Icon name="power" size={14} />
                <span>修复重载</span>
              </button>
              <button class="btn tiny" type="button" disabled={logsLoading.value} onClick={() => void fetchLogsLazy()}>
                <Icon name="refresh" size={14} />
                <span>刷新日志</span>
              </button>
              <button class="btn tiny" type="button" onClick={() => void copyRedactedLogs()}>
                <Icon name="copy" size={14} />
                <span>复制脱敏日志</span>
              </button>
            </div>
          </div>
          <div class="log-filter-bar" role="group" aria-label="日志筛选">
            <button
              id="diag-log-level-all"
              type="button"
              class={`log-filter-pill${logLevelFilter.value === "ALL" ? " active" : ""}`}
              aria-pressed={logLevelFilter.value === "ALL"}
              onClick={() => {
                if (logLevelFilter.value === "ALL") return;
                logLevelFilter.value = "ALL";
                void fetchLogsLazy();
              }}
            >
              全部
            </button>
            <button
              id="diag-log-level-warn"
              type="button"
              class={`log-filter-pill${logLevelFilter.value === "WARN,ERROR" ? " active" : ""}`}
              aria-pressed={logLevelFilter.value === "WARN,ERROR"}
              onClick={() => {
                if (logLevelFilter.value === "WARN,ERROR") return;
                logLevelFilter.value = "WARN,ERROR";
                void fetchLogsLazy();
              }}
            >
              仅告警与错误
            </button>
            <select
              id="diag-log-src-filter"
              class="log-filter-select"
              aria-label="日志模块筛选"
              value={logSrcFilter.value}
              onChange={(e) => {
                logSrcFilter.value = (e.currentTarget as HTMLSelectElement).value as
                  | "ALL"
                  | "CONTROL"
                  | "METER"
                  | "GUARD"
                  | "AGENT";
                void fetchLogsLazy();
              }}
            >
              <option value="ALL">全部模块</option>
              <option value="CONTROL">控制面</option>
              <option value="METER">流量计量</option>
              <option value="GUARD">熔断探活</option>
              <option value="AGENT">节点接入</option>
            </select>
          </div>
          <div class="log-box-wrap">
            <pre
              ref={logRef}
              class="log-pre"
              id="diag-log-pre"
              onScroll={(e) => {
                const el = e.currentTarget;
                followBottomRef.current = el.scrollHeight - el.scrollTop - el.clientHeight < 36;
              }}
            >
              {logsLoading.value ? "正在加载日志..." : redactLog(logsText.value || "展开后按需加载日志")}
            </pre>
          </div>
        </div>

        <details id="panel-onboarding-guide" class="ops-guide">
          <summary class="small" aria-label="客户端与自定义域名安全指引" style="cursor:pointer;font-weight:600">
            客户端与自定义域名安全指引
          </summary>
          <div class="small muted" style="margin-top:8px;display:flex;flex-direction:column;gap:6px">
            <div>
              <strong>iOS 客户端安全提醒：</strong>
              {ios_apple_id.shared_warning}
            </div>
            <div>
              <strong>自定义域名（{custom_domain.registrar}）：</strong>
              {custom_domain.default_behavior} {custom_domain.note}
            </div>
          </div>
        </details>
      </div>
    </details>
  );
}
