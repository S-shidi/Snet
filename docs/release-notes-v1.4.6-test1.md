<!-- release-notes-v1.4.6-test1 -->

## v1.4.6-test1

### .snet 节点域名（测试版）

- 网络可配置自定义 `.snet` 子域，节点域名为 `<设备名>.<网络子域>.snet`。
- 设备改名后域名同步变化；重名自动追加短节点 ID。
- DNS 由中继HUB 在 `10.88.x.254:53` 提供；启用 DNS 会自动加入中继HUB，界面会先提示确认。
- 桌面端使用系统 split DNS，只把 `.snet` 查询交给中继HUB。
- Android VPN 自动使用中继HUB DNS；标准 WireGuard 配置自动写入 `DNS = 10.88.x.254`。
- 未启用 DNS 或没有中继HUB 时，`.snet` 域名不可用，其他功能不受影响。

### 兼容性

- 与 `shared/v1.4.6-test1`、`server/v1.4.6-test1` 配套。
- 旧网络启动时自动补充 DNS 子域；旧客户端忽略新字段。
