import { useEffect, useRef, useState } from "preact/hooks";
import { Icon } from "@ownline/ui-kit";
import { createScrollPin, getQuotaThreshold, redactLog } from "@ownline/core-sdk";
import onboarding from "@ownline/core-sdk/src/generated/onboarding.json";
import { copyText, dashboardApi } from "./api";
import {
  activeModal,
  fetchLogsLazy,
  logsLoading,
  logsText,
  notify,
  opsOpen,
  quota,
  refreshBootstrap,
  settings,
} from "./state";

export function MaintenanceBand() {
  const [threshold, setThreshold] = useState(getQuotaThreshold(quota.value, settings.value.quota_threshold));
  const [busy, setBusy] = useState("");
  const logRef = useRef<HTMLPreElement>(null);
  const fileRef = useRef<HTMLInputElement>(null);
  const pinRef = useRef<ReturnType<typeof createScrollPin> | null>(null);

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
    if (!el) return;
    if (!pinRef.current) pinRef.current = createScrollPin();
    pinRef.current.preserve(el, () => {}, { followBottom: true });
  }, [logsText.value]);

  async function saveThreshold(e: Event) {
    e.preventDefault();
    setBusy("quota");
    try {
      await dashboardApi.postQuotaSettings(Number(threshold));
      notify(`流量预警阈值已保存为 ${threshold}%`);
      await refreshBootstrap();
    } catch (err) {
      notify(`保存失败：${err instanceof Error ? err.message : String(err)}`);
    } finally {
      setBusy("");
    }
  }

  async function runReconcile() {
    setBusy("reconcile");
    try {
      const res = await dashboardApi.postQuotaReconcile();
      notify(res.message || "已完成账单与流量校准");
      await refreshBootstrap();
    } catch (err) {
      notify(`校准失败：${err instanceof Error ? err.message : String(err)}`);
    } finally {
      setBusy("");
    }
  }

  async function runVerify() {
    setBusy("verify");
    try {
      const res = await dashboardApi.postVerify();
      notify(res.message || "健康自检通过");
      await fetchLogsLazy();
    } catch (err) {
      notify(`自检失败：${err instanceof Error ? err.message : String(err)}`);
    } finally {
      setBusy("");
    }
  }

  async function runRepair() {
    setBusy("repair");
    try {
      const res = await dashboardApi.postRepair();
      notify(res.message || "已触发服务修复并重载");
      await refreshBootstrap();
      await fetchLogsLazy();
    } catch (err) {
      notify(`修复失败：${err instanceof Error ? err.message : String(err)}`);
    } finally {
      setBusy("");
    }
  }

  async function copyRedactedLogs() {
    const text = redactLog(logsText.value || "(暂无日志)");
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
      class="card"
      id="ops-workspace"
      open={opsOpen.value}
      onToggle={(e) => {
        opsOpen.value = (e.currentTarget as HTMLDetailsElement).open;
      }}
    >
      <summary class="section-head" style="cursor:pointer;margin-bottom:0">
        <span class="section-title">
          <Icon name="shield" size={16} />
          <span>运维、备份与诊断日志</span>
        </span>
        <span class="small muted">按需展开</span>
      </summary>

      <div style="margin-top:16px;display:flex;flex-direction:column;gap:14px">
        <div class="maint-grid">
          <div class="card-subtle">
            <div style="font-weight:600;margin-bottom:6px">加密备份与恢复</div>
            <p class="small muted" style="margin:0 0 10px">
              使用浏览器端 AES-256-GCM 加密导出节点与配置，口令不上传服务器。
            </p>
            <div class="node-actions">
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

          <form class="card-subtle" onSubmit={(e) => void saveThreshold(e)}>
            <div style="font-weight:600;margin-bottom:6px">流量熔断阈值与校准</div>
            <div class="field" style="margin-bottom:8px">
              <label for="quota-threshold-input">
                <span>自动熔断比例 (%)</span>
                <span class="mono num">{threshold}%</span>
              </label>
              <input
                id="quota-threshold-input"
                type="number"
                min={50}
                max={99}
                value={threshold}
                onInput={(e) => setThreshold(Number((e.target as HTMLInputElement).value))}
              />
            </div>
            <div class="node-actions">
              <button class="btn tiny primary" type="submit" disabled={busy === "quota"}>
                保存阈值
              </button>
              <button
                class="btn tiny"
                type="button"
                disabled={busy === "reconcile"}
                onClick={() => void runReconcile()}
              >
                校准账单用量
              </button>
            </div>
          </form>
        </div>

        <div class="card-subtle">
          <div class="section-head">
            <strong style="font-size:13.5px">控制面诊断日志</strong>
            <div class="node-actions">
              <button class="btn tiny" type="button" disabled={busy === "verify"} onClick={() => void runVerify()}>
                健康自检
              </button>
              <button class="btn tiny" type="button" disabled={busy === "repair"} onClick={() => void runRepair()}>
                修复重载
              </button>
              <button class="btn tiny" type="button" disabled={logsLoading.value} onClick={() => void fetchLogsLazy()}>
                <Icon name="refresh" size={13} />
                <span>刷新日志</span>
              </button>
              <button class="btn tiny" type="button" onClick={() => void copyRedactedLogs()}>
                <Icon name="copy" size={13} />
                <span>复制脱敏日志</span>
              </button>
            </div>
          </div>
          <div class="log-box-wrap">
            <pre ref={logRef} class="log-pre" id="diag-log-pre">
              {logsLoading.value ? "正在加载日志..." : redactLog(logsText.value || "展开后按需加载日志")}
            </pre>
          </div>
        </div>

        <details id="panel-onboarding-guide" class="card-subtle">
          <summary class="small" style="cursor:pointer;font-weight:600">
            客户端与自定义域名安全指引
          </summary>
          <div class="small muted" style="margin-top:8px;display:flex;flex-direction:column;gap:6px">
            <div>
              <strong>iOS 客户端安全提醒：</strong>
              {onboarding.ios_apple_id.shared_warning}
            </div>
            <div>
              <strong>自定义域名（{onboarding.custom_domain.registrar}）：</strong>
              {onboarding.custom_domain.default_behavior} {onboarding.custom_domain.note}
            </div>
          </div>
        </details>
      </div>
    </details>
  );
}
