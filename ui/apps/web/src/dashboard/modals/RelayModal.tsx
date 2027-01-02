import { useAsyncAction } from "../../kit";
import { dashboardApi } from "../api";
import { nodes, notify, refreshBootstrap, serverViews } from "../state";
import { formVal, syncApplied } from "./modalHelpers";

export function RelayBody({ nodeName, onClose }: { nodeName: string; onClose: () => void }) {
  const servers = serverViews.value;
  const cur = servers.find((s) => s.primary.name === nodeName)?.primary || nodes.value.find((n) => n.name === nodeName);
  const candidates = servers.map((s) => s.primary).filter((n) => n.name !== nodeName && n.host !== cur?.host && n.enabled && n.role === "exit" && n.type !== "hysteria2");
  const { busy, run } = useAsyncAction();

  const onSave = (e: Event) => {
    e.preventDefault();
    const target = formVal(e, "target");
    if (!target) return;
    void run(async () => {
      try {
        const result = cur?.landing?.host
          ? await dashboardApi.postRelaySwitch(nodeName, target)
          : await dashboardApi.postRelayBind(nodeName, target);
        notify(syncApplied(result.config_sync) ? `${nodeName} 已绑定落地 ${target}` : "绑定已保存，远端仍需手动应用");
        await refreshBootstrap();
        onClose();
      } catch (err) {
        notify(`保存路由失败：${err instanceof Error ? err.message : String(err)}`);
      }
    });
  };

  const unbind = () => void run(async () => {
    try {
      const result = await dashboardApi.postRelayUnbind(nodeName);
      notify(syncApplied(result.config_sync) ? `${nodeName} 已解绑中转` : "解绑已保存，远端仍需手动应用");
      await refreshBootstrap();
      onClose();
    } catch (err) {
      notify(`解绑失败：${err instanceof Error ? err.message : String(err)}`);
    }
  });

  return (
    <form onSubmit={onSave}>
      <div class="field">
        <label for="relay-target-select">选择出口节点</label>
        <select id="relay-target-select" name="target" defaultValue={candidates.find((n) => n.host === cur?.landing?.host)?.name || candidates[0]?.name || ""}>
          {candidates.map((c) => <option key={c.name} value={c.name}>{c.name} ({c.host || c.ip || ""})</option>)}
        </select>
      </div>
      <div class="dialog-actions">
        {cur?.landing?.host && <button class="btn tiny danger" type="button" disabled={busy} onClick={unbind}>解除绑定</button>}
        <button class="btn tiny" type="button" onClick={onClose}>取消</button>
        <button class="btn tiny primary" type="submit" disabled={busy || !candidates.length}>保存路由</button>
      </div>
    </form>
  );
}
