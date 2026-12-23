# Snet 官方网站（单页）

Snet 官网的静态单页：介绍 Snet 的作用，并提供各平台客户端下载。
零构建，纯 `index.html` + `tokens.css` + `kit.css` + `app.js`。
另含新手图文指南 `help.html`（配套 `guide.css`）。

## 页面

| 文件 | 说明 |
|---|---|
| `index.html` | 官网首页：Hero / 卖点 / 核心能力 / 场景 / 下载 |
| `help.html` | 使用指南：准备、创建网络、邀请加入、公网访问、子网路由、玩客云、私有化部署 |
| `snet-website.html` | 首页的单文件版（CSS/JS/图片内联，可离线双击打开） |
| `tokens.css` / `kit.css` | 设计系统与组件（含滚动入场、卡片悬停动效） |
| `hero3d.js` | 首页 Hero 背景：原生 three.js WebGL，逐行移植 tj-web `hero-background`（同款着色器 / 粒子 / 点击重塑） |
| `console3d.js` | 首屏 3D 产品界面**分解图（爆炸视图）**：按真实界面内容拆成多块圆角磨砂玻璃板，沿 Z 轴展开、鼠标可倾斜 |
| `assets/console3d-preview.png` | 3D 控制台静态预览（无 WebGL 与单文件版的回退） |
| `vendor/three/` | 本地 three.js `r0.187.0`（`three.module.js` + `three.core.js`，MIT） |
| `hero.js` | Hero 的 Canvas2D 版，仅用于单文件版（`file://` 不能跑 ESM/three） |
| `build-standalone.py` | 生成单文件 `snet-website.html` |
| `guide.css` | 帮助页（文档）专用样式 |

## 页面结构

1. 顶栏：Logo、导航、中/EN 切换、GitHub、下载
2. Hero：主张 + 主 CTA + **3D 玻璃控制台**（HTML/CSS 3D，参照真实客户端界面，非截图）
3. 三个卖点：P2P 直连 / 按需中继 / 全平台
4. 核心能力：6 格
5. 典型场景：4 格
6. 下载区：macOS / Windows / Android / NAS·Linux，自动高亮当前系统 + Android 扫码
7. 页脚

## 设计说明（kit）

- **方向**：iOS 玻璃拟态。深色底 + 青/蓝霓虹，面板采用半透明 + 背景模糊（`backdrop-filter`）的毛玻璃质感，大圆角、柔和高光与投影；**不使用网格背景**。
- **Hero**：three.js WebGL 动态背景（移植 tj-web）；右侧为 **three.js 3D 客户端**（真实玻璃盒体：每块是带厚度的 BoxGeometry，正面贴 CanvasTexture 文字，公网/子网/成员沿 Z 轴错开，鼠标可倾斜）。无 WebGL / 单文件版回退到静态 3D 预览图。
- **滚动**：常规滚动（已移除整屏 `scroll-snap` 吸附，避免卡顿）。
- **页头控件**：Logo 40×40，语言切换按钮高 40、下载按钮高 40，页头高 64。
- **首屏产品图**：无线框的磨砂玻璃「厚度块」——子块用填充/明暗/投影+底部挤出边表现厚度，行用间距与浅底区分（不用描边细线），并支持指针倾斜与移动高光。
- **3D 玻璃插图**：价值(3)/场景(4) 用等距 SVG 玻璃块（顶/左/右三面体现厚度）插图；能力(6)/下载(4) 用磨砂玻璃图标块（底部挤出边体现厚度）；统一青蓝玻璃调性，静态 SVG 保证滚动流畅。
- **调色板**（全部在 `tokens.css`）：背景 `--bg`，正文 `--ink`/`--ink-2`/`--ink-3`，强调色 `--accent`（青），玻璃面 `--glass-*`。强调色只用于「可点击 / 已选中」，不与状态色混用。
- **对比度**（WCAG，`design/scripts/color.py` 实测）：正文 16.9:1、次级 8.4:1、强调色文字 10.9:1、强调色上的墨色 10.5:1。
- **字体**：系统无衬线栈（含 PingFang / 微软雅黑 / Noto Sans SC），不加载外部字体，保证首屏与离线可用。
- **按钮**：`--primary`（品牌动作）、`--secondary`（次要动作）、`--ghost`（仅图标）。营销页保留胶囊形按钮。
- **无障碍**：全站焦点环统一、44px 触控目标、`prefers-reduced-motion` 有静态回退、语义化标签、跳过链接。
- **支持宽度下限**：320px（在 320/360/375/768/1440 实测无横向溢出）。
- **唯一例外（相对颜色令牌）**：二维码卡是印刷式浅底，使用固定的 `--qr-*` 令牌，不随页面主题变化，确保可扫。

