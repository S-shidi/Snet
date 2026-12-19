# v1.5.6-test4

### 玩客云目标路由转发放行修复

- 修复 OpenWrt 目标端完成 DNS 接管后，成员到目标域名解析 IP 的实际 TCP/HTTP 流量仍被 fw4 `forward` 链丢弃的问题。
- 路由出口表存在时，在 `/usr/share/nftables.d/chain-pre/forward/20-snet-route-egress.nft` 自动创建持久 fw4 转发 include，仅放行 `tun*` 到当前 WAN 的流量；路由出口表全部移除后自动清理该 include 并重载 fw4。
- `snet_egress_<hash>` 的 `forward` 链在放行已解析/已委派前缀之后，增加按本网络子网限定的 `tun* -> WAN` drop 兜底，防止 fw4 的接口放行扩大出口范围；其他本机网络和 LAN 转发不受影响。
- 保持 53→15353 的目标端 DNS 重定向与内部监听逻辑；本版本重点补齐 `tun* -> WAN` 转发路径。
- 新增 fw4 forward include 规则生成、出口表检测和 scoped drop 规则测试。
- 本测试版提供玩客云（S805 / armv7）overlay 测试升级包；成员端继续使用 `v1.5.6-test2` Windows 测试包。
