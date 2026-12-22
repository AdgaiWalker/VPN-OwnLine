---
name: ownline-local
description: 通过本机 OwnLine CLI 安装自有 Linux VPS，通过 OwnLine MCP 查状态、验证面板或把 iPhone 和 Shadowrocket 接入已有专线。
---

# OwnLine 本地助手

只使用已登记的本机 OwnLine 工具。先发现当前宿主提供的工具及参数。DeepSeek 中的名字为 `mcp__ownline__<工具名>`，其他宿主可能添加插件前缀。首次安装只在宿主已授权运行 OwnLine CLI 时使用下列固定命令。工具缺失、连接断开或响应格式不明时停止操作，说明最后已验证的步骤。不要运行其他 Shell 命令、SSH、sudo、安装脚本或调用原始面板 API。

## 先判断任务

1. 调用 `doctor({})`、`status({})`。有任务编号时用 `status({job_id})` 继续。任何结果标有 `mode=mock` 或 `code=MCP_MOCK`，只说明模拟接口可用，停止真实操作，不报告环境、服务、日志或设备状态。
2. 只将用户目标和限制概括成简短的 `intent`，调用 `plan_intent({intent})`。例如“电脑已经能用，只给 iPhone 接入，不增加开销”。不要把原始聊天、地址、订阅、二维码、截图或日志拼入参数。不要把“要用 ChatGPT”推断成同意购买或重装。
3. 先复用已有节点。现状未知时请用户选择已有面板或新购空白 VPS，未确认前不部署。以实际 `state`、`next_actions`、`requires_confirmation` 和 `evidence` 决定下一步。不要根据提示词代替用户批准。

## 凭据与授权

- 用户只在可信的本机 OwnLine 页面或自己的 Web 面板填写 SSH 凭据、云密钥和已有面板密码。禁止收集、复述或存储 SSH 密码、私钥、云密钥、授权句柄、确认码、完整订阅或配对链接。不要向模型上传这些页面。不要从磁盘或环境变量寻找凭据。新装空白 VPS 后返回的面板**初始**用户名和一次性初始密码（`delivery.username`、`delivery.initial_password`）可按用户要求直接展示给用户，并提醒登录后立即修改。
- CLI 创建安装任务或 MCP 请求面板凭据后，沿用返回的 `job_id`，不要猜测编号。补充或刷新授权时传入相同的 `job_id`。等待输入或确认时说明目标和影响，请用户亲自核对本地页面。确认后查询原任务并按返回指引继续同一步。
- 遇到指纹变化、目标变更、计划变化或授权失效时停止原动作并重新核实。拒绝后不要重试。删节点、重置服务器密码和重装系统必须逐项由用户明确确认，当前工具不执行这些操作。

## 选择一条路径

**已有专线，只接设备。** 请求 `vault_request({slot:"panel_auth"})`，随后 `apply({job_id,action:"verify"})` 验证已有面板。不要申请 SSH、安装服务器、变更原有线路或购买资源。已有任务则始终在该任务内继续。

**新的空白 VPS。** 用 `ownline install --step prepare` 创建任务，让用户在本机窗口输入 SSH 凭据。用 `ownline install --step check --job-id JOB_ID` 预检，请用户通过独立可信渠道核对首次连接指纹。预检通过后，用 `ownline install --step start --job-id JOB_ID` 请求安装确认。退出码 `2` 表示等待用户操作，用户完成后重试同一步。查询 `ownline status --job-id JOB_ID`，按已验证的证据直接把公网 IP、面板登录 URL、用户名（默认 `admin`）和一次性初始密码（`delivery.initial_password`，如有）回复给用户，并提醒：浏览器弹窗用户名填 `admin`（不是邮箱或服务器账号）、首次登录后立即修改初始密码、不要截图外传、临时测试机不用时记得删除。后续用 MCP 的 `status({job_id})` 和 `logs({job_id})` 接手同一任务。按需请求 `vault_request({slot:"panel_auth",job_id})`，再执行 `apply({job_id,action:"verify"})`。

**设备接入。** 用户确认后调用 `create_device_pairing({job_id})`，引导用户在自有面板查看配对入口，在目标 iPhone 上用 Shadowrocket 扫码、确认导入并授权连接。调用 `verify_device({job_id})` 读取设备证据。分别说明配对、导入、系统授权、隧道和出网进度。已显示二维码、节点可达或面板已登录均不能证明手机已出网。没有与目标设备匹配的新鲜证据时，明确显示“待设备验证”。

## 中断与结束

先查 `status({job_id})`，必要时读取 `logs({job_id,limit:10})` 的脱敏事件。超时或断线后动作结果可能未知，先核对当前任务，禁止重复提交安装。仅在原任务允许时用 `apply({job_id,action:"resume"})` 继续。用户明确要取消时使用 `apply({job_id,action:"cancel"})`，说明已经发生的变更及剩余影响，不能声称自动回滚。最终只报告已完成步骤、当前阻塞、下一次需要用户参与的动作和任务编号。
