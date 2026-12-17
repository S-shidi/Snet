# v1.6.0-test1

### 目标路由：域名/网址出口

- 「子网路由」模块更名为「目标路由」，支持两种目标类型：
  - IP / 网段：保留原有私网、公网 IP/网段委派；
  - 域名 / 网址：自动提取规范化主机名（忽略协议、端口、路径和查询参数），只按域名解析出的 IP 路由。
- 域名规则由目标出口设备使用本机办公网 DNS 解析 A/AAAA，校验为公网 global unicast 后上报：
  - IPv4 展开为 `/32` 路由；
  - IPv6 展开为 `/128` 路由；
  - 每个地址族单独展示 `active / unavailable / error / pending` 状态。
- 网络所有者可在目标路由弹窗配置域名出口；所有连接该网络的成员端自动安装目标设备确认的路由，并可按现有目标路由开关在本机停用单条规则。
- 目标设备开启「目标路由出口网关」后，使用独立 nftables 表仅放行/转发/伪装已委派目标和域名解析前缀：
  - IPv4 SNAT/MASQUERADE；
  - IPv6 NAT66/MASQUERADE（存在可用 IPv6 上游时）；
  - TCP MSS/PMTU clamp；
  - 回程 `ESTABLISHED,RELATED` 放行；
  - 不提供 `0.0.0.0/0` 或 `::/0` 全局出口。
- 支持范围：
  - 出口设备：玩客云 OpenWrt fw4/nft 与运行 Linux `snetd` 的 Web/Docker/NAS 宿主（需 root/NET_ADMIN 与 nft）；
  - 成员端路由：Windows、macOS、Linux、Android 及 Web 宿主；纯浏览器仅提供管理界面；
  - 所有成员端同时支持 IPv4 与 IPv6 目标前缀，Android VpnService 自动重建地址与路由。
- 服务端新增 `PUT /api/v1/networks/{nid}/route-egress` 目标节点上报接口；域名规则在目标设备确认前保持待确认状态。
- 安全边界：
  - 域名解析结果必须在目标设备确认；
  - 拒绝私网、CGNAT、ULA/链路本地和文档示例地址；
  - 禁止域名规则与已有静态路由或其他域名解析前缀冲突。

### 说明

- 需要 shared `v1.6.0-test1`、客户端 `v1.6.0-test1`、服务端 `server/v1.6.0-test1` 配套。
- 纯浏览器页面不能充当出口网关；Web 宿主指运行 `snetd` 的 Linux/Docker/NAS 主机。
- 首期域名出口以目标设备解析结果为准；成员端 DNS 若与目标设备不同，可能无法命中路由前缀，测试时请使用同一公网解析结果。
