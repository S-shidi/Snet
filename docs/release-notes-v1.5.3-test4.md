<!-- release-notes-v1.5.3-test4 -->

## v1.5.3-test4

### 玩客云 OpenWrt 入站防火墙放行

- OpenWrt 固件启动并激活 Snet 网络时，自动写入受限 fw4 入站规则并加载：
  - 仅匹配 `iifname "tun*"`、来源为当前网络虚拟网段、目标为本机虚拟 IP。
  - 放行 TCP `22/80/443`（SSH 与 Snet Web 控制台）。
  - 放行 UDP `19433`（Snet 客户端“测试”使用的探针端口）。
  - 放行 ICMP echo-request（虚拟 IP ping）。
- 规则写入 `/usr/share/nftables.d/chain-pre/input/10-snet-input.nft`，重启、fw4 重载后仍生效；网络停用/移除时自动清理，不做全接口 `input ACCEPT`。
- 仅修改 `snetd` 运行时行为，保持原有 overlay 文件白名单，支持从旧版玩客云 Web 控制台直接在线升级。

### 兼容性

- 不修改共享协议，兼容现有服务端 `server/v1.5.3-test3` 与其他客户端。
- 本测试版不更新 stable 通道；玩客云在线升级包为 `Snet-v1.5.3-test4-wankecloud-overlay.tar.gz`。
