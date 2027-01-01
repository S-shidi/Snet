# Snet Client 文档

> 文档基线：客户端 `v1.6.5`。服务端、管理台和 relay 文档在独立的私有仓库，不在本仓库。

## 客户端

| 文档 | 用途 |
|---|---|
| [`../README.md`](../README.md) | 安装、平台入口、应用内一键升级与构建 |
| [`../deploy-prod/README-client.md`](../deploy-prod/README-client.md) | 客户端部署入口 |
| [`../deploy-prod/docker-client/README.md`](../deploy-prod/docker-client/README.md) | Docker / 群晖 NAS 客户端 |
| [`../deploy-prod/manual-client/README.md`](../deploy-prod/manual-client/README.md) | 二进制 + systemd 客户端 |
| [`MAC-DEV-NOTES.md`](MAC-DEV-NOTES.md) | macOS 客户端开发、签名与 LaunchDaemon |
| [`NETWORK-TROUBLESHOOTING.md`](NETWORK-TROUBLESHOOTING.md) | 直连、中继、NAT、路由排障；中继HUB 开关；成员测试 UDP `19433` |
| [`SNETCTL.md`](SNETCTL.md) | `snetctl` 命令、daemon 控制接口与 Hub register |
| [`INGRESS-AUTH.md`](INGRESS-AUTH.md) | 公网访问基础认证、IP 白名单与 edge 访问日志 |
| [`FILE-TRANSFER.md`](FILE-TRANSFER.md) | 文件互传行为、保存目录、`/ctl/file-transfers/*` 接口与平台支持 |
| [`HARDWARE.md`](HARDWARE.md) | OpenWrt 固件构建、设备刷机与一键升级 |
| [`ONLINE-STATUS-LOGIC.md`](ONLINE-STATUS-LOGIC.md) | 在线状态判定 |
| [`SSH-AI-TERMINAL.md`](SSH-AI-TERMINAL.md) | 远程 SSH 网关与 AI 协同终端 |

## 服务端（Cell）

| 文档 | 用途 |
|---|---|
| [`server-deployment.md`](server-deployment.md) | 协调服务端（Cell）一键部署、Compose、TLS、备份升级、多 Cell |
| [`../deploy-prod/server/README.md`](../deploy-prod/server/README.md) | 一键部署脚本、模板与手动部署 |

## 硬件固件

| 文档 | 用途 |
|---|---|
| [`../scripts/hardware/README.md`](../scripts/hardware/README.md) | OpenWrt Image Builder、设备矩阵、刷机 |

## 发布

