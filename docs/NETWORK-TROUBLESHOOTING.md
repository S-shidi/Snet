# 网络排障笔记

本文记录 Relay v2 与 P2P 直连在实际网络环境中的已知陷阱，以及 `PathManager` 必须保持的行为约束。

## 网关 SNAT 导致 P2P 打洞包被丢弃

### 现象

- 对端（例如 `SDNAS`）的 `DIRECT_PROBE` 已成功穿过双方 NAT，抓包可在本机 `directConn` 端口看到。
- 但 `PathManager` 不回 `DIRECT_PROBE_ACK`，`peerDirect` 长期停留在 `relay` / `probing`，`recvDrops` 持续增长。
- 抓包中的源地址不是对端公网 IP，而是本机网关的 LAN 地址，例如：

```text
192.168.1.1:4405 -> 192.168.1.11:38704 typ=12(DIRECT_PROBE)
```

### 根因

部分路由器在入站 DNAT 转发时同时执行 LAN 口 Masquerade（SNAT）：

- 源 IP 被改写为网关 LAN IP（如 `192.168.1.1`）；
- 源端口通常原样保留（如 `4405`）。

`matchCandidateLocked` 若严格要求入站源 IP 等于对端 `public` 候选的 IP，就会把合法打洞包判为未知源并丢弃。此前的 `hintIP` 兜底也只在 IP 匹配时生效，无法覆盖网关改写。

### 修复约束

`matchCandidateLocked` 必须兼容网关改写，满足以下全部条件时可将该帧认定为 `public` 路径：

1. 候选类型是 `public`；
2. 源端口与候选端口一致；
3. 入站源 IP 属于本机直连网段（即本机网关所在 LAN）；
4. 该对端没有可用的 LAN 候选（避免把真正的同 LAN 流量误判为公网）。

不要把该逻辑放宽为“任意本机网段源地址都接受”：仅当端口一致且没有 LAN 候选时才接受，避免伪造/串流。

### 验证

- `sdserver` 日志应出现：

```text
path <nid>: DIRECT_PROBE established peer=<id> addr=192.168.1.1:<port> kind=public
```

- `/ctl/status` 的 `relayPath.peerDirect[<id>]` 应从 `relay` 变为 `direct`；
- `recvDrops` 不再因打洞包持续增长；
- 直连延迟应显著低于公网中继（实测从约 588 ms 降至约 6 ms）。

## selfPublicIP 残留导致 Cone NAT 被误判为 symmetric

### 现象

- NAT 映射端口长期稳定（例如始终为 `39.180.139.217:4405`），但 `/ctl/status` 与协调服务端都显示 `natType: "symmetric"`。
- `peerDirect` 中该节点始终无法升级直连。

### 根因

Relay v2 模式下 `probeLoop` 会跳过公网 IP 探测，`d.selfPub` / `NetworkCfg.PublicIP` 可能仍是上一次 PPPoE 拨号或旧网络环境下的公网 IP。

`noteDirectMapping` 先比较 `selfPublicIP` 与 relay 观测到的映射 IP；两者不一致时直接判定 `symmetric`，使后续“端口稳定 = cone”的判断永远无法执行。

### 修复约束

- Relay v2 模式下必须动态刷新本机观测公网 IP：
  - 优先使用协调服务端返回的 `Self.PublicIPv4`；
  - 缺失时使用 `PathManager.MappedPublicIP()`（relay 对 direct socket 的注册回显）；
  - 观测值写入 `d.selfPub[nid]` 并持久化到 `NetworkCfg.PublicIP`。
- `noteDirectMapping` 在连续两次映射完全一致时应判定 `cone` 并同步更新 `selfPublicIP`；
- 空的 `selfPublicIP` 不得覆盖已知观测值。

### 无全局 IPv6 时不要盲目发 IPv6 探测

没有全局 IPv6 地址的主机不应创建 `directConn6`，也不应把 `ipv6` 候选加入探测轮转；否则会持续产生 `sendDrops`，并挤占 IPv4 打洞窗口。`PathManager` 只有在存在全局 IPv6 时才应启用 IPv6 候选。

## CGNAT 共享地址段委派路由

