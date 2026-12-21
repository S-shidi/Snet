# v1.5.6

### 目标路由与域名 DNS 修复

- Windows 目标路由改为仅写入 `store=active`，并清理升级前遗留的持久路由，避免 `netsh` 持久记录污染本地局域网冲突判断。
- 修复 Windows 路由表解析把 `Persistent Routes` 区段的 Metric 当作接口地址的问题；真实物理局域网冲突检测保持不变。
- 精确域名目标路由新增 DNS 接管：Windows 使用精确 FQDN NRPT 规则；开启“包含子域名”后继续匹配根域及所有子级域名。
- 目标设备子域名 DNS 转发在 UDP 失败或超时时回退 TCP，并限制重复超时日志；目标 DNS 监听状态纳入路由出口健康检查，监听失败时明确标记错误原因。
- 动态子域名解析前缀不再混入根域名周期上报，避免触发地址数量上限或向全网广播大量动态前缀。

### 玩客云 OpenWrt 目标出口

- 目标端 DNS 监听在标准 53 端口被占用时自动回退到内部端口 `15353`，并通过 scoped `prerouting` DNAT 把来自 Snet 子网的 UDP/TCP 53 转发到内部端口；成员端仍使用标准 `目标IP:53`。
- 补齐 Snet 子网内到目标虚拟 IP 的 53/udp、53/tcp 入站放行，以及目标路由 DNS 监听就绪前保持 pending/error 的健康状态。
- 在 `/usr/share/nftables.d/chain-pre/forward/20-snet-route-egress.nft` 自动创建仅放行 `tun*` 到当前 WAN 的 fw4 forward include；路由出口表全部移除后自动清理并重载 fw4。
- 出口 forward 链在放行已解析/委派前缀后增加按本网络子网限定的 `tun* -> WAN` drop 兜底，防止接口级放行扩大出口范围。

### 普通 Linux / NAS 与 Docker 宿主机目标出口

- 普通 Linux 服务器、NAS 作为目标路由出口网关时优先使用 nftables；内核不支持 nftables 时自动回退到 iptables/ip6tables 后端，继续提供前缀级放行、IPv4/IPv6 MASQUERADE、TCP MSS clamp 与 DNS 端口重定向。
- 非 OpenWrt Linux 目标增加统一主机防火墙协调：
  - 自动向宿主机所有启用的 nftables forward/input 基础链注入按 Snet 子网限定的放行规则；
  - 自动同时管理 nft 与 legacy 两种 iptables 后端，覆盖 ufw、firewalld、Docker `FORWARD` / `DOCKER-USER` 以及 NAS 自定义 iptables 规则；
  - Docker 客户端容器使用 host 网络与 `NET_ADMIN` 即可自动配置宿主机 ufw/firewalld/Docker 防火墙，无需挂载宿主机防火墙配置；
  - 主机防火墙或 Docker 重载后定时校验并恢复规则；最后一个目标网络移除时清理所有受管规则和链；
  - 所有主机放行规则按当前目标网络子网限定，未启用目标出口的网络流量不会因此绕过宿主机防火墙。
- 新增 iptables 后端所需的 `iproute2` 到 Docker 客户端镜像；IPv6 目标启用时同步检查并开启 IPv6 转发。
- `/ctl/status` 增加 `routeEgressSupported` 字段，用于标识当前主机是否具备目标出口能力。

### 配套与升级

- 配套发布：`shared/v1.5.6`、客户端 `v1.5.6`、服务端 `server/v1.5.6`。
- 发布资产：Windows 安装包/Setup ZIP/便携包、macOS DMG、Android APK、客户端 Linux/macOS binaries、玩客云 overlay 与完整 burn 镜像及校验文件。
- Docker 镜像：`snet-client:v1.5.6`、`snet-snetserv:v1.5.6`、`snet-relay:v1.5.6`、`snet-edge:v1.5.6`、`snet-admin-server:v1.5.6`（GHCR 与 ACR，同步 `latest`）。
- 本版本兼容玩客云 OpenWrt fw4 目标端；WankeCloud 与 Windows 成员端无需额外操作，玩客云在线升级保留 `/etc/snet` 设备身份与网络配置。
- 2026-12-21 同版本替换玩客云线刷固件：首次启动默认启用 NTP，修复无 RTC 设备时钟停留在构建时间导致 TLS 证书校验失败；版本号保持 `v1.5.6`。
