---
name: ownline-local
description: 通过本机 OwnLine CLI 诊断环境、从零安装空白 Linux VPS、排查失联端口或指引多节点扩容（纯 CLI + Skill）。
---

# OwnLine 本地助手

直接调用本机 `ownline` CLI（或薄壳中给出的 `OwnLine-Setup` 绝对路径）。工具缺失、命令失败或输出异常时立即停止并汇报最后已验证步骤；不要擅自执行未授权的 SSH、sudo、安装脚本或直接调用原始面板 API。

## 1. 先判现状

1. 先运行 `ownline doctor --json` 与 `ownline status --json`（有任务编号时加 `--job-id <id>`）。
2. 若已有运行中且健康的云端面板，日常查看状态、手机扫码、切家宽、一键升级一律引导用户打开 `https://...:8443/`，不要重复装机。

## 2. 三条本机 CLI 路径

- **首次空白机从 0 装机**：依次执行 `ownline install --step prepare` → `ownline install --step check --job-id <id>` → `ownline install --step start --job-id <id>`。退出码 `2` 表示等待用户在本机页面填写凭据、核对首次 SSH 指纹或确认安装；完成后用同一 `job_id` 重试同一步。最后查 `ownline status --job-id <id>`（必要时看 `ownline logs --limit 20 --json`），按已验证证据直接交付公网 IP、面板 URL、用户名 `admin` 与一次性初始密码 `delivery.initial_password`（如有），并附提醒：浏览器弹窗用户名填 `admin`、首次登录后立即修改初始密码、不要截图外传且临时测试机不用时记得删除。
- **第 2 台 / 第 N 台节点扩容**：严禁安装第二个面板；运行 `ownline node add --mode reverse|ssh --role <exit|relay> --name <name> [--auto-pair]`（SSH 模式按 `--step prepare|check|start` 分步，退出码 `2` 表示待本机填凭据或确认），并用 `ownline node status --job-id <id>` 轮询验收；存量旧节点补装联络员用 `ownline node attach-agent --name <node> [--mode reverse|ssh]`（不重装或中断 `sing-box`）。
- **多节点流量汇总与计费管控**：运行 `ownline node billing <status|set|topup|calibrate|resume> [--json]` 查看全网收发流量、余额与熔断状态，配置月包/余额按量/不限规则，记录充值、校准账单或恢复/暂停节点（复用本机 `/vault` 面板授权，严禁命令行传密码）。
- **失联与端口急救**：运行 `ownline probe-ports --host <ip>` 探测 `22`、`80`、`443`、`8443` 等端口可达性，并配合 `ownline status --job-id <id>` 与 `ownline logs --limit 20 --json` 做只读排查。

## 3. 凭据与确认红线

- SSH 密码/私钥、云密钥、已有面板密码只在本机 OwnLine `/vault` 页面填写，严禁索要、复述、落盘或从环境变量/磁盘读取；仅新装完成返回的 `delivery.username` 与 `delivery.initial_password` 可按用户要求直接交付。
- 遇到主机指纹变化、目标变更或授权失效时立即中止并重新核实；删节点、重置服务器密码、重装系统、创建或删除云主机必须逐项经用户明确确认。

## 4. 中断恢复

断线或超时后结果可能未知，先用 `ownline status --job-id <id>` 与 `ownline logs --limit 20 --json` 核对原任务，禁止盲目重复提交安装；最终只报告已完成步骤、当前阻塞、下一步需用户操作的动作及 `job_id`。
