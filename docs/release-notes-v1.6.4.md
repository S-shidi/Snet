# v1.6.4

### 邀请链接与协调服务地址修复

- 修复协调服务地址（域名或端口）变更后，已有网络仍使用旧 `snetServUrl` 的问题：服务端启动时会把网络记录迁移到当前 `SNETSERV_PUBLIC_URL`，管理台邀请弹窗与新生成邀请链接随之使用新地址。
- 客户端同步设备网络时采用服务端返回的规范协调服务地址，并迁移对应 recovery token 映射、清理旧地址的拨号 IP 固定项；服务端迁移后现有客户端会自动收敛到新地址。
- 旧邀请链接内部仍携带生成时的旧地址；如旧地址停用或需要更新已分享链接，请在管理台重置邀请链接。

### Android 加入网络与本地代理修复

- Android 支持 `snet://join` 深链：冷启动和已运行状态都会自动打开加入网络弹窗、预填邀请码并提交。
- 修复慢请求下本地 ctl 写超时导致代理误返回 `HTTP 502` 的问题：ctl 写超时延长至 45 秒，代理错误统一返回 JSON 并记录日志，前端补充 502 友好提示。

### 发布流程

- 稳定版发布继续使用 Draft Release + `Finalize stable release` 校验全平台资产后再发布并同步稳定下载源；预发布标签不会覆盖稳定版 `latest` 镜像或稳定下载清单。

### 配套与升级

- 配套版本：`shared/v1.6.4`、客户端 `v1.6.4`、服务端 `server/v1.6.4`。
- 客户端发布：Android APK、macOS DMG、Windows 安装包/Setup ZIP/便携包、Linux/macOS 二进制、玩客云 overlay 与校验文件。
- Docker 镜像：`snet-client:v1.6.4`（GHCR 与 ACR，同步 `latest`）。
- 服务端镜像：`snet-snetserv:v1.6.4`、`snet-relay:v1.6.4`、`snet-edge:v1.6.4`、`snet-admin-server:v1.6.4`（GHCR 与 ACR，同步 `latest`）。
- 部署服务端时请确认 `SNETSERV_PUBLIC_URL` 已设为当前对外协调地址；重启后在日志中确认 `migrated SnetServURL` 记录。

<!-- release-notes-v1.6.4 -->
