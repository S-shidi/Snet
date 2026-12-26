# v1.6.3

### 团队治理

- 新增 owner / admin / member 三级网络角色：owner 可转移所有权、删除网络和任免角色；admin 可管理成员审批、踢出普通成员、网络设置、目标路由、公网访问和审计，但不能转让/删除网络或任免角色；member 保持普通成员权限。
- 客户端成员列表支持设置管理员角色，并按角色隐藏无权限操作；管理员可进入网络管理视图。
- 新增网络审计日志：owner/admin 可在客户端查看最近操作、按条件查询并导出 CSV / JSONL；服务端默认保留 90 天 / 20000 条，可通过 `SNET_AUDIT_RETENTION_DAYS`、`SNET_AUDIT_MAX_ENTRIES` 调整。
- 审计覆盖登录/加入/审批/拒绝、踢出、角色变更、设置与路由变更、公网访问、套餐、管理员操作、备份恢复等；日志不记录密码、token 或私钥。
- 新增在线备份与管理台备份下载：`GET /internal/admin/backup`、`/admin/servers/{sid}/backup`；备份包包含 `snet.db`、`hub.db` 与 SHA-256 元数据。
- 新增命令行备份/恢复：`snetserv -db ... -backup <file>`、`snetserv -db ... -restore <file>`；恢复前校验包格式与校验和并保留 `.pre-restore-<unix>`。
- 管理台登录支持可选 TOTP：配置 `SNET_ADMIN_TOTP_SECRET` 或 `-admin-totp-secret` 后，登录需要 6 位验证码；`snetserv` 与 `admin-server` 均可启用。
- 配套共享协议新增审计事件与管理台登录 TOTP 字段。

### 配套与升级

- 配套版本：`shared/v1.6.3`、客户端 `v1.6.3`、服务端 `server/v1.6.3`。
- 客户端发布：Android APK、macOS DMG、Windows 安装包/Setup ZIP/便携包、Linux/macOS 二进制、玩客云 overlay 与校验文件。
- Docker 镜像：`snet-client:v1.6.3`（GHCR 与 ACR，同步 `latest`）。
- 服务端镜像：`snet-snetserv:v1.6.3`、`snet-relay:v1.6.3`、`snet-edge:v1.6.3`、`snet-admin-server:v1.6.3`（GHCR 与 ACR，同步 `latest`）。
- 旧客户端仍可使用；审计/角色/备份能力通过新客户端、管理台或 API 使用。

<!-- release-notes-v1.6.3 -->
