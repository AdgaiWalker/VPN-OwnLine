# 零停机极简架构重构技术方案

> Status: ACTIVE

- **日期**：`2027-01-02`
- **基线**：`main @ 5c7653c`（`v1.5.11` + PR #14 CI 并发加固）
- **理论与对标沉淀**：[CONCLUSIONS.md](../../research/CONCLUSIONS.md) | [02-architecture-and-control-plane.md](../../research/papers/02-architecture-and-control-plane.md) | [02-self-hosted-vpn-and-control-planes.md](../../research/github-projects/02-self-hosted-vpn-and-control-planes.md)
- **原子级验收标准与基线报告**：[2027-01-02-architecture-simplification-acceptance.md](2027-01-02-architecture-simplification-acceptance.md)
- **前置红线规则**：[AGENTS.md](../../AGENTS.md)

---

## 一、设计目标与零停机硬红线

### 1.1 产品北极星

让非技术小白能够从 **0 到 1 搭建并日常管理专线**，核心数据面坚定依赖成熟上游（`sing-box`、`Caddy`），并用最少的模块、最清晰的依赖方向和单一事实源承载全部能力，**做减法而不做 23 包式的过度拆分**。

### 1.2 四条零影响硬红线（全阶段机械锁死）

1. **生产环境零触碰**：全部 Phase 仅在本地分支与 PR 上推进、验证、合并；未经用户显式确认，不连接或改动线上 `https://v.goodloop.si/`。最终经完整验收并发布新版本后，才通过既有原子升级器（失败 20 秒自动回滚）平滑升级。
2. **持久化磁盘 Schema 绝对冻结**：`nodes.json`、`settings.json`、`fleet_state.json`、`agent_tokens.json`、`quota_settings.json`、`remote_apply_state.json`、`/opt/sing-box/config.json`、`Caddyfile` 保持字段级与二进制级兼容，零破坏性迁移。
3. **外部线协议绝对冻结**：双前缀 HTTP 路由（`/api/*` 与裸 `/*`）、SSE `/events`、订阅 `/s/<token>`、心跳 `/join/agent/heartbeat`、以及 `ownline` CLI JSON 输出契约 100% 兼容。
4. **混合版本舰队向后兼容**：老节点（`v1.5.9` / `v1.5.11`，无 `config_pull_v1` 能力）与新节点可长期混跑；淘汰 `traffic_local.json` 双写时保留存量只读合并，确保升级后 52 周热力图零丢失。

---

## 二、当前架构问题量化基线与论文/项目对标

### 2.1 当前代码实测基线（`main @ 5c7653c`，非测试生产代码 `49,708` LOC）

| 板块 | 生产 LOC | 占比 | 核心病灶 |
| :--- | ---: | ---: | :--- |
| 服务端面板核心（`ownlined` + Dashboard UI） | `29,841` | 60% | `httpapi` 膨胀至 `10,875` LOC（扇出 10、`Server` 42 字段、6 套手工 `FileMeta` 缓存），且 `installer -> httpapi` 倒挂 |
| 本机安装器 / CLI / Agent / 盲 Vault / Skill 注册 | `11,322` | 23% | `localsetup` + `agent` + `ownlinecli` 三头分裂、`agent -> localsetup` 倒挂、80 行镜像适配器、重复计费代理 |
| 共享底座（`sshkit` / 云 API / `contracts` / 前端 `sdk/kit`） | `5,651` | 11% | `go/internal/core` 195 个导出符号（扇入 10）；`BillingStore`/`TelemetryStore` 浅壳与 `splitFleetStateDoc` 拆包税 |
| 工程脚本与部署胶水（`scripts/` + `deploy/`） | `2,894` | 6% | `VERSION` 硬编码散落 14 个代码/配置/测试文件；UX 枚举检查只覆盖 `localsetup` 一侧 |

