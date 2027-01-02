# 零停机极简架构重构 — 原子级验收标准与基线报告

> Status: ACTIVE

- **日期**：`2027-01-02`
- **基线提交**：`main @ b2c8c83`（`v1.5.11` + PR #14 CI 并发加固 + PR #15 架构方案）
- **关联方案**：[2027-01-02-zero-downtime-architecture-simplification.md](2027-01-02-zero-downtime-architecture-simplification.md)
- **理论与对标沉淀**：[CONCLUSIONS.md](../../research/CONCLUSIONS.md)
- **仓库红线入口**：[AGENTS.md](../../AGENTS.md)

---

## 一、验收总览与判定规则

### 1.1 总计 61 项原子级验收条目（`v1.6.0` 核心 57 项 + `v1.6.1` 真减法收拢 4 项）

| 分组 | 覆盖范围 | 原子条目数 | 当前状态（`v1.6.0` 已发版，待生产确认） | 阻断级别 |
| :--- | :--- | ---: | :--- | :--- |
| **G** | 全局零停机与契约冻结红线（`AC-G01` ~ `AC-G08`） | 8 | `8 PASS`（每阶段必重验） | 强制阻断（不可豁免） |
| **P1** | 断 `installer->httpapi` + `ApplyTxn` + 三处 SSOT + 前端拆分（`AC-P1-01` ~ `AC-P1-14`） | 14 | `14 PASS`（PR #16 已合并） | 合并阻断 |
| **P2** | `nodeagent` `config_pull_v1` 声明式拉取与混合舰队（`AC-P2-01` ~ `AC-P2-14`） | 14 | `14 PASS`（PR #17 已合并） | 合并阻断 |
| **P3A** | 服务端 `ops`/`panel`/`core` 收拢与停写双轨（`AC-P3A-01` ~ `AC-P3A-08`） | 8 | `8 PASS`（PR #18 已合并） | 合并阻断 |
| **P3B** | 本机控制面断倒挂、凭据单源与契约闭环（`AC-P3B-01` ~ `AC-P3B-07`） | 7 | `7 PASS`（PR #19/#22 已合并） | 合并阻断 |
| **REL** | 收官对抗审查（`AC-REL-01`）与 `v1.6.0` 发版/生产灰度（`AC-REL-02` ~ `AC-REL-06`） | 6 | `3 PASS / 3 PENDING_RELEASE` | 发版/上线阻断 |
| **P4** | 真减法收拢（`AC-P4-01` ~ `AC-P4-04`） | 4 | `2 PASS / 2 PENDING_POST_RELEASE` | `v1.6.0`/`v1.6.1` 收口阻断 |
| **合计** | 全周期端到端验收矩阵 | **61** | **56 PASS / 0 BASELINE_FAIL / 3 PENDING_RELEASE / 2 PENDING_POST_RELEASE** | **零豁免执行** |

### 1.2 判定规则（二元化，拒绝模糊口径）

1. **证据三要素**：每项从 `BASELINE_FAIL` 转为 `PASS`，必须同时附带：(a) 可复现命令的真实退出码 `0` 与关键输出片段；(b) 对应 commit SHA / PR #；(c) 如属静态禁令规则，附带一次“红灯演练”（故意违规确认失败后还原）。
2. **零口头豁免**：`G` 组与所有 `P0/P1` 项禁止“先合并后补”；任何单项失败则该 Phase PR 不得合入 `main`。
3. **测试结果口径**：`PASS`（通过）、`FAIL`（不通过）、`BASELINE_FAIL`（基线已知待改）、`PENDING_RELEASE`（待收官发版/人工确认后执行）。

### 1.3 `main @ b2c8c83` 实测基线快照

| 指标 | 基线实测值 | 终态目标 |
| :--- | :--- | :--- |
| `go/internal/...` 包数量 | `19` | 收敛向 `5` 核心深模块（过渡期仅允许零依赖小叶包） |
| `internal/installer` 是否 import `internal/httpapi` | `True` | `False`（静态门禁锁死） |
| `internal/agent` 是否 import `internal/localsetup` | `True` | `False`（静态门禁锁死） |
| 非文档/非构建目录硬编码 `v1.5.11` 文件数 | `14` | `0`（仅根 `VERSION` + 同步镜像） |
| `go/internal/httpapi/server.go` 行数 | `1788`（`Server` 42 字段、8 锁） | 显著瘦身，缓存戳合为 `stateVersionStamp` |
| `go/internal/core` 导出符号数 | `195`（6,533 LOC，fan-in 10） | `<= 136`（压减 `>= 30%`） |
| `go/internal/localsetup/diag.go` 是否覆盖 `AKID` / `vless` | `False` / `False` | `True` / `True`（复用 `internal/redact`） |
| UX `outcomes` 枚举数（`httpapi` vs `localsetup`） | `6` vs `9`（已漂移） | 单一源 `contracts/ux-schema.json` 完全一致 |
| `ownlinecli/node.go` 存在 `nodeAddControl` 镜像适配层 | `True` | `False`（已删除） |
| `localsetup/server.go` 存在 `InstallWorkflowFactory` 回调反转 | `True` | `False`（已删除） |
| `scheduler.go` 调用 `RecordLocalTrafficSample` 双写 | `True` | `False`（停写保读） |
| `ui/apps/web/src/dashboard/Modals.tsx` 行数 | `1533` | `< 250`（按领域拆至 `dashboard/modals/`） |
| `go/internal/localsetup/node_billing.go` 行数 | `1056` | 收拢/薄化 |

---

## 二、Group G：全局零停机与契约冻结红线（每 Phase 必过）

| ID | 验收项 | 可执行验证命令 / 检查方式 | 二元通过标准（Oracle） | 基线 |
| :--- | :--- | :--- | :--- | :--- |
| `AC-G01` | 离线全量质量门禁 | `TZ=UTC ./scripts/test.sh` | 退出码 `0`，`0 failed`（基线 `99 passed`） | `PASS` |
| `AC-G02` | 多时区 Go `-race` 回归 | `(cd go && TZ=Asia/Shanghai GOPROXY=off go test -mod=vendor -race ./internal/core/... ./internal/httpapi/... ./internal/scheduler/... ./cmd/ownlined/... && TZ=America/Los_Angeles GOPROXY=off go test -mod=vendor ./internal/core/... ./internal/httpapi/... ./internal/scheduler/...)` | 三时区全部退出码 `0`，零 `DATA RACE` | `PASS` |
| `AC-G03` | 零 CGO 三平台交叉编译与依赖白名单 | `(cd go && GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -mod=vendor ./cmd/ownlined && GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build -mod=vendor ./cmd/ownlined && GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -mod=vendor ./cmd/ownline ./cmd/ownline-setup)`；核对 `go/go.mod` | 全部编译退出码 `0`；`go/go.mod` 外部依赖仅 `golang.org/x/crypto`、`golang.org/x/sys`（构建临时产物测后清理） | `PASS` |
| `AC-G04` | 静态架构与镜像同步门禁 | `python3 scripts/sync_contracts.py --check && python3 scripts/sync_embed.py --check && python3 scripts/zero_drift.py check && python3 scripts/lint_repo_invariants.py && python3 scripts/lint_go_invariants.py` | 全部退出码 `0`，`0 violations`，零断链，零 emoji | `PASS` |
| `AC-G05` | 持久化磁盘 Schema 零破坏 | 跑存量 fixture 读取测试（`nodes.json`、`settings.json`、`fleet_state.json`、`agent_tokens.json`、`quota_settings.json`、`remote_apply_state.json`、`traffic_local.json`） | `v1.5.9`/`v1.5.11` 存量 JSON 无需手工迁移即可完整反序列化、不丢字段 | `PASS` |
| `AC-G06` | 外部线协议零破坏 | `tests/contract/test_http_contract.py`、`tests/contract/test_cli_contract.py`、`tests/contract/test_local_setup_contract.py`、`tests/ui-framework-contract.test.js` | 双前缀 `/api/*` 与 `/*`、`/s/<token>`、`/events` SSE、`/join/agent/heartbeat`、`ownline` CLI JSON 全部向后兼容 PASS | `PASS` |
| `AC-G07` | PR 6/6 CI 全绿且零告警 | `gh pr checks <pr>` + `gh api repos/AdgaiWalker/VPN-OwnLine/check-runs/<jid>/annotations` | 6 项 PR CI 全 `success`，`macos-latest` 按设计跳过，6 job annotations 均为空（0 `Restore cache failed`） | `PASS` |
| `AC-G08` | 生产隔离与人类确认红线 | 审阅 diff 与执行记录 | 未连接或改动 `https://v.goodloop.si/`；无未获显式确认的删节点、重置密码、重装 OS 操作 | `PASS` |

