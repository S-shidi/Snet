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

脚本自动完成：探测公网 IP；从 GHCR 拉取 `snet-{snetserv,relay,edge}` 镜像
（默认 `latest`，可用 `--version v1.3.2` 固定版本）；创建
`/opt/stacks/snet/{compose.yaml,.env,data}`；随机生成密钥（`.env` 权限 `0600`，
不打印）；校验 Compose 后拉取并启动；证书缺失时自动用 certbot standalone 签发
（要求域名已解析、`80/tcp` 空闲）并安装续期 deploy hook；结束打印关键信息。

常用选项：`--name`、`--version`、`--email`、`--snet-port`、`--probe-port`、
`--relay-port`、`--internal-bind-ip`、`--cert`、`--key`、`--no-pull`、
`--no-start`、`--force`。完整说明见 [`../../docs/server-deployment.md`](../../docs/server-deployment.md)。

## 手动部署

不使用脚本时，可复制本目录的模板自行部署：

```bash
sudo mkdir -p /opt/stacks/snet/data
cd /opt/stacks/snet
sudo install -m 644 /path/to/Snet/deploy-prod/server/compose.yaml .
sudo install -m 644 /path/to/Snet/deploy-prod/server/.env.example .env
sudo chmod 600 .env
# 编辑 .env：镜像 tag、域名、证书路径、三个随机密钥（openssl rand -hex 32）
sudo docker compose -p snet --env-file .env -f compose.yaml config
sudo docker compose -p snet --env-file .env -f compose.yaml pull
sudo docker compose -p snet --env-file .env -f compose.yaml up -d
```

## 安全

- 不要把 `.env`、密钥、令牌、TLS/WireGuard 私钥提交到仓库或公开渠道。
- `.env` 保持 `0600`；`8094/tcp`、`8096/tcp` 不暴露公网；每个 Cell 使用独立密钥。