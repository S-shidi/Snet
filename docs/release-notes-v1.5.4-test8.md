# v1.5.4-test8

### 界面卡顿、网络/目标路由开关无响应修复

- 控制 API 不再在持有守护进程全局锁时访问协调服务器：`ingress`、`settings`、`routes`、`gateways`、`WireGuard 配置`、邀请/审批/成员管理/退出网络等操作均在锁外完成远程请求，慢请求或服务器不可达时不会卡住 `/ctl/status`、网络开关和目标路由开关。
- 目标路由开关改为即时更新界面，后台异步刷新；刷新网络详情、成员、公网访问和快捷服务时合并重复请求并采用失败退避，不再堆积挂起的 HTTP 请求和浏览器连接。
- 启动时先渲染本地状态，不再等待远程详情和成员数据；`/ctl/ingress`、`/ctl/netinfo`、`/ctl/peers`、`/ctl/services` 支持随请求取消。
- 拆分 DNS（split-DNS / suffix-domain resolver）配置改由后台合并串行应用，失败按退避重试；Windows PowerShell 配置增加 10 秒超时，网络开关不再等待系统 DNS 配置完成。
- Windows 路由表子网探测增加 5 秒缓存，减少轮询期间重复启动 `route print -4`。

### 多网络目标路由与后台负载

- 多个活跃网络需要同一目标前缀时，后续网络按确定性规则跳过并在路由状态中标注占用网络，不再周期性报告 route conflict；关闭/退出网络会唤醒其他网络重新接管。
- 同一合并 relay capability 上报，避免服务器不可达时重复发出多个 30 秒超时请求。
- 直连探测失败后增加指数退避和上限，减少反复 `DIRECT_PROBE` / `DIRECT_DEMOTE` 造成的探测包与日志风暴。
- 需要与 `shared/v1.5.4-test6`、服务端 `server/v1.5.4-test9` 配套使用。
