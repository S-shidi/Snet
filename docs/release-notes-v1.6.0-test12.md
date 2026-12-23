# v1.6.0-test12

- 查看窗口新增「全屏 / 退出全屏」按钮，支持浏览器 Fullscreen API、桌面端窗口全屏和 Android 沉浸式全屏；Android 返回键优先退出全屏。
- 修复查看窗口等待占位图被拉伸的问题：改为固定尺寸等比图标，视频保持 `object-fit: contain`，首帧到达后再隐藏占位层。
- 移除 Owner「更多 → 允许成员屏幕共享」开关及 `screenShareDisabled` 相关前端、客户端、服务端控制链路，成员屏幕共享默认始终允许；旧字段自动忽略。
- 修复移动端成员名称过长时覆盖中间路径箭头或「本设备」标签的问题，名称超长改为省略显示。
- 配套服务端 `server/v1.6.0-test5` 与 `shared/v1.6.0-test12`。
- 仅发布 Android、macOS、Windows 测试包；不合并主分支。
