import { useEffect, useState } from "preact/hooks";
import { Icon } from "../../kit";
import { copyText, dashboardApi } from "../api";
import { notify, refreshBilling, refreshBootstrap } from "../state";

export function AttachAgentBody({ host, nodeName, onClose }: { host: string; nodeName: string; onClose: () => void }) {
  const [command, setCommand] = useState("");
  const [errMsg, setErrMsg] = useState("");
  const [expiresIn, setExpiresIn] = useState(900);
  const [loadingCmd, setLoadingCmd] = useState(true);

  const issue = async () => {
    setLoadingCmd(true);
    setErrMsg("");
    try {
      const res = await dashboardApi.postAttachAgent({ host, name: nodeName });
      if (!res?.ok || !res.command) {
        setErrMsg(res?.error || "未能生成安装命令");
        return;
      }
      setCommand(res.command);
      if (typeof res.expires_in === "number" && res.expires_in > 0) setExpiresIn(res.expires_in);
    } catch (err) {
      setErrMsg(`生成失败：${err instanceof Error ? err.message : String(err)}`);
    } finally {
      setLoadingCmd(false);
    }
  };

  useEffect(() => {
    void issue();
  }, [host, nodeName]);

  const mins = Math.max(1, Math.round(expiresIn / 60));

  return (
    <>
      <p class="small muted" style="margin:0">
        安装或升级轻量节点 agent，不重启 sing-box，不影响代理与 SSH 连接；令牌 {mins} 分钟有效且仅可使用一次。
      </p>
      {loadingCmd ? (
        <div class="card-subtle small muted">正在生成一次性接入命令...</div>
      ) : errMsg ? (
        <div class="card-subtle small text-bad" role="status">{errMsg}</div>
      ) : (
        <div class="copy-box" id="attach-agent-command" style="word-break:break-all">{command}</div>
      )}
      <div class="dialog-actions">
        <button class="btn tiny" type="button" disabled={loadingCmd} onClick={() => void issue()}>
          重新生成令牌
        </button>
        {command && (
          <button
            class="btn tiny"
            type="button"
            onClick={() => void copyText(command).then((ok) => notify(ok ? "安装命令已复制" : "请手动复制"))}
          >
            <Icon name="copy" size={13} />
            <span>复制安装命令</span>
          </button>
        )}
        <button
          class="btn tiny primary"
          type="button"
          onClick={() => {
            void (async () => {
              await Promise.all([refreshBootstrap(), refreshBilling()]);
              onClose();
            })();
          }}
        >
          已执行，刷新状态
        </button>
      </div>
    </>
  );
}