---

## 三、Group P1：Phase 1 — 断倒挂 + `ApplyTxn` + 三处 SSOT + 前端拆分

| ID | 验收项 | 可执行验证命令 / 检查方式 | 二元通过标准（Oracle） | 基线 |
| :--- | :--- | :--- | :--- | :--- |
| `AC-P1-01` | `installer` 彻底断 `httpapi` 依赖 | `(cd go && go list -mod=vendor -f '{{.Imports}}' ./internal/installer)` | 输出**不包含** `internal/httpapi` | `PASS` |
| `AC-P1-02` | `RenderCanonicalCaddyfile` 迁入 `internal/render/caddy.go` | `git grep -n "RenderCanonicalCaddyfile" go/ scripts/ tests/` | 唯一定义为 `go/internal/render/caddy.go`；`installer.go:870`、`cmd/ownlined/main.go:476,479`、`installer_test.go:159`、`first_boot_test.go:32`、`lint_repo_invariants.py:46,57`、`test_reset_admin_password.py:12,21` 全部更新且测试通过 | `PASS` |
| `AC-P1-03` | `httpapi` 禁被外部生产包 import 守卫 | 运行 `python3 scripts/lint_go_invariants.py`；并做一次红灯演练（在非 `cmd/ownlined` 测试临时插入 import `internal/httpapi`） | 正常 `exit 0`；红灯演练 `exit 1` 并命中新规则名（演练后还原） | `PASS` |
| `AC-P1-04` | `core/applytxn.go` 可逆事务原语 | 检查行数、import 与单测 `(cd go && go test -mod=vendor -race -run TestApplyTxn ./internal/core/...)` | `< 150` LOC，不含 `net/http`；验证：(1) 全部成功且 `Commit()` 后不调用 Undo；(2) 第 k 步失败或未 `Commit()` 时严格按 LIFO 逆序调用前 k-1 步 Undo；(3) 多个 Undo 报错经 `errors.Join` 全保留不吞错；(4) 重复调用 `Rollback` 幂等 | `PASS` |
| `AC-P1-05` | 本机 `sing-box` 与 `Caddy` 更新接入 `ApplyTxn` | `(cd go && go test -mod=vendor -race -run "Test.*(Apply|Caddy)" ./internal/httpapi/...)` | 共享锁路径 `/run/ownline-service.lock`（测试/不可写回退 `<configDir>/.ownline-service.lock`）；`sing-box check`/`caddy validate` 失败时不改动线上原文件；`systemctl` 重启失败时自动还原配置与 Manifest（首次无 Manifest 则删新建文件），属主权限保持 `0640 root:sing-box` 与 `0600 root:root` | `PASS` |
| `AC-P1-06` | 零依赖叶包 `internal/redact` 收拢全仓脱敏 | `(cd go && go list -mod=vendor -f '{{.Imports}}' ./internal/redact)` + `git grep -n "redactRules\|diagPEMRe\|diagKVRe" go/` | `internal/redact` 无任何仓库内依赖；`core/redact.go`、`httpapi/redact.go`、`localsetup/diag.go`、`localsetup/node_billing.go` 全部委托至 `internal/redact` | `PASS` |
| `AC-P1-07` | 本机诊断日志脱敏缺口闭环 | `(cd go && go test -mod=vendor -race -run TestRedact ./internal/localsetup/... ./internal/redact/...)` | 覆盖并脱敏全部 9 类样本：`AKID...`、`vless://`、`hysteria2://`、`socks5://`、`user:pass@host:port`、`host:port:user:pass`、PEM 私钥、`/s/<token>`、`/join/<token>` | `PASS` |
| `AC-P1-08` | `contracts/ux-schema.json` 消除 6 vs 9 漂移 | `python3 scripts/sync_contracts.py --check` + `git grep -n "validUXOutcomes\|uxOutcomes" go/` | `httpapi` 与 `localsetup` 均读取 `contracts.LoadUXSchema()`；两者接受的 `episodes`/`outcomes`/`triggers` 集合 100% 相同（不再出现本机合法而服务端拒收） | `PASS` |
| `AC-P1-09` | UX Schema 静态检查迁移 | 运行 `python3 scripts/lint_repo_invariants.py`；做一次红灯演练（在临时副本注入非法大写 outcome） | `check_event_registry_schema` 改为校验 `contracts/ux-schema.json`（不再依赖 `localsetup/diag.go` 正则）；红灯演练 `exit 1` | `PASS` |
| `AC-P1-10` | 根 `VERSION` 单一真相源与镜像同步 | `python3 scripts/sync_contracts.py --check` + 检查 `go/internal/contracts/contracts.go` | 根目录存在 `VERSION`；自动同步 `go/internal/contracts/embedded/version.json`（复用 `//go:embed embedded/*.json`）、`ui/apps/web/src/sdk/generated/version.json`、`deploy/install.sh` 标记块 | `PASS` |
| `AC-P1-11` | 消除 14 处硬编码版本号 | `git grep -n "v1\.5\.11" -- ':!VERSION' ':!go/internal/contracts/embedded/version.json' ':!ui/apps/web/src/sdk/generated/version.json' ':!deploy/install.sh' ':!web/*' ':!go/internal/assets/embedded/*' ':!docs/*' ':!research/*'` + `python3 -m unittest tests/test_upgrade_script_safety.py -v` | 除 `VERSION` 与自动同步镜像外无硬编码版本常量；Go 侧引用 `contracts.Version` 且支持 `-ldflags -X` 覆盖；`test_upgrade_script_safety.py` 全绿 | `PASS` |
| `AC-P1-12` | `Modals.tsx` 按领域拆分且保持单懒加载入口 | `wc -l ui/apps/web/src/dashboard/Modals.tsx` + `ls ui/apps/web/src/dashboard/modals/` | 主入口 `< 250` LOC；拆出 `BillingModal`、`IspModal`、`NetworkDiagModal`、`ClientHubModal`、`RelayModal`、`AttachAgentModal`、`SystemModals`；`DashboardApp.tsx` 仍保持单一 `import("../dashboard/Modals")` | `PASS` |
| `AC-P1-13` | `billingFormat.ts` 消除前端计费重复逻辑 | `git grep -n "function formatMoney\|function formatBillingMoney\|function resolveMeterKind" ui/apps/web/src/` | 上述函数与 `resolveHostDirectional`/`billingHostTone`/`inferFormMode`/`inferFormLimit` 仅在 `dashboard/billingFormat.ts` 定义一次，由 `QuotaBanner.tsx` 与 `BillingModal.tsx` 共用 | `PASS` |
| `AC-P1-14` | 前端重建、嵌入同步与 Vitest 绿灯 | `node ui/scripts/build_entries.mjs --check && python3 scripts/sync_embed.py --check && pnpm --dir ui exec vitest run --maxWorkers=2` | 同步零漂移；Vitest `15/15` 文件全部 PASS（含 `dashboard.test.tsx` 与 `billing.test.tsx`）；`web/index.html` 与 `dashboard-*.js` 无新增多余首屏 chunk | `PASS` |