**已实证的四处 SSOT 断裂**：
1. **版本号**：14 个代码/配置/测试文件硬编码 `v1.5.11`（每次发版必改 15 文件）。
2. **脱敏规则**：`go/internal/core/redact.go`、`go/internal/httpapi/redact.go`、`go/internal/localsetup/diag.go`、`go/internal/localsetup/node_billing.go` 各维护一份；`localsetup/diag.go` 实测漏掉 `AKID...`、`vless://`/`hysteria2://`/`socks5://`、`host:port:user:pass` 三类规则。
3. **UX Episode 枚举**：`httpapi/server.go:36-57`（6 个 outcome）与 `localsetup/diag.go:165-171`（9 个 outcome）已发生真实漂移（`escalated`、`blocked_infra`、`blocked_redline` 本机合法、服务端拒收）。
4. **双轨流量落盘**：`traffic_local.json` 并行于 `fleet_state.json`，每次巡检多写一份文件，且 `traffic_local.go` 与 `traffic_counter.go` 重复遍历 `/sys/class/net`。

### 2.2 前沿论文与成熟项目解法映射

| 痛点 | 采用的设计范式 | 来源 |
| :--- | :--- | :--- |
| `singbox_apply.go` / `remote_apply.go` 分散手写回滚、半状态残留 | **可逆副作用链（Revertible Effects）+ Make-Before-Break** | DeepSeek Cordis (`arXiv:2608.25512`) + `caddyserver/caddy` |
| 面板改远端配置走 SSH 拼 shell + 缓存密码 + 409 host-key 弹窗 | **声明式电平触发拉取（Pull Reconciliation）** | Borg/Kubernetes + `tailscale/headscale` + `komari` |
| 装机工具重复实现第二套重型后端 | **0→1 冷启动与日常运营严格分离** | `outline-server` + `amnezia-client` |
| 19 个 Go 包互相缠绕、浅壳与镜像适配器 | **5 个极深单向无环模块 + 单一事实源** | APoSD + *Out of the Tar Pit* + `s-ui`/`3x-ui` |
| 远端节点测速仍从主控视角执行 | **目标视角 Agent 探测挂钩（预留）** | `komari-agent` |

---

## 三、终态极简架构（3 角色拓扑 + 5 核心模块）

### 3.1 运行时角色拓扑

```mermaid
flowchart LR
    subgraph Bootstrap["1. 一次性 0->1 引导 (Outline / Amnezia)"]
        SETUP["OwnLine-Setup / CLI\n(盲凭据冷启动, 装完即退场)"]
    end

    subgraph Master["2. 唯一控制面 (Master VPS: ownlined)"]
        UI["Preact 10 面板\n(日常运维唯一入口)"]
        PANEL["panel (薄 HTTP/SSE/订阅/调度)"]
        CORE["core (唯一领域内核 + ApplyTxn + Contracts)"]
        UI --> PANEL
        PANEL --> CORE
    end

    subgraph Edge["3. 所有节点统一模型 (主控本机 + 远端 VPS)"]
        AGENT["ownlined agent (Tailscale NetMap)\n1. 单向 HTTPS 心跳上报 RX/TX\n2. 响应拉取 desired_config\n3. 本地 ApplyTxn 校验->原子替换->回滚"]
        UPSTREAM["sing-box + Caddy"]
        AGENT --> UPSTREAM
    end

    SETUP -- "仅首次 SSH 冷启动" --> Master
    AGENT -- "单向 HTTPS + Bearer\n(日常零 SSH / 零密码缓存)" --> PANEL
```

### 3.2 Go 包终态单向无环分层（2027-01-02 审理修订）

原稿曾将“19 包机械合并为 5 包”作为终态指标。架构复审确认：**强行把 `sshkit`、`providers`、`installer`、`upgrader`、`netdiag` 合并进单一 `ops` 包只会制造低内聚的 7,500 行上帝包**。真正的目标是**单向无环分层 + 消除重复所有权 + 限制最大单包体积**：

- **保留高内聚零依赖叶包**：`redact`、`vault`、`store`、`contracts`、`provenance`、`render`、`assets`、`skillreg` 独立存在，维持极小公开表面积。
- **新增唯一数据面事务内核 `internal/dataplane`**（Phase 4 / `v1.6.1`，零 `net/http`）：统一拥有 `sing-box` 服务锁、配置检查、HY2 证书暂存、`core.Txn` 原子写、`/proc/net` PID+UDP 监听就绪校验与 LIFO 回滚，消除 `httpapi/singbox_apply.go` 与 `nodeagent/apply.go` 双重实现。
- **保留 AI Agent CLI 能力**：`ownline` CLI 的 `node-billing`、`attach-agent` 与拓扑编排能力明确保留（服务于 AI Agent 自动化运维），只消除内部同进程自环回与命名混淆，不砍对外 CLI 功能。
- **保持 `go.mod` 两依赖白名单不变**（`golang.org/x/crypto`、`golang.org/x/sys`），零 CGO，不引入 gRPC/Protobuf 等重型框架。
- **`sub.go` 留在 `httpapi`**：实测 `sub.go` 深度耦合缓存与 HTTP 响应头字段，强拆只会制造透传参数税。

