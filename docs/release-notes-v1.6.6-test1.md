# v1.6.6-test1

### 一键 SSH 与 AI 协同终端

- 支持远程 SSH 的设备在成员卡片和成员详情显示 SSH 图标，点击打开独立 SSH 窗口。
- 目标设备在设置中开启「允许远程 SSH」后，由 `snetd` 启动 Snet 侧 SSH 网关，转发到本机 sshd；仅接受当前网络成员虚拟 IP 来源，并上报 `remote-ssh:<端口>` 能力。
- 发起端 `snetd` 内置 SSH 客户端（x/crypto/ssh），支持密码、私钥、PTY、resize、断开/重连和主机密钥 TOFU 指纹确认；凭证只保存在本机。
- 桌面端新增 Wails 独立 SSH 窗口（macOS/Windows），Web/Docker 使用独立弹窗；窗口内左侧为 xterm.js 终端，右侧为 AI 协同面板。
- 新增内置 OpenAI-compatible AI 助手：支持 Base URL/模型/API Key 配置，提供 `run_command` 与 `ask_user` 工具调用，命令输出同步显示，决策问题阻塞等待用户回答。
- 默认智能审批策略：只读命令自动执行，修改/高风险命令弹出审批卡（可编辑命令、批准或拒绝）；支持每条确认和会话内自动执行模式。
- 设置页新增「SSH 与 AI」分组，可配置远程 SSH 网关端口和 AI Provider。

### 配套与升级

- 目标版本：`v1.6.6-test1`（基于 `v1.6.6`）。
- 当前为桌面端与 Web 端优先测试版本；Android 暂未提供独立 SSH 窗口。
- AI 命令执行第一版支持 POSIX 目标（Linux/macOS/OpenWrt）；Windows SSH 终端可用，AI 命令执行会提示手动操作。
