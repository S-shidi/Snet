# v1.5.4-test1

### 目标路由：域名/网址出口、IPv6 与官方 HUB 目标

- 「子网路由」统一更名为「目标路由」。
- 目标路由支持 `IP/网段` 与 `域名/网址`；域名/网址自动提取主机名，不按 URL 路径分流。
- 域名由目标出口设备解析 A/AAAA：
  - IPv4 展开为 `/32`，IPv6 展开为 `/128`；
  - 按地址族展示 `active / unavailable / error / pending`；
  - 成员端自动安装路由，并可在本机单独关闭某条目标路由。
- 出口网关仅转发/NAT 已委派目标和域名解析前缀，支持 IPv4 MASQUERADE 与 IPv6 NAT66/MASQUERADE，带 TCP MSS clamp 和回程放行；不提供 `0.0.0.0/0` 或 `::/0`。
- 官方中继 HUB 支持作为目标路由网关：
  - 服务端为 HUB 解析域名并上报目标路由解析结果；
  - 内置 Hub 对目标为 HUB 的前缀走主机出口和 NAT，不再错误回注 `snet-hub0`；
  - Hub 接口增加虚拟 IPv6 网段回程路由，支持 AAAA 出口（需容器/宿主具备可用 IPv6 上游）；
  - 默认套餐允许官方 HUB 作为目标路由网关，管理端仍可按套餐关闭。
- 管理端套餐页、表头、条数和 HUB 选项文案统一为「目标路由」。
- 所有成员端路由支持补全：Windows、macOS、Linux、Android、Web 宿主和 OpenWrt。
- 服务端新增 `PUT /api/v1/networks/{nid}/route-egress`，并兼容旧路由字段；新增域名解析、IPv6、HUB 出口与套餐迁移测试。

### 说明

- 与 shared `v1.5.4-test1`、服务端 `server/v1.5.4-test1` 配套；取代 `v1.6.0-test1` / `v1.6.0-test2` 测试版本命名。
- 纯浏览器仅提供管理界面，不能充当出口网关；Web 宿主需运行 `snetd` 且具备 nft/网络权限。
- 域名解析以目标设备（或官方 HUB 所在服务端）结果为准；成员端 DNS 若解析出不同 IP，可能无法命中目标路由前缀。
