import { useState } from "preact/hooks";
import { Icon } from "@ownline/ui-kit";
import { deriveNodeState } from "@ownline/core-sdk";
import type { NodeRecord } from "@ownline/core-sdk";
import { dashboardApi } from "./api";
import {
  activeModal,
  expandedNode,
  localRtt,
  nodes,
  notify,
  probeLocalLatency,
  refreshBootstrap,
  scene,
} from "./state";

function NodeEditor({ node, onDone }: { node: NodeRecord; onDone: () => void }) {
  const [name, setName] = useState(node.name);
  const [country, setCountry] = useState(node.country || "");
  const [expireAt, setExpireAt] = useState(node.expire_at || node.lifecycle?.expire_at || "");
  const [role, setRole] = useState(node.role || "standalone");
  const [saving, setSaving] = useState(false);

  async function save(e: Event) {
    e.preventDefault();
    setSaving(true);
    try {
      await dashboardApi.postEditNode({
        name: node.name,
        new_name: name.trim() || node.name,
        country: country.trim(),
        expire_at: expireAt.trim(),
        role,
      });
      notify(`已保存节点 ${name.trim() || node.name}`);
      await refreshBootstrap();
      onDone();
    } catch (err) {
      notify(`保存失败：${err instanceof Error ? err.message : String(err)}`);
    } finally {
      setSaving(false);
    }
  }

  return (
    <form class="card-subtle" onSubmit={(e) => void save(e)}>
      <div class="field-row">
        <div class="field">
          <label>节点名称</label>
          <input type="text" value={name} onInput={(e) => setName((e.target as HTMLInputElement).value)} required />
        </div>
        <div class="field">
          <label>地区/国家</label>
          <input type="text" value={country} onInput={(e) => setCountry((e.target as HTMLInputElement).value)} placeholder="如 SG / US / HK" />
        </div>
        <div class="field">
          <label>到期日期</label>
          <input type="date" value={expireAt} onInput={(e) => setExpireAt((e.target as HTMLInputElement).value)} />
        </div>
        <div class="field">
          <label>角色</label>
          <select value={role} onChange={(e) => setRole((e.target as HTMLSelectElement).value as NodeRecord["role"])}>
            <option value="standalone">直连 (standalone)</option>
            <option value="relay">中转入口 (relay)</option>
            <option value="exit">落地出口 (exit)</option>
          </select>
        </div>
      </div>
      <div class="dialog-actions">
        <button class="btn tiny" type="button" onClick={onDone}>
          取消
        </button>
        <button class="btn tiny primary" type="submit" disabled={saving}>
          {saving ? "保存中..." : "保存修改"}
        </button>
      </div>
    </form>
  );
}

