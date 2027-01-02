# Snet 官方网站（静态站）

Snet 官网：介绍 Snet 是什么、核心能力与场景，并提供全平台客户端下载与自建服务端部署入口。
零构建，纯 HTML + CSS + 原生 JS；另含单页帮助与文档 `help.html`、应用场景方案页 `solutions/ai-team.html`、`solutions/multi-site.html`、`solutions/nas-remote-access.html`、团队治理与访问安全页 `security.html` 和离线单文件版 `snet-website.html`。

## 页面

| 文件 | 说明 |
|---|---|
| `index.html` | 官网首页：首屏一句话定义 + 能力与场景 + 客户端下载与服务端部署 |
| `help.html` | 单页使用指南与文档：安装、创建网络、邀请加入、成员与连通性、公网访问、子网路由、文件互传与屏幕共享、玩客云/OpenWrt、自建服务端（Cell）、排障与 FAQ |
| `faq.html` | 常见问题页：基础、功能、自建服务端、证书/TURN、安全与下载 |
| `solutions/ai-team.html` | AI 团队协作方案落地页：协作断点、方案总览、AI 时代赋能、落地路径、适用团队、对比与边界、团队 FAQ |
| `solutions/multi-site.html` | 多设备异地互联方案落地页：异地互联断点、方案总览、跨 NAT 与子网路由、多网络、落地路径、对比与边界、场景 FAQ |
| `solutions/nas-remote-access.html` | 无公网 IP 访问 NAS / 家庭实验室落地页：访问断点、方案总览、典型用法、4 步上手、方案对比与边界、FAQ |
| `security.html` | 团队治理与访问安全页：三级角色、组与标签 L3 ACL、公网访问认证与限制、审计日志、备份恢复、管理台安全与安全 FAQ |
| `en/` | 独立英文静态页：`en/index.html`、`en/help.html`、`en/faq.html`、`en/solutions/ai-team.html`、`en/solutions/multi-site.html`、`en/solutions/nas-remote-access.html`、`en/security.html`，不依赖前端语言切换 |
| `robots.txt` / `sitemap.xml` | 搜索引擎与 AI 爬虫抓取策略、站点地图（含中英文 `hreflang` 互指） |
| `llms.txt` / `llms-full.txt` | 面向 AI 工具的站点摘要与完整文档文本入口 |
| `snet-website.html` | 首页的单文件版（CSS/JS/图片内联，可离线双击打开） |
| `tokens.css` | Blueprint 深色技术风设计令牌（配色、字体、间距、圆角、动效） |
| `kit.css` | 首页与共享组件（导航、按钮、卡片网格、架构条、下载卡、部署面板、页脚、滚动入场） |
| `guide.css` | 帮助页长文档专用样式（固定目录、步骤、提示框、流程/拓扑图、折叠块） |
| `solutions.css` | 方案与安全治理页样式（Hero 拓扑图、蓝图插图、架构图、工作流卡片、落地清单、对比表、边界与 FAQ、动效） |
| `solutions.js` | 方案与安全治理页轻量交互：滚动入场、等待恢复、页面不可见时暂停装饰动画 |
| `app.js` | 中英切换、平台识别、复制代码、目录高亮、滚动入场 |
| `analytics.js` | 百度统计接入（站点 ID `5328ab761e2d7bd1e8a51e2d44b5d974`）：异步加载 `hm.js`，并上报下载链接、`#download` 主按钮与站外链接点击事件；离线单文件版不引入 |
| `hero3d.js` | 首页 Hero 背景：three.js WebGL 以 3 条无描边柔和水带（顶部水流在 Logo 上方分叉为两股）缓慢汇入，约 6 秒完成；水沿各笔画中心路径推进，尾部逐段回缩被笔画吞入，最后一点水在最后成型的笔画终点消失并带轻涟漪；完成态在无轮廓亮边的前提下适度提亮（柔和透光、局部高光、底部焦散与轻微液面起伏），绿色粒子汇聚为淡绿色水珠；背景叠加约 200 个无序漂浮的星尘粒子，鼠标附近形成柔和磁吸并带出少量附加粒子缓慢吸附汇入；支持鼠标跟随、点击涟漪 / 水滴溅散并重新汇聚，限制 DPR，离屏 / 页面隐藏时暂停渲染 |
| `hero.js` | Hero 的 Canvas2D 版，仅用于单文件版（`file://` 不能跑 ESM/three），预计算测地到达时间图、逐帧湿润遮罩与各笔画终点，以 3 条无描边柔和水带缓慢汇入并回缩进笔画，低亮度水珠精灵使用同一套柔和透明水着色，包含无序漂浮的星尘粒子与鼠标柔和磁吸缓动汇聚效果，支持鼠标跟随、点击涟漪与重组 |
| `vendor/three/` | 本地 three.js `r0.187.0`（`three.module.js` + `three.core.js`，MIT） |
| `assets/` | Logo、favicon、控制台截图、二维码、首屏蓝图线稿等 |
| `build-standalone.py` | 生成单文件 `snet-website.html` |