---

## 四、Phase 1 详细设计：断倒挂 + 全仓 SSOT + `ApplyTxn` + 前端 `Modals` 拆分

**目标**：最小风险消除已实证的安全/漂移缺口与第一条依赖倒挂，建立全仓统一的可逆事务原语。（单个干净 PR，Cost: S–M）

### 1.1 切断 `internal/installer -> internal/httpapi` 倒挂
- 将纯模板函数 `RenderCanonicalCaddyfile` 及正则/校验辅助从 `go/internal/httpapi/caddy.go` 迁入 `go/internal/render/caddy.go`（`caddy.go` 实测对 `httpapi.Server` 依赖数为 0）。
- 同步更新全部已知调用点与契约检查：
  - `go/internal/installer/installer.go:870`
  - `go/cmd/ownlined/main.go:476,479`
  - `go/internal/installer/installer_test.go:159`
  - `go/internal/localsetup/first_boot_test.go:32`
  - `scripts/lint_repo_invariants.py:46,57`（`HOST_INVARIANTS`）
  - `tests/test_reset_admin_password.py:12,21`
- 在 `scripts/lint_go_invariants.py` 新增机械依赖守卫：
  - 除 `go/cmd/ownlined/` 外，**禁止任何非测试生产 Go 包 import `internal/httpapi`**。

### 1.2 统一可逆事务原语 `ApplyTxn`（Cordis Revertible Effects + Caddy Make-Before-Break）
- 在 `go/internal/core/applytxn.go`（零外部依赖，无 `net/http`）提供极简原语（< 120 行）：

```go
package core

import "context"

// Effect binds a side-effectful step with its explicit inverse operation.
type Effect struct {
    Name string
    Undo func(context.Context) error
}

// Txn executes side effects sequentially and unwinds all committed effects
// in LIFO order whenever a later step fails or Commit is not called.
type Txn struct {
    effects   []Effect
    committed bool
}

func (t *Txn) Do(ctx context.Context, name string, apply func(context.Context) error, undo func(context.Context) error) error
func (t *Txn) Commit()
func (t *Txn) Rollback(ctx context.Context) error // LIFO unwind, joins errors via errors.Join
```

- **统一 5 步标准执行流**（供 `sing-box` 与 `Caddy` 本机应用、以及 Phase 2 远端 `nodeagent` 应用共用）：
  1. `flock` 独占互斥锁（带 `context` 取消支持，复用 `store.WithFileLockCtx`）：锁路径固定为 **`/run/ownline-service.lock`**（与 `go/internal/httpapi/remote_apply.go:243` 完全一致，确保过渡期内老 SSH 推送与 `config_pull_v1` 拉取串行互斥；测试或 `/run` 不可写环境回退 `<configDir>/.ownline-service.lock`）；
  2. 写入临时文件并执行上游校验（`sing-box check -c <tmp>` 或 `caddy validate --config <tmp>`），校验失败直接丢弃临时文件（零线上影响）；
  3. 备份原配置与原 Provenance Manifest 并注册逆操作 `Undo`（若此前无 Manifest 则 `Undo` 负责删除新建文件）；
  4. 双签 Provenance + `AtomicWriteFileWithPrepare` 原子替换（严格保持 `/opt/sing-box/config.json` 为 `0640 root:sing-box`、`/etc/sing-box/.evergreen-provenance.json` 为 `0600 root:root`）+ `systemctl reload/restart`（若发生错误，`defer tx.Rollback(ctx)` 自动按 LIFO 逆序还原文件、Manifest、属主权限并重拉旧服务）；
  5. 健康核验（`is-active` / 端口存活 / 可选出口校验）；通过后调用 `tx.Commit()`。

