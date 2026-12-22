# OwnLine 本地宿主适配与验证（CLI + Skill）

OwnLine 采用纯粹的 **本机 `CLI + 薄壳 Skill`** 接入方式，不自建 Agent 宿主封装、不维护额外协议代理层、也不往云端面板添加 AI。Antigravity、Codex CLI、Claude Code 等外部 Agent 直接调用同一份 `OwnLine-Setup` 单包 CLI，并通过 `ownline skill` 读取与当前二进制版本严格匹配的[内嵌操作手册](../skills/ownline-local/SKILL.md)。

## 1. 自动注册与宿主目录

打开 `OwnLine-Setup`（无参双击启动本地向导）时，内置的纯 Go `skillreg` 模块会自动写入受管薄壳 `SKILL.md`，并在 macOS / Linux 上尝试维护 `~/.local/bin/ownline` 软链接：

| 宿主 / 规范 | 自动注册路径 | 触发条件 |
| --- | --- | --- |
| 通用规范（`.agents`） | `~/.agents/skills/ownline-local/SKILL.md` | 默认创建 |
| Claude Code | `~/.claude/skills/ownline-local/SKILL.md` | `~/.claude` 目录已存在 |
| Antigravity / Gemini | `~/.gemini/config/skills/ownline-local/SKILL.md` | `~/.gemini/config` 目录已存在 |
| Codex CLI | `~/.codex/skills/ownline-local/SKILL.md` | `~/.codex` 目录已存在 |

薄壳文件仅含管理标记（`<!-- managed-by: ownline skill setup -->`）、触发说明以及指向本机 `OwnLine-Setup` 的绝对路径（`PATH` 包含 `~/.local/bin` 时也可直接调用 `ownline`）：

- **不覆盖未受管文件**：若目标位置已存在用户手动维护的 `SKILL.md` 或软链接，程序会跳过并保留原文件。
- **macOS 临时路径保护**：若程序在 `/AppTranslocation/` 下运行，会拦截注册并提示先拖入「应用程序」目录后再打开。
- **手动管理与退出持久化**：支持 `ownline skill`（打印当前版本手册）、`ownline skill status`、`ownline skill setup`、`ownline skill remove`。点击向导页底部「移除」后，重启不会自动回写，直到再次手动接入；也可设置 `OWNLINE_SKIP_SKILL_AUTOSETUP=1` 关闭自动注册。

## 2. 本机与云端的职责分工

| 使用场景 | 推荐入口 | 说明 |
| --- | --- | --- |
| 首次空白 VPS 从 0 装机 | 本机 `ownline` CLI | 依次执行 `install --step prepare`、`check`、`start` 与 `status --job-id <id>` |
| 日常看状态、扫码、切家宽、升级 | 云端面板 `https://...:8443/` | 跨设备即开即用，不依赖安装电脑 |
| 面板失联、证书或防火墙急救 | 本机 `ownline` CLI | 使用 `ownline probe-ports --host <ip>` 与只读日志诊断 |
| 第 2 台 / 第 N 台节点扩容 | 总控面板 `/node/join-token`（后续补齐本地 CLI） | 严禁重复安装第二个管理面板 |

## 3. 安全与凭据边界

- **本地盲库输入**：SSH 密码/私钥、云密钥与已有面板密码只通过本机 OwnLine `/vault` 页面输入，严禁写入命令行参数、环境变量、诊断日志或发给模型。
- **严格指纹与人类确认**：安装前通过本机页面核对首次 SSH `ED25519` 指纹与执行摘要；遇到指纹变化、目标变更或授权失效立即中止。删节点、重置服务器密码、重装系统、创建或删除云主机必须由用户逐项明确确认。
- **交付与中断恢复**：新装空白机成功后，按已验证证据直接交付公网 IP、面板 URL、用户名 `admin` 与一次性初始密码 `delivery.initial_password`，并提醒登录后立即改密、勿截图外传及按需清理临时测试机。断线或超时后先查 `ownline status --job-id <id>` 与 `ownline logs --limit 20 --json`，禁止盲目重复提交安装。

## 4. 离线验证命令

在仓库根目录运行以下命令，可离线验证内嵌手册同步、文档链接完整性、仓库静态红线及单包安装器行为（隔离临时 `HOME`，不写入本机真实宿主目录、不消耗模型额度）：

```bash
python3 scripts/sync_embed.py --check
python3 scripts/zero_drift.py check
python3 scripts/lint_repo_invariants.py
python3 -m unittest tests/test_go_installer.py tests/test_docs_harness.py tests/test_onboarding_and_coldstart.py -v
(cd go && GOPROXY=off go test -mod=vendor -race ./internal/skillreg/... ./internal/assets/...)
```

## 5. 常见问题

- **终端找不到 `ownline` 命令**：确认 `~/.local/bin` 是否在 `PATH` 中，或直接执行薄壳 `SKILL.md` 中记录的 `OwnLine-Setup` 绝对路径。
- **移动或重新解压了 `OwnLine-Setup`**：重新运行一次 `OwnLine-Setup`（或执行新路径下的 `skill setup`），受管薄壳与 `~/.local/bin/ownline` 软链接会自动更新到新位置。
- **不希望软件自动注册 Skill**：在向导页底部点击「移除」，或在启动前设置 `OWNLINE_SKIP_SKILL_AUTOSETUP=1`。