委派子网除 `10/8`、`172.16/12`、`192.168/16` 外，还接受 RFC 6598 的
`100.64.0.0/10`（运营商级 NAT / CGNAT）。这表示目标节点所在的 CGNAT 内网可以被
委派给其他成员访问，而不是让本机直接使用 CGNAT 地址出网。

- 仅在“网络详情 → 子网路由”中作为目标网段使用，前缀范围 `/8`–`/32`。
- `100.64.0.0/10` 之外、但仍在 `100.0.0.0/8` 的地址不属于 CGNAT，仍按公网处理，只接受 `/32`。
- 公网出口仍只接受单个 `/32`；`0.0.0.0/0` 全局出口暂不支持。
- 与本地局域网冲突时沿用现有规则：默认跳过，桌面/Linux 可强制覆盖；覆盖协调服务器或中继地址会被拒绝。

## 目标路由出口（Linux / NAS / Docker）

普通 Linux 服务器、NAS 与 Docker 宿主作为目标路由出口时：

- 优先使用独立 `snet_egress_<hash>` nftables 表；内核不支持 nftables 时自动切换为按网络创建 `SNETE_<hash>_*` iptables/ip6tables 链，仍只放行/伪装已委派和动态解析的前缀。
- 主机存在 ufw、firewalld、Docker `FORWARD` / `DOCKER-USER` 或原生 nftables forward-drop 时，客户端会自动把按目标子网限定的 `tun* ↔ WAN` 规则插入对应链；Docker 容器通过 host 网络与 `NET_ADMIN` 直接管理宿主机内核规则，不需要额外挂载防火墙配置。
- 防火墙或 Docker 重载后规则会自动恢复；关闭目标出口或移除最后一个目标网络时自动清理。若所有可用规则栈都无法识别或写入失败，路由报告会显示错误原因。
- 旧 NAS（仅 legacy iptables、内核不支持 nftables）使用 iptables 后端，不再要求 nftables 内核能力。

## 本地 LAN NAT

Linux / Docker / NAS / macOS 客户端可在网络详情「更多 → LAN NAT」中，把本机作为家庭局域网的出口网关。macOS 使用 PF，Linux / OpenWrt 使用 iptables/fw4。

- 从本机 LAN 接口进入的流量会被标记并 NAT 成本机的 Snet 地址，再转发到该网络已生效的委派路由。
- 按接口标记，因此同一个 LAN 接口上的多个 IP 网段都会覆盖，不需要配置源网段。
- 包含私有、CGNAT 和公网 `/32` 委派路由。
- 远端网关 B 不需要额外配置，继续使用现有的 Snet 网段 NAT。
- 仍需要在家庭路由器或设备上添加目标网段路由；例如 `192.168.1.0/24 via 10.7.86.11`。
- 只建议添加目标网段路由，不建议把设备默认网关直接改成本机。
- 关闭 LAN NAT 或退出网络后，客户端会清理自己的 iptables 链和 fw4 include。
- WankeCloud / OpenWrt 固件使用 `iptables-nft`，LAN 接口通常为 `br-lan`；启用时会写入 `/etc/nftables.d/90-snet-lan-nat.nft` 并注册 fw4 include，随后 reload fw4。
- macOS 使用独立 PF anchor `com.apple/snet-lan`，不覆盖 relay gateway 的 `com.apple/snet` anchor；仅处理 IPv4 私有/CGNAT 网段，teardown 只清理自己的规则，不关闭系统 PF。局域网设备可将网关指向 Mac 的 LAN IP，路由流量仅限该网络已生效的委派路由，不提供互联网全局出口。


### 成员同步与恢复

- 客户端启动会把所有保存了恢复令牌的协调服务器纳入同步，不会因为本机还有另一个服务器的网络就跳过。
- 服务端只对客户端本地缺失的网络签发新的节点 token；本地已有的网络保持原 token，避免网络抖动时误伤在线节点。
- 设备网络列表请求失败时不会删除本地网络；只有成功取得该设备的权威网络列表且其中确实没有该网络时才会清理本地记录。
- 轮询遇到 401/404 不再直接删除网络，而是触发成员同步后再判断。

## 中继HUB 开关