### 1.3 全仓 SSOT 三处一次收口
1. **统一脱敏（堵安全缺口）**：
   - 新增零依赖叶包 `go/internal/redact`（`RedactText(string) string` + `IsSecretKey(string) bool` + 统一 10 条正则，合并 `core/redact.go`、`httpapi/redact.go`、`localsetup/diag.go` 与 `localsetup/node_billing.go` 的全部敏感键）。
   - `core.RedactText`、`httpapi.RedactText` 转为薄委托；`localsetup/diag.go` 改为调用 `redact.RedactText` / `redact.IsSecretKey`。
   - 补单测（`localsetup/diag_test.go`）：验证 `AKID...`、`vless://...`、`socks5://...`、`host:port:user:pass` 均被 `RedactDiagDetail` 完整脱敏。
2. **统一 UX Schema（消 6 vs 9 漂移）**：
   - 新增 `contracts/ux-schema.json`，由 `scripts/sync_contracts.py` 同步到 `go/internal/contracts/embedded/ux-schema.json`。
   - `internal/contracts` 提供只读解析函数 `LoadUXSchema()`；`httpapi/server.go:36-57` 与 `localsetup/diag.go:165-171` 同时引用同一权威集合。
   - 同步更新 `scripts/lint_repo_invariants.py:406`（`check_event_registry_schema`），从正则扫描 `localsetup/diag.go` 改为直接校验 `contracts/ux-schema.json`。
3. **统一 `VERSION` 单一真相源（15 文件 -> 1 文件）**：
   - 新增仓库根目录 `VERSION`（当前 `v1.5.11`）。
   - `scripts/sync_contracts.py` 自动校验/同步 `go/internal/contracts/embedded/version.json`（与 `go/internal/contracts/contracts.go:12` 现有 `//go:embed embedded/*.json` 保持完全一致，无需改 embed glob）、`ui/apps/web/src/sdk/generated/version.json` 及 `deploy/install.sh` 默认值块（带 `# BEGIN SYNCED VERSION` 标记）。
   - Go 侧全部 7 处版本常量引用 `contracts.Version`（支持构建期 `-ldflags "-X ..."` 覆盖）；UI 侧 `DashboardApp.tsx` 与 `Modals.tsx` 读取 `generated/version.json`；`scripts/build_go_installer.py` 与 `.github/workflows/release.yml` 直接读取 `VERSION`。
   - 更新 `tests/test_upgrade_script_safety.py` 改为断言单一源与同步镜像一致性。

### 1.4 前端 `Modals.tsx` 内聚拆分与计费工具去重
- 保持 `ui/apps/web/src/pages/DashboardApp.tsx` 的单一 `Modals` 懒加载入口不变（零额外首屏请求、零 chunk 抖动）。
- 将 `Modals.tsx`（`1,533` LOC）拆为 `ui/apps/web/src/dashboard/modals/`：`BillingModal.tsx`、`IspModal.tsx`、`NetworkDiagModal.tsx`、`ClientHubModal.tsx`、`RelayModal.tsx`、`AttachAgentModal.tsx`、`SystemModals.tsx`，`Modals.tsx` 仅保留分发与统一 `closeInstance` 绑定。
- 抽取 `ui/apps/web/src/dashboard/billingFormat.ts`，统一 `formatMoney`、`resolveMeterKind`、`resolveHostDirectional`、`billingHostTone`、`inferFormMode`、`inferFormLimit`，供 `QuotaBanner.tsx` 与 `BillingModal.tsx` 复用。
- 执行 `node ui/scripts/build_entries.mjs && python3 scripts/sync_embed.py --sync`。

---

## 五、Phase 2 详细设计：Tailscale NetMap 声明式配置拉取（`config_pull_v1`）

**目标**：让所有已安装 `ownlined agent` 的远端节点通过既有出站 HTTPS 心跳拉取目标配置、本地 `ApplyTxn` 生效并自动回滚，从根源消除日常 SSH 推送、密码缓存与 409 host-key 弹窗。（独立 PR，Cost: M）

### 2.1 向后兼容协议扩展（`go/internal/nodeagent/protocol.go`）

仅**追加可选字段**，老版 master 与老版 agent 互不破坏：

