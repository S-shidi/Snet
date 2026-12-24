# 协调服务端部署（Cell）

本文说明如何在 Linux 主机上用 Docker Compose 部署一套 Snet 协调服务端（下称 **Cell**）。
管理台 `admin-server` 为私有组件，不在本文范围。

> 本文只使用示例域名 `snet.example.com` 与示例公网 IP `203.0.113.10`，请替换为你自己的值。
> 不要把真实的密钥、令牌、证书私钥或 WireGuard 私钥提交到仓库或粘贴到公开渠道。

> 客户端默认预置官方协调服务器 `https://snet.uizhi.eu.org:8090`。自托管时在客户端
> 「设置 → 协调服务器」改为 `https://snet.example.com:8090`（替换为你的实际域名），
> 创建网络时会自动带入该地址；清空后会要求每次手动填写。

## 快速部署（一键脚本，推荐）

本仓库自带一键部署脚本 `deploy-prod/server/install-cell.sh`，任何用户 clone 本仓库即可使用：

```bash
git clone https://github.com/S-shidi/Snet.git
cd Snet
sudo ./deploy-prod/server/install-cell.sh --domain snet.example.com --email you@example.com
```

脚本自动完成：探测公网 IP；拉取 `snet-{snetserv,relay,edge}` 镜像（默认 GHCR、
`latest`；可用 `--version v1.6.0` 固定；可加 `--registry crpi-0ro5v5xbjp4autp9.cn-hangzhou.personal.cr.aliyuncs.com/snet`
切换阿里云 ACR 镜像）；创建 `/opt/stacks/snet/{compose.yaml,.env,data}`；
随机生成 `SNET_RELAY_SECRET`、`SNET_INTERNAL_ADMIN_TOKEN`、`SNET_EDGE_TOKEN`（`.env`
权限 `0600`，不打印密钥）；校验 Compose 后拉取并启动；**证书缺失时自动用 certbot
standalone 签发**（要求域名 A 记录已指向本机、`80/tcp` 空闲）并安装续期 deploy hook；
结束打印关键信息与后续步骤。

不使用脚本时，可按下方「手动部署」用本仓库的 `deploy-prod/server/compose.yaml` 与
`.env.example` 自行部署。

## 组件与拓扑

| 组件 | 镜像 | 职责 | 端口 |
|---|---|---|---|
| `snetserv` | `ghcr.io/s-shidi/snet-snetserv:vX.Y.Z` | 协调 API、设备/网络/IP 分配、成员与公钥、子网路由；内嵌 Hub | `8090/tcp`、`8091/udp`、`51821/udp`、内部 `8096/tcp` |
| `relay` | `ghcr.io/s-shidi/snet-relay:vX.Y.Z` | Relay v2 中继数据面，直连/打洞失败时回退 | `8092/udp`；指标 `8094/tcp`（仅本机） |
| `snet-edge` | `ghcr.io/s-shidi/snet-edge:vX.Y.Z` | Go 内嵌 Caddy 的公网 ingress（80/443、TLS 入口） | `80/tcp`、`443/tcp` |

> 镜像同时提供 GHCR（默认）与阿里云 ACR 两个可选源，tag 完全一致且公开可拉取：
> `crpi-0ro5v5xbjp4autp9.cn-hangzhou.personal.cr.aliyuncs.com/snet/snet-{snetserv,relay,edge}:vX.Y.Z`。
> 安装时加 `--registry crpi-0ro5v5xbjp4autp9.cn-hangzhou.personal.cr.aliyuncs.com/snet`，或在
> `.env` 设置 `SNET_REGISTRY=crpi-0ro5v5xbjp4autp9.cn-hangzhou.personal.cr.aliyuncs.com/snet` 即可切换。

```text
客户端 ──443/80──► snet-edge (Caddy) ──► snetserv:8090
客户端 ──8090/tcp─► snetserv（协调 API / TLS）
客户端 ──8091/udp─► snetserv（公网 IP 探测）
客户端 ──8092/udp─► relay（Relay v2）
WireGuard App ──51821/udp─► snetserv（内嵌 Hub, snet-hub0）
管理台（私有）──► snetserv:8096（内部 RPC，仅管理网/loopback）
```

