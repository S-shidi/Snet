<!-- release-notes-v1.5.3-test3 -->

## v1.5.3-test3

### Relay 票自动续期与自愈

- Relay 票定时刷新不再依赖设备本地墙钟：最长 30 分钟刷新一次，避免设备时间偏差把续票推迟到 1 小时票过期之后。
- 当 Relay 连接静默、HELLO 10 秒无 ACK 或 pending session 超时时，客户端主动重新请求 `/relay-ticket` 并使用新票重建 Relay 会话；失败重试最低间隔 20 秒。
- 增加 `RELAY_TICKET_REFRESH` 诊断日志，记录 `relay-silent` / `hello-timeout` / `pending-session-timeout` 触发原因。
- 适用于玩客云 OpenWrt 固件：即使旧票过期或系统时钟偏差，也会在发现 HELLO 无 ACK 后自动恢复中继，无需人工重启客户端。

### 兼容性

- 不修改共享协议帧结构，兼容旧版服务端与其他客户端。
- 与 `shared/v1.5.2`、`server/v1.5.3-test3` 配套；测试版镜像不更新 `latest`。
