# v1.6.0-test8

- Android 安装包瘦身：仅打包 arm64-v8a（移除 WebRTC 未使用的其它 ABI 原生库）、Go 原生库使用 `-s -w` 裁剪符号、APK 内 `.so` 启用 zip 压缩存储。
- macOS DMG 尝试 ULFO/ULMO 更高压缩格式并在校验通过且体积更小时采用；保留 universal 二进制。
- Windows 构建配置启用 NSIS solid LZMA 压缩（本轮不构建/发布 Windows 包）。
- 不合并分支，仅发布 Android 与 macOS 测试包。
