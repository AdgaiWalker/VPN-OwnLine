import { useAsyncAction } from "../kit";
import { DevicePairing } from "./DevicePairing";
import { AttachAgentBody } from "./modals/AttachAgentModal";
import { BillingBody } from "./modals/BillingModal";
import { ClientHubBody } from "./modals/ClientHubModal";
import { IspBody } from "./modals/IspModal";
import { NetworkDiagBody } from "./modals/NetworkDiagModal";
import { RelayBody } from "./modals/RelayModal";
import { AccountBody, BackupBody, FeedbackBody, LegacySubscription, SettingsBody } from "./modals/SystemModals";
import { Sheet } from "./Sheet";
import { activeModal, notify } from "./state";

export { inferFormLimit, inferFormMode } from "./billingFormat";

export function Modals() {
  const m = activeModal.value;
  const close = () => { activeModal.value = null; };
  const closeInstance = (expected: typeof m) => {
    if (expected && activeModal.value === expected) activeModal.value = null;
  };
  const { busy, run } = useAsyncAction();

  return (
    <>
      <Sheet id="client-hub-dialog" title="连接本机客户端" icon="zap" open={m?.kind === "client-hub"} onClose={close}><ClientHubBody onClose={close} /></Sheet>
      <Sheet id="qr-dialog" title="订阅与二维码" icon="qr" open={m?.kind === "qr"} onClose={close}>
        {m?.kind === "qr" && <DevicePairing key={m.deviceId || "list"} initialId={m.deviceId} />}
        <LegacySubscription />
      </Sheet>
      <Sheet id="relay-dialog" title={m?.kind === "relay" ? `中转路由 · ${m.nodeName}` : "中转路由"} icon="globe" open={m?.kind === "relay"} onClose={close}>{m?.kind === "relay" && <RelayBody key={m.nodeName} nodeName={m.nodeName} onClose={() => closeInstance(m)} />}</Sheet>
      <Sheet id="isp-dialog" title={m?.kind === "isp" ? `挂载家宽 · ${m.nodeName}` : "挂载家宽"} icon="home" open={m?.kind === "isp"} onClose={close}>{m?.kind === "isp" && <IspBody key={m.nodeName} nodeName={m.nodeName} onClose={() => closeInstance(m)} />}</Sheet>
      <Sheet id="network-diag-dialog" title={m?.kind === "network-diag" ? `链路诊断 · ${m.nodeName}` : "链路诊断"} icon="gauge" open={m?.kind === "network-diag"} onClose={close}>{m?.kind === "network-diag" && <NetworkDiagBody key={m.nodeName} nodeName={m.nodeName} onClose={() => closeInstance(m)} />}</Sheet>
      <Sheet id="billing-dialog" title={m?.kind === "billing" ? `计费设置 · ${m.nodeName || m.host}` : "计费设置"} icon="gauge" open={m?.kind === "billing"} onClose={close}>{m?.kind === "billing" && <BillingBody key={m.host} host={m.host} nodeName={m.nodeName} onClose={() => closeInstance(m)} />}</Sheet>
      <Sheet id="attach-agent-dialog" title={m?.kind === "attach-agent" ? `开启流量统计 · ${m.nodeName}` : "开启流量统计"} icon="activity" open={m?.kind === "attach-agent"} onClose={close}>{m?.kind === "attach-agent" && <AttachAgentBody key={m.host} host={m.host} nodeName={m.nodeName} onClose={() => closeInstance(m)} />}</Sheet>
      <Sheet id="settings-dialog" title="偏好设置与更新" icon="settings" open={m?.kind === "settings"} onClose={close}>{m?.kind === "settings" && <SettingsBody onClose={() => closeInstance(m)} />}</Sheet>
      <Sheet id="account-dialog" title="账户与安全" icon="lock" open={m?.kind === "account"} onClose={close}>{m?.kind === "account" && <AccountBody onClose={() => closeInstance(m)} />}</Sheet>
      <Sheet id="backup-dialog" title={m?.kind === "backup" && m.mode === "import" ? "解密恢复备份" : "备份加密口令"} icon="hard-drive" open={m?.kind === "backup"} onClose={close}>{m?.kind === "backup" && <BackupBody mode={m.mode} fileText={m.fileText} onClose={() => closeInstance(m)} />}</Sheet>
      <Sheet id="feedback-dialog" title="反馈与诊断" icon="message-square" open={m?.kind === "feedback"} onClose={close}>{m?.kind === "feedback" && <FeedbackBody onClose={() => closeInstance(m)} />}</Sheet>
      <Sheet id="confirm-dialog" title={m?.kind === "confirm" ? m.title : "确认操作"} icon="alert" open={m?.kind === "confirm"} onClose={close}>
        {m?.kind === "confirm" && (
          <>
            <p class="small muted" style="margin:0;overflow-wrap:anywhere;white-space:pre-line">{m.message}</p>
            <div class="dialog-actions">
              <button class="btn tiny" type="button" disabled={busy} onClick={() => closeInstance(m)}>取消</button>
              <button class={`btn tiny ${m.danger ? "danger" : "primary"}`} type="button" disabled={busy} onClick={() => void run(async () => {
                try { await m.onConfirm(); } catch (err) { notify(`操作失败：${err instanceof Error ? err.message : String(err)}`); } finally { closeInstance(m); }
              })}>{busy ? "执行中..." : m.confirmLabel}</button>
            </div>
          </>
        )}
      </Sheet>
    </>
  );
}
