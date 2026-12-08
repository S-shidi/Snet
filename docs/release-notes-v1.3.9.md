<!-- release-notes-v1.3.9 -->

## v1.3.9

### 网络套餐与管理台

- 每个 SnetServ 可独立配置网络套餐，限制路由数、加入设备数、公网访问数和每月中继流量。
- 升级后新建网络使用 `default` 套餐（路由 2 / 设备 10 / 公网 1 / 中继 1 GiB/月，均可调整）；升级前的存量网络自动回填 `legacy`（不限）。
- 中继按 UTC 自然月统计每个网络的 DATA 流量；达到套餐上限后硬性停止继续转发，snetserv 通过内部 `GET /usage` 拉取并持久化用量。
- 管理台新增套餐列表与编辑、网络所属套餐展示和切换；网络/设备/服务器列表支持筛选、分页和固定表头。
- 管理台改为左侧菜单布局，新增总览、服务器状态、待审批和资源概览；服务器操作收纳到「更多」。
- 新增「安全」页：修改管理员密码和账户名（需当前密码）；管理员账户名持久化保存。
- 设备列表新增按网络筛选，网络列表新增创建者与创建时间。

### 子网路由

- 委派路由支持 `100.64.0.0/10`（RFC 6598 CGNAT）共享地址段，前缀范围 `/8`–`/32`。
- 公网路由仍只接受单个 `/32` 出口 IP；`0.0.0.0/0` 全局出口不在本版本范围内。
- 服务端、共享 Web 校验与管理台删除接口保持同一套 CGNAT 规则。

### 兼容性

- shared 协议新增 `NetworkPlan`、`PlanUsage`、管理套餐请求和 `Network.PlanID`，旧客户端不受影响。
- 与 `shared/v1.3.9`、`server/v1.3.9` 配套。
- 服务端使用 bbolt，新增 `plans`、`planusage` bucket，升级自动迁移。

### 资产

- Android `versionCode` 升至 26，`versionName` 1.3.9；macOS、Windows、Linux、Android、玩客云固件与 `snet-client:v1.3.9` 容器镜像。
- 服务端 `snet-snetserv`、`snet-admin-server`、`snet-relay`、`snet-edge` 镜像由 `server/v1.3.9` 构建。