网络创建者可在「网络详情 → 更多 → 中继HUB」启用或关闭官方中继。Hub 是协调服务端创建的官方节点，不出现在成员列表中；公网访问和 WireGuard 出口依赖它。

- 启用：客户端调用 `POST /api/v1/networks/<nid>/hub`，服务端创建或复用官方 Hub 节点并设置 `useHubNode`。
- 关闭：客户端先读取 `GET /api/v1/networks/<nid>` 的 `hubNodeId`，再通过 `DELETE /api/v1/networks/<nid>/members/<hubNodeId>` 移除 Hub；服务端同时清除 `useHubNode` 并把依赖它的公网访问标记为不可用。
- Web 控制台通过本地守护进程的 `POST /ctl/hub`（`{nid, enabled}`）完成上述操作；Android、macOS、Windows 等独立前端未暴露该开关。

## 相关代码

- `internal/client/pathmanager.go`
  - `matchCandidateLocked`
  - `noteDirectMapping` / `MappedPublicIP`
  - `maintainDirect`
- `internal/client/daemon.go`
  - Relay v2 轮询中的 `selfIP` 刷新与 `NetworkCfg.PublicIP` 持久化
- `internal/client/daemon_test.go`
  - `TestSyncNetworksOnlyRemovesOnConfirmed404`
- `internal/client/pathmanager_test.go`
  - `TestPathManagerAcceptsGatewayMasqueradedPublicProbe`
  - `TestPathManagerStaleSelfPublicIPRecoversCone`

## 成员连通性测试

网络详情里的「测试」按钮由客户端守护进程执行，不使用系统 `ping`：

- 每个在线网络会在其虚拟 IP 的 UDP `19433` 端口启动一个回显监听器；
- 发起端从本机虚拟 IP 向目标成员发送 5 个探测包（间隔 90ms），按回复计算平均 RTT 与丢包率；
- 若对端是旧版本没有回显监听器，则自动回退到一次短时 ICMP 测试；
- 因此容器内没有 `CAP_NET_RAW`、或系统防火墙拦截 ICMP 时，只要两端都是当前版本，测试仍可正常返回结果。

## `.snet` 域名无法解析

### 现象

- 网络详情已开启 `.snet` 并显示成员域名，但浏览器或 `nslookup` 访问 `<设备名>.<子域>.snet` 失败。
- 成员直连/中继正常，改用虚拟 IP 访问正常。

### 排查与实现约束

- 域名格式必须是 `<dnsName>.<dnsDomain>`（例如 `sd-box.sd.snet`），不能只写设备名或子域。
- 服务端 Hub DNS 监听 `53/udp`，权威解析本网络 `.snet` 域名；需要网络开启中继 HUB 与 `.snet`。
- 客户端根据网络配置中的 `dnsDomain` / `dnsIp` 应用客户端拆分 DNS：
  - macOS 写入 `/etc/resolver/<dnsDomain>`，更新后刷新系统 DNS 缓存；
  - Windows 写入带 `Snet - ` 前缀的 NRPT 规则；
  - Android 在 VPN 建立/配置变化时重建 TUN 并设置 Hub DNS 与搜索域；
  - Linux 优先使用 `resolvectl`。当系统没有可用的 `systemd-resolved`（例如容器或精简 Debian）时，`snetd` 在 `127.0.0.153:53` 启动本地拆分 DNS 代理，只把匹配的 `.snet`/后缀域名转发给对应 Hub 或目标节点，其余域名转发原 `/etc/resolv.conf` 中的上游 DNS；退出时恢复原 `/etc/resolv.conf`。
- Docker 客户端修改的是容器内 `/etc/resolv.conf`。若在 Docker 宿主机浏览器直接访问 `.snet`，宿主机需使用可用的拆分 DNS（systemd-resolved 或自行将 DNS 指向共享主机网络命名空间内的 `127.0.0.153`）；其他成员设备不受影响。

### 快速验证

```bash
nslookup sd-box.sd.snet 10.88.88.254
```

返回 `10.88.88.1`（A）与 `fd00:a:58:58::1`（AAAA）即 Hub DNS 正常；若指定服务器正常而默认查询失败，问题在客户端系统 DNS 配置。