## 应用场景导航

顶部主导航不再包含「能力」入口，现为「应用场景」悬停下拉、「网络安全」「下载与部署」「帮助与文档」（FAQ 页保留 FAQ 入口）。「应用场景」悬停或键盘聚焦时显示下拉，当前包含独立页面「AI 团队协作」（`solutions/ai-team.html`）、「NAS 远程访问」（`solutions/nas-remote-access.html`）与「多设备异地互联」（`solutions/multi-site.html`），英文对应 `en/solutions/ai-team.html`、`en/solutions/nas-remote-access.html`、`en/solutions/multi-site.html`；「网络安全」对应 `security.html` / `en/security.html`。后续新增应用场景时，在 `website/solutions/` 与 `website/en/solutions/` 下创建独立介绍页，并同步更新全站页面顶部导航下拉、`sitemap.xml`、`llms*.txt` 与 `hreflang`。

## 首页结构（三段式）

1. **首屏 Hero**：一句话说清 Snet 是什么（基于 WireGuard 的私有组网，把设备与内网服务连成随时在线的私有局域网）+ 主/次 CTA + 平台条 + Blueprint 控制台线稿 + 能力概览条。
2. **中间部分**：
   - 核心能力（8 格）：P2P 直连优先、标准 WireGuard 接入、公网访问 80/443、子网路由与网关、文件互传、屏幕共享、连通性测试、可自建服务端；
   - 连接路径架构条：直连优先 → Relay v2 按需中继 → 中继HUB / `snet-edge`；
   - 应用场景（4 格）：无公网 IP 访问 NAS（卡片链接到 `solutions/nas-remote-access.html`）、本地 AI 与 NAS、多设备异地互联（卡片链接到 `solutions/multi-site.html`）、AI 团队/高效协作（卡片链接到 `solutions/ai-team.html`）+ 补充标签；
   - 治理与访问安全（4 格）：三级角色与权限、组与标签 L3 ACL、公网访问认证与限制、审计/备份/管理台安全，并链接到 `security.html`。
3. **底部下载与部署**：
   - 客户端下载：macOS / Windows / Android（含二维码）/ NAS·Linux，自动识别当前系统并在卡片左上角悬浮斜切标签「当前系统」（不占卡片布局、不遮挡标题），保留 Docker 部署折叠区（GHCR / 阿里云 ACR 可选镜像）与 iOS 标准 WireGuard 提示；
   - 自建服务端（Cell）区块：三容器 `snetserv` / `relay` / `snet-edge`、前置条件、一键命令（带复制按钮，支持 `--registry` 切换 GHCR / 阿里云 ACR）、跳转 `help.html#selfhost` 与 GitHub 完整文档。

## 设计说明（Blueprint 深色技术风）

