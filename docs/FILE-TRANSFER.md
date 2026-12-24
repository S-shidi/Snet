# 文件互传

文件互传用于在同一 Snet 网络内，把本机文件直接发送给另一台在线成员设备，交互类似局域网隔空投送。

## 行为与边界

- 文件内容只通过 WireGuard 隧道在发送端与接收端之间传输，不上传协调服务端；服务端只保存临时传输元数据、审批状态和接收端一次性端点信息。
- 接收方必须显式「接受」后，发送端才会开始发送；支持单接收者、一次最多 64 个文件、多文件进度、拒绝、发送方/接收方取消和超时。
- 发送端在发出请求前计算每个文件的 SHA-256；接收端逐个校验大小与 SHA-256，全部通过后才统一原子改名到保存目录，失败或取消不会留下半成品文件。
- 接收端在虚拟 IP 上临时监听 TCP 端口，使用随机一次性 token 鉴权；传输结束、拒绝、取消或过期后关闭监听。
- 请求等待接受超时为 120 秒；接受后传输元数据超时为 30 分钟，结束后短时保留终态记录用于界面展示。
- 首期只支持单个接收设备，不提供多选接收、断点续传或跨网络发送。

## 使用方式

- 网络详情页的成员卡片或成员信息弹窗提供「发送文件」入口；只有在线且声明了 `file-transfer` 能力的成员可接收。
- 网络详情页的「文件互传」入口打开传输中心，可查看收发记录、进度与保存路径。
- 默认保存目录为系统 `Downloads`（不可写时回退到 daemon 配置目录下的 `downloads`）；接收文件的保存目录在「设置 → 文件互传」中配置，留空恢复默认目录。自定义值保存在客户端配置字段 `fileTransferDir` 中。
- 传输完成提示条会持续显示本次会话中累计成功结果，不随服务端临时终态记录清理或轮询消失，用户可手动关闭；已关闭的 transfer 在当前页面会话内会记录为忽略状态，不会因终态记录保留而重新出现。刷新页面不会恢复旧提示。
- 首次传输仍需接收方显式「接受」。接受并完成后，只要接收端完成提示条保持打开，前端会持续为本次会话发送心跳，daemon 在 2 分钟 TTL 内保持该 `(网络, 发送方, 会话)` 的本地接收授权；发送端从同一提示条点击「继续发送」或拖入文件时携带同一 `sessionId`，接收端 daemon 自动接受并建立接收监听，不再次弹出审批提示，双方同一提示条累计展示会话内全部文件与进度。
- 任一方关闭提示条或心跳超时后会话授权失效：接收端立即撤销本地授权，发送端停止携带该 `sessionId`；另一方已打开的提示条保留最后结果，下一次发送重新经过接收方确认。
- 传输失败、被取消、被拒绝或超时时，双方提示条保留为终止状态并显示错误原因，不会随服务端终态记录清理而消失；用户手动关闭后通过已关闭 transfer 集合避免回弹，刷新页面不恢复。daemon 记录 offer/accept/发送/接收/失败/取消等生命周期日志（不含 token 与文件内容）用于诊断中断。
- 发送文件弹窗与发送完成提示条均支持拖拽文件上传；弹窗内可反复点击选择或多次拖入文件，已选文件会累加保留并去重（支持原生路径与浏览器文件混合），累计最多 64 个文件，发送时作为一次 offer 提交。
- 双方文件互传卡片采用“内容在上、操作区在下”的布局，操作按钮始终位于卡片底部并与内容左对齐，窄屏自动换行。
- 接收完成提示条会显示保存位置：桌面端与本机可访问图形界面的 Web 支持一键「打开文件夹」；无法原生打开宿主目录的平台（Docker / 远程 Web / Android 等）隐藏该按钮并降级为显示和复制路径。
- Web / Docker / Android WebView 通过 `POST /ctl/file-transfers/stage` 把浏览器选择或拖入的文件暂存到 daemon 临时目录，再以本地路径发起 offer；暂存文件两小时后自动清理。
- macOS 桌面端：原生文件选择使用 `POSIX path of` 返回 POSIX 路径；由于 root LaunchDaemon 受 macOS TCC 限制无法直接读写用户的 Downloads/Desktop 等目录，桌面 App 在用户态启动本机 Unix socket 文件助手：发送时由用户态读取选中文件并流式转交 daemon 暂存；接收时 daemon 先落到自身暂存目录并完成校验，再交由文件助手原子写入目标保存目录。daemon 直接可写的目录仍走直接路径。
- Docker Web 的 `/ctl/` 反向代理已关闭请求体大小限制并延长代理超时，以支持大文件暂存上传。
- 发送端界面在收到接收方「已接受」状态后自动调用 `/ctl/file-transfers/send` 开始实际传输，并轮询进度直到终态。
- `GET /ctl/file-transfers/config` 返回 `canOpenDir` 能力字段：macOS 使用 `open`、Windows 使用 `explorer`、有图形会话与 `xdg-open` 的 Linux 使用 `xdg-open`；容器环境、无桌面 Linux 与 Android 返回不支持。

