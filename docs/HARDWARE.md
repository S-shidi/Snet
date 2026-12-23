# OpenWrt 硬件固件

Snet 提供 OpenWrt 固件构建与刷机流程，当前支持玩客云 S805、NanoPi R5C 等设备。构建框架位于 [`scripts/hardware/`](../scripts/hardware/README.md)，产物默认输出到 `dist/hardware/<device>/`。

## 支持设备

| 设备 | 架构 | 典型刷机方式 |
|---|---|---|
| 玩客云 / WankeCloud S805 | armv7 | Amlogic USB 线刷工具写入 eMMC |
| NanoPi R5C | arm64 | 写入 SD 卡；按厂商流程写入 eMMC |

固件会注入：

- `snetd`、`snetctl`
- 共享 Web UI（`/www/snet`）
- `/etc/init.d/snetd` procd 服务
- `snet.lan` 本地域名与首次启动初始化脚本

## 构建

依赖：Debian/Ubuntu 或 openEuler/Fedora 的 `patch gawk unzip bzip2 zstd make gcc perl`，以及 `yq` 或 Python 3 + PyYAML。

```bash
# 查看设备矩阵
bash scripts/hardware/build-firmware.sh --list

# 构建单个设备
bash scripts/hardware/build-firmware.sh --device NanoPi-R5C
bash scripts/hardware/build-firmware.sh --device WankeCloud

# 构建全部设备
bash scripts/hardware/build-firmware.sh --all
```

设备定义在 [`scripts/hardware/devices.yaml`](../scripts/hardware/devices.yaml)；可通过 `imagebuilder_url`、`imagebuilder_version`、`extra_packages` 等字段覆盖默认值。

## 刷入设备

### 玩客云 S805

使用 Amlogic USB Burning Tool 载入构建出的线刷镜像，按工具提示进入刷机模式并写入 eMMC。发布版通常提供：

```text
Snet-v<version>-wankecloud-s805.burn.img
Snet-v<version>-wankecloud-s805.burn.img.xz
Snet-v<version>-wankecloud-overlay.tar.gz
SHA256SUMS-firmware-v<version>.txt
```

刷机前校验 SHA256；不要把镜像写入错误的磁盘。

### NanoPi R5C

首次写入 SD 卡（假设卡为 `/dev/sdX`）：

```bash
gzip -dc dist/hardware/nanopi-r5c/openwrt-24.10.5-rockchip-armv8-friendlyarm_nanopi-r5c-squashfs-sysupgrade.img.gz \
  | sudo dd of=/dev/sdX bs=4M conv=fsync status=progress
```

从已有 OpenWrt 升级：

```bash
sysupgrade -v /path/to/openwrt-24.10.5-rockchip-armv8-friendlyarm_nanopi-r5c-squashfs-sysupgrade.img.gz
```

写入 eMMC 时使用 FriendlyARM 对应 R5C 的 eMMC 安装流程；先确认设备节点，避免误写。

## 访问控制台

插上网线后，在浏览器打开：

```text
http://snet.lan
```

如果 `snet.lan` 无法解析，请检查主路由器 DNS，或直接使用设备 IP 访问。

## 固件升级

玩客云等固件支持设置页一键升级：下载 `Snet-v<version>-wankecloud-overlay.tar.gz`，校验 SHA256 后替换 `snetd`/`snetctl` 与 Web 资源并重启 procd 服务。升级失败会自动从备份恢复。

首次从不支持自升级的旧固件升级，仍需手动应用 overlay 或重新刷机；从该版本起才能后续一键升级。

完整构建参数、设备矩阵与打包细节见 [`scripts/hardware/README.md`](../scripts/hardware/README.md)。

### 玩客云 v1.5.3-test3 在线升级

- 升级包：`Snet-v1.5.3-test3-wankecloud-overlay.tar.gz`（SHA-256 `d1e2092ebf4617f4a6ebf6eb2e9c1bbfe61a3bc2b10b16125d9f7c4f55698270`）。
- 校验文件：`SHA256SUMS-firmware-v1.5.3-test3.txt`。
- Release：`https://github.com/S-shidi/Snet/releases/tag/v1.5.3-test3`。
- 阿里云 OSS：`https://snet-ink-dl.oss-cn-hangzhou.aliyuncs.com/test/Snet-v1.5.3-test3-wankecloud-overlay.tar.gz`；校验：`https://snet-ink-dl.oss-cn-hangzhou.aliyuncs.com/test/SHA256SUMS-firmware-v1.5.3-test3.txt`。
- 本版仅替换 `snetd`/`snetctl`/Web 静态资源，保留 `/etc/snet` 设备身份和网络配置；修复 Relay 票过期/墙钟偏差后的自动续票与中继自愈。


### 玩客云 v1.5.3-test4 在线升级（入站防火墙放行）