- **方向**：深墨蓝底 + 暖白文字 + 深邃蓝强调（取自 Snet Logo `#0158FF`，深色底上的可读强调为 `#5B96FF`，实心按钮用 `#0158FF` + 白字）；细线边框、编号式分区、等宽字体标注、蓝图网格与角标；不使用毛玻璃/霓虹渐变。
- **调色板**：全部在 `tokens.css`（`--bg`、`--surface*`、`--line*`、`--ink*`、`--accent*`、`--grid`、`--qr-*`）。强调色只用于可点击/选中/路径节点。
- **字体**：系统无衬线栈 + 系统等宽栈，不加载外部字体。
- **首屏产品线稿**：右侧产品图使用与其它方案页一致的 Blueprint 线稿 SVG（`assets/hero-console-blueprint.svg`），展示私有网拓扑、公网入口、子网路由与成员面板，并带流动虚线 / 状态点动效。
- **首屏动态背景**：3 条无描边柔和水带缓慢从 Hero 边缘流向 Snet Logo（顶部水流在 Logo 上方分叉为两股），约 6 秒完成；水沿各笔画中心路径铺开、尾部逐段被吞入，最后一点水在最后成型的笔画终点消失并带轻涟漪；完成态为无轮廓亮边的柔和通透水感（适度提亮，仅保留很淡的折射、局部高光、底部焦散与轻微液面起伏）；背景叠加约 200 个无序漂浮的星尘粒子，鼠标滑过时附近粒子与少量附加粒子被柔和磁吸缓动吸向指针 / Logo 中心，移出后恢复自由漂浮；绿色粒子汇聚成淡绿色水珠；汇聚中心跟随鼠标，点击产生涟漪与水滴溅散后重新汇聚；限制 DPR、离屏与页面隐藏时停止 WebGL 渲染；无 WebGL / 单文件版回退 Canvas2D 同款动效。
- **插图**：场景为内联 SVG 蓝图线稿；帮助页流程图/拓扑图使用 HTML + SVG 结构组件（双语文本不进图片）；真实界面截图继续使用 `assets/web-console.png`。
- **按钮**：`--primary` 品牌深蓝实底白字、`--secondary` 细线描边、`--ghost` 仅图标/轻量。
- **无障碍**：焦点环统一、44px 触控目标、`prefers-reduced-motion` 静态回退、语义化标签与跳过链接、无 JS 时内容默认可见。
- **支持宽度下限**：320px（在 320 / 375 / 768 / 1440 实测无横向溢出）。
- **唯一例外（相对颜色令牌）**：二维码卡是印刷式浅底，使用固定 `--qr-*` 令牌，不随页面主题变化，确保可扫。
- **ICP 备案**：首页、帮助页与单文件版页脚统一显示 `浙ICP备2026115736号-1`，链接到 `https://beian.miit.gov.cn/`（新窗口），不随语言切换变化。

## 中英双语与 AI 检索

- 中文页面：`index.html`、`help.html`、`faq.html`、`solutions/ai-team.html`、`solutions/multi-site.html`、`solutions/nas-remote-access.html`、`security.html`，带 `hreflang` 指向独立英文页。
- 英文页面：`en/index.html`、`en/help.html`、`en/faq.html`、`en/solutions/ai-team.html`、`en/solutions/multi-site.html`、`en/solutions/nas-remote-access.html`、`en/security.html`；帮助/FAQ/首页沿用独立英文页面模式，方案与安全治理页通过顶部「中 / EN」链接与中文页互指，不依赖前端 JS 切换，便于搜索引擎与 AI 抓取。
- 结构化数据：首页包含 `Organization` / `WebSite` / `SoftwareApplication`，帮助页包含 `TechArticle` / `HowTo`，FAQ 页包含 `FAQPage`，三个方案页与安全治理页均包含 `WebPage` / `BreadcrumbList` / `FAQPage`。
- `robots.txt` 允许搜索引擎与主流 AI 搜索/引用爬虫并声明 sitemap；`sitemap.xml` 声明十四个中英文页面及 `lastmod`。
- `llms.txt` / `llms-full.txt` 提供一句话定义、官方链接、核心事实、AI 团队方案、NAS 远程访问、多设备异地互联与治理安全摘要、部署要点与中英文 FAQ 文本。
- 修改中文帮助/FAQ 或新增页面后，需同步更新对应英文页面、`sitemap.xml`、`llms*.txt`，修改首页时重新运行 `build-standalone.py`。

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
| NAS / Linux | 站内 Docker 部署折叠区 + `deploy-prod/docker-client/README.md` |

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

修改 `index.html` / CSS / JS 后，重新生成单文件版：

```bash
python3 website/build-standalone.py
```

> `build-standalone.py` 会把 `index.html` 中引用的 CSS、`app.js`、`hero.js` 与图片内联；如首页新增外链图片资源，需同步加入其内联清单。

## 部署（阿里云 OSS + CDN）

`.github/workflows/website-oss.yml` 在推送 `website/**` 到 `master`（或手动触发）时，把站点文件同步到 OSS `snet-ink` 桶。

线上入口（主域名）：`https://snet.ink`（CDN 自定义域，HTTPS，HTTP 自动 301 到 HTTPS；`www.snet.ink` 302 跳转到 `https://snet.ink`）。

### 阿里云 OSS + CDN 现状

