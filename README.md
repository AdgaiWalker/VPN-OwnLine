# Evergreen · OwnLine (长青 · 个人专线)

> **纯 Go 零依赖 · 2 分钟帮小白搭建安全、可控、便宜的专属出海节点。**  
> **核心成本**：搭建普通节点每年仅需 **0 ~ 99 元**（服务器可完全白嫖），在此基础上只需再加 **约 95 元/年**（约 13 美元）挂载美国家宽 IP，即可升级为彻底防封的家庭住宅节点。  
> **核心优势**：客户端安装器与服务器控制面 **100% 纯 Golang 静态编译（6.7 ~ 7.6 MiB）**，全程零 Python、零第三方运行库；资产 100% 自有，独享原生纯净 IP，非合租、非机场，一个私有网页多端同步。

[![Release: v1.0.3](https://img.shields.io/badge/Release-v1.0.3-blue.svg)](https://github.com/AdgaiWalker/VPN-OwnLine/releases/latest)
[![Runtime: Pure Go](https://img.shields.io/badge/Runtime-Pure%20Go%20(Zero%20Python)-00ADD8.svg)](https://github.com/AdgaiWalker/VPN-OwnLine/releases/latest)
[![Package: 6.7-7.6 MiB](https://img.shields.io/badge/Installer-6.7--7.6%20MiB-success.svg)](https://github.com/AdgaiWalker/VPN-OwnLine/releases/latest)
[![Core: sing--box 1.14](https://img.shields.io/badge/Core-sing--box%201.14-orange.svg)](https://github.com/SagerNet/sing-box)
[![Gateway: Caddy 2.10](https://img.shields.io/badge/Gateway-Caddy%202.10-cyan.svg)](https://github.com/caddyserver/caddy)
[![Platform: 6 Archs](https://img.shields.io/badge/Platform-macOS%20%7C%20Win%20%7C%20Linux%20(x64%2FARM64)-success.svg)](https://github.com/AdgaiWalker/VPN-OwnLine/releases/latest)
[![License: MIT](https://img.shields.io/badge/License-MIT-green.svg)](LICENSE)

---

## 它是如何工作的？

```mermaid
flowchart LR
    Client["你的手机 / 电脑\n(小火箭 / FlClash)"] -->|"VLESS Reality / Hysteria2 加密"| Server["你的独立云服务器\n(ownlined + sing-box + Caddy)"] -->|"原生纯净出口"| Out["Google / ChatGPT / GitHub"]
```

* **极简零依赖（Pure Go 静态单文件）**：本机装机端与服务端控制面 `ownlined` 均由 Go 静态编译，无 Python、无虚拟环境、无运行时依赖下载；下载 7 MiB 压缩包解压双击即弹网页。
* **安全透明（官方原版核心 + 零数据收集）**：数据面仅安装官方原版 [sing-box](https://github.com/SagerNet/sing-box) 与 [Caddy](https://github.com/caddyserver/caddy) 并强制 SHA256/SHA512 校验；不记录上网历史，密码与密钥物理不出机。
* **资产自有与自愈（一个网页多端同步）**：服务器 100% 归你所有，自带 85% 流量超额熔断、20 秒升级故障自动回滚、双协议（VLESS Reality + Hysteria2）与家宽断流 0 泄露保护。

---

## 准备清单与花费预估

> **核心成本区间**：搭建普通节点每年仅需 **0 ~ 99 元**（服务器可完全白嫖），在此基础上只需再加 **约 95 元/年**（约 13 美元）挂载美国家宽 IP，即可升级为彻底防封的家庭住宅节点。

在开始前，你只需准备以下原材料（丰俭由人）：

| 原材料类别 | 推荐方案 | 预估花费 | 说明与官方链接 |
| :--- | :--- | :--- | :--- |
| **1. 海外云服务器**<br>*(必选 · 强烈推荐**美西地区**如硅谷/洛杉矶，光缆直连且对 AI 支持最纯净)* | **甲骨文云 Oracle** | **0 元 / 月 (永久白嫖)** | [Oracle Always Free](https://www.oracle.com/cloud/free/)（官方永久免费额度，需外币信用卡） |
| | **阿里云高校计划** | **0 元 或 9.9 元/月** | [阿里云「云工开物」](https://university.aliyun.com/)（高校学生与青年开发者专享算力补贴） |
| | **大促特惠活动机** | **约 8 ~ 11 元/月** | 腾讯云 1024 程序员节等官方活动特惠机（实测 **99元/年 硅谷**、**138元/年 新加坡**）；日常优惠可常刷 **[LINUX DO 社区](https://linux.do/)** 关注神价爆料 |
| | **RackNerd** | **约 7 元 / 月** | [RackNerd](https://www.racknerd.com/)（便宜实惠的海外年付小主机） |
| **2. 客户端上网软件**<br>*(必选 · 免费开源)* | **安卓 / Windows / Mac** | **0 元 完全免费** | [FlClash](https://github.com/chen08209/FlClash)（纯净开源，控制台提供免翻下载直链） |
| | **电脑专业版** | **0 元 完全免费** | [Clash Verge Rev](https://github.com/clash-verge-rev/clash-verge-rev)（适合喜欢规则分流的高阶用户） |
| | **iPhone / iPad** | **免费通道** | [Shadowrocket (小火箭)](https://apps.apple.com/app/shadowrocket/id932747118)（控制台内提供免费美区通道，一键自动配好） |
| **3. 真实美国家庭宽带**<br>*(可选进阶 · 彻底解决 AI 封号)* | **Webshare 静态住宅 (ISP)** | **约 \$13 / 年** | [Webshare](https://www.webshare.io/)（推荐 1 IP · 50 次换 IP · 250 GB/月套餐，服务商选 `AS20012`，用 [IPPure](https://ippure.com/) 测纯净度低于 5%） |

---

## 2 分钟极速装配

材料就绪后，选型、端口、家宽、客户端与可选域名指南均已内嵌产品界面。普通用户直接使用下方「方式 1」纯 Go 独立安装器即可，全程无需打开终端：

### 方式 1：免 Python 纯 Go 独立安装包（6.7 ~ 7.6 MiB · 零命令行 · 推荐）

直接前往 [最新版本发布页（v1.0.3）](https://github.com/AdgaiWalker/VPN-OwnLine/releases/latest) 下载对应电脑的纯 Go 独立安装包（零 Python、零依赖；解压点开后自动弹出本地引导网页，装好服务器后即可在私有网页内一键热更新）：

- **Apple Silicon Mac（M1 / M2 / M3 / M4 芯片）**：下载 `OwnLine-Setup-v1.0.3-macOS-arm64.zip`（`6.91 MiB`），解压后双击 **`OwnLine-Setup.app`**
- **Intel 芯片 Mac（旧款 Mac）**：下载 `OwnLine-Setup-v1.0.3-macOS-x64.zip`（`7.48 MiB`），解压后双击 **`OwnLine-Setup.app`**
- **Windows 10 / 11（x64 / ARM64）**：下载 `OwnLine-Setup-v1.0.3-Windows-x64.zip`（`7.57 MiB`）或 `Windows-arm64.zip`（`6.80 MiB`），解压后双击 **`OwnLine-Setup.exe`**（无黑框窗口）
- **Linux（x64 / ARM64）**：下载 `OwnLine-Setup-v1.0.3-Linux-x64.zip`（`7.38 MiB`）或 `Linux-arm64.zip`（`6.68 MiB`），解压后运行 **`./OwnLine-Setup`** 即可弹出本地引导网页
- **已部署老节点升级**：无需重新下载安装包，直接在你的私有管理网页「设置 -> 系统版本」点击 **「立即更新」**，服务端自动验哈希热更新控制面与静态网页，失败 20 秒内自动回滚。

> 首次打开提示说明：因开源项目未采购商业签名证书，首次双击若被系统安全策略拦截属于正常现象：**macOS** 若提示“无法验证开发者”或建议“移至废纸篓”，先点取消，再打开「系统设置 -> 隐私与安全性」下拉点击「仍要打开」；**Windows** 在 SmartScreen 警告弹窗点击「更多信息 -> 仍要运行」。

打开本机网页后支持「SSH 直连」（支持 `root` 或 Oracle / 腾讯云轻量 Ubuntu 默认 `ubuntu` 账号，自动提权；同一栏可填密码或粘贴完整私钥）与「腾讯云只读发现」。未买机器时可在页内展开「还没有服务器」；首次连接会弹窗核对服务器唯一指纹防篡改；安装完成后系统自动以你的服务器 IP 映射免费安全域名（`https://服务器IP短横线.sslip.io:8443/`）并自动申请浏览器信任证书，管理权限与密码 100% 留在本机与你自己的服务器，无任何第三方托管。复制保存初始密码后点击「关闭本地服务」即可清空内存凭据。

> 安全组端口要求：在云控制台防火墙 / 安全组（如甲骨文云为「VCN 安全列表入站规则」，腾讯云 / 阿里云为「防火墙规则」）放行 `SSH 端口（默认 22）`、`80/TCP`（自动申请 HTTPS 证书必需）、`8443/TCP`、`443/TCP`、`443/UDP`。仅支持空白 Ubuntu 22.04+ / Debian 12+ 服务器。

<a id="ai-assisted-setup"></a>

<details>
<summary>开发者 / AI 助手与命令行备选（方式 2 · 方式 3）</summary>

### 方式 2：本地 AI Agent + 盲态安全凭据输入（纯 Go CLI · 全平台）

不用学 Linux 命令，也**不要把服务器密码、SSH 私钥、腾讯云 API 密钥或 Webshare 口令发进聊天框**。  
下载安装包（内置 `ownline` CLI）或克隆仓库后，在 **Cursor / Claude Code / Codex / Antigravity** 等具备本机终端权限的工具中，输入下面这段提示词：

```text
在 Evergreen · OwnLine 环境下工作，完整规程见 skills/ownline-local/SKILL.md，选型清单见 web/src/data/onboarding.json：先运行 ownline doctor --json（源码目录可用 cd go && go run -mod=vendor ./cmd/ownline）；如我尚未购买服务器，先读 onboarding.json 为我对比方案与端口；需要 SSH、腾讯云 API、Webshare 或面板凭据时调用 ownline vault request --slot <ssh|tencent_api|webshare_isp|panel_auth> 弹起本机安全输入卡由我本人填写，凭句柄执行 check -> install -> apply 完成装配与验真，切勿索取或输出任何明文凭据。
```

- 桌面系统会自动在浏览器打开仅监听 `127.0.0.1` 的单屏凭据输入卡；无桌面 SSH/终端环境自动回退为本机隐藏输入。
- 密码与私钥仅存于本机临时内存句柄（`vh_...`），不落盘、不进诊断日志、不进 AI 对话上下文。

### 方式 3：自备服务器终端一行命令装配（极客备选）

登录云服务器终端（Ubuntu 22.04+ / Debian 12+），以 root 权限执行：
```bash
curl -fsSL https://raw.githubusercontent.com/AdgaiWalker/VPN-OwnLine/main/deploy/bootstrap.sh | sudo bash
```
* **运行完毕后，屏幕直接打出你的专属管理后台网址与初始密码**：
  ```text
  专属管理地址: https://服务器IP短横线.sslip.io:8443/
  面板账号:   admin
  初始密码:   xxxxxxxxxxxxxxxxxxxx
  ```

</details>

---

### 共同的下一步：登录后台，一键连接上网

用浏览器打开上述交付的专属 `https://...:8443/` 管理网址（系统已自动签发可信 HTTPS 证书，浏览器默认无警告），输入账号密码并按引导修改初始密码后即可进入面板；新增节点、查看配置一致性、核对云账单流量或绑定自有域名均可直接在网页内一键完成。

* **页面正上方会提供你的专属订阅链接和二维码**：
  ```text
  专属订阅链接: https://服务器域名:8443/s/xxxxxxxxxxxxxxxx
  ```
  > **如何连通**：
  > * **手机（小火箭）**：点网页上的【一键连接本机】或用小火箭内置相机扫码，轻按开关即通；另提供 `/s/xxxxxxxxxxxxxxxx/shadowrocket` 托管防泄漏配置（内置 `dns-server` / `fallback-dns-server` 加密 DoH、`dns-direct-system = false`、`hijack-dns = :53`、`udp-policy-not-supported-behaviour = REJECT`、`use-local-host-item-for-proxy = false`、移除 `10.0.0.0/8` 的 `tun-excluded-routes`、STUN `REJECT-NO-DROP` 阻断、`ipv6 = false`、`GEOIP,CN,DIRECT,no-resolve` 与 `FINAL,PROXY,dns-failed`）。
  > * **电脑（FlClash / Clash Verge）**：点【复制订阅链接】或一键导入，自动刷出可用线路并同步下发加密国内 DoH（`https://223.5.5.5/dns-query`）、`fake-ip-filter`、`sniffer` 与 `tun` 劫持配置，点连接即通。

> **排障提示**：如果管理网页转圈打不开或首次验收提示证书/端口未就绪，通常是因为云厂商默认拦截了入站端口，前往云控制台防火墙 / 安全组放行 **80/TCP、8443/TCP、443/TCP 与 443/UDP** 后重试即可。

---

## 开源基石致敬

安装、升级及节点控制的归属校验、失败恢复和兼容规则由内置 HMAC 存证门禁自动执行；旧节点的现有连接继续保留；无法确认服务归属时，在线修改会被拒绝，需要先核实归属。

本项目建立在以下卓越的开源技术之上：
* [sing-box](https://github.com/SagerNet/sing-box) - 下一代通用代理核心引擎
* [Caddy](https://github.com/caddyserver/caddy) - 现代化自动证书管理与反向代理网关
* [Shadowrocket](https://apps.apple.com/app/shadowrocket/id932747118) / [FlClash](https://github.com/chen08209/FlClash) / [Clash Meta (mihomo)](https://github.com/MetaCubeX/mihomo) - 客户端标准生态

---

## 免责声明

本项目为开源私有网络管理与自动化部署工具，仅供个人合规网络管理与技术研究。使用者自备服务器并遵守当地法律法规。本项目不提供、不托管、不中转任何网络代理服务，不对任何使用者行为承担连带法律责任。
