<!-- release-notes-v1.3.0 -->

## v1.3.0

### 客户端

- 新增**公网访问**（反向代理）操作界面（仅网络创建者）：
  - 选择网络内设备、填写端口与域名，保存后由服务端 Caddy 边缘生效。
  - 域名由 Caddy 自动申请 HTTPS 证书；支持 HTTP/HTTPS 上游。
  - 设备可自行开启/关闭“允许公网访问”；未开启的设备不会被暴露。
  - 显示映射状态（等待生效 / 已生效 / 失败）与错误原因。
- 成员可只读查看自己的公网访问授权开关；网络创建者集中管理映射。
- Android `versionCode` 升至 17。

### 服务端（`server/v1.3.0`）

- 新增 `ingress_routes` / 设备公网访问授权、owner API、设备授权 API、审计。
- 新增 `snet-edge` 边车：Go 内嵌 Caddy，与 Hub 共享网络命名空间，监听 80/443，通过 Hub WireGuard 访问设备 SNET IP:port。
- 支持 on-demand TLS + HTTP-01；Caddy Admin API 仅本机；证书落盘。
- 边缘通过 `X-Edge-Token` 拉取启用路由并回报状态。
- 新增 `snet-edge:v1.3.0` 镜像（ACR + GHCR）。

### 产物

- 客户端 `v1.3.0`：Android、macOS、Windows、玩客云固件、容器镜像。
- 服务端 `server/v1.3.0`：`snet-snetserv`、`snet-admin-server`、`snet-relay`、`snet-edge` 镜像与二进制包。
