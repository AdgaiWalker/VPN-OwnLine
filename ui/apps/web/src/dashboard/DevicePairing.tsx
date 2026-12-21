import { useEffect, useRef, useState } from "preact/hooks";
import { requestJson } from "@ownline/core-sdk";
import { enabledNodes } from "./state";

interface DeviceStatus {
  device_id: string;
  node?: string;
  phase: "pairing_created" | "expired" | "paired" | "subscription_fetched" | "challenge_pending" | "egress_verified" | "revoked";
  expires_at: number;
  route_available: boolean;
  subscription_fetched: boolean;
  fetched_at?: number;
  client_confirmed: boolean;
  import_confirmed_at?: number;
  permission_confirmed_at?: number;
  tunnel_confirmed_at?: number;
  egress_verified: boolean;
  verified_at?: number;
  verified_until?: number;
}

const timeLabel = (unix: number) => new Date(unix * 1000).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" });

function stateLabel(d: DeviceStatus) {
  if (d.phase === "revoked") return "已撤销";
  if (d.phase === "expired") return "二维码已过期";
  if (!d.route_available) return "原线路不可用";
  if (d.egress_verified && d.verified_at && d.verified_until && d.verified_until * 1000 > Date.now()) {
    return `${timeLabel(d.verified_at)} 浏览器出口已验证`;
  }
  if (d.phase === "pairing_created") return "等待扫码";
  if (d.phase === "challenge_pending") return "正在核对出口";
  if (d.subscription_fetched) return "已获取订阅，出口待验证";
  return "已配对，等待导入";
}