```go
// Append to HeartbeatRequest:
type ApplyReport struct {
    ConfigSHA256          string `json:"config_sha256"`
    AppliedTemplateSHA256 string `json:"applied_template_sha256,omitempty"`
    Revision              int64  `json:"revision"`
    Status                string `json:"status"` // applied | rolled_back | failed
    Error                 string `json:"error,omitempty"`
    ExitIP                string `json:"exit_ip,omitempty"`
    AppliedAt             string `json:"applied_at,omitempty"`
}

// On HeartbeatRequest:
Capabilities          []string     `json:"capabilities,omitempty"` // e.g. ["config_pull_v1"]
AppliedTemplateSHA256 string       `json:"applied_template_sha256,omitempty"`
LastApply             *ApplyReport `json:"last_apply,omitempty"`

// Append to HeartbeatResponse:
type DesiredConfigBundle struct {
    Revision           int64  `json:"revision"`
    TemplateSHA256     string `json:"template_sha256"`
    ConfigSHA256       string `json:"config_sha256,omitempty"` // exact disk hash when PreserveRealityKey == false
    PreserveRealityKey bool   `json:"preserve_reality_key,omitempty"`
    ConfigJSON         []byte `json:"config_json"`   // Base64 via encoding/json for byte-exact SHA-256
    ManifestJSON       []byte `json:"manifest_json"` // Base64 via encoding/json
}

// On HeartbeatResponse:
DesiredConfig *DesiredConfigBundle `json:"desired_config,omitempty"`
```

- **VLESS REALITY 私钥零外泄与边缘水合**：
  - 既有已加入的远端节点在 master 的 `nodes.json` 中可能不保存 `PrivateKey`（现行 `go/internal/httpapi/remote_apply.go:430-440` 通过 SSH 读取远端 `/opt/sing-box/config.json` 提取 `livePriv`）。
  - 在 `config_pull_v1` 下，当 `n.PrivateKey == ""` 时，master 使用占位符 `"__OWNLINE_PRESERVE_REALITY_PRIVATE_KEY__"` 渲染 `ConfigJSON`，置 `PreserveRealityKey: true`，并计算 `TemplateSHA256 = sha256(ConfigJSON)`。
  - 边缘 `nodeagent` 校验 `TemplateSHA256` 后，在内存中从本机 `/opt/sing-box/config.json` 提取 `livePriv` 替换占位符（**REALITY 私钥永不跨网传输**），再执行 `sing-box check` + `ApplyTxn`；生效后同时回报实际落盘 `ConfigSHA256` 与 `AppliedTemplateSHA256` + `Revision`。
- **稳态零开销与大小边界**：
  - 仅当节点在 `Capabilities` 中声明 `"config_pull_v1"` **且** 期望模板未收敛（`AppliedTemplateSHA256 != desiredTemplateSHA`，或非占位符模式下 `ConfigSHA256 != desiredConfigSHA`）且不在失败退避中时，master 才下发 `DesiredConfig`；稳态心跳响应体体积与当前完全一致。
  - `ConfigJSON` / `ManifestJSON` 采用 `[]byte` 经 Go `encoding/json` 以 Base64 序列化，保证字节级 SHA-256 校验不受 JSON 空白/键序影响。
  - 强制约束 `DesiredConfigBundle` 编码后上限 **`128 KiB`**（安全低于 `go/internal/nodeagent/agent.go:381` 现有的 `256 KiB` 响应读取上限）。
- **权限与零 systemd 单元改动**：
  - 实测现有 `ownline-agent.service`（`go/internal/httpapi/attach_agent.go:367-384`）已以 `root` 运行且含 `NoNewPrivileges=yes`、未启用 `ProtectSystem=strict`，存量远端节点升级二进制后**无需修改 systemd unit 文件**即可直接运行 `ApplyTxn`（严格维持 `0640 root:sing-box` 与 `0600 root:root`）。
- **收敛时延控制**：
  - Phase 2a：当节点存在 `pending_apply == true` 时，master 将 `HeartbeatSec` 动态下调为 `15` 秒（既有最小合法值），变更在 15 秒内自动收敛，零新接口、零新防火墙端口。
  - Phase 2b（按需可选）：若未来需要亚秒级生效，在既有 HTTPS 443 下增加长轮询 `GET /join/agent/poll`（hanging GET，最多挂起 55s）。
