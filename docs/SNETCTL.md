# snetctl 命令行

`snetctl` 随二进制发行包和 OpenWrt 固件提供，直接调用本机 `snetd` 的控制接口，适合没有 Web 控制台或需要脚本化操作的场景。

## 连接本机 daemon

默认控制地址为 `http://127.0.0.1:19432`。自定义端口或远程调试时使用全局参数：

```bash
snetctl --ctl http://127.0.0.1:19432 status
```

`snetd` 会在配置目录写入 `ctl-token`；`snetctl` 会自动查找并通过 `X-Ctl-Token` 鉴权。可用 `SNET_CTL_TOKEN_FILE` 指定 token 文件。若返回 `ctl 401`，重启 `snetd` 让 token 重新生成。

## 常用命令

| 命令 | 用途 |
|---|---|
| `snetctl version` | 输出版本、commit 与构建时间 |
| `snetctl status` | 查看 daemon 与全部网络状态 |
| `snetctl networks` | 只输出网络列表 |
| `snetctl create --name NAME [--subnet CIDR] [--server URL] [--code CODE]` | 创建网络 |
| `snetctl create-policy [--server URL]` | 查询协调服务器创建策略 |
| `snetctl join --link 'snet://join?...'` | 通过邀请链接加入网络 |
| `snetctl leave [--nid NID]` | 断开网络；不传 `--nid` 时断开全部 |
| `snetctl rejoin --nid NID` | 重新连接网络 |
| `snetctl remove --nid NID` | 移除本机网络配置 |
| `snetctl rename --nid NID --name NAME` | 修改网络名称 |
| `snetctl settings --nid NID [--name NAME] [--subnet CIDR] [--set-approval [--approval BOOL]]` | 修改网络设置 |
| `snetctl approve/deny --nid NID --pending ID` | 批准或拒绝待加入请求 |
| `snetctl delete --nid NID` | 删除网络 |
| `snetctl kick --nid NID --node NODEID` | 踢出节点 |
| `snetctl reset-code --nid NID` | 重置配对码 |
| `snetctl invite --nid NID` | 生成邀请链接 |
| `snetctl rotate-invite --nid NID` | 轮换邀请链接 |
| `snetctl netinfo --nid NID` | 查看网络详情 |
| `snetctl device-id [--set ID]` | 查看或设置本机设备 ID |
| `snetctl claim --nid NID` | 认领网络 Owner |
| `snetctl hub register ...` | 获取内嵌中继HUB 的 WireGuard 连接信息 |

## 从内嵌中继HUB 获取 WireGuard 配置

设备必须已经是目标网络成员。`--token` 通过 `X-Device-Token` 发送；命令返回 Hub 公钥、endpoint 与应路由的 CIDR。

```bash
snetctl hub register \
  --server https://snet.example.com \
  --device-id <device-id> \
  --network <network-slug> \
  --token <device-token> \
  --wg-endpoint 203.0.113.10:51820
```

参数：

- `--server`：SnetServ 基地址，例如 `https://snet.example.com`。
- `--device-id`：8–64 位字母、数字、`-` 或 `_`，不合法时本地报错，不发送请求。
- `--network`：网络 slug。
- `--token`：设备 token。
- `--wg-endpoint`：可选；提供时会顺带更新本节点在 Hub 侧的 endpoint。
- `--json`：输出服务端原始 JSON，便于交给 `jq`。

命令调用 `POST /api/hub/register`。Hub 数据面未就绪时返回 HTTP 503；设备不在网络中或 token 无效时由服务端拒绝。

## 脚本化建议

- 输出统一为 JSON，可直接用 `jq` 处理。
- 对写操作先执行 `status` 或 `netinfo` 确认目标网络 ID。
- 不要把 `ctl-token`、设备 token 或邀请链接写入日志或公开 CI 变量。