## 中英双语

- 每个可翻译文本节点带 `data-zh` / `data-en`；`app.js` 按当前语言写入 `textContent`。
- 默认语言：先读 `localStorage.snet-lang`，否则跟随 `navigator.language`（中文→中，英文→英），再否则中文。
- 切换会同步更新 `<html lang>`、页面标题与 `meta description`。
- 新增文案：给节点加 `data-zh` 与 `data-en` 两个属性即可；不要把 `data-zh` 放在含子元素的容器上（会覆盖子元素）。

## 下载映射

| 平台 | 链接 |
|---|---|
| macOS | `https://dl.snet.ink/stable/Snet-latest-mac.dmg` |
| Windows | `https://dl.snet.ink/stable/Snet-latest-win.exe` |
| Android | `https://dl.snet.ink/stable/Snet-latest-android.apk` |
| NAS / Linux | `deploy-prod/docker-client/README.md` |

下载按钮使用阿里云 CDN 上的稳定 latest 直链，本页不托管二进制。
Android 二维码编码的是 APK 稳定直链：
`https://dl.snet.ink/stable/Snet-latest-android.apk`。

### 重新生成二维码

```bash
python3 - <<'PY'
import qrcode
url = "https://dl.snet.ink/stable/Snet-latest-android.apk"
qr = qrcode.QRCode(error_correction=qrcode.constants.ERROR_CORRECT_M,
                   box_size=12, border=3)
qr.add_data(url); qr.make(fit=True)
qr.make_image(fill_color="#0a0e1a", back_color="#ffffff").save(
    "website/assets/qr-android-download.png")
PY
```

## 本地预览

```bash
cd website
python3 -m http.server 8080
# 打开 http://localhost:8080
```

## 部署（阿里云 OSS + CDN）

`.github/workflows/website-oss.yml` 在推送 `website/**` 到 `master`（或手动触发）时，把站点文件同步到 OSS `snet-ink` 桶。

线上入口：`https://www.snet.ink`（CDN 自定义域，HTTPS，HTTP 自动 301 到 HTTPS）。

## 素材来源

- `assets/web-console.png`：`docs/assets/web-console.png`
- `assets/snet-architecture.svg`：`marketing/snet-architecture.svg`（当前页面未引用，留作扩展）
- `assets/qr-android-download.png`：本地生成
- `assets/favicon.svg`：本站图标

## 更新检查清单

- 版本号：下载按钮不写死版本，统一指向 `https://dl.snet.ink/stable/Snet-latest-*`，由 `mirror-downloads` 在发版后更新。
- 平台变动：如新增/移除平台，更新「下载区」卡片与 `README` 映射表。
- 文案改动后，在 320 / 375 / 768 / 1440 各看一遍，确认无横向溢出、双语齐全、扫码可跳转。

## 首页结构（4 屏）

1. **首屏 Hero**：主张 + 主/次 CTA + 平台条；右侧 three.js 3D 客户端（真实玻璃盒、圆盘特点块、鼠标倾斜）。
2. **为什么 Snet**：定位一句 + 三支点（安装几分钟 / 切换简单 / 打通混合环境）+ 能力网格。
3. **应用场景**：远程办公·回家 / 家庭 NAS / 异地组网 / 内网穿透。
4. **客户端下载**：各平台卡 + Android 扫码 + Docker 部署（站内，不跳 GitHub）。
> 普通分区滚动，不做整屏吸附。