- **请求体上限**：`maxAgentHeartbeatBytes`（当前 64 KB）保持不变；`DesiredConfig` 位于**响应体**中，不会撑爆请求限额（单节点 `sing-box` JSON 通常 < 8 KB）。

### 2.2 端到端安全与防呆不变量（Red / Blue 对抗设计）

| 潜在风险（Red） | 防御不变量（Blue） |
| :--- | :--- |
| 伪造或串节点下发配置 | 复用现有 TLS（可选 pinned `master_ca_cert_pem`）+ `X-OwnLine-Host` + per-host SHA-256 `Bearer` token（`agentTokens.Verify`）；边缘节点再校验 `Manifest.System == "Evergreen-OwnLine"`、`Manifest.NodeID` 与本机一致、`ComputeConfigSHA256(ConfigJSON) == ConfigSHA256 == Manifest.ConfigSHA256` |
| 回放或配置降级 | `Revision` 单调递增；边缘节点持久化 `last_applied_revision`，拒绝 `Revision < last_applied_revision` 的旧包 |
| 坏配置导致重启死循环 | 边缘节点记录 `last_failed_sha` 与退避计数；同一坏 SHA 连续回滚后不再重试，等待 master 下发新 `Revision` |
| 配额熔断期误拉起 `sing-box` | 若 `QuotaPaused == true`，`ApplyTxn` 只原子更新配置文件与 Manifest，**保持 `sing-box` 停止状态**，待配额恢复后再启动 |
| 远端网络被新配置打断 | `ApplyTxn` 生效后在节点本地核验 `systemctl is-active sing-box` 及基础出口连通；任一步失败立即 LIFO 自动回滚，下一跳心跳上报 `LastApply{Status: "rolled_back"}`，master 置回清晰告警而不假报成功 |
| 多协程/并发升级竞态 | 边缘节点所有配置变更共用 `store.WithFileLockCtx` 对 **`/run/ownline-service.lock`**（测试/不可写回退 `<configDir>/.ownline-service.lock`）加排他锁，与 legacy SSH `remote_apply.go:243` 互斥 |

### 2.3 混合舰队零停机过渡矩阵

| 节点类型 | `POST /api/editnode` / `/hy2/toggle` / `/relay/*` 行为 | 前端展示 |
| :--- | :--- | :--- |
| 本机节点（`n.Local == true`） | 直接走本地 `ApplyTxn` 同步生效 | 立即显示已生效 |
| 已升级远端节点（含 `config_pull_v1`） | 原子写入 `nodes.json` + 记录 `desired_sha` & `Revision++` -> 返回 `mode: "queued_pull"`；**零 SSH、零密码输入、零 host-key 弹窗** | 显示"等待节点自动拉取生效（通常 <= 15s）"，收到匹配 `ConfigSHA256` 心跳后自动转绿 |
| 老版本远端节点（无 `config_pull_v1`） | 保持现有 SSH 应用链路兼容；提供一键升级 `ownlined agent` 提示 | 与 `v1.5.11` 体验完全一致，零中断 |

### 2.4 目标节点真实视角诊断（预留挂钩）
- 在 `HeartbeatResponse` 中预留可选 `PendingTask *DiagTask` 扩展位，后续可在零 SSH 前提下让远端 `nodeagent` 从**目标 VPS 自身视角**执行直连 vs ISP A/B 测速与 `sysctl` 实际生效校验，闭环 [CONCLUSIONS.md](../../research/CONCLUSIONS.md) 第 4 节 P1 诊断盲点。

---

## 六、Phase 3（随 `v1.6.0` 已落地）与 Phase 4（`v1.6.1` 真减法收拢）

为避免双轨并存期强求总 LOC 净减，将架构收拢拆为两阶段：Phase 3 随 `v1.6.0` 发布完成全部断倒挂、核心瘦身与 `config_pull_v1` 上线；Phase 4 在 `v1.6.0` 线上验证 `config_pull_v1` 稳定后，于 `v1.6.1` 执行真正的减法合并。

### 3A：服务端与领域内核收拢（已完成，PR #18）
1. **隔离 `ops` 模块（零 `net/http` 服务端耦合）**：
   - 抽出 `exit_probe.go`、`netdiag.go`、`node_write_gate.go`，并在 `lint_go_invariants.py` 锁死禁止 `ops`/`dataplane`/`netdiag` 等包引用 `net/http` 服务端符号或 `internal/httpapi`。
