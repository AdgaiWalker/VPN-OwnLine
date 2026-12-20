# 远程节点下发与 Shadowrocket 订阅：问题、根因与方案

## 实测问题

1. 在 OwnLine 里给 SSH 接入的远程节点「俄勒冈」挂载 Webshare 住宅 IP 后，
   面板显示 `住宅 IP` 和 `出口 168.158.184.163 (Mesa)`，但服务器上的
   `/opt/sing-box/config.json` 仍然只有 `direct` 出站，`route.final=direct`。
   不手工改远程配置时，真实出口仍是 GCP 的 `136.67.3.190`。
2. 从 `v.goodloop.si` 的「导入 Shadowrocket」导入订阅，Shadowrocket 提示
   「不能获取订阅节点」。请求带 Shadowrocket UA 时，`/s/<token>` 返回
   `ownline.conf`，只有 `[General]`、`[Host]`、`[Rule]`，没有 `[Proxy]`、
   `[Proxy Group]`，而 `FINAL,PROXY,dns-failed` 又引用了 `PROXY`。
3. 临时在订阅 URL 后加 `?target=v2ray` 后得到 base64 VLESS/HY2 URI 列表，
   Shadowrocket 可以导入并连接。实测本机出口 IP 为 `168.158.184.163`。
4. 节点体检只检查 TCP 端口。端口可达不代表住宅出口生效，不能据此宣称
   “住宅 IP 已生效”。

## 根因

### 控制面状态已保存，数据面没有收敛通道

`handlePostEditNode` 只在 `updated.Local == true` 时调用
`applyLocalSingBoxConfig`；远程节点保存后直接返回
`config_sync: remote_manual_required`。进程里没有后续的 SSH 下发、重试或
status/ack，所以「面板期望状态」和「节点实际配置」可以长期分叉。

### ISP 实际是主机级语义，却只写在单条节点上

同一台服务器同时有 VLESS 和 HY2 两个 inbound。只给主节点设置 ISP、不给
同主机的 HY2 节点同步，会让同一主机的两个协议出现不同出口。

### Shadowrocket 分支的 config 渲染不完整

`RenderShadowrocketConf` 只生成规则部分，没有生成 proxy 定义；但 UA/路径
协商仍把 Shadowrocket 导向该分支。Shadowrocket 原生接受标准 base64
URI 列表，这个列表没有缺失问题。

## 技术方案

### 原则

- 用户意图必须能变成可验证的结果：desired state -> apply -> readback ->
  egress verification。
- 不把“保存成功”当成“生效成功”。
- 主机是配置单元：同一 host 的多个 inbound 必须一起渲染。
- SSH 私钥/密码不得写入 nodes.json、settings.json、日志或 API 响应。

### 本轮实现（v1.3.9 本地改动）

1. Shadowrocket 的 UA/路径统一返回标准 base64 URI 列表，不再返回不完整
   的 `.conf`；旧 `/shadowrocket`、`/sr`、`?target=shadowrocket` URL 兼容。
2. `handlePostEditNode` 在节点状态更新后，对远程节点调用
   `applyRemoteHostConfig`：
   - 用当前进程内存里的 SSH 凭据连接节点；
   - 读取线上 config 取得 REALITY 私钥；
   - 将该 host 的所有 enabled managed inbound 重新渲染为 fail-closed
     ISP 配置；
   - 签名新的 provenance manifest；
   - SSH 上传到临时文件，`sing-box check` 通过后原子替换、重启并检查
     `systemctl is-active`；
   - 失败则恢复旧配置并回滚 nodes.json。
3. SSH 凭据仅在 addnode 成功后在进程内存保留，用于同进程内的后续编辑；
   重启后过期，返回 `remote_manual_required` 和明确原因。
4. 同一 host 的 ISP 同步给所有非 external 的协议节点（VLESS + HY2）。
5. 新增 `applied_remote` 响应；UI 把它和 `applied_local` 一样显示为已生效。
   不能自动应用时明确显示“已保存但远端未应用”。

### 真实出口验活

配置下发成功之后，会在该节点上启动一个短生命周期的本地 sing-box 客户端，
通过刚应用的 VLESS inbound 请求 `https://api.ipify.org`，并把返回的地址
与预期住宅出口 IP 比较。不一致时重新下发旧配置并回滚节点状态，最终返回
失败，不再只凭 `tcp reachable` 宣称生效。

### 尚未完成（下一轮）

1. **自动重试队列**：当前是请求内同步应用，失败即回滚并直接把错误交给
   操作者；没有后台指数退避重试。SSH 凭据仍然只在进程内，不允许落盘，
   因此进程重启后的自动重试需要另行设计反向调用/受限 agent。
2. **上线**：本地改动尚未发布到线上 `v.goodloop.si`（线上仍为旧版）。

已保存 applied revision 元数据到 `dataDir/remote_apply_state.json`
（host、applied_at、config_sha256、egress_ip、egress_verified），
并在 `/api/bootstrap` 的 `remote_apply` 中返回；该文件不包含 SSH 凭据。

## 验收

- Shadowrocket 链接点击一次即显示节点，无需手动加 `?target=v2ray`。
- 远程节点挂载 ISP 后，远程 `sing-box` 的 `outbounds` 只剩
  `type=socks, tag=isp-out`，`route.final=isp-out`。
- 经节点请求 `api.ipify.org` 返回住宅 IP，而不是 VPS 公网 IP。
- 修改失败时保留旧配置，面板显示失败，不出现“看起来已生效”。
- 同主机的 VLESS、HY2 都同步使用同一 ISP 配置。

## 本轮回归

- 新增 Go 测试：远程 ISP 改动成功返回 `applied_remote`；失败回滚；
  无凭据时保持 `remote_manual_required`。
- 更新 Shadowrocket HTTP 契约测试为 base64 URI 列表。
- `./scripts/test.sh` 全部通过（91 项）。

### v1.3.10 修正

- 给本机节点设置 ISP 时同时关闭同主机所有节点遗留的 WARP 状态（`warp_enabled=false`，`warp.enabled=false`），不再让 WARP 与 ISP 共存。
- 清空 ISP 后节点直接出口，不再恢复一个可能未连接的 WARP 默认值；需要 WARP 时重新开启并通过实时 WARP 检测。
- 回归：`TestISPSwitchClearsWARPAndClearingISPFallsBackDirect`。