## 下载直链（已上线）

下载按钮与二维码使用阿里云 CDN 上的**稳定 latest 直链**（Tailscale 式），域名 `dl.snet.ink` 已启用 HTTPS，并将 HTTP 请求 301 跳转到 HTTPS：

- `https://dl.snet.ink/stable/Snet-latest-mac.dmg`
- `https://dl.snet.ink/stable/Snet-latest-win.exe`
- `https://dl.snet.ink/stable/Snet-latest-android.apk`（二维码也指向它）

Release 发布后由 `mirror-downloads` 流水线把产物写成这些固定键，并生成 `version.json` / `SHA256SUMS`。二维码可用 `build-standalone.py` 里的方式重新生成（指向 APK 直链）。

## 阿里云 OSS + CDN 现状

- 对象存储：阿里云 OSS（标准存储 + 本地冗余），华东1（杭州）。
- Bucket：官网静态站 `snet-ink`，下载桶 `snet-ink-dl`（公共读 + CORS）。
- 站点：OSS 静态网站托管 + CDN 自定义域 `www.snet.ink`（HTTPS）。
- 下载：CDN 自定义域 `dl.snet.ink` 回源 `snet-ink-dl`，HTTPS，`/stable/` 不缓存；Android APK 也通过 CDN 正常下载。
- 证书：VPS 上用 `acme.sh` + Let's Encrypt DNS-01 签发 `snet.ink` / `*.snet.ink` 通配符证书，通过 `ali_cdn` deploy hook 自动部署到 `www.snet.ink` 与 `dl.snet.ink`，systemd timer 每日检查续期。
- 发布：GitHub Actions 在 release 时把 `Snet-*` 产物上传为 `/stable/Snet-latest-*` 固定键，并生成 `version.json` / `SHA256SUMS`。
- Linux/NAS：站内 Docker 部署说明（compose 片段），不依赖 GitHub。

---

## 部署到阿里云 OSS + CDN（详细）

> 前提：`snet.ink` 已实名并 **ICP 备案通过**（内地 CDN 自定义域必须备案）；已购 OSS 存储包与 CDN 中国内地下行流量包。

### 1. OSS 桶结构

| 桶 | 用途 | 权限 | 配置 |
|---|---|---|---|
| `SITE_BUCKET`（如 `snet-ink`） | 官网静态站 | 公共读 | 开「静态网站托管」，默认首页 `index.html`、404 `index.html` |
| `DL_BUCKET`（如 `snet-ink-dl`） | 安装包下载 + 客户端升级 | 公共读 | 安装包非机密，客户端需匿名下载；关闭「阻止公共访问」，配置 CORS |

> 下载桶用**公共读**而非私有：客户端升级要在无凭证的情况下直接下载安装包和 `version.json`。防盗链/限速交给 CDN 处理即可。

两个桶放在**同一内地 region**（本文示例为**华东1(杭州)** `oss-cn-hangzhou`，Endpoint `oss-cn-hangzhou.aliyuncs.com`）。

### 2. 对象键（稳定名）

- 站点：站点文件直接放桶根目录（`index.html`、`help.html`、`assets/…`、`vendor/three/…` 等）。
- 下载：`/stable/` 前缀下固定键：
  - `stable/Snet-latest-mac.dmg`
  - `stable/Snet-latest-win.exe`
  - `stable/Snet-latest-android.apk`
  - `stable/version.json`（客户端检查更新用的清单，含版本与各平台 `sha256`）、`stable/SHA256SUMS`

### 3. 客户端升级（阿里云优先，GitHub 兜底）

客户端会按以下顺序获取版本与安装包：

1. `https://dl.snet.ink/stable/version.json`（阿里云 CDN，HTTPS 主源）
2. `https://snet-ink-dl.oss-cn-hangzhou.aliyuncs.com/stable/version.json`（OSS 默认域名回退）
3. GitHub Releases API / 资产（`ghproxy.net` 兜底）