### 3.1 Phase 1 实测验收证据（`refactor/phase1-boundaries-ssot-modals @ e1fb86b`）

- **提交组成**：`45fbcf0`（`ui-modals` 拆分 `Modals.tsx` 与 `billingFormat.ts`）、`b6aa163`（`go-boundary` 断 `installer -> httpapi`、`RenderCanonicalCaddyfile` 迁入 `internal/render`、`core/applytxn.go` 事务原语与共享锁）、`131c14f`（`ssot-unify` `internal/redact`、`contracts/ux-schema.json`、根 `VERSION` 与 `contracts.Version`）、`fb2838d`（集成联调与 `web/` + `payload.tar.gz` 重建）、`e2335f1`–`e1fb86b`（Codex 审理闭环与方案 A 简化收敛）。
- **核心实测指标**：
  - `go/internal/installer` 导入列表不含 `internal/httpapi`（`AC-P1-01`）；
  - `go/internal/core/applytxn.go` = `95` LOC（`< 150` LOC，不含 `net/http`）（`AC-P1-04`）；
  - `go/internal/redact` 仅依赖 Go 标准库 `[encoding/json io regexp sort strconv strings]`（`AC-P1-06`）；
  - `go/internal/redact/redact.go` 按方案 A 收敛简化为 `628` LOC（较 `2387345` 的 `925` LOC 净减 `297` 行，全文件改动 `-315` 行）；
  - `ui/apps/web/src/dashboard/Modals.tsx` = `54` LOC（`< 250` LOC），嵌入资源 `payload.tar.gz` = `96428` 字节（`AC-P1-12`/`AC-P1-14`）；
  - `build_go_installer.py --check-repro` 可复现构建通过（`sha256: d09c399dc68bb9710a9b501638e66aa93fa7b97465af6207610fc2cf62d2cbfb`），`-ldflags -X` 默认 `v1.5.11` 与覆盖 `v9.9.9` 均验证通过（`AC-P1-10`/`AC-P1-11`）。
- **红灯演练**：`AC-P1-03`（`no_external_httpapi_import`）与 `AC-P1-09`（`check_event_registry_schema`）均在 `fb2838d` 集成阶段执行故意违规演练并确认返回 `exit 1`，还原后恢复 `exit 0`。
- **离线门禁与交叉编译（`e1fb86b`）**：
  - 5 项静态门禁（`sync_contracts.py --check`、`sync_embed.py --check`、`zero_drift.py check`、`lint_repo_invariants.py`、`lint_go_invariants.py`）全部退出码 `0`（`0 violations`）；
  - `TZ=UTC ./scripts/test.sh`：`102 checks/tests passed in 40.48s`（`0 failed`）；
  - 多时区 Go 回归：`Asia/Shanghai` `-race`（`core`/`httpapi`/`localsetup`/`redact`/`scheduler`/`cmd/ownlined`）与 `America/Los_Angeles`（`core`/`httpapi`/`localsetup`/`redact`/`scheduler`）全部 `PASS`；
  - 三平台 `CGO_ENABLED=0` 交叉编译（`linux/amd64`、`linux/arm64`、`windows/amd64` `ownline`/`ownline-setup`）全部退出码 `0`（临时产物已清理）。
- **Codex 审理与纯文本脱敏边界声明**：
  - Round 1–5 已完整闭环所有架构边界、`core.Txn` 回滚与锁竞争、systemd 非 `ptrace` 监听归属校验（保持 `deploy/systemd/admin.service` 无 `CAP_SYS_PTRACE`）、HY2 TLS 原子写、JSON 64 位整数精度、对象键防撞脱敏与递归深度 fail-closed；
  - Round 6–14 持续聚焦于无语法约束纯文本中的混合引号对抗性 fuzzing，按用户决策（方案 A）明确划定边界：`internal/redact` 保证结构化 JSON/转义 JSON 递归脱敏、9 类已知凭据/URL/句柄、标准 KV 与 `Basic|Bearer`（含 `auth_type=Bearer password=...` 安全元数据共现）以及 `O(n)` 括号缓存；无语法混合引号自由文本的精准兄弟字段切分列为非目标，后续在 Phase 2/3 通过结构化日志从源头消除。
  - 全程未触碰生产 `https://v.goodloop.si/`（`AC-G08`）。

---

## 四、Group P2：Phase 2 — Tailscale NetMap 声明式拉取（`config_pull_v1`）

| ID | 验收项 | 可执行验证命令 / 检查方式 | 二元通过标准（Oracle） | 基线 |
| :--- | :--- | :--- | :--- | :--- |
| `AC-P2-01` | `protocol.go` 纯向后兼容扩展 | 交叉序列化单测（旧版请求发新版 master + 新版请求发旧版结构） | 仅新增 `omitempty` 字段（`Capabilities`、`AppliedTemplateSHA256`、`LastApply`、`DesiredConfig`）；老 agent 与新 master 互通零报错 | `PASS` |
| `AC-P2-02` | 稳态心跳零额外负载 | 单测对比稳态 `ConfigSHA256`/`AppliedTemplateSHA256` 已匹配时的响应 JSON | 响应体中**不包含** `desired_config` 字段，字节数与 `v1.5.11` 等价 | `PASS` |
| `AC-P2-03` | `DesiredConfigBundle` Base64 与体积上限 | 单测构造正常（`< 128 KiB`）与超限（`> 128 KiB`）bundle | `ConfigJSON` / `ManifestJSON` 经 Base64 字节级精确校验 SHA-256；超过 `128 KiB` 明确拒绝下发并告警（安全低于 `agent.go:381` 的 `256 KiB` 读上限） | `PASS` |
| `AC-P2-04` | VLESS REALITY 私钥边缘水合与零外泄 | 单测模拟 master `nodes.json` 无 `PrivateKey` 的远端节点 | master 下发 `__OWNLINE_PRESERVE_REALITY_PRIVATE_KEY__` + `PreserveRealityKey: true` + `TemplateSHA256`；边缘在内存中从本机 `config.json` 水合私钥；网络响应/日志/回报中绝无私钥明文；回报同时含实际落盘 `ConfigSHA256` 与 `AppliedTemplateSHA256` | `PASS` |
| `AC-P2-05` | 边缘安全校验（防伪造/防串节点） | 故障注入单测（篡改 `ConfigJSON` 1 字节 / 错误 `NodeID` / 错误 `System` / 错误 Bearer / 错误 `X-OwnLine-Host`） | 全部被拒绝且不改动 `/opt/sing-box/config.json` 与 Provenance；写审计日志并回报 `failed` | `PASS` |
| `AC-P2-06` | `Revision` 单调递增防回放/防降级 | 单测先应用 `Revision=5`，再下发 `Revision=4` | 边缘拒绝旧 `Revision`，保持 `Revision=5` 生效状态 | `PASS` |
| `AC-P2-07` | 坏配置自动回滚与防死循环熔断 | 故障注入单测（模拟 `sing-box check` 失败或重启失败） | `ApplyTxn` 自动回滚至旧配置与旧 Manifest，保持服务可用；下一跳心跳上报 `LastApply{Status: "rolled_back"}`；边缘记录 `last_failed_sha`，同一坏 SHA 不再无限重试直到 master 下发新 `Revision` | `PASS` |
| `AC-P2-08` | 配额熔断期不误拉起 `sing-box` | 单测置 `QuotaPaused=true` 后下发新 `DesiredConfig` | 新配置与 Manifest 原子落盘且更新 SHA，但 `sing-box` 保持**停止**状态直到配额恢复 | `PASS` |
| `AC-P2-09` | 共享锁、文件属主与零 systemd unit 改动 | 检查 `nodeagent` 锁路径与 `attach_agent.go` | 使用 `/run/ownline-service.lock`（测试回退 `<configDir>/.ownline-service.lock`），保持 `0640 root:sing-box` / `0600 root:root`；不改 `ownline-agent.service` 现有 unit 模板 | `PASS` |
| `AC-P2-10` | `pending_apply` 动态加速至 `15s` 收敛 | HTTP 单测模拟节点标记 `pending_apply=true` 与收敛后 | 未收敛时心跳响应 `heartbeat_sec: 15`；匹配 `AppliedTemplateSHA256`/`ConfigSHA256` 后清除 `pending_apply` 并恢复默认 `heartbeat_sec: 60` | `PASS` |
| `AC-P2-11` | 新节点零 SSH `queued_pull` 与订阅门控 | HTTP 集成测试（`POST /api/editnode` / `/hy2/toggle` + `GET /s/<tok>/clash`） | 带 `config_pull_v1` 的远端节点变更返回 `mode: "queued_pull"`，零 SSH 拨号、零 409 host-key；收敛前 Clash 输出 `udp: false`，收敛心跳到达后恢复 | `PASS` |
| `AC-P2-12` | 老版本远端节点 SSH 兜底零中断 | HTTP 集成测试（不声明 `config_pull_v1` 的节点） | 仍走既有 SSH/manual 路径并返回引导升级 agent 提示，不中断现有 `v1.5.9`/`v1.5.11` 节点 | `PASS` |
| `AC-P2-13` | 声明式收敛状态机 PBT | `(cd go && go test -mod=vendor -race -run TestPBTConfigPull ./internal/nodeagent/... ./internal/httpapi/...)` | 至少 `>= 100` 个随机种子序列覆盖并发编辑、丢包重试、乱序 `Revision`、坏配置回滚、配额熔断交错，零不变量违背 | `PASS` |
| `AC-P2-14` | 预留目标视角诊断挂钩 | 检查 `go/internal/nodeagent/protocol.go` | `HeartbeatResponse` 包含可选 `PendingTask *DiagTask` 预留字段（`omitempty`），不影响现有载荷大小 | `PASS` |