export function DevicePairing({ initialId }: { initialId?: string }) {
  const [devices, setDevices] = useState<DeviceStatus[]>([]);
  const [selected, select] = useState(initialId || "");
  const [route, setRoute] = useState("");
  const pendingJob = useRef("");
  const [code, setCode] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [revoke, setRevoke] = useState("");
  const [revision, reload] = useState(0);
  const [loaded, setLoaded] = useState(false);
  const [unavailable, setUnavailable] = useState(false);
  const shownId = useRef("");
  const focused = devices.find(d => d.device_id === selected);
  const candidates = enabledNodes.value.filter(n => n.role !== "relay" && n.role !== "standalone");

  useEffect(() => {
    const ctrl = new AbortController();
    let timer: ReturnType<typeof setTimeout>;
    const refresh = async () => {
      try {
        const data = await requestJson<{devices: DeviceStatus[]}>("/api/devices", {signal: ctrl.signal});
        if (ctrl.signal.aborted) return;
        if (!Array.isArray(data.devices)) { setUnavailable(true); return; }
        setDevices(data.devices);
        setLoaded(true);
        setUnavailable(false);
        if (selected && data.devices.some(d => d.device_id === selected && d.phase === "pairing_created") && shownId.current !== selected) {
          const res = await requestJson<{image: string}>("/api/devices/code", {body: {device_id: selected}, signal:ctrl.signal});
          if (ctrl.signal.aborted) return;
          if (!res.image?.startsWith("data:image/png;base64,")) throw new Error();
          shownId.current = selected;
          setCode(res.image);
        }
        if (data.devices.length > 0) timer = setTimeout(refresh, selected ? 3000 : 15000);
      } catch {
        if (!ctrl.signal.aborted) setUnavailable(true);
      }
    };
    void refresh();
    return () => { ctrl.abort(); clearTimeout(timer); };
  }, [revision, selected]);

  const choose = (id: string) => {
    setCode("");
    shownId.current = "";
    select(id);
    setRevoke("");
    setError("");
    reload(v => v+1);
  };

  const pair = async () => {
    setBusy(true);
    try {
      // Retrying a timed-out request must not issue a second pairing.
      pendingJob.current ||= crypto.randomUUID();
      const result = await requestJson<DeviceStatus>("/api/devices/pair", {
        body: {confirm: true, node: route, job_id: pendingJob.current}, timeoutMs: 10000,
      });
      if (!result.device_id) throw new Error();
      pendingJob.current = "";
      setDevices(rows => [result, ...rows.filter(d => d.device_id !== result.device_id)]);
      choose(result.device_id);
    } catch {
      setError("无法创建配对，请检查线路与流量配额。");
    } finally { setBusy(false); }
  };
  const cancel = async () => {
    setBusy(true);
    try {
      await requestJson("/api/devices/revoke", {body: {confirm: true, device_id: revoke}, timeoutMs: 10000});
      setDevices(rows => rows.filter(d => d.device_id !== revoke));
      choose("");
    } catch { setError("撤销未确认，请刷新后重试。"); }
    finally { setBusy(false); }
  };

  return (
    <section class="device-pair" aria-label="iPhone 配对">
      {unavailable ? (
        <div role="status" class="small muted">
          无法读取设备状态，请检查面板版本与连接。
          <button class="btn tiny" type="button" onClick={() => reload(v => v+1)}>重试</button>
        </div>
      ) : focused ? (
        <>
          <div class="pair-row"><strong>iPhone · {selected.slice(-6)}</strong>
            <button type="button" class="btn tiny" onClick={() => choose("")}>所有设备</button>
          </div>
          <div role="status" class="small">{stateLabel(focused)} · {focused.node || "所选线路"}</div>
          {focused.phase === "pairing_created" && focused.route_available && (
            <>
              {code && <img src={code} class="qr-img" alt="限时 iPhone 配对二维码" />}
              <p class="small muted">请先断开手机 VPN，用相机扫码，在 Safari 中领取。二维码仅可用一次，{timeLabel(focused.expires_at)} 到期。</p>
            </>
          )}
          {focused.phase !== "pairing_created" && (
            <>
              <dl class="device-evidence">
                <div class="pair-row" key="subscription">
                  <dt>订阅拉取</dt>
                  <dd>{focused.subscription_fetched ? (focused.fetched_at ? `已拉取 · ${timeLabel(focused.fetched_at)}` : "已拉取") : "待拉取"}</dd>
                </div>
                <div class="pair-row" key="egress">
                  <dt>浏览器出口</dt>
                  <dd>{focused.egress_verified && focused.verified_at && focused.verified_until && focused.verified_until * 1000 > Date.now() ? `已验证 · ${timeLabel(focused.verified_at)}` : "待验证"}</dd>
                </div>
                {([
                  ["Shadowrocket 导入", focused.import_confirmed_at],
                  ["iOS VPN 授权", focused.permission_confirmed_at],
                  ["隧道开启", focused.tunnel_confirmed_at],
                ] as const).filter(([, timestamp]) => Boolean(timestamp)).map(([name, timestamp]) => (
                  <div class="pair-row" key={name}>
                    <dt>{name}</dt>
                    <dd>{`用户确认 · ${timeLabel(timestamp as number)}`}</dd>
                  </div>
                ))}
              </dl>
              <p class="small muted">导入 Shadowrocket 并打开连接后，在原配对浏览器点击「验证本次出口」即可。结果保留 5 分钟。</p>
            </>
          )}
          <button type="button" class="btn tiny danger" disabled={busy} onClick={() => setRevoke(selected)}>撤销设备订阅</button>
          {revoke && <div class="card-subtle">
            <p class="small">撤销后无法再获取此设备的订阅。已下载的节点配置仍可能使用。</p>
            <div class="dialog-actions">
              <button type="button" class="btn tiny" disabled={busy} onClick={() => setRevoke("")}>取消</button>
              <button type="button" class="btn tiny danger" disabled={busy} onClick={() => void cancel()}>确认撤销</button>
            </div>
          </div>}
        </>
      ) : (
        <>
          {loaded && selected && <p class="small muted" role="status">此配对已失效或已撤销，可重新创建。</p>}
          <div class="pair-row">
            <label for="pair-route">iPhone · Shadowrocket</label>
            <select id="pair-route" value={route} disabled={busy} onChange={e => { pendingJob.current = ""; setRoute(e.currentTarget.value); }}>
              <option value="">自动选择出口</option>
              {candidates.map(n => <option key={n.name} value={n.name}>{n.name}</option>)}
            </select>
          </div>
          <button type="button" class="btn primary" disabled={busy || !loaded} onClick={() => void pair()}>
            {busy ? "生成中…" : "创建一次性配对码"}
          </button>
          {devices.map(d => (
            <button class="pair-row device-line" key={d.device_id} type="button" onClick={() => choose(d.device_id)}>
              <span>iPhone · {d.device_id.slice(-6)}</span><span class="small muted">{stateLabel(d)}</span>
            </button>
          ))}
        </>
      )}
      {error && <div role="alert" class="text-bad small">{error}</div>}
    </section>
  );
}
