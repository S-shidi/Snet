# v1.5.6-test5

### 普通 Linux / NAS 与 Docker 宿主机目标出口支持

- 普通 Linux 服务器、NAS 作为目标路由出口网关时，优先使用 nftables；内核不支持 nftables 时自动回退到 iptables/ip6tables 后端，继续提供前缀级转发放行、IPv4/IPv6 MASQUERADE、TCP MSS clamp、DNS 53/内部端口 DNAT 与输入放行。
- 非 OpenWrt Linux 目标增加统一的主机防火墙协调：
  - 自动向宿主机所有启用的 nftables forward/input 基础链注入按 Snet 子网限定的放行规则；
  - 自动同时管理 nft 与 legacy 两种 iptables 后端，覆盖 ufw、firewalld、Docker `FORWARD` / `DOCKER-USER` 以及 NAS 自定义 iptables 规则；
  - Docker 客户端容器使用 host 网络与 `NET_ADMIN` 即可自动配置宿主机 ufw/firewalld/Docker 防火墙，无需额外挂载宿主机防火墙配置；
  - 主机防火墙或 Docker 重载后定时校验并恢复规则；最后一个目标网络移除时清理所有受管规则和链；
  - 所有主机放行规则按当前目标网络的子网限定，未启用目标出口的网络流量不会因此绕过宿主机防火墙。
- 新增 iptables 后端所需的 `iproute2` 到 Docker 客户端镜像；IPv6 目标启用时同步检查并开启 IPv6 转发。
- `/ctl/status` 增加 `routeEgressSupported` 字段，用于标识当前主机是否具备目标出口能力。
- 本测试版仍兼容玩客云 OpenWrt fw4 目标端；WankeCloud 与 Windows 成员端无需额外操作。
