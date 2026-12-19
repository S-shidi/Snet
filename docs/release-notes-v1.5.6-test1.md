# v1.5.6-test1

### Windows 目标路由冲突修复

- 修复 Windows `netsh add route` 默认写入持久路由的问题：Snet 的隧道路由与目标路由改为仅写入 `store=active`，删除时同时清理旧的 `store=persistent` 记录。
- 修复 Windows 本地路由表解析误把 `Persistent Routes` 区段的 Metric 列当作接口地址、进而把 Snet 自己的目标路由识别成本地物理局域网的问题。
- 启动时清理 `snet-*` 接口遗留的 PersistentStore 路由，避免升级前版本留下的路由继续污染本地冲突判断。
- 目标路由在本地不存在真实重叠物理子网时保持生效，不再反复在“生效/冲突”之间切换；真实物理局域网冲突检测保持不变。
- 本测试版仅提供 Windows 测试安装包；服务端与共享协议保持 `v1.5.5`。