export function NodesSection() {
  const [editingName, setEditingName] = useState("");
  const [busyNode, setBusyNode] = useState("");
  const list = nodes.value;
  const rtts = localRtt.value;

  async function toggleHy2(n: NodeRecord) {
    setBusyNode(n.name);
    try {
      await dashboardApi.postToggleHy2(n.name, n.host || n.ip || "", !n.hy2_enabled);
      notify(`${n.name} HY2 已${n.hy2_enabled ? "关闭" : "开启"}`);
      await refreshBootstrap();
    } catch (err) {
      notify(`HY2 切换失败：${err instanceof Error ? err.message : String(err)}`);
    } finally {
      setBusyNode("");
    }
  }

  async function toggleWarp(n: NodeRecord) {
    setBusyNode(n.name);
    try {
      await dashboardApi.postToggleWarp(n.name, !n.warp_enabled);
      notify(`${n.name} WARP 已${n.warp_enabled ? "关闭" : "开启"}`);
      await refreshBootstrap();
    } catch (err) {
      notify(`WARP 切换失败：${err instanceof Error ? err.message : String(err)}`);
    } finally {
      setBusyNode("");
    }
  }

  async function checkNode(n: NodeRecord) {
    setBusyNode(n.name);
    try {
      const res = await dashboardApi.postNodeCheck(n.name);
      notify(res.message || `${n.name} 体检完成`);
      await refreshBootstrap();
    } catch (err) {
      notify(`体检失败：${err instanceof Error ? err.message : String(err)}`);
    } finally {
      setBusyNode("");
    }
  }

  function requestRemove(n: NodeRecord) {
    activeModal.value = {
      kind: "confirm",
      title: `删除节点「${n.name}」`,
      message: "确认从控制面移除此节点并清理关联订阅配置？此操作不可撤销。",
      confirmLabel: "确认删除",
      danger: true,
      onConfirm: async () => {
        await dashboardApi.postRemoveNode(n.name, true);
        notify(`已移除节点 ${n.name}`);
        if (expandedNode.value === n.name) expandedNode.value = "";
        await refreshBootstrap();
      },
    };
  }

  async function autoPair() {
    try {
      const res = await dashboardApi.postRelayAutoPair();
      notify(res.message || "中转自动配对已完成");
      await refreshBootstrap();
    } catch (err) {
      notify(`自动配对失败：${err instanceof Error ? err.message : String(err)}`);
    }
  }

  return (
    <section aria-labelledby="nodes-heading">
      <div class="section-head">
        <h2 class="section-title" id="nodes-heading">
          <Icon name="server" size={16} />
          <span>节点列表</span>
          <span class="tag num">{list.length}</span>
        </h2>
        <div class="node-actions">
          {list.length >= 2 && (
            <button class="btn tiny" type="button" onClick={() => void autoPair()}>
              自动配对中转
            </button>
          )}
          <button
            class="btn tiny"
            type="button"
            onClick={() => {
              void probeLocalLatency(true);
              void refreshBootstrap();
            }}
          >
            <Icon name="refresh" size={13} />
            <span>测速刷新</span>
          </button>
          <button
            class="btn tiny primary"
            type="button"
            id="btn-add-node"
            onClick={() => {
              scene.value = "setup";
            }}
          >
            <Icon name="plus" size={13} />
            <span>添加节点</span>
          </button>
        </div>
      </div>

      <div id="nodes-list" class="node-list">
        {list.length === 0 ? (
          <div class="card-subtle small muted">
            暂无已接入节点。点击右上角「添加节点」粘贴服务器信息即可一键部署。
          </div>
        ) : (
          list.map((n) => {
            const isOpen = expandedNode.value === n.name;
            const isBusy = busyNode === n.name;
            const host = n.host || n.ip || "";
            const derived = deriveNodeState(n, list, {}, {});
            const rtt = rtts[n.name] ?? rtts[host];
            const healthy = !derived.isBad;

            return (
              <article class="node-row" key={n.name} data-node-name={n.name}>
                <div class="node-main">
                  <div class="node-id">
                    <span class={`status-dot ${healthy ? "ok" : "warn"}`} />
                    <div style="min-width:0">
                      <div class="node-name">{n.name}</div>
                      <div class="node-meta">
                        {host && <span class="mono">{host}</span>}
                        {n.country && <span>{n.country}</span>}
                        <span class="tag">{n.role || "standalone"}</span>
                        {n.hy2_enabled && <span class="tag ok">HY2</span>}
                        {n.warp_enabled && <span class="tag ok">WARP</span>}
                        {n.isp?.server && <span class="tag ok">ISP 家宽</span>}
                        {n.landing?.host && <span class="tag">落地 → {n.landing.host}</span>}
                        {derived.expiryLabel && (
                          <span class={`tag ${derived.expiryKind === "expired" ? "bad" : "warn"}`}>
                            {derived.expiryLabel}
                          </span>
                        )}
                        {typeof rtt === "number" && <span class="mono num">{rtt} ms</span>}
                        {n.used_gb != null && n.total_gb != null && (
                          <span class="mono num">
                            {Number(n.used_gb).toFixed(1)}/{Number(n.total_gb).toFixed(0)} GB
                          </span>
                        )}
                      </div>
                    </div>
                  </div>
                  <div class="node-actions">
                    <button
                      class="btn tiny"
                      type="button"
                      disabled={isBusy}
                      aria-expanded={isOpen}
                      onClick={() => {
                        expandedNode.value = isOpen ? "" : n.name;
                        setEditingName("");
                      }}
                    >
                      <span>{isOpen ? "收起" : "管理"}</span>
                      <Icon name="chevron-down" size={13} />
                    </button>
                  </div>
                </div>

                {isOpen && (
                  <div class="node-drawer">
                    <div class="node-actions">
                      <button class="btn tiny" type="button" disabled={isBusy} onClick={() => void checkNode(n)}>
                        <Icon name="activity" size={13} />
                        <span>节点体检</span>
                      </button>
                      <button class="btn tiny" type="button" disabled={isBusy} onClick={() => void toggleHy2(n)}>
                        {n.hy2_enabled ? "关闭 HY2" : "开启 HY2"}
                      </button>
                      <button class="btn tiny" type="button" disabled={isBusy} onClick={() => void toggleWarp(n)}>
                        {n.warp_enabled ? "关闭 WARP" : "开启 WARP"}
                      </button>
                      <button
                        class="btn tiny"
                        type="button"
                        onClick={() => {
                          activeModal.value = { kind: "relay", nodeName: n.name };
                        }}
                      >
                        <Icon name="globe" size={13} />
                        <span>中转路由</span>
                      </button>
                      <button
                        class="btn tiny"
                        type="button"
                        onClick={() => {
                          activeModal.value = { kind: "isp", nodeName: n.name };
                        }}
                      >
                        <Icon name="home" size={13} />
                        <span>挂载家宽</span>
                      </button>
                      <button
                        class="btn tiny"
                        type="button"
                        onClick={() => setEditingName(editingName === n.name ? "" : n.name)}
                      >
                        编辑信息
                      </button>
                      <button class="btn tiny danger" type="button" disabled={isBusy} onClick={() => requestRemove(n)}>
                        删除节点
                      </button>
                    </div>
                    {editingName === n.name && <NodeEditor node={n} onDone={() => setEditingName("")} />}
                  </div>
                )}
              </article>
            );
          })
        )}
      </div>
    </section>
  );
}
