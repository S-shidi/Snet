# 协调服务端部署（Cell）

本文说明如何在 Linux 主机上用 Docker Compose 部署一套 Snet 协调服务端（下称 **Cell**）。
管理台 `admin-server` 为私有组件，不在本文范围。

> 本文只使用示例域名 `snet.example.com` 与示例公网 IP `203.0.113.10`，请替换为你自己的值。
> 不要把真实的密钥、令牌、证书私钥或 WireGuard 私钥提交到仓库或粘贴到公开渠道。

> 客户端不内置官方默认协调服务器。部署完成后，在客户端「设置 → 协调服务器」填写
> `https://snet.example.com:8090`（替换为你的实际域名），创建网络时会自动带入该地址。

## 快速部署（一键脚本，推荐）

本仓库自带一键部署脚本 `deploy-prod/server/install-cell.sh`，任何用户 clone 本仓库即可使用：

```bash
git clone https://github.com/S-shidi/Snet.git
cd Snet
sudo ./deploy-prod/server/install-cell.sh --domain snet.example.com --email you@example.com
```

脚本自动完成：探测公网 IP；从 GHCR 拉取 `snet-{snetserv,relay,edge}` 镜像（默认
`latest`，可用 `--version v1.3.2` 固定）；创建 `/opt/stacks/snet/{compose.yaml,.env,data}`；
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
- 防火墙放行：`443/tcp`、`80/tcp`、`8090/tcp`、`8091/udp`、`8092/udp`、`51821/udp`。
  `8094/tcp` 与 `8096/tcp` **不要暴露公网**。

## 手动部署

```bash
sudo mkdir -p /opt/stacks/snet/data
cd /opt/stacks/snet
```

创建 `compose.yaml`：

```yaml
name: snet

services:
  relay:
    image: ghcr.io/s-shidi/snet-relay:v1.3.0
    container_name: snet-relay
    restart: unless-stopped
    environment:
      SNET_RELAY_SECRET: ${SNET_RELAY_SECRET:?set SNET_RELAY_SECRET}
      SNET_RELAY_SECRET_OLD: ${SNET_RELAY_SECRET_OLD:-}
    command:
      - "-addr"
      - "0.0.0.0:8092"
      - "-metrics-addr"
      - "0.0.0.0:8094"
      - "-secret"
      - "${SNET_RELAY_SECRET}"
      - "-secret-old"
      - "${SNET_RELAY_SECRET_OLD:-}"
    ports:
      - "8092:8092/udp"
      - "127.0.0.1:8094:8094/tcp"
    healthcheck:
      test: ["CMD-SHELL", "wget -qO- http://127.0.0.1:8094/healthz >/dev/null"]
      interval: 10s
      timeout: 3s
      retries: 5
      start_period: 5s

  server:
    image: ghcr.io/s-shidi/snet-snetserv:v1.3.0
    container_name: snet-server
    restart: unless-stopped
    depends_on:
      relay:
        condition: service_healthy
    cap_add:
      - NET_ADMIN
    environment:
      SNET_RELAY_SECRET: ${SNET_RELAY_SECRET}
      SNET_RELAY_SECRET_OLD: ${SNET_RELAY_SECRET_OLD:-}
      SNET_RELAY_V2_ENDPOINTS: ${SNET_RELAY_V2_ENDPOINTS}
      SNET_INTERNAL_ADMIN_TOKEN: ${SNET_INTERNAL_ADMIN_TOKEN}
      SNET_EDGE_TOKEN: ${SNET_EDGE_TOKEN}
    command:
      - "-addr"
      - "0.0.0.0:8090"
      - "-probe-addr"
      - "0.0.0.0:8091"
      - "-db"
      - "/data/snet.db"
      - "-public-url"
      - "${SNETSERV_PUBLIC_URL}"
      - "-internal-addr"
      - "0.0.0.0:8096"
      - "-internal-token"
      - "${SNET_INTERNAL_ADMIN_TOKEN}"
      - "-internal-allow-cidr"
      - "${SNET_INTERNAL_ADMIN_ALLOW_CIDR:-172.16.0.0/12}"
      - "-edge-token"
      - "${SNET_EDGE_TOKEN}"
      - "-hub-listen"
      - "0.0.0.0:51821"
      - "-hub-interface"
      - "snet-hub0"
      - "-hub-data-dir"
      - "/data/hub"
      - "-hub-endpoint"
      - "${SNET_HUB_ENDPOINT}"
      - "-relay-secret"
      - "${SNET_RELAY_SECRET}"
      - "-relay-secret-old"
      - "${SNET_RELAY_SECRET_OLD:-}"
      - "-relay-v2-endpoints"
      - "${SNET_RELAY_V2_ENDPOINTS}"
      - "-tls-cert"
      - "${TLS_CERT_PATH}"
      - "-tls-key"
      - "${TLS_KEY_PATH}"
    ports:
      - "8090:8090/tcp"
      - "8091:8091/udp"
      - "51821:51821/udp"
      - "127.0.0.1:8096:8096/tcp"
    volumes:
      - /etc/letsencrypt:/etc/letsencrypt:ro
      - ./data:/data

  edge:
    image: ghcr.io/s-shidi/snet-edge:v1.3.0
    container_name: snet-edge
    restart: unless-stopped
    depends_on:
      server:
        condition: service_started
    network_mode: "service:server"
    environment:
      SNET_SERVER_URL: ${SNETSERV_PUBLIC_URL}
      SNET_EDGE_TOKEN: ${SNET_EDGE_TOKEN}
      SNET_EDGE_DATA: /data
    volumes:
      - snet-edge-data:/data

volumes:
  snet-edge-data:
```