| 文档 | 用途 |
|---|---|
| [`release-notes-v1.5.3.md`](release-notes-v1.5.3.md) | v1.5.3 正式版发布说明 |
| [`release-notes-v1.6.0-test2.md`](release-notes-v1.6.0-test2.md) | v1.6.0-test2 发布说明（测试版） |
| [`release-notes-v1.5.4-test1.md`](release-notes-v1.5.4-test1.md) | v1.5.4-test1 发布说明（测试版） |
| [`release-notes-v1.5.4-test2.md`](release-notes-v1.5.4-test2.md) | v1.5.4-test2 发布说明（测试版） |
| [`release-notes-v1.6.6.md`](release-notes-v1.6.6.md) | v1.6.6 正式版发布说明（按映射公网授权、子网路由 IP、Hub DNS 可见性、界面与默认服务器优化） |
| [`release-notes-v1.6.5.md`](release-notes-v1.6.5.md) | v1.6.5 正式版发布说明（团队治理、ACL、公网访问认证、管理台与界面优化） |
| [`release-notes-v1.6.4.md`](release-notes-v1.6.4.md) | v1.6.4 正式版发布说明（邀请链接/协调服务地址迁移与 Android 加入网络修复） |
| [`release-notes-v1.6.3.md`](release-notes-v1.6.3.md) | v1.6.3 正式版发布说明（团队治理：角色、审计、备份恢复与管理台 TOTP） |
| [`release-notes-v1.6.2.md`](release-notes-v1.6.2.md) | v1.6.2 正式版发布说明（文件互传、断点续传与全平台通知） |
| [`release-notes-v1.6.1.md`](release-notes-v1.6.1.md) | v1.6.1 正式版发布说明（升级源切换 dl.snet.ink） |
| [`release-notes-v1.6.0.md`](release-notes-v1.6.0.md) | v1.6.0 正式版发布说明（Android 屏幕共享） |
| [`release-notes-v1.5.6.md`](release-notes-v1.5.6.md) | v1.5.6 正式版发布说明 |
| [`release-notes-v1.5.6-test5.md`](release-notes-v1.5.6-test5.md) | v1.5.6-test5 发布说明（Linux/Docker 目标出口测试版） |
| [`release-notes-v1.5.6-test4.md`](release-notes-v1.5.6-test4.md) | v1.5.6-test4 发布说明（玩客云测试版） |
| [`release-notes-v1.5.6-test3.md`](release-notes-v1.5.6-test3.md) | v1.5.6-test3 发布说明（玩客云测试版） |
| [`release-notes-v1.5.6-test2.md`](release-notes-v1.5.6-test2.md) | v1.5.6-test2 发布说明（Windows 测试版） |
| [`release-notes-v1.5.6-test1.md`](release-notes-v1.5.6-test1.md) | v1.5.6-test1 发布说明（Windows 测试版） |
| [`release-notes-v1.5.5.md`](release-notes-v1.5.5.md) | v1.5.5 正式版发布说明 |
| [`release-notes-v1.5.5-test1.md`](release-notes-v1.5.5-test1.md) | v1.5.5-test1 发布说明（测试版） |
| [`release-notes-v1.5.4.md`](release-notes-v1.5.4.md) | v1.5.4 正式版发布说明 |
| [`release-notes-v1.5.4-test11.md`](release-notes-v1.5.4-test11.md) | v1.5.4-test11 发布说明（测试版） |
| [`release-notes-v1.5.4-test10.md`](release-notes-v1.5.4-test10.md) | v1.5.4-test10 发布说明（测试版） |
| [`release-notes-v1.5.4-test9.md`](release-notes-v1.5.4-test9.md) | v1.5.4-test9 发布说明（测试版） |
| [`release-notes-v1.5.4-test8.md`](release-notes-v1.5.4-test8.md) | v1.5.4-test8 发布说明（测试版） |
| [`release-notes-v1.5.4-test7.md`](release-notes-v1.5.4-test7.md) | v1.5.4-test7 发布说明（测试版） |
| [`release-notes-v1.5.4-test6.md`](release-notes-v1.5.4-test6.md) | v1.5.4-test6 发布说明（测试版） |
| [`release-notes-v1.5.4-test5.md`](release-notes-v1.5.4-test5.md) | v1.5.4-test5 发布说明（测试版） |
| [`release-notes-v1.5.4-test4.md`](release-notes-v1.5.4-test4.md) | v1.5.4-test4 发布说明（测试版） |
| [`release-notes-v1.5.4-test3.md`](release-notes-v1.5.4-test3.md) | v1.5.4-test3 发布说明（测试版） |
| [`release-notes-v1.6.0-test1.md`](release-notes-v1.6.0-test1.md) | v1.6.0-test1 发布说明（测试版） |
| [`release-notes-v1.5.3-test5.md`](release-notes-v1.5.3-test5.md) | v1.5.3-test5 发布说明（测试版） |
| [`release-notes-v1.5.3-test4.md`](release-notes-v1.5.3-test4.md) | v1.5.3-test4 发布说明（测试版） |
| [`release-notes-v1.5.3-test3.md`](release-notes-v1.5.3-test3.md) | v1.5.3-test3 发布说明（测试版） |
| [`release-notes-v1.5.3-test2.md`](release-notes-v1.5.3-test2.md) | v1.5.3-test2 发布说明（测试版） |
| [`release-notes-v1.5.3-test1.md`](release-notes-v1.5.3-test1.md) | v1.5.3-test1 发布说明（测试版） |
| [`release-notes-v1.5.2.md`](release-notes-v1.5.2.md) | v1.5.2 正式版发布说明 |
| [`release-notes-v1.5.2-test5.md`](release-notes-v1.5.2-test5.md) | v1.5.2-test5 发布说明（测试版） |
| [`release-notes-v1.5.2-test4.md`](release-notes-v1.5.2-test4.md) | v1.5.2-test4 发布说明（测试版） |
| [`release-notes-v1.5.2-test3.md`](release-notes-v1.5.2-test3.md) | v1.5.2-test3 发布说明（测试版） |
| [`release-notes-v1.5.2-test2.md`](release-notes-v1.5.2-test2.md) | v1.5.2-test2 发布说明（测试版） |
| [`release-notes-v1.5.2-test1.md`](release-notes-v1.5.2-test1.md) | v1.5.2-test1 发布说明（测试版） |
| [`release-notes-v1.5.1.md`](release-notes-v1.5.1.md) | v1.5.1 正式版发布说明 |
| [`release-notes-v1.5.0.md`](release-notes-v1.5.0.md) | v1.5.0 正式版发布说明 |
| [`release-notes-v1.4.9-test4.md`](release-notes-v1.4.9-test4.md) | v1.4.9-test4 发布说明（测试版） |
| [`release-notes-v1.4.9-test3.md`](release-notes-v1.4.9-test3.md) | v1.4.9-test3 发布说明（测试版） |
| [`release-notes-v1.4.9-test2.md`](release-notes-v1.4.9-test2.md) | v1.4.9-test2 发布说明（测试版） |
| [`release-notes-v1.4.9-test1.md`](release-notes-v1.4.9-test1.md) | v1.4.9-test1 发布说明（测试版） |
| [`release-notes-v1.4.8.md`](release-notes-v1.4.8.md) | v1.4.8 发布说明 |
| [`release-notes-v1.4.7.md`](release-notes-v1.4.7.md) | v1.4.7 正式版发布说明 |
| [`release-notes-v1.4.6.md`](release-notes-v1.4.6.md) | v1.4.6 正式版发布说明 |
| [`release-notes-v1.4.6-test6.md`](release-notes-v1.4.6-test6.md) | v1.4.6-test6 发布说明（测试版） |
| [`release-notes-v1.4.6-test5.md`](release-notes-v1.4.6-test5.md) | v1.4.6-test5 发布说明（测试版） |
| [`release-notes-v1.4.6-test4.md`](release-notes-v1.4.6-test4.md) | v1.4.6-test4 发布说明（测试版） |
| [`release-notes-v1.4.6-test3.md`](release-notes-v1.4.6-test3.md) | v1.4.6-test3 发布说明（测试版） |
| [`release-notes-v1.4.6-test2.md`](release-notes-v1.4.6-test2.md) | v1.4.6-test2 发布说明（测试版） |
| [`release-notes-v1.4.6-test1.md`](release-notes-v1.4.6-test1.md) | v1.4.6-test1 发布说明（测试版） |
| [`release-notes-v1.4.5.md`](release-notes-v1.4.5.md) | v1.4.5 正式版发布说明 |
| [`release-notes-v1.4.4.md`](release-notes-v1.4.4.md) | v1.4.4 正式版发布说明 |
| [`release-notes-v1.4.3.md`](release-notes-v1.4.3.md) | v1.4.3 正式版发布说明 |
| [`release-notes-v1.4.3-test2.md`](release-notes-v1.4.3-test2.md) | v1.4.3-test2 发布说明（测试版） |
| [`release-notes-v1.4.3-test1.md`](release-notes-v1.4.3-test1.md) | v1.4.3-test1 发布说明（测试版） |
| [`release-notes-v1.4.2-test1.md`](release-notes-v1.4.2-test1.md) | v1.4.2-test1 发布说明（测试版） |
| [`RELEASING.md`](RELEASING.md) | 客户端与 shared 发布流程、tag、GHCR 与回滚 |
| [`release-notes-v1.4.0.md`](release-notes-v1.4.0.md) | v1.4.0 发布说明（CI 自动追加到 Release） |
| [`release-notes-v1.3.10.md`](release-notes-v1.3.10.md) | v1.3.10 发布说明（CI 自动追加到 Release） |
| [`release-notes-v1.3.9.md`](release-notes-v1.3.9.md) | v1.3.9 发布说明（CI 自动追加到 Release） |
| [`release-notes-v1.3.8.md`](release-notes-v1.3.8.md) | v1.3.8 发布说明（CI 自动追加到 Release） |
| [`release-notes-v1.3.7.md`](release-notes-v1.3.7.md) | v1.3.7 发布说明（CI 自动追加到 Release） |
| [`release-notes-v1.3.6.md`](release-notes-v1.3.6.md) | v1.3.6 发布说明（CI 自动追加到 Release） |
| [`release-notes-v1.3.5.md`](release-notes-v1.3.5.md) | v1.3.5 发布说明（CI 自动追加到 Release） |
| [`release-notes-v1.3.0.md`](release-notes-v1.3.0.md) | v1.3.0 发布说明（CI 自动追加到 Release） |

## 维护规则

- 结构变化（新包、端口、配置字段、平台契约）→ 同步更新 `README.md` 和本索引。
- 不把服务端源码、管理台、内部 RPC、私有 registry 或生产凭据写进本仓库。
- `deploy-prod/server/` 是公开的一键部署工具包（脚本 + Cell 模板），仅使用 GHCR 公开镜像，不得引用私有 ACR、私有 IP 或服务端密钥。
- 过时但仍需保留的客户端文档放入 `archive/` 或 `docs/archive/`，不要留在当前文档目录。
