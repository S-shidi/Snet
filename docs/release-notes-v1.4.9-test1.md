<!-- release-notes-v1.4.9-test1 -->

## v1.4.9-test1

### Relay：刷新 ticket 时平滑切换会话

- 客户端刷新 Relay ticket 时，新 SessionID 先进入 pending 状态，旧会话继续承载流量。
- 向所有存活 relay 发送 HELLO，全部 ACK 后才切换 SessionID。
- 切换期间不再把 relay link 标记为未就绪，也不会清零 `lastRecv`。
- 最长等待 10 秒；未 ACK 的链路单独降级重连，不阻塞其他链路。
- 需要配套 `server/v1.4.9-test1`；服务端会保留旧 relay session 到过期或空闲超时。

### 测试

- `go test ./...`
- `go vet ./...`
- `go test -race ./internal/client`
- 服务端集成测试通过