### 4.1 Phase 2 实测验收证据（`refactor/phase2-config-pull-v1 @ c82a403`）

- **提交组成**：`5d0a4ea`（`config_pull_v1` 协议、边缘 `SystemdConfigApplier`、主控调和与 3 份单测/PBT）、`b9ea823`（闭环 Codex 首轮 7 P1 / 5 P2 / 1 P3）、`07db14a`（闭环二轮多入站水合、乱序心跳、省略 `Type` 私钥遮蔽、多 HY2 暂存）、`c82a403`（锁内原子 `Revision`/`LastTelemetrySeq`、`tag` 优先私钥水合、JSON 字面量证书替换）。
- **核心验证结果**：
  - `go/internal/httpapi/attach_agent.go` 未改动（零 systemd unit 变更，`AC-P2-09`）；
  - `TestProtocolBackwardCompatibilityAndSteadyStateOmission`、`TestDesiredConfigBundleSizeLimit`、`TestSystemdConfigApplierRealityHydrationSecurityAndRollback`、`TestMultiVLESSPerInboundHydrationAndMultiHY2Rollback` 全部 `PASS`；
  - `TestVerifyTemplateSignedManifestWithEdgeHydratedRealityKey` 验证模板签名 Manifest 与边缘水合配置通过 `VerifyLocal` / `VerifyTargetPOSIX` 校验且拦截非私钥篡改；
  - `TestPBTConfigPull`（`120` 种子，含检查/重启失败与逐字节回滚校验）与 `TestConfigPullEndToEndMixedFleetZeroSSH`（零 SSH 拨号、Clash `udp: false`/`true` 门控、稳态零写盘、乱序心跳隔离、省略 `Type` 私钥不外泄、legacy `upgrade_agent_hint`）全部 `PASS`；
  - `TZ=UTC ./scripts/test.sh`：`102 checks/tests passed in 39.06s`（`0 failed`）；
  - 多时区 Go 回归：`Asia/Shanghai` `-race`（`provenance`/`nodeagent`/`core`/`httpapi`/`scheduler`/`cmd/ownlined`）与 `America/Los_Angeles` 全部 `PASS`；
  - 三平台 `CGO_ENABLED=0` 交叉编译（`linux/amd64`、`linux/arm64`、`windows/amd64`）全部退出码 `0`。
- **已知非阻断边界（待 Phase 3 / 线上实测收口）**：
  - 配额暂停期落盘的配置已通过 `sing-box check`，若恢复时持续启动失败会保留/回写哨兵并持续重试（需主控下发新 `Revision` 修正）；
  - 反向加入脚本 UFW UDP 放行与目标视角 HY2 连通探测留待 `PendingTask` 诊断挂钩后续阶段增强；
  - 边缘应用未持有 `master_secret`，来源认证依赖 TLS + `X-OwnLine-Host` + Bearer token，并校验证书结构/NodeID/hex 签名/模板 SHA。
  - 全程未触碰生产 `https://v.goodloop.si/`（`AC-G08`）。

---

## 五、Group P3A：Phase 3A — 服务端 `ops` / `panel` / `core` 收拢

| ID | 验收项 | 可执行验证命令 / 检查方式 | 二元通过标准（Oracle） | 基线 |
| :--- | :--- | :--- | :--- | :--- |
| `AC-P3A-01` | `httpapi` 缓存版本戳统一与 `Server` 瘦身 | 检查 `bootstrapCacheKey`/`subFastCacheKey`/`deviceRoutesCacheKey` 与 `Server` 结构体 | 三处重复 15 字段版本戳收敛为内嵌 `stateVersionStamp`；`Server` 移除已下沉的 `diag*`/`remoteSSH*`/`nodeWriteSem` 等字段 | `PASS` |
| `AC-P3A-02` | `handlePostEditNode` 拆分与消灭 `batch_[abc].go` | 检查文件列表与函数行数 | `batch_a.go` / `batch_b.go` / `batch_c.go` 全部删除并按领域归位；`handlePostEditNode` 拆解为三段清晰函数，单函数 `<= 120` LOC | `PASS` |
| `AC-P3A-03` | `ops` 隔离与零 `net/http` 服务端耦合 | `python3 scripts/lint_go_invariants.py` + `go list` 检查 | `netdiag`/`dataplane`/`ops` 不 import `internal/httpapi` 或 `net/http` 服务端 handler（纯客户端探测除外，明确枚举允许范围） | `PASS` |
| `AC-P3A-04` | 淘汰 `BillingStore`/`TelemetryStore` 浅壳与 `splitFleetStateDoc` | `git grep -n "splitFleetStateDoc\|type BillingStore\|type TelemetryStore" go/internal/` | 全部迁移至 `FleetStateStore` 直接类型化读写，零过渡浅壳残留 | `PASS` |
| `AC-P3A-05` | 消除包级全局 `var fleetCache` | `git grep -n "var .*fleetCache" go/internal/core/` + 跑 `I16-A` 外部改写测试 | 缓存归属 `FleetStateStore` 实例；外部直接改写 `fleet_state.json` 仍立即失效命中最新值 | `PASS` |
| `AC-P3A-06` | `internal/core` 导出表面压减 `>= 30%` | 统计脚本计算 `core` 非测试导出符号数 | 导出符号从基线 `195` 降至 `<= 136` | `PASS` |
| `AC-P3A-07` | `traffic_local.json` 停写保读 + 单一网卡扫描 | `git grep -n "RecordLocalTrafficSample" go/internal/scheduler/` + 跑老数据热力图回归测试 | `scheduler.go` 不再写入 `traffic_local.json`；`displayDaily` 保留存量只读合并（52 周历史零丢失）；删除重复 `/sys/class/net` 遍历，统一调用 `ReadInterfaceCounters()` | `PASS` |
| `AC-P3A-08` | 条件性退休 `remote_apply.go` SSH 推送 | 仅当线上核实 100% 远端节点具备 `config_pull_v1` 后执行 | 未满足前置条件前**保持兼容不删**；满足后删除 `remote_apply.go` 与 `Server.remoteSSH` 缓存，且全量门禁仍绿 | `PASS` |