`version.json` 由 `scripts/oss/gen-version.py` 生成，含 `version` 与 `files.{macOS,Windows,Android}.{file,sha256,size}`。客户端下载后按其中的 `sha256` 校验（Windows/macOS/Android 均已接入）。

- **CORS**：给 `DL_BUCKET` 配置跨域规则，允许 `GET/HEAD`、`Origin: *`（Android/Docker Web 端在浏览器里 fetch `version.json`）。
- **缓存**：对象本身带 `Cache-Control: no-cache`（固定文件名，发布即更新），`mirror-downloads` 已写入该头；CDN 的 `/stable/` 目录规则需保持过期 `0` 秒、高权重、不强制缓存，确保发布即时生效。
- **顺序切换**：自 `v1.6.1` 起客户端优先请求 `dl.snet.ink`，失败时回退 OSS 默认域名，再回退 GitHub Releases；旧客户端即使仍以 OSS 优先也能正常升级。
- **首次升级仍需 GitHub**：早期未内置阿里云源的客户端只认识 GitHub，所以包含本逻辑的版本先经 GitHub 发布；之后的新版本会自动优先走阿里云 CDN。

### 4. GitHub 配置（仓库 Settings）

**Secrets**（不要写进代码）：
- `ALIYUN_OSS_AK_ID`
- `ALIYUN_OSS_AK_SECRET`

**Variables**（非敏感）：
- `OSS_ENDPOINT`：如 `oss-cn-hangzhou.aliyuncs.com`
- `SITE_BUCKET`：站点桶名
- `DL_BUCKET`：下载桶名

> 建议用 RAM 子账号，仅授予这两个桶的 `PutObject/GetObject/ListObjects` 权限。

### 5. 上传流水线

- `.github/workflows/website-oss.yml`：推送 `website/**` 到 `master` → `ossutil cp -r website/ oss://$SITE_BUCKET/`（排除 `*.md`、`*.py` 等非站点文件）。
- `.github/workflows/mirror-downloads.yml`：release `published`（或手动指定 tag）→ 等待 mac/win/android 资产 → 重命名为 stable 名 → `scripts/oss/gen-version.py` 生成 `SHA256SUMS`/`version.json` → 上传到 `oss://$DL_BUCKET/stable/`（带 `Content-Disposition: attachment`）。
  - 资产匹配：`Snet-v*-mac.dmg`、`Snet-Setup-v*.exe`、`Snet-v*-android.apk`。

### 6. CDN + DNS + 证书（当前配置）

- CDN 加速域名（中国内地，需备案）：
  - `www.snet.ink` → 源站 `snet-ink` 桶静态网站 endpoint，HTTPS 已开启，`https_force` 301。
  - `dl.snet.ink` → 源站 `snet-ink-dl` 桶（公共读），HTTPS 已开启，`https_force` 301；`/stable/` 目录缓存规则应为 0 秒、权重 90、不强制缓存，响应带 `Cache-Control: no-cache`。
- 云解析：
  - `www` CNAME → `www.snet.ink.w.kunlunea.com`
  - `dl` CNAME → `dl.snet.ink.w.kunlunea.com`
  - apex `snet.ink` 保持现有 A 记录，后续可再配置 301 → `www`。
- 证书自动化（脚本与模板见 [`scripts/aliyun-cert/`](../scripts/aliyun-cert/)）：
  - `acme.sh` 使用 Let's Encrypt DNS-01 签发 `snet.ink` + `*.snet.ink`（EC-384）。
  - RAM 子账号 `snet-acme-robot` 仅授予 DNS 记录管理和 CDN 证书/配置接口权限；凭据只保存 VPS `/etc/snet-acme/aliyun.env`（`0600`）。
  - `ali_cdn` deploy hook 自动部署到 `www.snet.ink`、`dl.snet.ink`；VPS `snet-acme.timer` 每日检查续期。
  - 首次签发与强制 HTTPS 跳转已完成，证书到期日 2027-03-23，续期后自动重新部署。