- 升级包：`Snet-v1.5.3-test4-wankecloud-overlay.tar.gz`（6,399,939 字节，SHA-256 `a7cad90745f6383c296bb29ad57db6cdb0734a55324e7bdf5fc7e2716dc73363`）。
- 阿里云 OSS：`https://snet-ink-dl.oss-cn-hangzhou.aliyuncs.com/test/Snet-v1.5.3-test4-wankecloud-overlay.tar.gz`；校验：`https://snet-ink-dl.oss-cn-hangzhou.aliyuncs.com/test/SHA256SUMS-firmware-v1.5.3-test4.txt`。
- Release：`https://github.com/S-shidi/Snet/releases/tag/v1.5.3-test4`。
- 本版启动后自动为当前 Snet 虚拟网段放行本机 `tun*` 入站：TCP 22/80/443、UDP 19433（测试探针）、ICMP echo-request；规则持久化在 `/usr/share/nftables.d/chain-pre/input/10-snet-input.nft`。
- 升级后无需手动执行 nft 命令，可直接从 Mac 使用虚拟 IP 测试、SSH 和访问 Snet Web 控制台。
- 注意：玩客云日志显示系统时间落后（2026-12-05），v1.5.3-test3 的票刷新自愈可维持中继；建议升级后通过 NTP 校正时间。


### 玩客云 v1.5.3-test5（IPv6 门控与 NAT 诊断修正）

- 升级包：`Snet-v1.5.3-test5-wankecloud-overlay.tar.gz`（6,399,231 字节，SHA-256 `47d2b3ba4a007e18bb4200d5b65b6ab6c77565bc5c410208725bb6a9399d2718`）。
- 阿里云 OSS：`https://snet-ink-dl.oss-cn-hangzhou.aliyuncs.com/test/Snet-v1.5.3-test5-wankecloud-overlay.tar.gz`；校验：`https://snet-ink-dl.oss-cn-hangzhou.aliyuncs.com/test/SHA256SUMS-firmware-v1.5.3-test5.txt`。
- Release：`https://github.com/S-shidi/Snet/releases/tag/v1.5.3-test5`。
- 保留 v1.5.3-test4 的受限入站防火墙规则；无可用全局 IPv6 源时不再发送无效 IPv6 直连探测；NAT 类型不再将重复的 Relay 映射误判为 `cone`；`DIRECT_PROBE` 日志增加实际候选 `specs=...`。
- 两侧均为对称/端口受限 NAT 时 IPv4 直连仍不可建立，需一侧固定 UDP 端口映射或双端可用公网 IPv6；Relay 作为稳定回退。

### 玩客云 v1.5.3 正式版

- Release：`https://github.com/S-shidi/Snet/releases/tag/v1.5.3`，包含 `Snet-v1.5.3-wankecloud-overlay.tar.gz`、`Snet-v1.5.3-wankecloud-s805.burn.img.xz` 与 `SHA256SUMS-firmware-v1.5.3.txt`。
- 在线升级包：`Snet-v1.5.3-wankecloud-overlay.tar.gz`（6,415,426 字节，SHA-256 `0f92d5c6431d29a9e8a38d4d48958e0216ce2383553d1cb1f51a061f40091bdd`）。
- 阿里云 OSS：`https://snet-ink-dl.oss-cn-hangzhou.aliyuncs.com/stable/Snet-v1.5.3-wankecloud-overlay.tar.gz`；校验：`https://snet-ink-dl.oss-cn-hangzhou.aliyuncs.com/stable/SHA256SUMS-firmware-v1.5.3.txt`。
- 正式版包含 v1.5.3-test4 的 OpenWrt 受限入站防火墙放行与 v1.5.3-test5 的 IPv6 源门控/NAT 诊断修正；升级入口为玩客云 Web 控制台设置页一键升级，保留 `/etc/snet` 设备身份与网络配置。

### 玩客云 v1.6.0 正式版

- Release：`https://github.com/S-shidi/Snet/releases/tag/v1.6.0`，包含 `Snet-v1.6.0-wankecloud-overlay.tar.gz`、`Snet-v1.6.0-wankecloud-s805.burn.img.xz` 与 `SHA256SUMS-firmware-v1.6.0.txt`。
- 在线升级包：`Snet-v1.6.0-wankecloud-overlay.tar.gz`（6,607,565 字节，SHA-256 `041d7d77dc5ed898928066c090921e8ce5e0191d03ddd8e1b33417fc35ff8f0d`）。
- 线刷镜像：`Snet-v1.6.0-wankecloud-s805.burn.img.xz`（119,743,164 字节，SHA-256 `1d0ce28b4b2484817cdcf7b948dfa5ada93f89dc15999f9f73cd30a50bc4ec84`）。
- 阿里云 OSS：`https://snet-ink-dl.oss-cn-hangzhou.aliyuncs.com/stable/Snet-v1.6.0-wankecloud-overlay.tar.gz`；校验：`https://snet-ink-dl.oss-cn-hangzhou.aliyuncs.com/stable/SHA256SUMS-firmware-v1.6.0.txt`。
- 正式版汇总 v1.6.0 Android 屏幕共享查看/审批/独立观看窗口与全屏、成员列表单行展示与成员信息弹窗；升级保留 `/etc/snet` 设备身份与网络配置。