- 一个可独立运行、备份、升级与故障隔离的单元称为一个 **Cell**：`snetserv` + `relay` + `snet-edge`。
- 同一台主机可运行多个 Cell，但 Compose 项目名、容器名、端口、数据目录与密钥必须互不相同。

## 前置条件

- Linux + Docker Engine + Docker Compose v2。
- 容器需要 `NET_ADMIN`；主机内核需启用 `wireguard` 模块（`modprobe wireguard`）。
- 公网域名 A 记录指向本机公网 IPv4，例如 `snet.example.com -> 203.0.113.10`。
- TLS 证书（推荐 Let's Encrypt），默认路径：
  - `/etc/letsencrypt/live/snet.example.com/fullchain.pem`
  - `/etc/letsencrypt/live/snet.example.com/privkey.pem`
- 防火墙放行：`443/tcp`、`80/tcp`、`8090/tcp`、`8091/udp`、`8092/udp`、`51821/udp`、`3478/tcp+udp`、`5349/tcp`、`49160-49200/udp`（TURN）。
  `8094/tcp` 与 `8096/tcp` **不要暴露公网**。
- `snet-edge` 需要独占 `80/tcp` 与 `443/tcp`：如果宿主机已有 nginx/面板/反向代理占用，先备份并停止禁用；不能释放时只能用 `compose-relay-only.yaml` 部署不含 edge 的 Cell。
- 公网 IP 为 EIP/NAT（网卡只有内网 IP）时，`install-cell.sh` 会自动检测并写入 `SNET_TURN_LISTEN_IP` / `SNET_TURN_EXTERNAL_IP`；无法自动探测公网 IP 时显式传 `--public-ip <IPv4>`。

## 手动部署（可选）

推荐不要手写整份配置，先让脚本生成，再按需修改：

```bash
sudo ./deploy-prod/server/install-cell.sh --domain snet.example.com --no-start
sudoedit /opt/stacks/snet/.env
cd /opt/stacks/snet
sudo docker compose -p snet --env-file .env -f compose.yaml config
sudo docker compose -p snet --env-file .env -f compose.yaml up -d
```

最小 `.env` 只需要：

```dotenv
SNET_DOMAIN=snet.example.com
SNET_CELL_NAME=snet
SNET_RELAY_SECRET=<openssl rand -hex 32>
SNET_EDGE_TOKEN=<openssl rand -hex 32>
# 仅接入私有管理台时需要；普通单机可留空
SNET_INTERNAL_ADMIN_TOKEN=<openssl rand -hex 32>
SNET_PUBLIC_CREATE=code
SNET_PUBLIC_CREATE_CODE=<你的验证码>
```

- 端口、对外 URL、Hub、Relay、TLS 证书路径都会由 Compose 按域名推导。
- 自定义端口、证书路径、ingress/限流、固定镜像版本等都在 `.env.example` 底部“高级”区。
- `snetserv` 与 `relay` 必须使用同一个 `SNET_RELAY_SECRET`。
- `snetserv` 与 `snet-edge` 必须使用同一个 `SNET_EDGE_TOKEN`。
- `SNET_INTERNAL_ADMIN_TOKEN` 仅用于私有管理台，留空会禁用内部 Admin RPC。

## DNS 与 TLS

证书需同时供 `snetserv` 与内置 TURN 使用，默认路径固定为：

```text
/etc/letsencrypt/live/snet.example.com/fullchain.pem
/etc/letsencrypt/live/snet.example.com/privkey.pem
```

已有证书（例如由 VPS 上的 `acme.sh` 签发并同步）可直接放到该目录，安装脚本会跳过本地 certbot 签发；`install-cell.sh` 也会生成含 `server` 与 `turn` 重启的 renewal hook。

```bash
# 域名 A 记录生效后，用 standalone 方式签发（临时占用 80/tcp）
sudo certbot certonly --standalone --non-interactive --agree-tos -d snet.example.com
```

证书续期后容器不会自动加载新证书，用 deploy hook 先重启 server，再重启 edge 与 turn：

