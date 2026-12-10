<!-- release-notes-v1.4.2-test1 -->

## v1.4.2-test1

### 套餐级中继HUB路由开关

- 网络套餐新增 `allowHubRoute`：是否允许中继HUB作为子网路由目标。
- 默认套餐初始关闭，管理台可编辑；新建套餐默认关闭；legacy 与升级前套餐迁移为允许。
- 子网路由弹窗在不允许时隐藏中继HUB的新增目标，已有中继HUB路由仍展示/可删除；服务端强制校验。

### 命名统一

- 用户可见的 “WireGuard HUB” / “官方 Hub” 统一为 “中继HUB”。

### 兼容性

- 与 `shared/v1.4.2-test1`、`server/v1.4.2-test1` 配套。
- `allowHubRoute` 为增量字段；旧服务端缺失该字段时客户端按允许处理。
