<!-- release-notes-v1.4.9 -->

## v1.4.9

### Relay 会话平滑切换

- Relay ticket 刷新时，新 SessionID 先进入 pending 状态，旧会话继续承载流量。
- 所有存活 relay 链路 ACK 后才切换；最长等待 10 秒，未 ACK 链路单独重连。
- 配合服务端保留旧 relay session，避免每 45 分钟刷新时短暂断流。

### 成员列表与公网访问

- 成员视角显示 `.snet` 域名时增加行高和留白，域名缩进对齐设备名称。
- 成员行中间的“本设备”/直连/离线标识恢复绝对居中。
- 无目标映射的设备不再显示橙色“已允许公网访问”提示。

### 默认协调服务器

- 新客户端初始化预置 `https://snet.uizhi.eu.org:8090`。
- 旧配置首次加载迁移一次；用户主动清空后不会在重启时回填。
- 自托管用户仍可覆盖为自己的 Cell。

### 其他

- Android VPN MTU 调整为 1200，改善移动 IPv6 路径兼容性。

### 兼容性

- 与 `shared/v1.4.9`、`server/v1.4.9` 配套。
- 稳定版同步更新 `latest` 镜像，并构建 Android、Windows、macOS、Linux 与玩客云资产。