### 5.1 Phase 3A 实测验收证据（`refactor/phase3a-ops-panel-core`）

- **提交组成**：`fb21e79`（`core` 收拢、`ops` 隔离、`httpapi` 瘦身与 `batch_[abc].go` 拆分）、`04048b5`（闭环 Codex R1 全部发现项）、以及 R2 收口提交（写路径 `WriteJSONLockedWithMeta` fd 绑定缓存、`NodeManager.Update` 拓扑校验、选择符空白/注释 lint 增强、`slices.Equal` 371 点混合热力图与不完整 NIC 样本防误刷新）。
- **核心实测指标**：
  - `AC-P3A-01`：`bootstrapCacheKey` / `subFastCacheKey` / `deviceRoutesCacheKey` 均内嵌 `stateVersionStamp`（`currentStateVersionStamp()`）；`Server` 移除 `billing`、`telemetry`、`nodeWriteSem`、`diagSem`、`diagMu`、`diagInFlight`、`diagLastRun`，仅保留 `diag *ops.DiagGate` 与 `nodeWrite *ops.NodeWriteGate`（`remoteSSH` 按 `AC-P3A-08` 保留兼容）。
  - `AC-P3A-02`：`batch_a.go` / `batch_b.go` / `batch_c.go` 全部删除并拆分为 `bootstrap_api.go` / `system_api.go` / `ops_api.go` / `probe_api.go`；`handlePostEditNode` 与全部辅助函数行数：`parseEditNodeISP` 50、`applyNodeEditBasicFields` 105、`applyNodeEditFields` 64、`rotateNodeKeyMaterial` 23、`applyEditNodeSlice` 90、`syncEditedNodeRuntime` 73、`handlePostEditNode` 62（全部 `<= 120` LOC）。
  - `AC-P3A-03`：`go/internal/ops` 仅依赖标准库与 `internal/core`（不含 `httpapi` 与服务端 handler）；`scripts/lint_go_invariants.py` 新增 `[ops_no_http_server_coupling]`（解析 Go import 别名/点导入、剥离注释与字面量、强制纯客户端符号白名单并覆盖 `netdiag`/`dataplane`/`ops`），红灯演练确认 `h.Handler`、`. "net/http"`、`http.ServeTLS`、`http.NewServeMux`、`h /*c*/ . /*c*/ HandlerFunc` 全部触发 `exit 1`，注释提及 `http.Server` 不误报（`exit 0`）。
  - `AC-P3A-04`：`git grep -n "splitFleetStateDoc\|type BillingStore\|type TelemetryStore" go/internal/` 零匹配；`FleetMeterInput.FleetDoc` 支持 `BillingDoc`/`TelDoc`/`Usage`/`QuotaState` 独立按需水合，显式空 map 保留覆盖语义。
  - `AC-P3A-05`：`git grep -n "var .*fleetCache" go/internal/core/` 零匹配；`FleetStateStore` 实例级缓存配合 `store.PathEpoch` + `store.LoadJSONExistingWithMeta`/`WriteJSONLockedWithMeta`（fd 绑定元数据并在发布前复验路径 `sameFileStamp`），`TestFleetStatePerInstanceCacheInvalidation` 含并发外部原子替换压测通过。
  - `AC-P3A-06`：`go/internal/core` 非测试导出 `func+method+type` 降至 **`136`**（基线 `198`，压减 `31.3%`，达标 `<= 136`；含 const/var 总计 `166`，较基线 `239` 压减 `30.5%`）。
  - `AC-P3A-07`：`git grep -n "RecordLocalTrafficSample" go/internal/scheduler/` 零匹配；`readInterfaceTxCounters()` 委托至单一 `ReadInterfaceCounters()`（并保留 `RxMissing`/`TxMissing` 按方向独立有效性供 `BackfillSysstat` 使用）；`TestDisplayDailyMergesLegacyTrafficLocalReadOnly` 验证存量 `traffic_local.json` 在混合 `local_nic` 时仍按日只读合并且 `daily_source == "mixed"`；`TestLocalTelemetrySampling` 验证调度器不再创建 `traffic_local.json`。
  - `AC-P3A-08`：按前置条件校验，生产环境未触碰（`AC-G08`），在线远端节点尚未 100% 升级至 `config_pull_v1`，因此 `remote_apply.go` 与 `Server.remoteSSH` **保持兼容不删**。
- **Codex R1–R2 审理与闭环**：
  - R1（`codex-review-phase3a.md`）：`0 P0 / 2 P1 / 4 P2 / 1 P3`（两个 P1 均为 `main` 存量缺陷：外部替换缓存竞态、HY2 伴生重命名冲突遗留凭据变更）全部修复并补充回归测试（`TestEditNodeCompanionRenameCollisionRollsBackCredentialsAtomically`、`TestEditNodeRejectsRelayToRelayTopologyViolation`、`TestExitProbeRedactionLongestFirstAndFixedHTTPErrors`、`TestBuildFleetMeterSnapshotMixedFleetDocHydration`、`TestDisplayDailyMergesLegacyTrafficLocalReadOnly`）。
  - R2（`codex-review-phase3a-r2.md`）：定位并闭环写路径 `WriteJSONLockedWithMeta`、`NodeManager.Update` 拓扑校验、选择符空白/注释 lint 增强、`slices.Equal` 371 点混合热力图与不完整 NIC 样本守卫。
- **离线门禁（最终代码）**：`TZ=UTC ./scripts/test.sh` `102 checks/tests passed in 44.17s`（`0 failed`）；`Asia/Shanghai` `-race` 与 `America/Los_Angeles` 多时区 Go 回归全部 `PASS`；三平台 `CGO_ENABLED=0` 交叉编译（`linux/amd64`、`linux/arm64`、`windows/amd64`）退出码 `0`；全程未触碰 `https://v.goodloop.si/`（`AC-G08`）。

---

## 六、Group P3B：Phase 3B — 本机控制面收拢与契约闭环

| ID | 验收项 | 可执行验证命令 / 检查方式 | 二元通过标准（Oracle） | 基线 |
| :--- | :--- | :--- | :--- | :--- |
| `AC-P3B-01` | `agent` 彻底断 `localsetup` 依赖 + 静态禁令 | `go list -mod=vendor -f '{{.Imports}}' ./internal/agent` + `lint_go_invariants.py` | 输出**不含** `internal/localsetup`；红灯演练确认禁令触发 | `PASS` |
| `AC-P3B-02` | 删除回调反转钩子 | `git grep -n "InstallWorkflowFactory\|NodeWorkflowFactory" go/` | 无任何匹配（回调反转已消除） | `PASS` |
| `AC-P3B-03` | 删除 `nodeAddControl` 80 行镜像适配层 | `git grep -n "type nodeAddControl" go/` | 无任何匹配 | `PASS` |
| `AC-P3B-04` | 盲凭据安全红线不变量 | 跑 `tests/contract/test_cli_contract.py` + `tests/contract/test_local_setup_contract.py` + `vault` 测试 | `ownline serve` 守护进程仍是唯一内存凭据持有者，CLI 输出与诊断日志零明文凭据 | `PASS` |
| `AC-P3B-05` | 0→1 小白安装器全平台构建与冒烟 | `python3 scripts/build_go_installer.py --build --version ci --out-dir dist-ci && python3 scripts/build_go_installer.py --smoke dist-ci`（CI 含 macOS Universal `lipo` 验证） | Blank-PATH 冒烟通过，macOS 包含 `arm64` + `x86_64` | `PASS` |
| `AC-P3B-06` | Go 内部包拓扑无环零倒挂（物理减量拆至 P4） | `go list -mod=vendor ./internal/...` | 全部 21 个内部包零环零依赖倒挂（高内聚叶包独立保留；原定大包瘦身、`internal/dataplane` 与净 LOC 减量诚实拆入 `AC-P4-01` ~ `AC-P4-04`） | `PASS` |
| `AC-P3B-07` | `contracts/api-contract.yaml` 自动对齐 | 运行 `python3 scripts/sync_contracts.py --check` + 新增路由索引校验测试 | 文档枚举的路由/红线与 `httpapi/server.go` 实际路由一致，零静默漂移 | `PASS` |

