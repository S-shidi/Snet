<!-- release-notes-v1.3.4 -->

## v1.3.4

### 客户端

- 成员虚拟 IP 与公网访问卡片 URL 支持点击复制。
- 创建者网络“更多”菜单移除重复的“公网访问”“子网路由管理”入口（卡片内仍可配置）。
- Android 扫码加入邀请链接后自动提交加入，无需再手动点击“加入”。
- Android 端成员“测试”改用隧道路径判定（直连/中继/离线），不再错误显示 100% 丢包；
  桌面端仍使用真实 UDP/ICMP 探测。
- Android `versionCode` 升至 21，`versionName` 1.3.4。

### 资产

- Android、macOS、Windows、Linux 二进制、玩客云固件与 `snet-client:v1.3.4` 容器镜像。
- 与服务端 `server/v1.3.2`、`shared/v1.3.4` 兼容。
