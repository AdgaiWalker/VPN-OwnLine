# OwnLine 本地 Agent 接入与验证

本机 Agent 通过 stdio 启动 `ownline mcp`。每个宿主都使用同一份 [OwnLine 工作流](../skills/ownline-local/SKILL.md) 和同一份原生程序。服务器和 Web 面板由用户自己运行。MCP 没有公网监听地址，无需额外部署云端连接器或容器。

## 1. 在 Mac 上启用

如果已经收到在本机生成的 Agent 包，可直接使用包里的 `deepseek.patch.yml`。选择从源码构建时，在仓库根目录执行以下命令。需要本地 Go 工具链、Python 3 和已就绪的嵌入资源。默认采用 vendor 离线编译，Go 交叉编译两份 Linux 服务端并嵌入本机 CLI。

```bash
bundle="$HOME/Applications/OwnLine-Agent"
python3 scripts/build_agent_bundle.py --output "$bundle" --read-only
dsh --profile headless --patch "$bundle/deepseek.patch.yml"
```

[构建脚本](../scripts/build_agent_bundle.py)只接受新目录。已有相同目录时，选择新的版本目录并在启动参数中切换。若已持有经核验、匹配当前平台的独立 CLI，也可仅运行[配置生成脚本](../scripts/prepare_ownline_harness.py)。后者不编译，不补充 CLI 中缺失的 Linux 服务端。

```bash
python3 scripts/prepare_ownline_harness.py --binary /absolute/path/to/ownline --output "$bundle"
```

两种构建方式二选一。输出配置中写入了绝对路径。更换电脑或移动安装目录后，请在新位置重新生成。生成脚本不会读取或修改个人 Agent 配置，也不自动信任程序。选择仅本人可写的目录，检查二进制来源和构建摘要。

首次连接建议使用只读 bundle。在新开的 DeepSeek 会话中可以直接输入：

> /ownline-local 只查看我的本机环境和已有任务，先不要做修改。

若选择命令行中的单次任务，可使用同一份配置。下面的命令会使用宿主配置的真实模型，可能产生费用。需要持续等待用户批准时，建议在同一个 Web 会话内完成后续步骤。

```bash
dsh --profile headless --patch "$bundle/deepseek.patch.yml" "/ownline-local 只检查本机环境和已有任务"
```

只读 bundle 列出四个读取工具，名字以 `mcp__ownline__` 开头。完成只读验收并得到用户逐项确认后，才使用不带 `--read-only` 的完整 bundle，完整 live catalog 列出十个工具。开发测试专用的 `ownline mcp --mock` 只提供四个模拟工具。收到 `mode=mock` 或 `code=MCP_MOCK` 时，不能声称完成真实检查或部署。

## 2. 两种接入路径

| 用户目标 | Agent 的顺序 | 需要用户参与的步骤 |
| --- | --- | --- |
| 已有可用面板，接入新设备 | `doctor`、`status`、`plan_intent`、`vault_request(panel_auth)`、`apply(verify)`、`create_device_pairing`、`verify_device` | 在本机输入面板凭据、确认操作，从本人面板扫码，在 iPhone 上导入并授权 |
| 新购空白 VPS | 先检查和规划，使用 `vault_request(ssh)`、`ssh_check`、`install`、`status`。面板交付后在同一任务中继续面板授权与设备接入 | 核对 SSH 指纹与安装影响，在本机领取交付信息。面板要求首次改密时，由本人完成后再授权 |
| 断线、超时或进程重启 | 先凭已有 `job_id` 查询 `status`，必要时用 `logs` 查看脱敏阶段。按任务允许的操作恢复或取消 | 需要新授权时只在本人页面重新输入。结果未知时先核实远端，避免重复安装 |

当 `requires_confirmation=true` 时，处理本机界面上的待办，然后在原任务上按 `next_actions` 继续。用户拒绝后停止操作。不要通过命令行传递密码、私钥、API 密钥、面板令牌、订阅或配对链接。不要把凭据页面交给模型代填。Agent 宿主可能把对话和工具结果发送给模型服务，本地 stdio 不保证推理在本机进行。

手机端要分别核对导入、授权、连接和实际出口。系统权限和客户端内部状态可能只能由用户确认。一次验证仅证明与当前配对和时间关联的出口结果，不能一直沿用。

## 3. 分发文件与其他宿主

| 产物 | 使用方式 | 验证范围 |
| --- | --- | --- |
| `bin/ownline` 与 `skills/ownline-local/SKILL.md` | 作为本机执行程序和共享指引。相同内容还会复制到两个要求自带 Skill 的包装目录 | 离线打包检查，校验多个副本内容一致 |
| `deepseek.patch.yml` | 使用 [Cordis 叠加配置](../config/agent-harness/deepseek.patch.yml)，追加独立 Skill 来源和一个本地 MCP 客户端。原有用户插件目录保持不变 | DeepSeek 实际客户端、headless profile 与离线脚本模型。Web 仅验证配置组合 |
| `codex.toml` | 核对本机路径后将[配置段](../config/agent-harness/codex.toml)合入可信配置，按宿主方式安装共享 Skill。避免重复定义同名服务 | TOML 字段和路径验证。未运行 Codex 接入测试 |
| `claude/` | 目录包含 `.claude-plugin/plugin.json`、`.mcp.json` 和 `skills/`。可通过 `claude --plugin-dir "$bundle/claude"` 为当前会话加载 | 文件结构及 JSON 校验。未运行 Claude Code 接入测试 |
| `workbuddy/` | 目录包含 `connector-meta.json`、`mcp.json`、图标和 Skill。使用本地自定义 MCP 时按需导入该配置。不要上传含个人绝对路径的样例 | JSON 和 Skill 检查。未运行 WorkBuddy 或提交至平台 |