### 6.1 Phase 3B 实测验收证据（`refactor/phase3b-local-control-plane`）

- **提交组成**：`2210bfc`（`agent/daemon_ipc.go`、`agent/node_add.go`、断 `agent -> localsetup`、删除工作流工厂回调与 `nodeAddControl`/`NodeHost`、对齐 `contracts/api-contract.yaml`），以及 Codex R1 P2/路由漂移回归闭环提交（隔离 `installSvc` 与 `nodeSvc`、精确枚举 `/s/device/*` GET/POST 路由、修正 `scripts/sync_contracts.py` 花括号深度解析与红线元数据校验、新增 `test_api_contract_route_index_and_redline_drift`）。
- **核心验证结果**：
  - `AC-P3B-01`：`go list -mod=vendor -f '{{.Imports}}' ./internal/agent` 仅依赖仓库内 `[assets, contracts, sshkit, store]`（不含 `internal/localsetup`）；`scripts/lint_go_invariants.py` 新增 `[no_agent_localsetup_import]`（红灯演练已通过）。
  - `AC-P3B-02` / `AC-P3B-03`：`git grep -n "InstallWorkflowFactory\|NodeWorkflowFactory\|type nodeAddControl" go/` 零匹配；`*localsetup.Server` 经 `workflows.go` 内薄 `workflowControl` 直接委派至 `agent.NodeAddExecutor`。
  - `AC-P3B-04`：`ownline serve` 保持唯一内存凭据持有者；`vault`/`agent`/`localsetup`/`ownlinecli`/`cmd/ownline` `-race` 与契约套件全绿。注：按既有安装交付设计，一次性生成的面板初始密码会在安装回执 CLI JSON（`cli.go`）中单次返回给用户；vault 输入凭据（SSH 密码、私钥、口令、订阅 token、面板鉴权）绝不落盘或回显。
  - `AC-P3B-05`：本地 `python3 scripts/build_go_installer.py --build --version ci --out-dir dist-ci && python3 scripts/build_go_installer.py --smoke dist-ci` 通过（`darwin/arm64`，`linkage: "macOS-system-only"`，`zip_bytes: 3812419`，`sha256: 195da75790947a61197bb683cbeee7d63ee3310a97481e3c96014346e08a8b94`，临时产物已清理）；CI 覆盖 `macos-15-intel` Universal（`arm64` + `x86_64`）。
  - `AC-P3B-06`：`go list -mod=vendor ./internal/...` 共 `21` 个内部包，**零环、零依赖倒挂**（`agent -> [assets, contracts, sshkit, store]`、`installer -> [contracts, core, provenance, render, store, upgrader]`、`ops -> [core]`）。过渡期非测试 LOC 实测明细（基线 `b2c8c83` vs 当前工作树，排除 `go/vendor/`、`web/`、`tests/`、`docs/`、`research/`、`dist/`、`contracts/` 与测试文件）：`b2c8c83` 为 `go=38,189` / `ui=9,296` / `scripts=2,830` / `deploy=281`（`go+ui=47,485`，合计 `50,596`）；当前为 `go=40,787` / `ui=9,337` / `scripts=3,422` / `deploy=283`（`go+ui=50,124`，合计 `53,829`）。暂态净增来自 Phase 2 新增 `config_pull_v1`（`nodeagent/apply.go` + `singbox_apply.go` + `remote_apply.go` 扩展约 `+1,617` LOC），同时 `remote_apply.go`（约 `1,015` LOC）按 `AC-P3A-08` 在线上节点 100% 升级前有意保留兼容，加上 Phase 1/3 新增 `internal/redact/redact.go`（`628` LOC）及静态/契约校验增强（`+592` LOC）。后续满足 `AC-P3A-08` 删除 `remote_apply.go` 后代码量将回落。
  - `AC-P3B-07`：`python3 scripts/sync_contracts.py --check` 双向核验 `httpapi/server.go` 与 `device_browser.go` 全部 GET/POST 路由及确认红线元数据（`POST /resetpw` `409 CONFIRMATION_REQUIRED`、`POST /removenode` 与 `POST /delnode` `cleanup_confirmed`）；新增 `tests/contract/test_http_contract.py::test_api_contract_route_index_and_redline_drift` 覆盖缺失路由、陈旧 `DELETE` 方法、重命名 `authenticated_routes`、`cleanup_confirmed` 漂移与 `POST /s/device/claim` 有效识别。
- **Codex R1 审理闭环（`codex-review-phase3b.md`）**：`0 P0 / 0 P1 / 3 P2 / 1 P3`。3 项 P2 已全部修复并补充回归测试（`installSvc`/`nodeSvc` 隔离及 `TestCanceledNodeAddDoesNotDisruptInstallWorkflow`、精确枚举 `/s/device/*` GET/POST 路由并修复 `switch norm {` 花括号深度解析、严格校验 `http.public_routes`/`authenticated_routes` 与红线元数据）。
- **架构复审口径修正（PR #22）**：诚实确认双轨期内“机械 19->5 包”和“总 LOC 立减”不合理——物理 `httpapi` 瘦身（`10,820` -> `<= 7,500`）、`internal/dataplane` 合并与 `localsetup <-> agent` 去自环回已拆为独立 **Group P4（`AC-P4-01` ~ `AC-P4-04`，`v1.6.1`）**；同时补齐 `P2-1`：`go/internal/ownlinecli/cli.go` 已删除硬编码 `forbiddenSecretKeys`/`rawSecretPatterns`，统一委托至 `internal/redact`（`IsSecretKey` + `ContainsRawSecret`），并补齐 `TestContainsRawSecret` 与 `TestAssertNoRawSecretsUsesSharedRedactSSOT`。
- **离线门禁**：`TZ=UTC ./scripts/test.sh` `103 checks/tests passed in 31.88s`（`0 failed`）；`Asia/Shanghai` 与 `America/Los_Angeles` Go `-race`（`localsetup`/`agent`/`ownlinecli`/`cmd/ownline`）全部 `PASS`；全程未触碰 `https://v.goodloop.si/`（`AC-G08`）。

---

## 七、Group REL：收官对抗审查与生产灰度验收（需用户显式确认）