```bash
sudo tee /etc/letsencrypt/renewal-hooks/deploy/snet-cell.sh >/dev/null <<'EOF'
#!/bin/sh
case "${RENEWED_LINEAGE:-}" in
  /etc/letsencrypt/live/snet.example.com)
    docker restart snet-server >/dev/null
    docker restart snet-edge snet-turn >/dev/null
    ;;
esac
EOF
sudo chmod 755 /etc/letsencrypt/renewal-hooks/deploy/snet-cell.sh
```

## 启动

```bash
cd /opt/stacks/snet
sudo docker compose -p snet --env-file .env -f compose.yaml config   # 校验
sudo docker compose -p snet --env-file .env -f compose.yaml pull
sudo docker compose -p snet --env-file .env -f compose.yaml up -d
```

Compose 会先启动 `relay` 并通过其健康检查，再启动 `server`；`edge` 与 `server` 共享网络命名空间。

## 验证

```bash
docker compose -p snet ps
curl -fsS https://snet.example.com:8090/healthz
curl -fsS http://127.0.0.1:8094/healthz          # relay
docker exec snet-server sh -c 'wg show snet-hub0'  # 内嵌 Hub
curl -fsS -H "X-Internal-Admin-Token: $TOKEN" \
  http://127.0.0.1:8096/internal/admin/hub/status
```

内部 Hub 正常时返回：

```json
{"mode":"embedded","peers_count":0,"wgReady":true}
```

TURN 验证（公网防火墙需已放行）：

```bash
# 5349 TCP TLS 证书校验
openssl s_client -connect snet.example.com:5349 -servername snet.example.com </dev/null
# 3478 UDP STUN/TURN 需可返回响应；容器日志应显示 relay 内网地址初始化完成
docker logs --tail 30 snet-turn
```

若为 `degraded`，检查内核 `wireguard` 模块、容器 `NET_ADMIN`，以及 `51821/udp` 是否被占用
（`relay` 的基础端口为 `51820`，勿冲突）。`snet-edge` 日志出现连接本机公网域名超时，通常是
云主机 EIP 无回环访问；当前 Compose 已为 `server` 配置域名网络别名，让 edge 经容器网络访问本机 API。

## 同机多 Cell

多个 Cell 使用不同参数，例如第二套：

```text
项目名/容器名：snet2 / snet2-server / snet2-relay / snet2-edge
端口：8097/tcp、8098/udp、8093/udp、8104/tcp（指标）、8109/tcp（内部）、51822/udp（Hub）
目录：/opt/stacks/snet2
```

每个 Cell 使用独立的 `SNET_RELAY_SECRET`、`SNET_INTERNAL_ADMIN_TOKEN`、`SNET_EDGE_TOKEN` 与数据库。

## 备份、升级与回滚

- 数据：`/opt/stacks/snet/data/snet.db`（bbolt）；Hub 身份：`data/hub/hub.db`。
- **备份**：先停 `server` 再复制数据库，避免热拷贝；备份后重新启动。
- **升级**：修改 `compose.yaml`/`.env` 的镜像 tag → `docker compose ... pull` → `up -d`。
- **回滚**：切回上一镜像 tag/digest；必要时恢复数据库备份。
- Relay 密钥轮换：新值写入 `SNET_RELAY_SECRET`，旧值放入 `SNET_RELAY_SECRET_OLD`，等 ticket TTL（1 小时）后清空旧值。

## 安全

- 不要提交 `.env`、密钥、令牌、TLS/WireGuard 私钥。
- `.env` 权限保持 `0600`。
- `8094/tcp` 与 `8096/tcp` 不要暴露公网；内部 RPC 仅绑定 loopback 或管理网，并限制来源 CIDR。
- 每个 Cell 使用独立密钥；不同 Cell 不要复用同一个密钥。
- URL 不是密钥：`SNET_PUBLIC_CREATE=open` 时知道地址即可创建网络。新安装默认“不开放”：
  - `code`：客户端创建时需输入管理员设置的验证码；
  - `disabled`：仅允许管理台创建 managed 网络并分发邀请码。
  `.env` 值只在首次启动时作为种子，之后请在管理后台“服务器 → 创建权限”修改，管理台设置优先。验证码只保存哈希，忘记只能重置。