### 玩客云 v1.5.6 正式版

- Release：`https://github.com/S-shidi/Snet/releases/tag/v1.5.6`，包含 `Snet-v1.5.6-wankecloud-overlay.tar.gz`、`Snet-v1.5.6-wankecloud-s805.burn.img.xz` 与 `SHA256SUMS-firmware-v1.5.6.txt`。
- 在线升级包：`Snet-v1.5.6-wankecloud-overlay.tar.gz`（6,540,237 字节，SHA-256 `1002b97398692787475c14e5a1c5fd6eb60201f7638e0e7bc07e797dae5119ce`）。
- 线刷镜像：`Snet-v1.5.6-wankecloud-s805.burn.img.xz`（119,682,912 字节，SHA-256 `91c166650b60ea41d68d7815591d00c8fcabd23b60f10436657688dabf62fc57`）。
- 阿里云 OSS：`https://snet-ink-dl.oss-cn-hangzhou.aliyuncs.com/stable/Snet-v1.5.6-wankecloud-overlay.tar.gz`；校验：`https://snet-ink-dl.oss-cn-hangzhou.aliyuncs.com/stable/SHA256SUMS-firmware-v1.5.6.txt`。
- 2026-12-21 同版本更新线刷固件：首次启动默认配置并启用 NTP（`ntp.aliyun.com`、`cn.pool.ntp.org`、`pool.ntp.org`），修复玩客云无 RTC 时系统时间停留在构建时间、导致 HTTPS 证书校验失败的问题；Release 与 OSS `stable` 资产已替换，版本号保持 `v1.5.6`。
- 正式版汇总 v1.5.6 目标路由持久记录清理、URL/精确域名目标路由 DNS 接管、目标端 53 端口冲突回退内部 `15353` 与 scoped DNAT、fw4 forward include/scoped drop、普通 Linux/NAS/Docker 目标出口的 nftables/iptables 回退与宿主机防火墙自动协调；升级保留 `/etc/snet` 设备身份与网络配置。

### 玩客云 v1.5.5 正式版

- Release：`https://github.com/S-shidi/Snet/releases/tag/v1.5.5`，包含 `Snet-v1.5.5-wankecloud-overlay.tar.gz`、`Snet-v1.5.5-wankecloud-s805.burn.img.xz` 与 `SHA256SUMS-firmware-v1.5.5.txt`。
- 在线升级包：`Snet-v1.5.5-wankecloud-overlay.tar.gz`（6,531,201 字节，SHA-256 `72e86dffb528a1529588b28244fde69643d017becded6bc37a682fb8e048efdd`）。
- 阿里云 OSS：`https://snet-ink-dl.oss-cn-hangzhou.aliyuncs.com/stable/Snet-v1.5.5-wankecloud-overlay.tar.gz`；校验：`https://snet-ink-dl.oss-cn-hangzhou.aliyuncs.com/stable/SHA256SUMS-firmware-v1.5.5.txt`。
- 正式版汇总 v1.5.5 诊断日志上传/管理台查看、Android TUN 稳定性与日志导出修复、设置面板重命名按钮同行右对齐、升级进度区域对齐、首页卡片图标高亮色与目标路由卡片文案清理；升级保留 `/etc/snet` 设备身份与网络配置。

### 玩客云 v1.5.4 正式版

- Release：`https://github.com/S-shidi/Snet/releases/tag/v1.5.4`，包含 `Snet-v1.5.4-wankecloud-overlay.tar.gz`、`Snet-v1.5.4-wankecloud-s805.burn.img.xz` 与 `SHA256SUMS-firmware-v1.5.4.txt`。
- 在线升级包：`Snet-v1.5.4-wankecloud-overlay.tar.gz`（6,522,796 字节，SHA-256 `c2991ec57fd246b5f179476028ddf5cc4b7e88a6ce4a9917f4524a6bd05ca708`）。
- 阿里云 OSS：`https://snet-ink-dl.oss-cn-hangzhou.aliyuncs.com/stable/Snet-v1.5.4-wankecloud-overlay.tar.gz`；校验：`https://snet-ink-dl.oss-cn-hangzhou.aliyuncs.com/stable/SHA256SUMS-firmware-v1.5.4.txt`。
- 正式版汇总 v1.5.4 目标路由域名/网址出口、子域名动态解析、同局域网跳过与多网络路由修复、Relay 票自愈、连接与成员加载稳定性、目标路由弹窗及托盘更新；升级保留 `/etc/snet` 设备身份与网络配置。