- 对象存储：阿里云 OSS（标准存储 + 本地冗余），华东1（杭州）。
- Bucket：官网静态站 `snet-ink`，下载桶 `snet-ink-dl`（公共读 + CORS）。
- 站点：OSS 静态网站托管 + CDN 自定义域 `snet.ink`（主域名，HTTPS），`www.snet.ink` 配置 302 跳转到 `https://snet.ink`。
- 下载：CDN 自定义域 `dl.snet.ink` 回源 `snet-ink-dl`，HTTPS，`/stable/` 不缓存；Android APK 也通过 CDN 正常下载。
- 证书：VPS 上用 `acme.sh` + Let's Encrypt DNS-01 签发 `snet.ink` / `*.snet.ink` 通配符证书，通过 `ali_cdn` deploy hook 自动部署到 `snet.ink`、`www.snet.ink` 与 `dl.snet.ink`，systemd timer 每日检查续期。
- 发布：GitHub Actions 在 release 时把 `Snet-*` 产物上传为 `/stable/Snet-latest-*` 固定键，并生成 `version.json` / `SHA256SUMS`。
- Linux/NAS：站内 Docker 部署说明（compose 片段），不依赖 GitHub。

### 对象键（稳定名）

- 站点：站点文件直接放桶根目录（`index.html`、`help.html`、`snet-website.html`、`assets/…`、`vendor/three/…` 等）。
- 下载：`/stable/` 前缀下固定键：
  - `stable/Snet-latest-mac.dmg`
  - `stable/Snet-latest-win.exe`
  - `stable/Snet-latest-android.apk`
  - `stable/version.json`、`stable/SHA256SUMS`

### 客户端升级（阿里云优先，GitHub 兜底）

1. `https://dl.snet.ink/stable/version.json`（阿里云 CDN，HTTPS 主源）
2. `https://snet-ink-dl.oss-cn-hangzhou.aliyuncs.com/stable/version.json`（OSS 默认域名回退）
3. GitHub Releases API / 资产（`ghproxy.net` 兜底）

`version.json` 由 `scripts/oss/gen-version.py` 生成，含 `version` 与 `files.{macOS,Windows,Android}.{file,sha256,size}`。客户端下载后按其中的 `sha256` 校验。

- **CORS**：给 `DL_BUCKET` 配置跨域规则，允许 `GET/HEAD`、`Origin: *`（Android/Docker Web 端在浏览器里 fetch `version.json`）。
- **缓存**：对象本身带 `Cache-Control: no-cache`（固定文件名，发布即更新），CDN 的 `/stable/` 目录规则需保持过期 `0` 秒、高权重、不强制缓存。
- **首次升级仍需 GitHub**：早期未内置阿里云源的客户端只认识 GitHub；v1.6.1+ 优先走 `dl.snet.ink`。

### GitHub 配置（仓库 Settings）

**Secrets**（不要写进代码）：
- `ALIYUN_OSS_AK_ID`
- `ALIYUN_OSS_AK_SECRET`

**Variables**（非敏感）：
- `OSS_ENDPOINT`：如 `oss-cn-hangzhou.aliyuncs.com`
- `SITE_BUCKET`：站点桶名
- `DL_BUCKET`：下载桶名

### 上传流水线

- `.github/workflows/website-oss.yml`：推送 `website/**` 到 `master` → `ossutil cp -r website/ oss://$SITE_BUCKET/`（排除 `*.md`、`*.py` 等非站点文件）。
- `.github/workflows/mirror-downloads.yml`：release `published`（或手动指定 tag）→ 等待 mac/win/android 资产 → 重命名为 stable 名 → `scripts/oss/gen-version.py` 生成 `SHA256SUMS`/`version.json` → 上传到 `oss://$DL_BUCKET/stable/`（带 `Content-Disposition: attachment`）。
  - 资产匹配：`Snet-v*-mac.dmg`、`Snet-Setup-v*.exe`、`Snet-v*-android.apk`。

### CDN + DNS + 证书（当前配置）

- CDN 加速域名（中国内地，需备案）：
  - `snet.ink`（主域名）→ 源站 `snet-ink` 桶静态网站 endpoint，HTTPS 已开启，`https_force` 301。
  - `www.snet.ink` → 302 跳转到 `https://snet.ink`（HTTPS 已开启）。
  - `dl.snet.ink` → 源站 `snet-ink-dl` 桶（公共读），HTTPS 已开启，`https_force` 301；`/stable/` 目录缓存规则应为 0 秒、权重 90、不强制缓存，响应带 `Cache-Control: no-cache`。
