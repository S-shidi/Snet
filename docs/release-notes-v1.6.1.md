# v1.6.1

### 升级源切换为 dl.snet.ink 优先

- 客户端与 Web 端稳定下载源顺序调整为：`https://dl.snet.ink/stable`（阿里云 CDN，HTTPS 主源）→ `https://snet-ink-dl.oss-cn-hangzhou.aliyuncs.com/stable`（OSS 默认域名回退）→ GitHub Releases（最后兜底）。
- macOS、Windows、Android、Docker Web 与共享 Web UI 的更新检查与安装包下载均使用新的优先级；CDN 不可用时自动回退，不影响已有升级链路。
- 官网 `www.snet.ink` 与下载站 `dl.snet.ink` 已启用 HTTPS 和 HTTP 301 强制跳转；下载站使用 Let's Encrypt `snet.ink` / `*.snet.ink` 通配符证书，并由 VPS 上的 `acme.sh` + systemd timer 自动续期、自动部署到 CDN。
- 下载站稳定直链保持不变：`https://dl.snet.ink/stable/Snet-latest-mac.dmg`、`Snet-latest-win.exe`、`Snet-latest-android.apk`、`version.json`、`SHA256SUMS`。

### 配套与升级

- 配套版本：`shared/v1.6.1`、客户端 `v1.6.1`；服务端与共享协议无变更，继续兼容 `server/v1.6.0`，无需升级服务端。
- 客户端发布：Android APK、macOS DMG、Windows 安装包/Setup ZIP/便携包、Linux/macOS 二进制、玩客云 overlay 与校验文件。
- Docker 镜像：`snet-client:v1.6.1`（GHCR 与 ACR，同步 `latest`）。
- 旧版本客户端继续正常使用；后续版本升级将优先通过 `dl.snet.ink` 下载。

<!-- release-notes-v1.6.1 -->