> 请把镜像 `v1.3.0` 替换为目标版本；客户端与服务端使用相同的 `vX.Y.Z` 版本号。
> 也可直接使用本仓库 `deploy-prod/server/compose.yaml` 与 `.env.example` 模板。

创建 `.env`（权限 `0600`）：

```dotenv
SNETSERV_PUBLIC_URL=https://snet.example.com:8090
SNET_HUB_ENDPOINT=snet.example.com:51821
SNET_RELAY_V2_ENDPOINTS=snet.example.com:8092
TLS_CERT_PATH=/etc/letsencrypt/live/snet.example.com/fullchain.pem
TLS_KEY_PATH=/etc/letsencrypt/live/snet.example.com/privkey.pem
SNET_INTERNAL_ADMIN_ALLOW_CIDR=172.16.0.0/12

SNET_RELAY_SECRET=<64-hex>
SNET_INTERNAL_ADMIN_TOKEN=<64-hex>
SNET_EDGE_TOKEN=<64-hex>
SNET_RELAY_SECRET_OLD=
```

生成随机密钥（不要打印到终端历史/日志）：

```bash
openssl rand -hex 32   # 分别填入三个 <64-hex> 占位符
chmod 600 .env
```

约束：

- `snetserv` 与 `relay` 必须使用**同一个** `SNET_RELAY_SECRET`。
- `snetserv` 与 `snet-edge` 必须使用**同一个** `SNET_EDGE_TOKEN`。
- `SNET_INTERNAL_ADMIN_TOKEN` 用于内部管理 RPC，需与（私有）管理台配置一致。

## DNS 与 TLS

```bash
# 域名 A 记录生效后，用 standalone 方式签发（临时占用 80/tcp）
sudo certbot certonly --standalone --non-interactive --agree-tos -d snet.example.com
```

证书续期后容器不会自动加载新证书，用 deploy hook 重启 server：

```bash
sudo tee /etc/letsencrypt/renewal-hooks/deploy/snet-cell.sh >/dev/null <<'EOF'
#!/bin/sh
case "${RENEWED_LINEAGE:-}" in
  /etc/letsencrypt/live/snet.example.com) docker restart snet-server >/dev/null ;;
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

若为 `degraded`，检查内核 `wireguard` 模块、容器 `NET_ADMIN`，以及 `51821/udp` 是否被占用
（`relay` 的基础端口为 `51820`，勿冲突）。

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

- 镜像拉取失败：确认能访问 `ghcr.io`，并已在目标主机登录（若镜像未公开）。
- `docker compose config` 报缺少变量：补齐 `.env` 中的必填项。
- `certbot` 申请失败：确认 80/tcp 可从公网访问、域名 A 记录已生效。
- Hub `degraded`：确认内核 WireGuard 可用、容器具备 `NET_ADMIN`、Hub UDP 端口未被占用。