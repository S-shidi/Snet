# v1.5.6-test3

### 玩客云目标域名路由 DNS 端口冲突修复

- 修复玩客云 OpenWrt 上 dnsmasq 占用 `tun` 地址 `10.10.x.x:53` 时，Snet 目标端域名 DNS 监听无法绑定、域名路由被标记为错误并从目标路由卡片消失的问题。
- 目标端 DNS 监听优先使用标准 53 端口；检测到 `EADDRINUSE` 时自动改用内部端口 `15353`，日志明确记录端口切换。
- 目标端 nftables 出口表新增 scoped `prerouting` DNAT 规则，只把来自 Snet 子网、访问目标虚拟 IP 的 UDP/TCP 53 转发到内部端口；成员端和旧客户端仍使用标准 `目标IP:53`，`forwardDNSQuery` 保持兼容。
- Snet nftables 输入链、OpenWrt fw4 输入 include、firewalld/ufw 同步放行内部端口，控制面继续仅对本网络子网和本节点虚拟 IP 放行。
- 目标路由在 DNS 监听尚未就绪时保持 pending/error 并给出明确原因，不再先上报 active；监听就绪后自动恢复 active 并重新出现在目标路由卡片。
- 路由出口规则签名包含 DNS 监听端口和重定向状态，监听端口变化会自动重装 nft 规则；动态解析新增前缀时同样保留当前重定向规则。
- 新增端口占用回退、nft 重定向规则、OpenWrt 输入规则和监听就绪健康检查测试。
- 本测试版提供玩客云（S805 / armv7）overlay 测试升级包；成员端可使用已发布的 `v1.5.6-test2` Windows 测试包。