## 本地控制接口

除特别说明外均使用现有 `/ctl` 鉴权（`X-Ctl-Token`，Docker Web 还需 `X-Snet-Web` 会话）。

| 方法 | 路径 | 说明 |
|---|---|---|
| `GET` | `/ctl/file-transfers/config` | 读取当前保存目录、是否为自定义目录及默认目录 |
| `POST` | `/ctl/file-transfers/config` | 设置保存目录，`{"dir":""}` 恢复默认目录 |
| `POST` | `/ctl/file-transfers/open-dir` | 打开本机已完成接收传输的保存目录，仅接受 `{"nid":"...","transferId":"..."}`；仅允许打开该记录对应的 `saveDir`，不接受任意路径 |
| `GET` | `/ctl/file-transfers?nid=...` | 列出该网络的收到/发出记录，并合并本机进度与落盘路径 |
| `GET` | `/ctl/file-transfers/state?nid=...&id=...` | 查询单条传输状态（含本机进度字段） |
| `POST` | `/ctl/file-transfers/stage` | `multipart/form-data` 上传待发送文件到 daemon 暂存目录，返回本地路径 |
| `POST` | `/ctl/file-transfers/offer` | 以本地路径向目标成员发起传输请求 |
| `POST` | `/ctl/file-transfers/accept` | 接收方接受请求并启动临时监听 |
| `POST` | `/ctl/file-transfers/decline` | 接收方拒绝待处理请求 |
| `POST` | `/ctl/file-transfers/cancel` | 发送方或接收方取消非终态传输 |
| `POST` | `/ctl/file-transfers/send` | 发送方在请求被接受后开始通过隧道发送文件 |
| `POST` | `/ctl/file-transfers/session/heartbeat` | 接收端完成提示条保持打开时续期持续发送会话授权，`{"nid":"...","transferId":"..."}` |
| `POST` | `/ctl/file-transfers/session/close` | 关闭完成提示条时撤销持续发送会话授权，`{"nid":"...","transferId":"..."}` |

## 平台支持

客户端通过设备能力 `file-transfer` 上报是否支持该功能；共享 Web UI、macOS 桌面端、Docker / Linux Web 与 Android WebView 已接入。Android 通过 WebView 文件选择器和 `content://` 读取实现上传；纯浏览器页面依赖同机运行的 daemon 完成实际文件流量与落盘。完成提示条与保存目录设置使用同一套共享 UI；只有 daemon 声明 `canOpenDir` 时接收端才显示「打开文件夹」，其余平台保留路径展示与复制。

## 协议

共享协议定义在 `shared/protocol/filetransfer.go`，包括能力/状态常量、文件元数据（含 SHA-256）、可选持续会话字段 `sessionId`、offer/accept/update 请求响应以及本机进度字段。服务端仅透传并校验 `sessionId` 的长度/格式，是否自动接受由接收端 daemon 本地授权决定。服务端对应接口为：

- `GET/POST /api/v1/networks/{nid}/file-transfers`
- `GET /api/v1/networks/{nid}/file-transfers/{transferID}`
- `POST /api/v1/networks/{nid}/file-transfers/{transferID}/{accept,decline,cancel,status}`

一次性端点 token 仅对发送方和接收方在 `accepted` / `transferring` 状态可见，终态或非参与者不可见。
