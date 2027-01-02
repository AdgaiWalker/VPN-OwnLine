import { useState } from "preact/hooks";
import { Icon } from "../kit";
import type { NodeRecord, ServerView } from "../sdk";
import { dashboardApi } from "./api";
import {
  activeModal,
  expandedNode,
  findBillingHost,
  isNetworkFailure,
  notify,
  nodes,
  probeLocalLatency,
  refreshBootstrap,
  scene,
  serverViews,
  waitForConfirmed,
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
    const targetName = name.trim() || node.name;
    const nextCountry = country.trim();
    try {
      await dashboardApi.postEditNode({
        name: node.name,
        new_name: targetName,
        country: nextCountry,
        expire_at: expireAt.trim(),
        role,
      });
      notify(`已保存节点 ${targetName}`);
      await refreshBootstrap();
      onDone();
    } catch (err) {
      if (isNetworkFailure(err)) {
        const applied = await waitForConfirmed(() => {
          const cur = nodes.value.find((n) => n.name === targetName);
          return Boolean(cur) && (cur?.country || "") === nextCountry && cur?.role === role;
        });
        if (applied) {
          notify(`已保存节点 ${targetName}（连接重建后已确认）`);
          onDone();
          return;
        }
      }
      notify(`保存失败：${err instanceof Error ? err.message : String(err)}`);
    } finally {
      setSaving(false);
    }
  }

  return (
    <form class="card-subtle" noValidate onSubmit={(e) => void save(e)}>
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
            <option value="relay">中转 (relay)</option>
            <option value="exit">出口 (exit)</option>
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
  const servers = serverViews.value;
  const hasRelay = servers.some((s) => s.primary.role === "relay" || Boolean(s.primary.landing?.host));

  async function runOp(nodeName: string, failPrefix: string, fn: () => Promise<string>) {
    setBusyNode(nodeName);
    try {
      notify(await fn());
      await refreshBootstrap();
    } catch (err) {
      notify(`${failPrefix}：${err instanceof Error ? err.message : String(err)}`);
    } finally {
      setBusyNode("");
    }
  }

  const toggleHy2 = (s: ServerView) => {
    const n = s.primary;
    const nextEnabled = !s.derived.isHy2Active;
    const doneMsg = `${n.name} HY2 已${nextEnabled ? "开启" : "关闭"}`;
    return runOp(n.name, "HY2 切换失败", async () => {
      try {
        await dashboardApi.postToggleHy2(n.name, s.host, nextEnabled);
        return doneMsg;
      } catch (err) {
        if (!isNetworkFailure(err)) throw err;
        const applied = await waitForConfirmed(() => {
          const hy2 = nodes.value.find(
            (x) => x.name === `${n.name}-HY2` || (x.host === n.host && x.type === "hysteria2"),
          );
          if (hy2) return hy2.enabled === nextEnabled;
          const primary = nodes.value.find((x) => x.name === n.name);
          return Boolean(primary?.hy2_enabled) === nextEnabled;
        });
        if (!applied) throw err;
        return `${doneMsg}（连接重建后已确认）`;
      }
    });
  };

  const toggleWarp = (n: NodeRecord) => {
    const nextEnabled = !n.warp_enabled;
    const doneMsg = `${n.name} WARP 已${n.warp_enabled ? "关闭" : "开启"}`;
    return runOp(n.name, "WARP 切换失败", async () => {
      const res = await dashboardApi.postToggleWarp(n.name, nextEnabled);
      if (res.config_sync !== "applied_local" && res.config_sync !== "applied_remote") return "WARP 尚未在目标服务器生效";
      return doneMsg;
    });
  };

  const checkNode = (n: NodeRecord) => runOp(n.name, "体检失败", async () => {
    const res = await dashboardApi.postVerify(n.name);
    if (res.result) {
      const ok = res.result.health === "ok";
      const msTxt = typeof res.result.ms === "number" ? ` (${res.result.ms} ms)` : "";
      return ok
        ? `${n.name} 体检连通正常${msTxt}`
        : `${n.name} 体检异常：${res.result.detail || res.result.health || "不可达"}`;
    }
    return res.message || `${n.name} 体检完成`;
  });

  function requestRemove(s: ServerView) {
    const n = s.primary;
    activeModal.value = {
      kind: "confirm",
      title: `删除服务器「${n.name}」`,
      message: "确认从控制面移除此服务器及关联协议订阅配置？此操作不可撤销。",
      confirmLabel: "确认删除",
      danger: true,
      onConfirm: async () => {
        await dashboardApi.postRemoveNode(n.name, true);
        notify(`已移除服务器 ${n.name}`);
        if (expandedNode.value === n.name) expandedNode.value = "";
        await refreshBootstrap();
      },
    };
  }

  const autoPair = () => runOp("", "自动配对失败", async () => {
    const res = await dashboardApi.postRelayAutoPair();
    return res.message || "中转自动配对已完成";
  });

  return (
    <section aria-labelledby="nodes-heading">
      <div class="section-head">
        <h2 class="section-title" id="nodes-heading">
          <Icon name="server" size={16} />
          <span>服务器与线路</span>
          <span class="meta-count num">{servers.length} 台</span>
        </h2>
        <div class="node-actions">
          {servers.length >= 2 && hasRelay && (
            <button class="btn tiny" type="button" onClick={() => void autoPair()}>
              自动配对中转
            </button>
          )}
          <button
            class="btn tiny"
            type="button"
            onClick={() => {
              void (async () => {
                await probeLocalLatency(true);
                await refreshBootstrap();
              })();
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
        {servers.length === 0 ? (
          <div class="card-subtle small muted">
            暂无已接入服务器。点击右上角「添加节点」粘贴服务器信息即可一键部署。
          </div>
        ) : (
          servers.map((s) => {
            const n = s.primary;
            const isOpen = expandedNode.value === n.name;
            const isBusy = busyNode === n.name;
            const ipTitle = s.ipHealth
              ? [s.ipHealth.city, s.ipHealth.country, s.ipHealth.asn, s.ipHealth.org].filter(Boolean).join(" · ")
              : "";
            const q = s.quota;
            const qPct =
              q && q.total_gb && q.used_gb != null
                ? Math.round((Number(q.used_gb) / Number(q.total_gb)) * 100)
                : null;
            const bh = findBillingHost(s.host || n.host);
            const showWarp = Boolean(n.local || n.warp_enabled);
            const showRelayRoute = servers.length >= 2 && (n.role === "relay" || Boolean(n.landing?.host));

            return (
              <article class="node-row" key={s.key} data-node-name={n.name}>
                <div class="node-main">
                  <div class="node-id">
                    <span class={`status-dot ${s.healthy ? "ok" : "warn"}`} />
                    <div style="min-width:0;flex:1">
                      <div class="node-title-row">
                        <span class="node-name">{n.name}</span>
                        <span class="tag">{s.roleLabel}</span>
                        {s.protocols.map((proto) => (
                          <span key={proto} class={`tag ${proto === "HY2" ? "ok" : ""}`}>
                            {proto}
                          </span>
                        ))}
                        {n.warp_enabled && <span class="tag">WARP 配置</span>}
                        {s.isp?.server && (
                          <span class={`tag ${n.remote_apply?.pending_apply ? "warn" : "ok"}`} title={ipTitle || "已挂载静态住宅 IP 出口"}>
                            {s.isp.ai_only ? "住宅 IP · 仅 AI" : "住宅 IP · 全局"}{n.remote_apply?.pending_apply ? "（待应用）" : ""}
                          </span>
                        )}
                        {n.remote_apply?.pending_apply && (
                          <span class="tag warn" title={n.remote_apply.pending_reason || "远端配置尚未应用生效"}>
                            配置待应用
                          </span>
                        )}
                        {n.landing?.host && (
                          <span class="tag">落地 → {s.derived.targetText || n.landing.host}</span>
                        )}
                        {s.derived.expiryLabel && (
                          <span class={`tag ${s.derived.expiryKind === "expired" ? "bad" : "warn"}`}>
                            {s.derived.expiryLabel}
                          </span>
                        )}
                        {!s.healthy && s.unhealthyReason && (
                          <span class="tag warn">{s.unhealthyReason}</span>
                        )}
                        {bh?.manual_paused ? (
                          <span class="tag bad">已暂停</span>
                        ) : bh?.quota_paused || bh?.status.state === "tripped" ? (
                          <span class="tag bad">已熔断</span>
                        ) : null}
                        {bh?.agent_upgrade_status === "syncing" && (
                          <span class="tag warn">同步中</span>
                        )}
                        {bh?.agent_upgrade_status === "failed" && (
                          <span class="tag bad" title={bh.agent_upgrade_error || "节点自动同步失败"}>同步失败</span>
                        )}
                      </div>
                      <div class="node-telemetry mono">
                        {s.host && <span>{s.host}</span>}
                        {n.country && <span>{n.country}</span>}
                        {s.exitIp && (
                          <span title={ipTitle || undefined}>
                            出口 {s.exitIp}
                            {s.ipHealth?.city ? ` (${s.ipHealth.city})` : ""}
                          </span>
                        )}
                        {s.isp?.server && s.isp.server !== s.exitIp && (
                          <span>家宽入口 {s.isp.server}</span>
                        )}
                        {s.latencyMs != null && <span class="num">{s.latencyMs} ms</span>}
                        {q && q.used_gb != null && q.total_gb != null && (
                          <span class="num">
                            {Number(q.used_gb).toFixed(1)}/{Number(q.total_gb).toFixed(0)} GB
                            {qPct != null ? ` (${qPct}%)` : ""}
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
                    <div class="node-actions drawer-actions">
                      <button class="btn tiny" type="button" disabled={isBusy} onClick={() => void toggleHy2(s)}>
                        <Icon name="power" size={14} />
                        <span>{s.derived.isHy2Active ? "关闭 HY2" : "开启 HY2"}</span>
                      </button>
                      {showWarp && (
                        <button class="btn tiny" type="button" disabled={isBusy} onClick={() => void toggleWarp(n)}>
                          <Icon name="wifi" size={14} />
                          <span>{n.warp_enabled ? "关闭 WARP" : "开启 WARP"}</span>
                        </button>
                      )}
                      {showRelayRoute && (
                        <button
                          class="btn tiny"
                          type="button"
                          onClick={() => {
                            activeModal.value = { kind: "relay", nodeName: n.name };
                          }}
                        >
                          <Icon name="globe" size={14} />
                          <span>中转路由</span>
                        </button>
                      )}
                      <button
                        class="btn tiny"
                        type="button"
                        onClick={() => {
                          activeModal.value = { kind: "isp", nodeName: n.name };
                        }}
                      >
                        <Icon name="home" size={14} />
                        <span>{s.isp?.server ? "切换住宅 IP" : "挂载家宽"}</span>
                      </button>
                      <span class="drawer-sep" aria-hidden="true" />
                      <button class="btn tiny" type="button" disabled={isBusy} onClick={() => void checkNode(n)}>
                        <Icon name="activity" size={14} />
                        <span>节点体检</span>
                      </button>
                      <button
                        class="btn tiny"
                        type="button"
                        onClick={() => {
                          activeModal.value = { kind: "network-diag", nodeName: n.name };
                        }}
                      >
                        <Icon name="gauge" size={14} />
                        <span>链路诊断</span>
                      </button>
                      {(s.host || n.host) &&
                        bh &&
                        bh.meter_kind !== "provider_meter" &&
                        (typeof bh.can_attach_agent === "boolean"
                          ? bh.can_attach_agent
                          : bh.meter_kind === "unmetered" && !n.local && !bh.agent_registered) && (
                        <button
                          class="btn tiny"
                          type="button"
                          onClick={() => {
                            activeModal.value = {
                              kind: "attach-agent",
                              host: s.host || n.host,
                              nodeName: n.name,
                            };
                          }}
                        >
                          <Icon name="activity" size={14} />
                          <span>开启流量统计</span>
                        </button>
                      )}
                      {(s.host || n.host) && (
                        <button
                          class="btn tiny"
                          type="button"
                          onClick={() => {
                            activeModal.value = {
                              kind: "billing",
                              host: s.host || n.host,
                              nodeName: n.name,
                            };
                          }}
                        >
                          <Icon name="gauge" size={14} />
                          <span>计费设置</span>
                        </button>
                      )}
                      <button
                        class="btn tiny"
                        type="button"
                        onClick={() => setEditingName(editingName === n.name ? "" : n.name)}
                      >
                        <Icon name="pencil" size={14} />
                        <span>编辑信息</span>
                      </button>
                      <button class="btn tiny danger drawer-danger" type="button" disabled={isBusy} onClick={() => requestRemove(s)}>
                        <Icon name="trash-2" size={14} />
                        <span>删除节点</span>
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
