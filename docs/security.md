# v0.1.0 安全审查记录

P1-08 · 2026-12-21 · 本地控制端、独立探针与隔离 SQLite 库

| 核对范围 | 验证内容 | 回归入口 |
| --- | --- | --- |
| 管理端 | 未登录访问受限，登录轮换会话，注销后 WebSocket 失效。写入与握手检查来源。 | [认证和请求头](../internal/api/server_test.go)、[WebSocket](../internal/api/socket_test.go) |
| 探针 | 节点密钥与管理员会话分离。轮换、吊销后旧密钥失效，空授权不发起测量。 | [节点和心跳](../internal/api/resources_test.go)、[独立探针](../e2e/tests/security.spec.ts) |
| 网络目标 | 核对本地授权、混合 DNS 答复拒绝、连接地址固定、禁止跳转及重启后下载预算。 | [目标策略](../internal/policy/policy_test.go)、[测量](../internal/agent/measure_test.go)、[下载预算](../internal/agent/limits_test.go) |
| 敏感配置 | 检查通知密钥创建与恢复、渠道只写字段、失败信息脱敏和演示模式禁发通知。 | [控制端配置](../cmd/singprobe/main_test.go)、[渠道](../internal/alerts/channels_test.go)、[投递](../internal/alerts/deliver_test.go) |
| 导出 | 未登录请求被拒，CSV 处理公式前缀，HTML 转义输入且无需外部资源。 | [导出](../internal/analysis/export_test.go) |

本次改动统一拒绝重复或含义不明确的关键请求头，保留非浏览器客户端省略 `Origin` 的用法。状态码见 [v1 契约](contract.md)。本地令牌文件、SQLite 回滚日志和探针状态锁已加入 Git 忽略规则。

本次只验证项目内的控制逻辑。DNS 与通知测试使用本地替身，未连接外部目标。部署环境的 HTTPS 反向代理、文件权限和真实通知渠道尚未实测。
