# 公网访问认证

公网访问映射可选启用入口认证（基础认证 / PIN 访问码 / OIDC SSO）、IP 白名单以及路径/方法限制。

## 配置项

- `authMode`：`none`（默认）、`basic`、`pin` 或 `oidc`
- `authUser`：基础认证用户名（1–64 位字母、数字、`.`、`_`、`-`）
- `authPassword`：只写字段，至少 8 位；更新时留空表示保留原密码
- `authPin`：只写字段，6–8 位数字访问码；更新时留空表示保留原 PIN
- `allowIps`：IP 或 CIDR 列表，最多 32 条；空列表表示不限制
- `allowMethods`：允许的 HTTP 方法白名单（GET/POST/PUT/PATCH/DELETE/HEAD/OPTIONS）；空表示不限制，未命中返回 405
- `denyPaths`：禁止路径列表（Caddy path 匹配，如 `/admin/*`）；命中返回 403
- `allowedUsers`：OIDC 允许的用户名列表（与 `allowedGroups` 任一匹配即可）
- `allowedGroups`：OIDC 允许的组列表

示例：

```json
{
  "targetNodeId": "node-id",
  "domain": "nas.example.com",
  "scheme": "http",
  "port": 8080,
  "authMode": "oidc",
  "allowedUsers": ["alice@example.com"],
  "allowedGroups": ["snet-users"],
  "allowIps": ["203.0.113.10", "203.0.113.0/24"],
  "allowMethods": ["GET", "POST"],
  "denyPaths": ["/admin/*", "/api/internal/*"]
}
```

## 行为

- 未启用认证的旧映射保持原行为。
- `basic`：未认证返回 401；IP 不在白名单返回 403。密码只以 bcrypt hash 存在服务端与 edge 配置中，API 不返回 hash。
- `pin`：snet-edge 提供 `/__snet_auth/login` 登录页、HMAC 签名 12 小时 Cookie 会话与 `/__snet_auth/logout`；同一域名+IP 每分钟失败超过 5 次返回 429；PIN 只以 bcrypt hash 存储。
- `oidc`：snet-edge 作为 OIDC RP（配置 `SNET_EDGE_OIDC_ISSUER`、`SNET_EDGE_OIDC_CLIENT_ID`、`SNET_EDGE_OIDC_CLIENT_SECRET`，可选 `SNET_EDGE_OIDC_REDIRECT_URL`），回调 `/__snet_auth/oidc/callback`，校验 state/nonce/id_token，按 `allowedUsers` / `allowedGroups` 限制访问者。
- 所有认证路由带通用限流（默认 600 次/分钟/IP）。
- `allowMethods` 未命中返回 405；`denyPaths` 命中返回 403。
- `snet-edge` 将所有公网访问请求写入 `<edge-data>/caddy/access.log`（JSON lines），不记录 Authorization/Cookie。
- 网络 owner 与 admin 均可配置公网访问；member 不可管理。
- 公网认证/限制属于管理边界，不替代上游应用自身的鉴权。
