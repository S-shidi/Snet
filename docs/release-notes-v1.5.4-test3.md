# v1.5.4-test3

### 目标路由刷新与 Windows 日志导出修复

- 修复成员端目标路由卡片长期显示旧数据、点击刷新/网络重连无效、只能重启客户端的问题：
  - 成员详情优先使用实时 `/peers` 路由；
  - 后台与手动刷新会更新所有非离线成员的 `netinfo`，不再只刷新 owner 网络；
  - 点击刷新、恢复连接、修改路由后强制执行完整刷新并缓存失效；
  - peer 刷新节流从 10 秒缩短到 5 秒。
- 修复 Windows 服务模式 `/ctl/logs` 始终为空：
  - `setupServiceLog` 同时写入服务日志文件和内存 ring；
  - daemon 记录实际日志路径，`/ctl/logs` 依次读取显式日志、`snetd.log`、`daemon.log`、`Snet-startup.log`，最后回退内存 ring；
  - 导出日志会标记各日志来源，前端对空日志给出明确错误提示。
- 与 shared `v1.5.4-test1`、服务端 `server/v1.5.4-test1` 兼容；无需服务端升级。