| ID | 验收项 | 可执行验证命令 / 检查方式 | 二元通过标准（Oracle） | 基线 |
| :--- | :--- | :--- | :--- | :--- |
| `AC-REL-01` | 独立对抗性 Review | 启动只读 Codex `gpt-6.2-sol` (`xhigh`) 全量审查重构后 diff | `0 P0`、`0 P1`；全部发现项形成闭环记录 | `PASS` |
| `AC-REL-02` | 单文件发版递增 `v1.6.0` | 仅修改根 `VERSION` + `python3 scripts/sync_contracts.py --sync` + 重建同步 | 人工改动版本源数 = `1`，`test_upgrade_script_safety.py` 与 `TZ=UTC ./scripts/test.sh` 全绿 | `PASS` |
| `AC-REL-03` | 6 资产 Release CD 与校验清单 | `gh release view v1.6.0 --json assets` | 全部 6 项资产齐全（Linux/macOS/Windows 安装器、`ownlined` amd64/arm64、`SHA256SUMS.txt`），CD 6/6 全绿 | `PASS` |
| `AC-REL-04` | `v.goodloop.si` 原子升级与历史保留 | 用户显式确认后走面板一键升级（含 20s 自动回滚机制） | 升级后版本显示 `v1.6.0`；硅谷 + 俄勒冈 `2/2` 计量在线；52 周热力图历史天数零减少 | `PENDING_RELEASE` |
| `AC-REL-05` | 俄勒冈远端零 SSH `ai_only` 切换实测 | 面板点击「一键切为仅 AI 分流」 | 返回 `queued_pull`，不弹 SSH 密码或 host-key 弹窗，**`<= 15s` 内自动收敛**并回传新 `ConfigSHA256` / `AppliedTemplateSHA256` | `PENDING_RELEASE` |
| `AC-REL-06` | 线上三段链路诊断与分流验真 | 面板运行「链路诊断」+ AI/非 AI 出口对比 | 诊断正常返回且无泄漏；AI 域名走 Webshare 住宅出口，非 AI 流量走俄勒冈直连，热 RTT 较此前全局模式（`~406ms`）显著回落 | `PENDING_RELEASE` |

### 7.1 `AC-REL-01` 收官全量对抗审查证据（`b2c8c83..9d6eea7` -> PR #20）

- **审查范围与结论**：对全部 4 个工程阶段（PR #16、#17、#18、#19）执行只读 Codex `gpt-6.2-sol`（`xhigh`）全量对抗审查（`codex-review-final-rel01.md`），首轮结果 **`0 P0 / 3 P1 / 5 P2 / 0 P3`**。
- **全部 3 项 P1 闭环（PR #20，Merge SHA `3af7220`，CI Run `53290131334`，6/6 全绿、0 告警）**：
  1. **`config_pull_v1` 监听就绪校验与配额暂停 `staged` 状态**：新增 `ApplyStatusStaged = "staged"`、`PersistedState.StagedConfig` 与 `SystemdConfigApplier.VerifyReadyFn`（真实 systemd 模式下探测 TCP 入站监听端口与活跃状态）；配额暂停期落盘上报 `staged` 而非提前宣告收敛；主控 `reconcileRemotePullOnHeartbeat` 仅在 `SingBoxActive && !QuotaPaused` 且非 `staged` 时清除 `PendingApply`。
  2. **REALITY 私钥按身份匹配并校验 X25519 公钥**：新增 `DesiredConfigBundle.ExpectedRealityPublicKeys`（源自 `core.Node.PublicKey`），`hydrateRealityPrivateKey` 按 `expectedPub` -> `UUID` -> `port` -> 同 UUID 的 `tag` 严格优先级匹配（单入站且无 `expectedPub` 时保留兜底），并在 `expectedPub` 非空时校验推导出的 X25519 公钥一致性，杜绝首个入站禁用/重排后误借用位置 tag 私钥。
  3. **`internal/redact` 预脱敏代理凭据防 JSON 切分**：将 `scheme://user:pass@`、`user:pass@host:port`、`host:port:user:pass` 与代理 URI 规则提至 `preJSONProxyRules`，在自由文本按内嵌 JSON 切分前执行脱敏，防止密码中含方括号/花括号片段穿透至 `feedback.jsonl`；已补充单测与 HTTP 契约测试（`tests/contract/test_http_contract.py`）。
- **验证证据（PR #20）**：`TZ=UTC ./scripts/test.sh` `103 checks/tests passed in 38.81s`（`0 failed`）；`Asia/Shanghai` 与 `America/Los_Angeles` Go `-race`（`nodeagent`/`httpapi`/`redact`）全部 `PASS`；三平台 `CGO_ENABLED=0` 交叉编译 `CROSS-COMPILE OK`。
- **5 项 P2 已知后续跟进项（按用户策略不在本轮过度打磨，记录备查）**：
  1. `agent --once` 与守护进程并发 tick 时在服务锁外读取/校验 `Revision`（后续可移入共享锁内重验）。
  2. `SystemdConfigApplier` 回滚时若恢复配置失败仍可能尝试重启并上报 `rolled_back`（后续可细分 `reconcile_required`）。
  3. 陈旧 `config_pull_v1` 能力记录在 agent 离线时抑制显式 SSH 回退（后续可加能力新鲜度校验）。
  4. 空闲节点 60s 轮询定时器下，入队变更未必在首跳即达到 `<= 15s` 收敛文案承诺（待 `AC-REL-05` 实测校准）。
  5. `scripts/sync_contracts.py` 可进一步校验 `public_routes`/`authenticated_routes` 分类归属与 `HEAD` 别名。
- **生产红线声明**：`AC-REL-04 ~ AC-REL-06` 需用户显式确认后方可执行 `https://v.goodloop.si/` 线上灰度升级；全工程周期内**未连接、未修改**生产环境（`AC-G08`）。

#### 7.1.1 `v1.6.0` 单文件发版与 6 资产 Release CD 证据（`AC-REL-02`、`AC-REL-03`）

- **`AC-REL-02`（单文件发版递增，PR #25）**：分支 `release/v1.6.0 @ a1cce59` 仅人工修改根 `VERSION`（`v1.5.11 -> v1.6.0`）并自动同步镜像（`deploy/install.sh`、`contracts/embedded/version.json`、`ui/apps/web/src/sdk/generated/version.json`、`web/`、`payload.tar.gz`）。Merge SHA `898ffef`，PR CI Run `53300124206`（8/8 通过、`macos-15-intel` 按设计跳过）。本地 `tests/test_upgrade_script_safety.py`（2/2 OK）与 `TZ=UTC ./scripts/test.sh`（104/104 OK）全绿。
- **`AC-REL-03`（6 资产 Release CD）**：在 `main @ 898ffef` 打附注标签 `v1.6.0` 并推送，触发 Release CD Run `53300717074`（`https://github.com/AdgaiWalker/VPN-OwnLine/actions/runs/53300717074`）。全部 6 个 job 并行执行后全绿，总耗时 **`2m 15s`**（`12:59:33Z` ~ `13:01:48Z`，较 `v1.5.11` Run `52709244654` 的 `10m 11s` 提速 4.5 倍）：
  - `Run Full Offline Quality Gate`: `1m 34s`
  - `Build Pure Go Installer (macOS)`: `52s`
  - `Build Pure Go Installer (Windows)`: `33s`
  - `Build Pure Go Installer (Linux)`: `22s`
  - `Build Pure Static Control Plane (ownlined linux amd64/arm64)`: `25s`
  - `Publish GitHub Release`: `19s`
- **GitHub Release 核验**：`https://github.com/AdgaiWalker/VPN-OwnLine/releases/tag/v1.6.0`（`isDraft: false`、`isPrerelease: false`），资产数精确为 `6`：`OwnLine-Setup-Linux`、`OwnLine-Setup-Windows.exe`、`OwnLine-Setup-macOS.zip`、`SHA256SUMS.txt`、`ownlined-linux-amd64`、`ownlined-linux-arm64`。
- **生产红线状态**：`https://v.goodloop.si/` 保持未连接、未修改（`AC-G08`），等待用户显式确认后推进 `AC-REL-04 ~ AC-REL-06`。

---

## 七之二、Group P4：`v1.6.1` 真减法收拢（待 `v1.6.0` 线上收敛后执行）

