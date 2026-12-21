# v1.6.0-test3

- Android 屏幕共享首期：仅 Android 发起，WebRTC Mesh 直连优先、直连失败时由 TURN 中继回退；每共享最多 4 个观看者，超出拒绝。
- 同网络 Android / macOS / Windows / Web 控制台观看：网络成员行内「观看」按钮进入全屏观看页；不提供复制链接，不录制、不回放、不传输音频或控制输入。
- Owner 可停止共享、移出观看者；网络详情可关闭屏幕共享，关闭后立即结束当前共享并拒绝新请求；Android 发布端必须系统授权 MediaProjection 并显示常驻通知，锁屏/退后台/断网/进程退出自动停止。
- 新增 TURN 短期 HMAC 凭证、信令临时内存会话与过期清理；服务端不存储媒体。
- 同时包含 Linux `.snet` 拆分 DNS 回退修复（无 resolvectl/systemd-resolved 时由 snetd 管理本地 stub DNS）。
