# 公网访问认证

公网访问映射可选启用入口基础认证（用户名/密码）和 IP 白名单。

## 配置项

- `authMode`：`none`（默认）或 `basic`
- `authUser`：基础认证用户名（1–64 位字母、数字、`.`、`_`、`-`）
- `authPassword`：只写字段，至少 8 位；更新时留空表示保留原密码
- `allowIps`：IP 或 CIDR 列表，最多 32 条；空列表表示不限制

示例：

```json
{
  "targetNodeId": "node-id",
  "domain": "nas.example.com",
  "scheme": "http",
  "port": 8080,
  "authMode": "basic",
  "authUser": "alice",
  "authPassword": "a-strong-password",
  "allowIps": ["203.0.113.10", "203.0.113.0/24"]
}
```

## 行为

- 未启用认证的旧映射保持原行为。
- `basic` 开启后，未认证请求返回 401；IP 不在白名单返回 403。
- 密码只以 bcrypt hash 存在服务端与 edge 配置中，客户端 API 不返回 hash。
- `snet-edge` 将所有公网访问请求写入 `<edge-data>/caddy/access.log`（JSON lines），不记录 Authorization/Cookie。
- 网络 owner 与 admin 均可配置公网访问；member 不可管理。