2. **瘦身 `httpapi`**：
   - 合并 `bootstrapCacheKey` / `subFastCacheKey` / `deviceRoutesCacheKey` 三份重复版本戳为内嵌结构体 `stateVersionStamp`。
   - 拆解 408 行的 `handlePostEditNode` 为多段原子事务辅助函数（单函数 `<= 105` LOC）。
   - 按领域重命名历史批次文件 `batch_a.go` / `batch_b.go` / `batch_c.go` -> `bootstrap_api.go` / `ops_api.go` / `system_api.go` / `probe_api.go`。
3. **收口 `core`**：
   - 移除仅做透传的 `BillingStore` / `TelemetryStore` 浅壳与 `splitFleetStateDoc`，统一由 `FleetStateStore` 提供类型化读写。
   - 将包级全局 `var fleetCache` 收归为 `FleetStateStore` 实例成员（保留 fd 绑定缓存失效不变量）。
   - 将 `core` 非测试导出 `func+method+type` 从 `198` 压减至 `136`（`-31.3%`）。
   - 停止 `scheduler.go` 对 `traffic_local.json` 的新写入（统一走 `fleet_state.json`），**保留 `displayDaily` 对存量 `traffic_local.json` 的只读兜底合并**；删除 `traffic_local.go` 重复扫描 `/sys/class/net` 的代码，统一调用 `ReadInterfaceCounters()`。

### 3B：本机控制面断倒挂与凭据单源（已完成，PR #19 + PR #22）
1. **消除 `agent -> localsetup` 倒挂**：
   - 将守护进程 IPC 与 node-add DTO 下沉至 `internal/agent`，删除 `InstallWorkflowFactory` / `NodeWorkflowFactory` 回调反转与 `ownlinecli/node.go` 中 `nodeAddControl` 镜像适配器。
   - **安全红线不变**：`ownline serve` 守护进程仍是唯一持有内存 `vault.BlindVault` 与审批状态的进程，CLI 永不接触明文凭据。
2. **契约对齐与 CLI 凭据单源收口**：
   - `contracts/api-contract.yaml` 与 `scripts/sync_contracts.py` 实现双向路由索引与确认红线元数据自动校验。
   - `ownlinecli/cli.go` 移除本地硬编码 `forbiddenSecretKeys` / `rawSecretPatterns`，统一委托至 `internal/redact`（`IsSecretKey` + `ContainsRawSecret`）。

### Phase 4：`v1.6.0` 线上验证后的真减法收拢（规划为 `v1.6.1`）
1. **抽出唯一数据面事务内核 `internal/dataplane`（`AC-P4-01`）**：
   - 将 `httpapi/singbox_apply.go` 中无 `net/http` 的锁解析、HY2 证书暂存、`core.Txn` 原子切换、`/proc/net` PID+UDP 监听就绪校验与 LIFO 回滚抽入 `internal/dataplane`，让主控本机（`httpapi`）与远端边缘（`nodeagent/apply.go`）共用同一份事务引擎（消除 `2 -> 1` 双重实现，边缘端同步获得 UDP/PID 就绪校验）。
2. **退休 SSH 推送并瘦身 `internal/httpapi`（`AC-P4-02` / `AC-P4-04`）**：
   - 在确认线上全部远端节点均已升级至 `config_pull_v1`（满足 `AC-P3A-08`）后，删除 `httpapi/remote_apply.go` 的 SSH 拼 shell 下发分支与 `Server.remoteSSH` 内存密码缓存，将 `internal/httpapi` 非测 LOC 从 `10,820` 压减至 `<= 7,500`，并实现总非测生产代码较过渡期峰值（`~54,000` LOC）净减少。
3. **本机控制面去自环回并保留全部 AI Agent CLI 能力（`AC-P4-03`）**：
   - 100% 保留 `ownline` CLI 的 `node-billing`、`attach-agent` 与拓扑编排能力；消除 `localsetup <-> agent` 同进程 TCP HTTP 自环回（改为进程内直接分派），并将 `node_billing.go` 中的 `attach_agent` 状态机拆分至独立文件消除命名混淆。

---

## 七、分阶段交付节奏、验证门禁与回滚预案