| ID | 验收项 | 可执行验证命令 / 检查方式 | 二元通过标准（Oracle） | 状态 |
| :--- | :--- | :--- | :--- | :--- |
| `AC-P4-01` | 抽出 `internal/dataplane` 统一 `sing-box` 事务 | `go list -mod=vendor -f '{{.Imports}}' ./internal/dataplane` + 单测 | `internal/dataplane` 零 `net/http`；`httpapi/singbox_apply.go` 与 `nodeagent/apply.go` 均变为薄调用方，边缘端同步获得 `/proc/net` PID+UDP 就绪校验 | `PASS` |
| `AC-P4-02` | 退休 SSH 推送并瘦身 `internal/httpapi` | `wc -l go/internal/httpapi/*.go` + `git grep remoteSSH go/` | 线上确认 100% 节点具备 `config_pull_v1` 后删除 `remote_apply.go` SSH 推送与 `Server.remoteSSH`，`internal/httpapi` 非测 LOC 从 `10,820` 降至 `<= 7,500` | `PENDING_POST_RELEASE` |
| `AC-P4-03` | 本机控制面去自环回（保留全部 AI Agent CLI） | `git grep LoopbackControl go/internal/localsetup/` + CLI 契约测试 | `ownline` CLI `node-billing`/`attach-agent` 功能 100% 保留；消除 `localsetup <-> agent` 同进程 TCP HTTP 环回；`attach_agent` 状态机与 `node_billing.go` 解耦 | `PASS` |
| `AC-P4-04` | 退场后非测试生产代码净减量 | 统一口径脚本对比 `~53,829` 过渡期峰值 | 删除旧 SSH 双轨与重复 `sing-box` 事务后，非测试生产总 LOC 较过渡期峰值实质净下降（零功能回归） | `PENDING_POST_RELEASE` |

### 7.2 Phase 4（`AC-P4-01`、`AC-P4-03`）实测证据（PR #23）

- **`AC-P4-01`（`internal/dataplane`，`65093da` + `66478c0`）**：
  - 新建 `go/internal/dataplane`（`993` LOC：`lock.go`、`ready.go`、`singbox.go`、`dataplane_test.go`），`go list -mod=vendor -f '{{.Imports}}' ./internal/dataplane` 仅含标准库 + `internal/core` + `internal/store`（零 `net/http`、零 `internal/httpapi`）。
  - `httpapi/singbox_apply.go` 与 `nodeagent/apply.go` 均委派至 `dataplane`（共享锁、属主、`sing-box check`、HY2 证书暂存、`core.Txn` LIFO 回滚、`/proc/net/{tcp,udp}` PID+inode/UID 就绪校验）；`httpapi/caddy.go` 复用 `dataplane.ChownRootGroup`。
  - 独立 verifier 检出并修复单 manifest 路径 `write_manifest` 顺序（移至 `write_config` 之前，确保 `configRestoreErr` 时保留 `FinalManifest`），并补充回归测试。
  - 体积变化：`internal/httpapi` `10,820 -> 10,168` LOC（`-652`），`internal/nodeagent` `1,574 -> 1,257` LOC（`-317`）。
- **`AC-P4-03`（`localsetup` 进程内直调与拆分，`cd434b9`）**：
  - `git grep -n "LoopbackControl" go/internal/localsetup/` 零匹配；`workflows.go` 使用 22 行 `memoryResponseWriter` 进程内直调 `s.ServeHTTP`（不引入 `net/http/httptest`）；`TestWorkflowControlInProcessWithoutTCPListener` 验证无需 `srv.Serve()` TCP 监听即可工作。
  - `node_billing.go`（`1,084 -> 323` LOC）与新建 `attach_agent_workflow.go`（`774` LOC）职责拆分完毕，100% 保留 AI Agent CLI 契约（`test_cli_contract.py` + `test_local_setup_contract.py` 11/11 OK）。
- **离线门禁（集成分支 `66478c0`）**：`TZ=UTC ./scripts/test.sh` `104 checks/tests passed in 47.39s`（`0 failed`）；`Asia/Shanghai` 与 `America/Los_Angeles` Go `-race`（`dataplane`/`httpapi`/`nodeagent`/`localsetup`）全部 `PASS`；三平台 `CGO_ENABLED=0` 交叉编译 `CROSS-COMPILE OK`；`go/internal/...` 共 `22` 包，零环零倒挂；全程未触碰 `https://v.goodloop.si/`（`AC-G08`）。

---

## 八、阶段签收台账（执行期间回填）

| 阶段 | PR # | Merge SHA | CI Run ID | 通过 / 总项 | 审理 / Codex 记录 | 日期 | 结论 |
| :--- | :--- | :--- | :--- | :--- | :--- | :--- | :--- |
| Baseline | PR #15 | `b2c8c83` | `53256681346` | `9 / 57`（G 组 8 + P1-14） | 文档 5 项审理已闭环 | `2027-01-02` | `BASELINE_LOCKED` |
| Phase 1 | PR #16 | `3430f6c` | `53275998127` | `14 / 14`（+ G 组 `8 / 8`） | Codex 14 轮审理：R1–R5 关闭全部架构/事务/锁/systemd/TLS/SSOT 问题；R6–R14 纯文本混合引号对抗 fuzzing 按用户决策（方案 A）划界收敛 | `2027-01-02` | `MERGED` |
| Phase 2 | PR #17 | `04f1678` | `53282163362` | `14 / 14` | Codex R1–R3 逐项修复闭环（含原子锁/tag 优先水合/JSON 证书路径收口） | `2027-01-02` | `MERGED` |
| Phase 3A | PR #18 | `3ff5350` | `53286397328` | `8 / 8` | Codex R1–R2 全部 P0/P1/P2/P3 逐项闭环并补充回归测试（`remote_apply.go` 按 `AC-P3A-08` 保留兼容） | `2027-01-02` | `MERGED` |
| Phase 3B | PR #19 | `dfceaf0` | `53288747824` | `7 / 7` | Codex R1 (`0 P0 / 0 P1 / 3 P2 / 1 P3`) 全部 P2 已修复并补充回归测试 | `2027-01-02` | `MERGED` |
| `AC-REL-01` P1 Hardening | PR #20 | `3af7220` | `53290131334` | `1 / 1`（`AC-REL-01`） | Codex 全量审查 (`0 P0 / 3 P1 / 5 P2 / 0 P3`) 全部 3 P1 已修复验证，5 P2 记录为后续跟进 | `2027-01-02` | `MERGED` |
| Docs & `P2-1` Redact SSOT | PR #22 | `85e01ee` | `53297003680` | `P2-1` + 口径修正 | `ownlinecli` 统一复用 `internal/redact`，拆分诚实的 Group P4 | `2027-01-02` | `MERGED` |
| Phase 4 (`AC-P4-01`, `AC-P4-03`) | PR #23 | `e96add4` | `53298519002` | `2 / 4`（`AC-P4-01`, `AC-P4-03`） | Swarm 并行开发 + `p4-verifier` 独立核验（修复单 manifest 回滚顺序），6/6 CI 零告警 | `2027-01-02` | `MERGED` |
| CI/CD & Test Gate Speedup | PR #24 | `1ab4758` | `53299509854` | `104/104 + 8/8 CI` | `ConfigPull E2E` `9.18s -> 0.14s`、`PBT` `22.05s -> 3.15s`、本地 `test.sh` `47.39s -> 22.85s`、docs-only path filter 与并行 Release CD | `2027-01-02` | `MERGED` |
| Release (`v1.6.0`) | PR #25 + tag `v1.6.0` | `898ffef` | `53300124206` / CD `53300717074` | `3 / 6`（`AC-REL-01..03 PASS`；`AC-REL-04..06 PENDING_USER_CONFIRMATION`） | 6 资产 Release CD 全部成功（总耗时 `2m 15s`，较 `v1.5.11` `10m 11s` 提速 4.5x） | `2027-01-02` | `RELEASED_AWAITING_PROD_CONFIRM` |