- 云解析：
  - `@`（`snet.ink`）→ 指向 CDN 为 `snet.ink` 分配的 CNAME（或按 CDN 控制台提示配置 A/ALIAS），替换原 A 记录。
  - `www` CNAME → `www.snet.ink.w.kunlunea.com`（若 CDN 为 `www` 分配新 CNAME 则同步更新）。
  - `dl` CNAME → `dl.snet.ink.w.kunlunea.com`。
- 证书自动化（脚本与模板见 [`scripts/aliyun-cert/`](../scripts/aliyun-cert/)）：
  - `acme.sh` 使用 Let's Encrypt DNS-01 签发 `snet.ink` + `*.snet.ink`（EC-384）。
  - RAM 子账号 `snet-acme-robot` 仅授予 DNS 记录管理和 CDN 证书/配置接口权限；凭据只保存 VPS `/etc/snet-acme/aliyun.env`（`0600`）。
  - `ali_cdn` deploy hook 自动部署到 `snet.ink`、`www.snet.ink`、`dl.snet.ink`；VPS `snet-acme.timer` 每日检查续期。
  - 首次签发与强制 HTTPS 跳转已完成，证书到期日 2027-03-23，续期后自动重新部署。
- 缓存建议：站点 HTML 短缓存（如 60s），`assets/`、`vendor/` 长缓存；下载 `/stable/` 保持 0 秒，保证发布即更新。

### 首次手动上传（可选，验证连通）

```bash
# 安装并配置 ossutil（或用 CI）
ossutil config -e oss-cn-hangzhou.aliyuncs.com -i <AK_ID> -k <AK_SECRET>
# 站点
ossutil cp -r website/ oss://SITE_BUCKET/ -f
# 下载（先放占位/真实文件到 dist/ 并重命名）
ossutil cp dist/Snet-latest-mac.dmg oss://DL_BUCKET/stable/Snet-latest-mac.dmg -f
```

### 上线检查清单

- [x] ICP 通过，`snet.ink`、`www.snet.ink`、`dl.snet.ink` 已备案
- [x] 两个 OSS 桶 + 静态托管配置完成；`DL_BUCKET` 已设公共读并配 CORS
- [x] CDN 域名 + 通配符证书 + DNS CNAME 生效，HTTP 自动 301 到 HTTPS
- [x] Secrets/Variables 已配置
- [x] 推送一次 `website/` 或手动跑 `website-oss`，`https://snet.ink` 正常渲染，`https://www.snet.ink` 302 跳转到主域名
- [x] 跑一次 `mirror-downloads`（或发版），`https://dl.snet.ink/stable/Snet-latest-*` 点击即下（含 Android APK）
- [x] 扫码二维码（指向 APK 直链）可下载
- [x] `version.json` / `SHA256SUMS` 可访问，且 `v1.6.1+` 客户端检查更新优先命中 `dl.snet.ink`
- [x] VPS `snet-acme.timer` 已启用，通配符证书自动续期并部署到 CDN
- [x] 页脚显示 ICP 备案 `浙ICP备2026115736号-1`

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

## 更新检查清单

- 版本号：下载按钮不写死版本，统一指向 `https://dl.snet.ink/stable/Snet-latest-*`，由 `mirror-downloads` 在发版后更新。
- 平台变动：如新增/移除平台，更新「下载区」卡片与 `README` 映射表。
- 新增文案：同时提供 `data-zh` 与 `data-en`；不要把 `data-zh` 放在含子元素的容器上。
- 帮助页章节变动：同步更新 `help.html` 左侧目录与 `app.js` 高亮的 `id`。
- 首屏/帮助页涉及新的本地图片时：检查 `build-standalone.py` 是否需要内联新资源。
- CDN 缓存：修改首页脚本/样式后，同步更新 `index.html` 与 `en/index.html` 中的 `?v=` 查询参数（如 `hero3d.js?v=...`）；修改 `analytics.js` 时同步更新各页面 `/analytics.js?v=...`，避免 CDN 继续返回旧资源。
- 文案与样式改动后：运行 `python3 website/build-standalone.py`，在 320 / 375 / 768 / 1440 各看一遍，确认无横向溢出、双语齐全、ICP 显示、扫码可跳转。
