# SNET OpenWrt 固件构建

YAML 驱动的多设备 OpenWrt Image Builder 框架。

## 环境依赖

Debian / Ubuntu：

```bash
sudo apt-get update
sudo apt-get install -y patch gawk unzip bzip2 zstd make gcc perl
```

openEuler / Fedora：

```bash
sudo dnf install -y patch gawk unzip bzip2 zstd make gcc perl
```

还需要 `yq`（推荐）或 Python 3 + PyYAML。脚本会优先使用 `yq`，没有时回退到 PyYAML。

## 设备矩阵

编辑 `devices.yaml`：

```yaml
devices:
  - name: "NanoPi-R5C"
    target: "rockchip/armv8"
    profile: "friendlyarm_nanopi-r5c"
    arch: "arm64"
    post_script: ""
    packages: "-luci -luci-ssl"
    imagebuilder_url: ""
```

可选字段：

- `imagebuilder_url`：覆盖自动生成的 Image Builder 下载地址
- `imagebuilder_version`：覆盖全局 OpenWrt 版本
- `extra_packages`：追加软件包
- `image_name`：额外输出的镜像名前缀

## 构建

```bash
# 查看设备
bash scripts/hardware/build-firmware.sh --list

# 单个设备
bash scripts/hardware/build-firmware.sh --device NanoPi-R5C

# 全部设备
bash scripts/hardware/build-firmware.sh --all
```

产物默认在：

```text
dist/hardware/<device>/
```

构建会把以下内容注入固件：

- `snetd` / `snetctl`
- `shared/web` 构建出的 `/www/snet`
- `/etc/init.d/snetd` procd 服务
- `/etc/config/uhttpd` 与 `/etc/config/nginx` 默认首页与 `snet.lan` 域名支持
- `/etc/config/dhcp` 与 `/etc/dnsmasq.conf` 预置 `snet.lan` 静态解析
- `/etc/uci-defaults/99-snet-setup.sh` 首次启动初始化（含默认 NTP 服务器、`sysntpd` 启用与时间同步，适配无 RTC 设备）

## 访问控制台

```text
插上网线，在浏览器输入 http://snet.lan 即可访问 SNET 控制台。
```

如果 `snet.lan` 无法访问，请检查你的主路由器 DNS 设置，或手动使用设备 IP 访问。

Image Builder 缓存默认在：

```text
~/.cache/snet-openwrt/
```

可用 `SNET_IB_CACHE=/path` 覆盖。

## NanoPi R5C

当前矩阵使用 OpenWrt `24.10.5`，Image Builder 会自动尝试 `.tar.xz`，不存在时回退到 `.tar.zst`。

生成的设备镜像：

```text
dist/hardware/nanopi-r5c/openwrt-24.10.5-rockchip-armv8-friendlyarm_nanopi-r5c-squashfs-sysupgrade.img.gz
dist/hardware/nanopi-r5c/openwrt-24.10.5-rockchip-armv8-friendlyarm_nanopi-r5c-ext4-sysupgrade.img.gz
```

首次写入 SD 卡（假设卡是 `/dev/sdX`）：

```bash
gzip -dc dist/hardware/nanopi-r5c/openwrt-24.10.5-rockchip-armv8-friendlyarm_nanopi-r5c-squashfs-sysupgrade.img.gz \
  | sudo dd of=/dev/sdX bs=4M conv=fsync status=progress
```

从已有 OpenWrt 升级：

```bash
sysupgrade -v /path/to/openwrt-24.10.5-rockchip-armv8-friendlyarm_nanopi-r5c-squashfs-sysupgrade.img.gz
```

写入 eMMC 时请使用 FriendlyARM 对应 R5C 版本的 eMMC 安装流程（通常先从 SD 启动，再按厂商说明写入 eMMC）。不要把 `sdX` 写错。

## WankeCloud / S805

官方 OpenWrt `downloads.openwrt.org` 没有 `s805` 的 Image Builder，因此默认矩阵会明确报错：

```text
Image Builder download failed for WankeCloud
Check target/version or set imagebuilder_url in devices.yaml.
```

解决办法是使用社区或自行构建的 S805 Image Builder，并把完整 tarball 地址填入：

```yaml
- name: "WankeCloud"
  target: "s805"
  profile: "Thunder One Cloud"
  arch: "armv7"
  post_script: "amlogic-pack.sh"
  packages: "-luci -luci-ssl"
  imagebuilder_url: "https://<community-or-local-mirror>/openwrt-imagebuilder-s805...tar.xz"
```

如果没有公开链接，需要从 OpenWrt 源码构建 S805 Image Builder，或使用社区维护的 WankeCloud 固件构建仓库。脚本不会伪造来源或下载地址。

## WankeCloud 可重复重打包

官方 OpenWrt/ImmortalWrt 没有 S805 Image Builder，因此 WankeCloud 使用
`build-wankecloud-repack.sh`：

