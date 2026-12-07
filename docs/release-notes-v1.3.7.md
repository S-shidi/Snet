<!-- release-notes-v1.3.7 -->

## v1.3.7

### 客户端

- 子网路由支持单个私有 IP、私有 `/8–/32` 网段，以及单个公网 `/32` 出口 IP。
- 公网 `/32` 路由经目标节点访问，目标节点沿用设备级 `allow_relay` 开关；不新增逐路由授权。
- 子网路由校验与虚拟网段校验分离；拒绝重叠 CIDR、非法/保留地址，以及包含协调服务器或中继字面 IP 的路由。
- 路由状态改为读取时按目标节点能力派生，不再持久化 `pending/active`，减少状态漂移。
- 移除“强制覆盖本地 LAN 冲突”：冲突网段现在直接跳过并提示，不再修改本机物理路由。
- 修复强制路由导致客户端路由反复重建/重启、恢复困难的问题；删除网关 pin 和强制路由安装逻辑。
- 修复路由安装失败后不再重试的问题；失败会在下一轮继续安装。
- 修复公网 `/32` 在 macOS 使用 net route 的问题，改用 host route。
- 修复 WireGuard 生成客户端作为网关时，其委派 CIDR 在合并到 Hub 时被丢弃的问题。
- 修复 Web 适配器缺少 `setRoutes` 导致的 `TypeError: k.setRoutes is not a function`。
- 补丁重建：恢复 Web 适配器缺失的 `setNodeIP`、`setRelayOptions`、`renameDevice`、`renameNodeDevice`，修复修改节点 IP、重命名设备和中继开关报 `TypeError`。
- 修复强制/旧 LaunchDaemon 造成的 macOS 服务重启循环；安装脚本会清理旧 `snetd`/`vnetd` 并校验 ctl token 与版本。
- 设备名称现在在启动和成员同步后重新上报所有网络；设置页与成员列表“本设备”名称保持一致。
- Android `versionCode` 升至 24，`versionName` 1.3.7。

### 服务端（`server/v1.3.7`）

- 委派路由支持私有单 IP/`/8–/32` 和公网 `/32`；拒绝公网 CIDR、IPv6、重叠网段、保留地址及包含协调/中继字面 IP 的路由。
- 路由状态改为读取时按目标节点 `allow_relay` 能力派生，不再持久化或由心跳改写信道。
- 邀请链接使用已耗尽、过期或锁定中的配对码时不再返回死链接：owner 侧触发重新生成，管理员邀请接口自动轮换。
- 管理台网络列表不再展示不可用的配对码。

### 资产

- Android、macOS、Windows、Linux 二进制、玩客云固件与 `snet-client:v1.3.7` 容器镜像。
- 服务端 `server/v1.3.7`：`snet-snetserv`、`snet-admin-server`、`snet-relay`、`snet-edge` 镜像与二进制包。
- 与 `shared/v1.3.7`、`server/v1.3.7` 配套。
