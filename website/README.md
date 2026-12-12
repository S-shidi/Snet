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
| macOS / Windows / Android | `https://github.com/S-shidi/Snet/releases/latest` |
| NAS / Linux | `deploy-prod/docker-client/README.md` |

所有客户端都从 GitHub Releases 获取，本页不托管二进制。
Android 二维码编码的是 Releases 最新版地址：
`https://github.com/S-shidi/Snet/releases/latest`。

### 重新生成二维码

```bash
python3 - <<'PY'
import qrcode
url = "https://github.com/S-shidi/Snet/releases/latest"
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

## 部署（GitHub Pages）

已提供 `.github/workflows/website-pages.yml`：推送 `website/**` 到 `master` 即自动发布。

首次启用：仓库 **Settings → Pages → Build and deployment → Source** 选择 **GitHub Actions**。
随后每次推送 `website/` 改动会自动部署，站点地址见 Actions 的 `github-pages` 环境。

> 也可用 Cloudflare Pages / Vercel 直接指向 `website/` 目录，无需构建。

## 素材来源

- `assets/web-console.png`：`docs/assets/web-console.png`
- `assets/snet-architecture.svg`：`marketing/snet-architecture.svg`（当前页面未引用，留作扩展）
- `assets/qr-android-download.png`：本地生成
- `assets/favicon.svg`：本站图标

## 更新检查清单

- 版本号：下载按钮不写死版本，统一指向 `releases/latest`。
- 平台变动：如新增/移除平台，更新「下载区」卡片与 `README` 映射表。
- 文案改动后，在 320 / 375 / 768 / 1440 各看一遍，确认无横向溢出、双语齐全、扫码可跳转。
