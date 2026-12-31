<div align="center">

# Snet

[中文](README.md) | [English](README.en.md)

`wireguard` · `p2p` · `nat-traversal` · `self-hosted` · `openwrt` · `android` · `macos` · `windows` · `nas` · `remote-access`

**建立一个独属于你的私人或办公网络，无论你在何处，你的网络始终都在线**

P2P 直连 + 按需中继 · macOS / Windows / Android / NAS / iOS

[官网](https://snet.ink) · [NAS / 远程访问文档](https://snet.ink/help.html) · [使用指南](https://snet.ink/help.html) · [GitHub Releases](https://github.com/S-shidi/Snet/releases)

[![License](https://img.shields.io/badge/License-BSD--3--Clause-blue.svg)](LICENSE)
[![Release](https://img.shields.io/github/v/release/S-shidi/Snet?display_name=tag)](https://github.com/S-shidi/Snet/releases/latest)
[![Tests](https://github.com/S-shidi/Snet/actions/workflows/ci.yml/badge.svg)](https://github.com/S-shidi/Snet/actions/workflows/ci.yml)

[![Download macOS](https://img.shields.io/badge/Download-macOS-000000?style=for-the-badge&logo=apple&logoColor=white)](https://github.com/S-shidi/Snet/releases/latest)
[![Download Windows](https://img.shields.io/badge/Download-Windows-0078D4?style=for-the-badge&logo=windows&logoColor=white)](https://github.com/S-shidi/Snet/releases/latest)
[![Download Android](https://img.shields.io/badge/Download-Android-3DDC84?style=for-the-badge&logo=android&logoColor=white)](https://github.com/S-shidi/Snet/releases/latest)
[![Docker](https://img.shields.io/badge/Docker-NAS%20%2F%20Linux-2496ED?style=for-the-badge&logo=docker&logoColor=white)](deploy-prod/docker-client/README.md)

</div>

<div align="center">
  <img src="docs/assets/web-console.png" alt="Snet 控制台" width="100%" />
  <p><sub>Snet 控制台：网络状态、设备在线情况、直连 / 中继路径、公网地址与子网路由</sub></p>
</div>

## 目录

- [为什么是 Snet](#why-snet)
- [安装客户端](#install)
- [Docker / NAS](#docker-nas)
- [快速开始：部署协调服务端（Cell）](#self-host)
- [硬件固件](#hardware)
- [常见问题（FAQ）](#faq)
- [文档](#docs)

<a id="why-snet"></a>
## 为什么是 Snet

Snet 是一个基于 WireGuard 的自托管私有组网 / VPN 工具：把电脑、NAS、手机、路由器和云主机接入同一张私有局域网，在没有公网 IP 的情况下远程访问家里的 NAS、路由器、Docker 服务、公司内网和家庭实验室。P2P 直连优先，直连失败时按需 Relay v2 中继；客户端内置官方默认协调服务器，也可以一键自建协调服务端（Cell）。

离开公司或家之后，你仍然可以访问公司与家里的网络和服务。Snet 把你的多台设备加入同一个虚拟网络，使用体验接近本地局域网。

- **全平台**：macOS、Windows、Android、Linux / Docker / 群晖 NAS；桌面端支持多网络并行。
- **P2P 优先，按需中继**：LAN、IPv6、NAT 打洞优先；同 LAN 直连失败时自动尝试公网 hairpin，最后回退 Relay v2。
- **路径与地址可见**：成员卡片展示真实公网地址、直连 / 中继状态、NAT 类型和子网路由。
- **成员连通性测试**：在网络详情对任意成员执行「测试」，通过隧道内 UDP 测试包报告响应速度与丢包，不依赖系统 ICMP。
- **文件互传**：在网络内把文件直接通过 WireGuard 隧道发送给其他在线设备；文件内容不经协调服务端，接收方显式接受后传输，支持多文件、SHA-256 校验、进度展示、取消/拒绝与可配置保存目录，详见 [`docs/FILE-TRANSFER.md`](docs/FILE-TRANSFER.md)。
- **标准 WireGuard 接入**：一键生成 `.conf` 和二维码，手机、软路由、任何标准 WireGuard 客户端都能直接导入。
- **`.snet` 域名**：启用后按 `<设备名>.<子域>.snet` 解析网络成员；macOS 写入系统 split-DNS resolver，Linux 优先使用 `resolvectl`，无 systemd-resolved 时自动启用内置本地拆分 DNS 代理，避免影响普通域名解析。
- **中继HUB / 原生网关**：无需改造现有 LAN，通过中继HUB或委派路由访问内网网段；网络创建者可在「网络详情 → 更多 → 中继HUB」启用或关闭中继HUB，关闭会移除 Hub 节点并停用依赖它的公网访问。
- **创建权限可控**：自建协调服务器可在管理后台设置开放创建、验证码限制或完全禁止；客户端创建时会自动读取策略并提示验证码。
- **冲突网段强制覆盖**：委派子网与本机局域网重叠时默认跳过；桌面/Linux 可显式“强制”并确认覆盖（本地该网段将不可达，覆盖协调/中继地址会被拒绝）。Android 当前为稳定的单网络模式，暂不支持强制覆盖。
- **CGNAT 子网路由**：委派路由支持 `100.64.0.0/10` 共享地址段（运营商 CGNAT），可用于访问处于多层 NAT 后的内网；公网仍只接受单个 `/32` 出口 IP，不提供 `0.0.0.0/0` 全局出口。
- **LAN NAT 本地网关**：Linux / Docker / NAS / macOS 可把本机作为家庭局域网的 NAT 出口；macOS 使用独立 PF anchor，让未安装 Snet 的设备通过网关或静态路由访问网络中的委派子网。
- **内置官方默认协调服务器**：客户端内置官方默认地址，安装后可直接创建网络；自定义地址在创建网络时填写，也可在设置中保存为默认地址或预置 `config.json` 的 `defaultServerUrl`。自托管部署见下方「快速部署协调服务端」。

### 和 Tailscale/ZeroTier 有什么区别？

- 完全自托管，协调服务器、Relay、ingress 全部跑在自己的服务器上
- 不依赖第三方 SaaS
- 支持 OpenWrt 硬件固件（玩客云/NanoPi 一键刷机）
- 客户端内置官方默认服务器，开箱即用

### 典型场景

- **远程办公 / 回家**：在外访问家里 NAS、路由器管理页与公司内网服务。
- **多设备互联**：笔记本、台式机、手机、NAS 组成一个随时在线的私有局域网。
- **标准 WireGuard 接入**：iPhone / iPad / 软路由等标准客户端一键导入 `.conf` 或扫码接入。
- **异地组网**：把分布在不同城市、不同 NAT 后的机器拉进同一个网段。
- **小团队办公网络**：自建一套协调服务端，数据与链路都掌握在自己手里。

**什么时候不适合用 Snet？**

- 需要 0.0.0.0/0 全局出口（翻墙）——Snet 明确不提供
- 需要多租户隔离的 SaaS——当前为单 Cell 私有化部署
- 需要流媒体加速或 CDN——Snet 是组网工具，不是加速器

> 本仓库包含客户端与硬件固件。协调服务端（`snetserv`）、Relay（`relay`）与公网 ingress（`snet-edge`）为独立服务端组件，其职责与端口见下文；管理台 `admin-server` 为私有组件，不在本说明内。

## 架构一览

![SNET 架构](docs/assets/snet-architecture.png)

客户端（`snetd` + Web 控制台 + `snetctl`）默认连接内置官方协调服务器，也可在创建网络时指定自建 Cell；服务端核心为 `snetserv` + `relay`，可选 `snet-edge`，一个 Cell 即可独立运行、备份、升级与故障隔离。

```text
客户端 ──443/80──► snet-edge (Caddy ingress) ──► snetserv:8090
客户端 ──8090/tcp─► snetserv（协调 API / TLS）
客户端 ──8091/udp─► snetserv（公网 IP 探测）
客户端 ──8092/udp─► relay（Relay v2）
WireGuard App ──51821/udp─► snetserv（内嵌 Hub, snet-hub0）
```

| 组件 | 镜像 | 职责 | 端口 |
|---|---|---|---|
| `snetserv` | `ghcr.io/s-shidi/snet-snetserv:vX.Y.Z` | 协调 API、设备 / 网络 / IP 分配、成员与公钥、子网路由；内嵌 Hub | `8090/tcp`、`8091/udp`、`51821/udp`、内部 `8096/tcp` |
| `relay` | `ghcr.io/s-shidi/snet-relay:vX.Y.Z` | Relay v2 中继数据面，直连 / 打洞失败时回退 | `8092/udp`；指标与健康检查 `8094/tcp`（仅本机） |
| `snet-edge` | `ghcr.io/s-shidi/snet-edge:vX.Y.Z` | 可选组件，负责 80/443 入口与 TLS 证书自动签发；已有外部 Caddy/Nginx 时可跳过。Go 内嵌 Caddy，与 `snetserv` 共享网络命名空间 | `80/tcp`、`443/tcp` |

<a id="install"></a>
## 安装客户端

> 如果你使用自建协调服务器，请先完成下方「快速部署协调服务端」，再回来安装客户端。

- **macOS（Apple Silicon / Intel，macOS 12+）**：从 [Latest Release](https://github.com/S-shidi/Snet/releases/latest) 下载通用 `.dmg`。
- **Windows**：从 [Latest Release](https://github.com/S-shidi/Snet/releases/latest) 下载 `Snet-v*-win-Setup.zip`，解压后运行安装程序。
- **Android**：从 [Latest Release](https://github.com/S-shidi/Snet/releases/latest) 下载 APK。
- **NAS / Linux**：[Docker 客户端部署](deploy-prod/docker-client/README.md)。

客户端首次启动后打开 Web 控制台，阅读并同意《用户使用与隐私协议》、设置管理密码，然后创建或加入网络。创建网络时默认使用内置官方协调服务器；使用自建服务端时，在创建网络弹窗中填写 `https://snet.example.com:8090`，也可在「设置 → 协调服务器」保存为默认地址或预置 `config.json` 的 `defaultServerUrl`。在「设置 → 更新」中可检查最新版本并一键升级（macOS 自动挂载 `.dmg` 替换应用并重启，Windows 静默运行 NSIS 安装器并重启，Android 自动下载 `.apk` 并调起系统安装器，玩客云固件下载 overlay 后替换 `snetd`/`snetctl` 与 Web 资源并重启 procd 服务，必要时可手动上传升级包并填写 SHA-256；Docker / Linux Web 端仍展示宿主机 `docker compose pull && docker compose up -d` 一键复制命令）。

### 命令行（snetctl）

`snetctl` 随二进制发行包和固件提供，可在没有 Web 控制台时管理本机 daemon。高级用户可通过 `snetctl hub register` 为设备获取 Hub 连接信息，详见 [`docs/SNETCTL.md`](docs/SNETCTL.md)。

<a id="docker-nas"></a>
## Docker / NAS

```bash
mkdir -p /opt/snet
cd /opt/snet
curl -fLO https://raw.githubusercontent.com/S-shidi/Snet/master/deploy-prod/docker-client/compose.yaml
docker compose up -d
```

默认镜像（GHCR）：

```text
ghcr.io/s-shidi/snet-client:latest
```

也可选阿里云 ACR 镜像（公开拉取，tag 与 GHCR 完全一致，国内访问更稳）：

```text
ACR_REGISTRY/snet-client:latest
```

在 `compose.yaml` 中改 `image:`，或设置 `SNET_IMAGE` 即可切换，例如：

```bash
export SNET_IMAGE=ACR_REGISTRY/snet-client:v1.6.6
```

镜像 tag 统一为 `vX.Y.Z`（与 Git tag 相同，带 `v` 前缀），`latest` 跟随最新稳定版。生产环境建议固定版本，例如 `ghcr.io/s-shidi/snet-client:v1.6.6` 或阿里云同 tag 地址。自 `v1.2.4` 起不再提供无 `v` 前缀的镜像 tag，旧 compose 里的 `snet-client:1.2.3` 需改为 `snet-client:v1.6.6`。

Web 控制台：

```text
http://<主机IP>:8081
```

完整说明见 [`deploy-prod/docker-client/README.md`](deploy-prod/docker-client/README.md)。

<a id="self-host"></a>
## 快速开始：部署协调服务端（Cell）

Snet 的协调服务端以 Docker 运行，核心为 `snetserv` + `relay`，另有可选的 `snet-edge`（见上方架构与端口表）；管理台 `admin-server` 为私有组件，不在本说明内。

- **snetserv**：签发邀请与成员令牌、分配虚拟 IP、维护成员在线状态与子网路由；直接使用 `-tls-cert` / `-tls-key` 提供 HTTPS，无需额外反向代理。内嵌 Hub 在内核 WireGuard 上创建 `snet-hub0` 并监听 `51821/udp`，标准 WireGuard 客户端可直接接入。
- **relay**：多个 relay 可共用一组密钥组成中继池；同一 Cell 的 `snetserv` 与 `relay` 必须使用一致的密钥，指标端口不对公网开放。
- **snet-edge（可选）**：把发往本 Cell 域名的 `80/443` 请求交给协调服务，负责入口与证书；已有外部 Caddy / nginx 时可跳过。
- 一个可独立运行、备份、升级与故障隔离的单元称为一个 **Cell**：`snetserv` + `relay`，通常再配可选的 `snet-edge`。同一主机可运行多个 Cell，但 Compose 项目名、容器名、端口、数据目录与密钥必须互不相同。
- 镜像版本与客户端保持一致，使用 `vX.Y.Z`；`latest` 跟随最新稳定版。

**前置条件**：Linux + Docker Compose v2、内核 `wireguard` 模块（`modprobe wireguard`）、公网域名 A 记录指向本机；放行 `443/tcp`、`80/tcp`、`8090/tcp`、`8091/udp`、`8092/udp`、`51821/udp`（`8094/tcp` 与 `8096/tcp` 不暴露公网）。

**一键部署（推荐，只需提供域名）**：

```bash
git clone https://github.com/S-shidi/Snet.git
cd Snet
sudo ./deploy-prod/server/install-cell.sh \
  --domain snet.example.com \
  --email you@example.com
```

普通用户只需要提供域名和邮箱。脚本自动完成：探测公网 IP；拉取 `snet-{snetserv,relay,edge}` 镜像（默认 GHCR、`latest`；可加 `--registry ACR_REGISTRY` 改用阿里云 ACR 镜像）；创建 `/opt/stacks/snet/{compose.yaml,.env,data}`；生成密钥和创建验证码；自动推导 API/Hub/Relay/证书路径；校验 Compose 后启动；证书缺失时自动签发并安装续期 hook。

> 已有外部 Caddy / Nginx 时可跳过 `snet-edge`：编辑生成的 `compose.yaml`，删除 `edge` 服务以及 `server` 服务里的 `80:80` / `443:443` 端口映射，执行 `docker compose up -d server relay`，再由外部代理把域名转发到 `127.0.0.1:8090`（`snetserv` 自带 TLS）。

`.env` 默认只保留域名、名称、密钥和创建策略；端口、URL、Hub、证书路径、ingress/限流全部走默认值。需要固定版本时加 `--version v1.6.0`。

常用选项：`--name`（默认 `snet`）、`--version`、`--email`、`--registry`（镜像源前缀，默认 `ghcr.io/s-shidi`，可选阿里云 `ACR_REGISTRY`）、`--public-create`、`--create-code`、`--no-start`、`--force`。完整说明见 [协调服务端部署](docs/server-deployment.md)。

**验证部署**：

```bash
docker compose -p snet ps
curl -fsS https://snet.example.com:8090/healthz        # 协调 API
curl -fsS http://127.0.0.1:8094/healthz                # relay（仅本机）
docker exec snet-server sh -c 'wg show snet-hub0'      # 内嵌 Hub
```

手动部署（Compose + `.env`）、TLS 与续期、同机多 Cell、备份升级回滚与故障排查见 [协调服务端部署](docs/server-deployment.md)。

<a id="hardware"></a>
## 硬件固件

OpenWrt 固件构建在 [`scripts/hardware/`](scripts/hardware/README.md)：

```bash
bash scripts/hardware/build-firmware.sh --list
bash scripts/hardware/build-firmware.sh --device NanoPi-R5C
bash scripts/hardware/build-firmware.sh --all
```

支持玩客云 S805、NanoPi R5C 等设备；玩客云固件构建后通过 USB 线刷工具刷入，NanoPi R5C 写入 SD/eMMC，详见 [`docs/HARDWARE.md`](docs/HARDWARE.md)。

固件会注入 `snetd`、`snetctl`、共享 Web UI、procd 服务以及预置域名 `snet.lan`（插上网线，在浏览器输入 `http://snet.lan` 即可访问 SNET 控制台；如果 `snet.lan` 无法访问，请检查你的主路由器 DNS 设置，或手动使用设备 IP 访问）。

## 从源码构建

要求 Go 1.26、Node.js 20。

```bash
go test ./...
go build ./cmd/client/...
./scripts/build-web.sh
./scripts/build-client-release.sh
```

构建产物在 `dist/`。

Android：

```bash
./scripts/build-android-web.sh
```

macOS / Windows 的完整打包流程见 [`docs/MAC-DEV-NOTES.md`](docs/MAC-DEV-NOTES.md) 和 `.github/workflows/`。

<a id="faq"></a>
## 常见问题（FAQ）

### Snet 和 Tailscale / ZeroTier 有什么区别？

Snet 基于 WireGuard，强调自托管、P2P 直连优先和按需中继。协调服务器、Relay、公网入口可以部署在自己的服务器上；也内置官方默认协调服务器，安装后能直接创建网络。支持标准 WireGuard 配置导入、OpenWrt / 玩客云固件和子网路由，详见 [多设备异地互联方案](https://snet.ink/solutions/multi-site.html)。

### 没有公网 IP，怎么访问家里的 NAS？

在 NAS 或家用常开设备（Linux / NAS / OpenWrt / 玩客云）上运行 Snet 客户端并加入网络，远程的电脑或手机也加入同一网络，然后通过虚拟 IP 或**子网路由**访问 NAS 和家里局域网。使用官方默认协调服务器时不需要公网 IP；完整步骤见 [使用指南](https://snet.ink/help.html)、[Docker 客户端 / NAS](deploy-prod/docker-client/README.md) 和 [网络排障](docs/NETWORK-TROUBLESHOOTING.md)。

### 玩客云怎么刷 Snet？

下载对应版本的玩客云 S805 固件，用 Amlogic USB Burning Tool 线刷入 eMMC；首次启动后浏览器打开 `http://snet.lan`，用邀请链接加入网络。刷机前校验 SHA256，并确认镜像匹配硬件批次，详见 [硬件固件与刷机](docs/HARDWARE.md)。

### Snet 开源吗？服务端可以自建吗？

客户端、共享 Web UI、桌面/移动应用、Docker/NAS 客户端与固件使用 BSD-3-Clause。服务端（`snetserv`、`relay`、`snet-edge`）与管理台是独立组件，自建部署与商业授权条款见 Snet-Server 仓库的 `LICENSE` / `COMMERCIAL.md`，以仓库说明为准。

### 公网访问怎么配置？

需要 owner/admin 权限，并先启用中继 HUB；在网络的「公网访问」里为目标设备添加域名、协议、端口映射，目标设备允许后由 `snet-edge` 自动申请证书并启用 HTTPS。使用官方默认服务器时按界面提示把域名 CNAME 到协调服务器公网域名；自建 Cell 时把 A/AAAA 记录指向服务器公网 IP。详见 [使用指南](https://snet.ink/help.html#public)。

### 支持 iPhone / iPad 吗？

支持通过标准 WireGuard 客户端接入：启用中继 HUB 后生成 `.conf` 或二维码导入即可；目前没有原生 iOS / iPadOS App。Android 使用官方 App（当前单网络模式），macOS / Windows / Linux 桌面端支持多网络并行。

### 哪些场景不适合 Snet？

不提供 `0.0.0.0/0` 全局出口，不适合翻墙、流媒体加速或 CDN；当前是单 Cell 私有化部署，不面向多租户 SaaS；大型企业所需的 SSO、SIEM、EDR 等治理能力不在当前定位内。

<a id="docs"></a>
## 文档

- [客户端部署入口](deploy-prod/README-client.md)
- [Docker 客户端 / NAS](deploy-prod/docker-client/README.md)
- [二进制 + systemd 客户端](deploy-prod/manual-client/README.md)
- [协调服务端部署（Cell）](docs/server-deployment.md)
- [snetctl 命令行](docs/SNETCTL.md)
- [硬件固件构建与刷机](docs/HARDWARE.md)
- [硬件固件构建框架](scripts/hardware/README.md)
- [文件互传](docs/FILE-TRANSFER.md)
- [网络排障](docs/NETWORK-TROUBLESHOOTING.md)
- [在线状态逻辑](docs/ONLINE-STATUS-LOGIC.md)
- [文档索引](docs/README.md)

## 安全

不要在 issue、PR 或聊天中粘贴真实 `.env`、私钥、token、二维码或导出的 WireGuard 配置。安全报告请使用 GitHub Security Advisories，见 [`SECURITY.md`](SECURITY.md)。

## 许可证

客户端组件使用 BSD 3-Clause。服务端（`snetserv`、`relay`、`snet-edge`）与管理台为独立私有组件，不在本仓库中，不适用本仓库的 BSD 许可证。如需商业使用或私有化部署，见 [`COMMERCIAL.md`](COMMERCIAL.md)。

## Android 屏幕共享（测试版）

Android 发起、成员在线观看的屏幕共享说明与隐私边界见 [`docs/SCREEN-SHARING.md`](docs/SCREEN-SHARING.md)。