- 缓存建议：站点 HTML 短缓存（如 60s），`assets/`、`vendor/` 长缓存；下载 `/stable/` 保持 0 秒，保证发布即更新。

### 7. 首次手动上传（可选，验证连通）

```bash
# 安装并配置 ossutil（或用 CI）
ossutil config -e oss-cn-hangzhou.aliyuncs.com -i <AK_ID> -k <AK_SECRET>
# 站点
ossutil cp -r website/ oss://SITE_BUCKET/ -f
# 下载（先放占位/真实文件到 dist/ 并重命名）
ossutil cp dist/Snet-latest-mac.dmg oss://DL_BUCKET/stable/Snet-latest-mac.dmg -f
```

### 8. 上线检查清单

- [x] ICP 通过，`www.snet.ink`、`dl.snet.ink` 已备案
- [x] 两个 OSS 桶 + 静态托管配置完成；`DL_BUCKET` 已设公共读并配 CORS
- [x] CDN 域名 + 通配符证书 + DNS CNAME 生效，HTTP 自动 301 到 HTTPS
- [x] Secrets/Variables 已配置
- [x] 推送一次 `website/` 或手动跑 `website-oss`，`https://www.snet.ink` 正常渲染
- [x] 跑一次 `mirror-downloads`（或发版），`https://dl.snet.ink/stable/Snet-latest-*` 点击即下（含 Android APK）
- [x] 扫码二维码（指向 APK 直链）可下载
- [x] `version.json` / `SHA256SUMS` 可访问，且 `v1.6.1+` 客户端检查更新优先命中 `dl.snet.ink`
- [x] VPS `snet-acme.timer` 已启用，通配符证书自动续期并部署到 CDN

### 附录：RAM 最小权限策略（示例）

在阿里云 RAM 建子账号后，新建自定义策略（把桶名换成你的），只授予这两个桶：

```json
{
  "Version": "1",
  "Statement": [
    {
      "Effect": "Allow",
      "Action": [
        "oss:PutObject",
        "oss:GetObject",
        "oss:ListObjects",
        "oss:ListParts",
        "oss:AbortMultipartUpload"
      ],
      "Resource": [
        "acs:oss:*:*:snet-ink",
        "acs:oss:*:*:snet-ink/*",
        "acs:oss:*:*:snet-ink-dl",
        "acs:oss:*:*:snet-ink-dl/*"
      ]
    }
  ]
}
```

Region → Endpoint 对照（常用）：
`华东1(杭州)=oss-cn-hangzhou.aliyuncs.com`、`华东2(上海)=oss-cn-shanghai.aliyuncs.com`、`华北2(北京)=oss-cn-beijing.aliyuncs.com`、`华南1(深圳)=oss-cn-shenzhen.aliyuncs.com`。

### 附录：GitHub Variables / Secrets

UI：仓库 **Settings → Secrets and variables → Actions**
- **Variables**（非敏感）：`OSS_ENDPOINT`、`SITE_BUCKET`、`DL_BUCKET`
- **Secrets**（敏感）：`ALIYUN_OSS_AK_ID`、`ALIYUN_OSS_AK_SECRET`

CLI（在你本机、已 `gh auth login`，不要写入 shell 历史）：
```bash
gh variable set OSS_ENDPOINT --body "oss-cn-hangzhou.aliyuncs.com"
gh variable set SITE_BUCKET --body "snet-ink"
gh variable set DL_BUCKET   --body "snet-ink-dl"

# 交互式粘贴，避免明文进历史
gh secret set ALIYUN_OSS_AK_ID
gh secret set ALIYUN_OSS_AK_SECRET
```

首次验证：Actions → **Deploy website to Aliyun OSS** → Run workflow；再 **Mirror release binaries to Aliyun OSS** → Run workflow（填 tag，如 `v1.6.1`），检查 OSS 两个桶与 `https://dl.snet.ink/stable/` 下的版本清单与安装包。