上述三个非 DeepSeek 宿主共用程序和工具契约。模板均不包含账号密码、环境变量密钥、远程 MCP 地址或云端 OAuth 托管授权。确认宿主支持原生本地程序后再启用。模板参考 [DeepSeek MCP 客户端](https://github.com/deepseek-ai/deepseek-harness/blob/master/packages/mcp/mcp-client/README.md)、[Codex MCP 配置参考](https://developers.openai.com/ja-JP/docs/config-file/config-reference)、[Claude Code 插件清单](https://code.claude.com/docs/en/plugins/manifest-reference) 与 [腾讯 WorkBuddy 连接器](https://open.workbuddy.cn/en/docs/connector)。本机实际安装的 DeepSeek 版本优先于主干文档。

## 4. 无模型费用的离线复验

在源码仓库根目录运行，使用本机已安装的 Node 和 DeepSeek Harness。检查工具会创建临时 HOME、DSH_HOME 和工作目录，不导入个人账户或凭据，不调用模型服务，不需要 VPS。只执行由本机可信源码构建的二进制。

```bash
python3 -m unittest tests/test_agent_harness_bundle.py tests/test_onboarding_and_coldstart.py
node scripts/check_ownline_dsh.mjs "$(command -v dsh)" "$bundle/bin/ownline"
node scripts/check_ownline_dsh.mjs "$(command -v dsh)" "$bundle/bin/ownline" --read-only
```

本轮使用 Node 24.18.0 和 `@deepseek-ai/dsh-mcp-client` 0.2.1-rc.3。已验证[隔离脚本](../scripts/check_ownline_dsh.mjs)和生成的真实路径配置。下列结果只适用于这一组合。

| 测试 | 观测结果 |
| --- | --- |
| [打包测试](../tests/test_agent_harness_bundle.py) | 两个用例通过。支持空格、中文和引号路径，拒绝覆盖已有目录、缺失输入及变量插值路径 |
| DeepSeek 组件 | 发现 4 个模拟工具、10 个正式工具。逐一执行四个模拟工具和四个正式只读工具，校验文本与 JSON 一致。正式结果区分检查状态，并验证已有节点场景不会计划重新部署或购买 |
| [故障注入](../scripts/dsh_fixtures/faults.mjs) | 对单独的 Mock 连接注入无响应、主动取消和断线。客户端分别报告错误并能重新发现工具，重连后由新进程响应。正式工具同期仍能使用，卸载后注册表为空 |
| 实际 headless profile | 使用隔离 profile 和脚本化离线 provider，在不请求模型的情况下加载同一份 Skill，经 `doctor`、`status`、`plan_intent` 和 `logs` 运行读取循环，最终事件为 `OFFLINE_OK` |
| Web 配置 | 在独立临时目录通过 `--dump-config` 确认新增客户端和 Skill 来源。未启动个人 Web 实例 |

[脚本化模型](../scripts/dsh_fixtures/provider.mjs)按预定顺序输出工具调用，验证实际 Agent 循环、协议接线和结果返回。它没有评估真实模型的自主规划。客户端取消实验只覆盖被故意挂起的测试调用，不能据此确认远端任务已经回滚。已授权安装、真实 iPhone 出网及其他宿主的运行兼容性须另列证据。

## 5. 卡点与处理记录

- **配置能解析，实际没有工具**。DeepSeek 的 `--patch` 接受补丁列表。直接传入新的普通条目会尝试修改不存在的 ID。改用 `insert`，在同一个文件中追加 Skill 和 MCP 客户端，再用真实 headless 会话核对 `tool_call` 和 `tool_result`。
- **默认 provider 名可能冲突**。本地已有文件系统 Skill 来源。为 OwnLine 单独命名 provider，关闭它自身的默认目录和文件监听，仅扫描发布包中的 `skills`，保留原宿主的默认来源。
- **旧检查只接受 Mock**。将模拟和正式模式拆开检测，正式模式只读四项并核对其实际含义。用隔离的第三个连接测试故障，避免对真实任务施加写入或断连。
- **宿主版本与主干配置不一致**。本机版本不依赖新版工具延迟加载字段。离线 profile 使用已安装包的 LlmAdapter，禁用远程模型和遥测插件，隔离子进程工作目录，失败时只打印固定阶段名。
- **安装目录被移动后找不到程序**。生成时绑定最终绝对路径，配置采用 JSON 转义。重建到新目录后切换启动参数即可，切勿把旧配置原样分发给其他用户。
