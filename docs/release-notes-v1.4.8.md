<!-- release-notes-v1.4.8 -->

## v1.4.8

### LAN NAT：WankeCloud / OpenWrt

- 在 Linux / Docker / NAS 之外，新增 WankeCloud / OpenWrt 支持。
- 复用现有 `iptables-nft` 规则：LAN 入接口标记、目标路由转发、源地址 NAT。
- 自动写入 `/etc/nftables.d/90-snet-lan-nat.nft`，并在 `/etc/config/firewall` 注册 fw4 include，放行 LAN 与 `tun*` 的转发。
- 启用/关闭 LAN NAT 时 reload fw4；关闭后清理 include 和 iptables 链。
- 玩客云 LAN 接口 `br-lan` 已纳入自动检测。
- macOS、Windows、Android 仍暂不支持。

### 使用提示

- 仍需要在家庭路由器或设备上把目标网段路由到本机。
- 启用 LAN NAT 会 reload 一次防火墙，期间已有连接可能短暂重连。
