# v1.6.0-test4

- 独立观看窗口：macOS/Windows 原生 Wails 窗口、Web 新窗口、Android 独立 Activity；macOS 返回按钮避开红绿灯。
- Android 切后台继续共享，锁屏/熄屏自动停止；竖屏采集按真实屏幕比例输出，观看窗口内不再需要拉宽窗口才能放大。
- Android 共享入口迁移到“更多 → 共享我的屏幕”，交互同 LAN NAT，开启时默认勾选“观看需要审批”。
- 新增观看审批：所有观看者（含 Owner）需目标 Android 同意；同轮共享内同意后重进免审批；前台提示条 + 后台通知审批；拒绝/超时/满员提示。
- 服务端配套 `server/v1.6.0-test4`、`shared/v1.6.0-test4`。
