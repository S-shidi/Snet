# 协调服务端一键部署（Cell）

本目录提供公开的 Cell 一键部署脚本与模板，便于任何用户在自己的 Linux 主机上
部署一套 Snet 协调服务端（`snetserv` + `relay` + `snet-edge`）。

> 管理台 `admin-server` 为私有组件，不在本目录范围内。

## 前置条件

- Linux + Docker Engine + Docker Compose v2。
- 容器需要 `NET_ADMIN`；主机内核启用 `wireguard` 模块（`modprobe wireguard`）。
- 一个真实域名，A 记录指向本机公网 IPv4。
- 公网放行：`443/tcp`、`80/tcp`、`8090/tcp`、`8091/udp`、`8092/udp`、`51821/udp`。
  `8094/tcp` 与 `8096/tcp` 不要暴露公网。

## 一键部署

```bash
git clone https://github.com/S-shidi/Snet.git
cd Snet
sudo ./deploy-prod/server/install-cell.sh --domain snet.example.com --email you@example.com
```

- `--domain`：你的域名（把 `snet.example.com` 替换成真实域名）。
- `--email`：Let's Encrypt 账号邮箱（可选；省略则用无邮箱方式注册）。
- `--registry`：镜像仓库前缀（可选；默认 `ghcr.io/s-shidi`，可用阿里云 ACR `crpi-0ro5v5xbjp4autp9.cn-hangzhou.personal.cr.aliyuncs.com/snet`）。

脚本自动完成：探测公网 IP；拉取镜像（默认 `latest`）；创建
`/opt/stacks/snet/{compose.yaml,.env,data}`；生成密钥和创建验证码；自动推导
API/Hub/Relay/证书路径；校验 Compose 后启动；证书缺失时自动签发并安装续期 hook。

常用选项：`--name`、`--version`、`--email`、`--registry`、`--public-create`、`--create-code`、
`--no-start`、`--force`。完整说明见 [`../../docs/server-deployment.md`](../../docs/server-deployment.md)。

### 可选镜像源（GHCR / 阿里云 ACR）

服务端三镜像同时提供 GHCR（默认）与阿里云 ACR（同 tag，公开可拉取）：

| 组件 | GHCR | 阿里云 ACR |
|---|---|---|
| `snetserv` | `ghcr.io/s-shidi/snet-snetserv:vX.Y.Z` | `crpi-0ro5v5xbjp4autp9.cn-hangzhou.personal.cr.aliyuncs.com/snet/snet-snetserv:vX.Y.Z` |
| `relay` | `ghcr.io/s-shidi/snet-relay:vX.Y.Z` | `crpi-0ro5v5xbjp4autp9.cn-hangzhou.personal.cr.aliyuncs.com/snet/snet-relay:vX.Y.Z` |
| `snet-edge` | `ghcr.io/s-shidi/snet-edge:vX.Y.Z` | `crpi-0ro5v5xbjp4autp9.cn-hangzhou.personal.cr.aliyuncs.com/snet/snet-edge:vX.Y.Z` |

使用阿里云镜像只需在安装时加 `--registry`：

```bash
sudo ./deploy-prod/server/install-cell.sh \
  --domain snet.example.com \
  --email you@example.com \
  --registry crpi-0ro5v5xbjp4autp9.cn-hangzhou.personal.cr.aliyuncs.com/snet
```

手动部署时在 `.env` 设置 `SNET_REGISTRY=crpi-0ro5v5xbjp4autp9.cn-hangzhou.personal.cr.aliyuncs.com/snet` 即可；不设置时保持 GHCR 默认。

## 手动部署（可选）

推荐先用脚本生成配置，再按需修改：

```bash
sudo ./deploy-prod/server/install-cell.sh --domain snet.example.com --no-start
sudoedit /opt/stacks/snet/.env
cd /opt/stacks/snet
sudo docker compose -p snet --env-file .env -f compose.yaml config
sudo docker compose -p snet --env-file .env -f compose.yaml up -d
```

`.env` 最少只需要：

```dotenv
SNET_DOMAIN=snet.example.com
SNET_CELL_NAME=snet
SNET_RELAY_SECRET=<openssl rand -hex 32>
SNET_EDGE_TOKEN=<openssl rand -hex 32>
# 接管理台时才需要：
SNET_INTERNAL_ADMIN_TOKEN=<openssl rand -hex 32>
SNET_PUBLIC_CREATE=code
SNET_PUBLIC_CREATE_CODE=<你的验证码>
```

其他端口、URL、Hub、证书路径、限流均有默认值，见 `.env.example` 底部“高级”注释。

## 安全

- 不要把 `.env`、密钥、令牌、TLS/WireGuard 私钥提交到仓库或公开渠道。
- `.env` 保持 `0600`；`8094/tcp`、`8096/tcp` 不暴露公网；每个 Cell 使用独立密钥。