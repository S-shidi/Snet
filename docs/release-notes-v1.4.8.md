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
- 玩客云可从「设置 → 关于与更新」下载本版本 overlay 完成升级。

### 兼容性

- 与 `shared/v1.4.8` 配套；服务端无需升级，兼容 `server/v1.4.6`。

### 资产

- Android `versionCode` 31，`versionName` 1.4.8；macOS、Windows、Linux、Android、玩客云固件与 `snet-client:v1.4.8` 镜像。
- 玩客云发布 `burn.img.xz`、`overlay.tar.gz` 和固件 SHA256。