- 下载固定版本的 shiyu1314/openwrt-onecloud 25.12 线刷包作为 base
- 保留 base 内的 DDR / U-Boot / boot / resource 分区
- 构建 armv7 `snetd`/`snetctl` 和共享 Web UI
- 替换 rootfs 内的 SNET overlay
- 用固定 commit 的 hzyitc/AmlImg 重新打包

```bash
bash scripts/hardware/build-wankecloud-repack.sh
```

也可以通过统一入口：

```bash
bash scripts/hardware/build-firmware.sh --device WankeCloud
```

产物：

```text
dist/hardware/wankecloud/Snet-v<version>-wankecloud-s805.burn.img
dist/hardware/wankecloud/Snet-v<version>-wankecloud-s805.burn.img.xz
dist/hardware/wankecloud/Snet-v<version>-wankecloud-overlay.tar.gz
dist/hardware/wankecloud/SHA256SUMS-firmware-v<version>.txt
```

base 镜像和 SHA256 已固定；升级 SNET 客户端不需要重新构建整个 OpenWrt。
如果需要从 OpenWrt 源码完整构建（而不是基于已知可用 base 重打包），需要
Lean's LEDE 的 `amlogic/meson8b` 构建流程，见后续独立 workflow。

## 固件内一键升级

`Snet-v<version>-wankecloud-overlay.tar.gz` 是设置页一键升级使用的增量包：

- 内容：`usr/bin/snetd`、`usr/bin/snetctl`、`www/snet/*`、`manifest.json`
- 不包含 `/etc/snet`，升级时 `device.id`、网络成员关系、Web 密码保持不变
- `manifest.json` 声明 `target=wankecloud-s805`、`arch=armv7`、
  `kind=overlay-procd` 和文件白名单
- 校验：同名 `SHA256SUMS-firmware-<version>.txt`

客户端流程：

1. `GET /ctl/check-update?platform=openwrt` 解析 release 里的 overlay 与 SHA 文件；
2. `POST /ctl/upgrade/apply` 下载并校验后，备份当前文件到
   `/etc/snet/backup/v<旧版本>-<时间>/`；
3. 通过 `setsid` 脱离的安装脚本停止 `snetd`，原子替换二进制和 Web 资源；
4. 启动后检查版本与进程稳定性；失败自动从备份恢复并重启旧版本；
5. 结果写入 `/etc/snet/update/result.json`，控制台重连后读取。

自动下载失败时，设置页也支持手动上传升级包并填写 SHA-256。
**首次从没有自升级能力的旧固件升级仍需手动一次**（SSH 应用 overlay 或重刷固件）；
从该版本起才能后续一键升级。

### LAN NAT

玩客云固件内置 `iptables-nft`。客户端开启网络详情「更多 → LAN NAT」后：

- 使用 `br-lan` 作为 LAN 入接口；
- 写入 `/etc/nftables.d/90-snet-lan-nat.nft`；
- 在 `/etc/config/firewall` 注册 fw4 include，允许 LAN 与 `tun*` 之间的转发；
- 需要设备本身有 root 权限和可用的 `fw4`。

> 复用说明：`target` / `manifest.json` / 下载校验 / 进度与结果接口是通用的；
> 其他硬件只需要新增自己的构建产物和安装策略（例如 OpenWrt 板使用
> `sysupgrade`，普通 Linux 使用 systemd 重启），不需要重写控制台流程。

## Amlogic 打包

`amlogic-pack.sh` 是通用 Image Builder 路径的 Amlogic 打包骨架；WankeCloud
的推荐路径是 `build-wankecloud-repack.sh`。`amlogic-pack.sh` 仍然需要：


```bash
export AML_BOOTLOADER=/path/to/u-boot.bin
export AML_DTB=/path/to/wankecloud.dtb
export AML_AMLIMG=/path/to/AmlImg
```

脚本会检查三个文件/工具是否存在，并给出错误提示。玩客云最终 `.burn.img` 还需要板级分区模板；不同批次的 WankeCloud 可能使用不同 DDR/分区布局，必须使用对应硬件的 bootloader 和 DTB，不能混用。

## 物理复位键

镜像使用自定义 `/etc/rc.button/reset`，不依赖 ext4 rootfs 上的 OpenWrt factoryreset：

- 小于 3 秒：重启
- 3 到 8 秒：忽略
- 大于等于 8 秒：执行 `/usr/sbin/snet-factory-reset.sh`

SNET 恢复出厂会：

- 停止 `snetd`
- 删除 `/etc/snet/config.json`
- 删除 `/etc/snet/device.id`
- 清除 Web 密码（密码哈希在 config 中）
- 将 `network.lan` 恢复为 `eth0` DHCP
- 保留已安装的 SNET 二进制、Web UI、nginx 代理和 ctl token
- 重启设备

这样既不会因为删除基础设施配置导致无法登录 Web，也会生成新的设备身份并清除网络成员关系。