| 阶段 | PR 内容 | 风险 | 门禁要求 | 预期收益 |
| :--- | :--- | :--- | :--- | :--- |
| Phase 1 | 断 `installer->httpapi` + `ApplyTxn` + 统一 `VERSION`/`redact`/`ux-schema` + 拆 `Modals.tsx` & `billingFormat.ts` | 低 | `TZ=UTC ./scripts/test.sh` + 交叉编译 + 6/6 CI + `localsetup/diag_test.go` 脱敏实测 | 发版 15->1 文件，堵本机日志漏脱敏缺口，消除第一条倒挂 |
| Phase 2 | `nodeagent` `config_pull_v1` 声明式拉取 + 混合舰队兼容 | 中 | 新增状态机 PBT 与故障注入（伪造 SHA / 回放 / 坏配置回滚 / 熔断期保持停止）+ 6/6 CI | 远端切换 `ai_only`/`hy2` 零 SSH、零密码、自动收敛回滚 |
| Phase 3A | `ops` / `panel` / `core` 收拢 + `traffic_local.json` 停写保读 | 中 | 全量门禁 + 存量老数据升级迁移测试 + 6/6 CI | `httpapi` 显著瘦身，消除浅壳与双写 |
| Phase 3B | 本机端收拢，断 `agent->localsetup`，删镜像适配器 | 中 | 全量 CLI/LocalSetup 契约测试 + 6/6 CI | 彻底消除第二条倒挂与 80 行镜像层 |
| 收官 | 独立 Codex `gpt-6.2-sol` (`xhigh`) 架构与安全审查 | 低 | 零 P0/P1 后打 `v1.6.0` | 用户显式确认后从 `v1.5.x` 原子升级 `v.goodloop.si` |

### 7.1 统一验证命令（每个 Phase 必跑）
```bash
node ui/scripts/build_entries.mjs && python3 scripts/sync_embed.py --sync
python3 scripts/sync_contracts.py --check
python3 scripts/zero_drift.py check
python3 scripts/lint_repo_invariants.py
python3 scripts/lint_go_invariants.py
TZ=UTC ./scripts/test.sh
(cd go && GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -mod=vendor ./cmd/ownlined && \
  GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -mod=vendor ./cmd/ownline ./cmd/ownline-setup)
```

### 7.2 停止/重评信号与回滚预案
- **停止信号**：若 Phase 2 故障注入显示坏配置回滚后无法在 1 个心跳周期内上报 `rolled_back` 并解除死循环，或 Phase 3 拆包需要穿透超过 4 个依赖字段，立即停下来先收敛接口，禁止硬推。
- **代码回滚**：每阶段均为独立 PR，出现回归直接 `git revert` 该 merge commit。
- **线上回滚**：`v.goodloop.si` 仅通过 `ownlined upgrade` 原子升级（校验失败 20 秒自动回滚至前一稳定二进制），且全程不破坏任何存量 JSON schema。

### 7.3 审理修订记录（`2027-01-02`）
1. **P0（远端 REALITY 私钥托管）**：补充边缘水合占位符 `__OWNLINE_PRESERVE_REALITY_PRIVATE_KEY__` + `TemplateSHA256` / `AppliedTemplateSHA256`，避免 master 未存私钥时配置渲染失败或私钥跨网传输。
2. **P1（agent 权限与属主）**：核实 `attach_agent.go:367-384` 已以 `root` 运行且无 `ProtectSystem=strict`，明确零 systemd unit 变更及 `0640 root:sing-box` / `0600 root:root` 属主保护。
3. **P1（共享 flock 路径）**：统一为 `/run/ownline-service.lock`（与 `remote_apply.go:243` 一致），保证混合舰队升级期互斥。
4. **P1（精确迁移位点与 embed 规则）**：补齐 `RenderCanonicalCaddyfile` 全部调用/测试位点、`lint_repo_invariants.py:406` UX 检查迁移、以及 `embedded/version.json` 复用现有 `//go:embed embedded/*.json` glob。
5. **P2（Base64 字节精确哈希与大小上限）**：明确 `[]byte` Base64 序列化语义与 `128 KiB` `DesiredConfigBundle` 上限（低于 `agent.go:381` 的 `256 KiB` 读取限制）。