## 创建网络权限

协调服务器支持三种公共创建策略，可在管理后台按 Cell 修改，立即生效，无需重启：

| 模式 | 行为 |
|---|---|
| `open` | 知道服务器 URL 即可创建网络 |
| `code` | 客户端创建网络前必须输入验证码 |
| `disabled` | 禁止公共创建；仅管理台可创建 managed 网络并分发邀请码 |

- 一键部署默认选择“不开放”：生成验证码并写入 `.env` 的 `SNET_PUBLIC_CREATE_CODE`，首次启动后生效。
- `.env` 只作为首次启动种子；之后以管理后台“服务器 → 创建权限”的设置为准。
- 验证码只保存哈希，管理后台只能重置/轮换，不能查看。
- 新客户端会先读取公开策略：`code` 模式弹出验证码输入框，`disabled` 模式直接提示联系管理员。
- 旧客户端在 `code`/`disabled` 模式下不会弹窗，会收到创建失败；升级客户端后再开放 code 模式。

## 故障排查

- 镜像拉取失败：确认能访问 `ghcr.io` 或阿里云 ACR（`crpi-0ro5v5xbjp4autp9.cn-hangzhou.personal.cr.aliyuncs.com`）；两种公开镜像均无需登录。
- `docker compose config` 报缺少变量：补齐 `.env` 中的必填项。
- `certbot` 申请失败：确认 80/tcp 可从公网访问、域名 A 记录已生效。
- 域名拼写错误或无解析：确认 A 记录指向服务器公网 IP；例如只存在 `servere.example.com` 而实际使用 `server.example.com` 时，客户端无法连接且证书申请失败。
- `80/443` 端口被占用：检查宿主机 nginx/面板/反向代理；完整 Cell 需停止并禁用占用进程，或在安装时改用 `compose-relay-only.yaml`。0 条 ingress 路由时 `snet-edge` 不监听 80/443 属正常，首条公网访问映射创建后才监听。
- 公网 IP 自动探测失败或 `.env` 缺少 `SNET_TURN_IP`：出站 443 可能被代理/透明网关拦截；显式传 `--public-ip <公网IPv4>`，并检查 `SNET_TURN_IP`、`SNET_TURN_LISTEN_IP`、`SNET_TURN_EXTERNAL_IP`。
- TURN 启动失败或客户端无法中继：确认 `3478/tcp+udp`、`5349/tcp`、`49160-49200/udp` 已放行；EIP/NAT 主机确认 `.env` 中 `SNET_TURN_LISTEN_IP` 为内网 IP、`SNET_TURN_EXTERNAL_IP` 为 `公网/内网`。
- 公网 `/healthz` 超时但本机 `127.0.0.1:8090` 正常：检查云防火墙/安全组是否放行 TCP `80,443,8090` 和 UDP `8091,8092,51821`；`8094/8096` 不要对外。
- `snet-edge` 日志反复 `dial tcp <公网IP>:8090: i/o timeout`：云主机 EIP 不可回环；确认使用包含 `server` 域名网络别名的 Compose 模板，或让 edge 通过本机内网访问 API。
- 证书续期后 edge 失联或 TURN 仍用旧证书：确认续期流程先重启 `<name>-server`，再重启 `<name>-edge` 与 `<name>-turn`；edge 与 server 共享网络命名空间，单独重启 server 会导致 edge DNS/API 连接失败。
- 证书复用路径错误：将 `fullchain.pem`、`privkey.pem` 放到 `/etc/letsencrypt/live/<domain>/`；TURN 与默认配置也读取该目录，只修改 `--cert/--key` 不足以让 TURN 加载证书。
- 内嵌 Hub `degraded`：确认内核 WireGuard 可用、容器具备 `NET_ADMIN`、Hub UDP 端口未被占用；重启后加载模块可将 `wireguard` 写入 `/etc/modules-load.d/wireguard.conf`。
- 云主机接入私有管理台：内部 `8096` 不要暴露公网；无 `wg-admin` 时通过管理主机建立 SSH 本地转发隧道访问目标 `127.0.0.1:8096`，并在管理台登记该隧道地址。