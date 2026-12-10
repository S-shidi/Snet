<!-- release-notes-v1.4.3 -->

## v1.4.3

### 套餐与中继HUB

- 网络套餐新增 `allowHubRoute`：控制是否允许中继HUB作为子网路由目标。
- 默认套餐初始关闭，管理台可编辑；legacy 与升级前自定义套餐迁移为允许；关闭后保留已有中继HUB路由，仅阻止新增。
- 用户可见的 “WireGuard HUB” / “官方 Hub” 统一为 “中继HUB”。
- 套餐详情新增“中继HUB路由”权限；指标改为竖向单列，权限名称使用亮色显示。

### 稳定性

- 内置中继HUB 增加容器出口 MASQUERADE，修复 HomeNET 委派公网地址无法回程的问题。

### 兼容性

- 与 `shared/v1.4.3`、`server/v1.4.3` 配套。
- 旧服务端缺少 `allowHubRoute` 时客户端按允许展示。
