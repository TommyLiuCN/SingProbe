# SingProbe 开发交接

**状态为暂停。** 仓库分支 `work`，首个开发快照，目标版本 v0.1.0。本次仅保存已有进度，不发布版本。版本常量和包版本代表开发目标。恢复时以 Git 提交、锁文件和本页验收记录为准，工作区旧二进制可能早于最后的迁移和校验修改。

## 快照包含的内容

| 模块 | 接手入口 | 现状与边界 |
| --- | --- | --- |
| 控制端 | `cmd/singprobe`、`internal/api` | HTTP、会话、探针上报、浏览器 WebSocket、定时告警及清理已有实现。启动参数见 `-help`。API 与入口包还没有专门的 Go 测试。 |
| 存储 | `internal/store`、`internal/model` | SQLite WAL，按顺序执行监测、告警、冷却记录三个迁移。节点密钥以摘要存储。任务启停与调整频率保留排期。 |
| Linux 探针 | `cmd/singprobe-agent`、`internal/agent`、`internal/policy` | 实现心跳、机器信息、ICMP、TCP、DNS、HTTP(S)、TLS、下载限额与 UDP 路径。远端任务还需匹配探针本地授权。空授权列表仅允许心跳与缺测上报。 |
| 历史与评测 | `internal/analysis` | 分服务统计、权重评分、北京时间高峰窗口、历史压缩、清理与 CSV、JSON、HTML 导出已有实现及测试。保留期外缺测口径需在界面复核。 |
| 模拟和告警 | `internal/demo`、`internal/alerts` | 三条模拟线路、30 天场景和实时刷新。事件、冷却、恢复、加密通知配置和发件箱已有实现。模拟环境禁用外发。 |
| 控制台 | `web/src` | 已有登录、导航、图表组件、节点与任务表单。概览、节点列表、详情、监测、对比、历史共六页有源码，未做完整浏览器验收。 |
| 自动化 | `e2e/tests`、Go 各包的 `*_test.go` | Playwright 已有安全、仪表盘、分析和管理流程用例。完整运行依赖嵌入前端的新控制端。 |

## 已做验证与实际限制

- 保存快照时复核了 `go test -count=1 ./internal/{policy,store,analysis,alerts,demo} ./cmd/... ./internal/api` 和 `go test -count=1 -v ./internal/agent`。有测试的包均通过，入口和 API 包只验证编译。使用 Linux、Go 1.26.12。探针测试需要本地回环套接字。
- 已在本地构建两个 Go 程序，启动演示 API 并请求健康检查和三节点 24 小时分析。一次模拟样本中洛杉矶节点的 8 次失败与 2 次缺测分开计数。此结果不能用于评价真实服务商。
- 之前的 API 构建通过了 3 项 Playwright 安全测试。之后修改过 JSON 校验、会话配置及冷却迁移，下一阶段应先重建再全量复测。尚未完成最终竞态检查、全页面交互或性能验收。
- 本机不能成功发送非特权 ICMP Echo，已验证权限不足返回 `missing/permission`，并测试模拟报文。TCP、HTTP(S)、TLS、限量下载和路径有本地回环测试。没有进行公网测量、真实 VPS 部署、真实 Telegram 或 Webhook 发送。
- 保存时在 `web/` 运行 `tsc --noEmit` 报 TS2307，缺少 `src/pages/Events.tsx` 和 `src/pages/Settings.tsx`。`src/main.tsx` 引用的 `base.css`、`layout.css`、`charts.css`、`pages.css`、`responsive.css` 均未交付。前端单测脚本尚无对应测试文件。根路径暂无可用的打包界面。
- 尚缺正式 OpenAPI、Dockerfile、Compose、systemd、Makefile、GitHub Actions、许可证文件、完整部署与性能验收报告。原架构建议 MIT，发布前确认许可并补齐文件。不得据此快照宣称可生产部署。

## 下一阶段分工

以下为建议责任角色，没有后台任务在继续执行。每组在自己的目录开发，以 [v1 契约](contract.md) 和 `internal/model/model.go` 为共同依据。涉及跨模块字段变化时，由集成负责人同步修改契约、前后端类型、测试与 OpenAPI。

| 优先级 | 角色与范围 | 下一项工作 | 完成条件 |
| --- | --- | --- | --- |
| P0 | 前端，`web/` | 补两个页面、五份样式、主题与响应式布局。接通告警规则、渠道保密输入、权重和保留期。补时间与空值单测。 | `npm test` 和 `npm run build` 通过，八页可访问，模拟标识始终可见。 |
| P0 | 后端与契约，`internal/api`、`cmd/singprobe` | 补会话、同源、WS、错误响应、密钥文件、限流与维护任务测试。核对字段并写 OpenAPI。 | 旧库升级保留冷却时间，越权操作被拒，注销后 WS 失效，无凭据回显。 |
| P1 | 探针与安全，`internal/agent`、`internal/policy` | 补安装与协议口径文档。验证空授权、DNS 地址固定、下载重启预算、轮换吊销和受限主机资源。 | 在隔离环境跑实际二进制，无外部目标访问，分别记录 ICMP 成功或权限限制。 |
| P1 | 分析与告警，`internal/analysis`、`internal/alerts`、`internal/demo` | 核对过期窗口、跨午夜、已归档精度、冷却与恢复的联动。验证导出与页面同口径。 | 清理前后可解释，同一服务的数据可核对，模拟导出明确标注，模拟发件箱为空。 |
| P1 | 验收，`e2e/` | 补真实二进制本地接入，复测认证、三态样本、图表交互、筛选与导出、暗色及小屏。 | 桌面、平板、手机用例全量通过，无外网依赖或明文密钥产物。 |
| P2 | 发布与集成，根构建文件、`deploy/`、`.github/`、`docs/` | 完成镜像、Compose、systemd、CI、许可证、部署和备份说明。测量 CPU、RSS、启动时间、数据库体积及查询耗时。 | 从干净检出可构建并启动，生产空实例与演示实例分离，验收报告附命令、实测条件和限制。 |

## 恢复顺序

1. **恢复基线。** 先从 `work` 重新构建，见[根 README](../README.md)。Linux 需 Go 1.26、CGO、C 编译器和 Node.js 22.18 以上，建议 Node.js 24。检查两个 npm 锁文件。禁止复用或提交旧数据库和密钥。
2. **并行完成 P0。** 前端按现有 Hash 路由和组件补齐页面，后端同时补测试及契约。探针、分析与验收组可以先做不依赖界面的隔离测试。
3. **集成 P1。** 从根目录执行下列命令。当前快照在前端步骤会阻塞，禁止跳过构建后拿旧程序作为验收证据。

   ```sh
   go test -count=1 ./...
   go test -race ./...
   go vet ./...
   (cd web && npm ci && npm test && npm run build)
   mkdir -p bin
   CGO_ENABLED=1 go build -tags ui -o bin/singprobe ./cmd/singprobe
   CGO_ENABLED=0 go build -o bin/singprobe-agent ./cmd/singprobe-agent
   (cd e2e && npm ci && npm test)
   ```

   Playwright 的 Chromium 安装见 [e2e 说明](../e2e/README.md)。集成时分别检查新库、旧库升级、无数据、模拟以及本地探针上报。失败修复后重跑相关用例和完整回归。
4. **完成 P2 后再决定发布。** 实测 Compose 和 Linux 服务，记录无法验证的环境。没有实际完成的步骤不得标记通过。用户未授权访问真实 VPS 或使用真实通知凭据。

## 交接注意事项

- 生产配置使用 `SP_ADMIN_PASSWORD_FILE` 或 `SP_ADMIN_PASSWORD` 二选一。口令长 12–128 字节。HTTPS 反代需设置 `SP_PUBLIC_ORIGIN`。通知使用数据库外的 32 字节加密密钥，默认路径为数据库路径追加 `.key`，备份与权限必须独立管理。
- 探针从 `SP_AGENT_TOKEN_FILE` 读取密钥，本地授权由 `SP_AGENT_ALLOW` 控制。控制端服务地址使用 HTTPS，只有字面量回环 IP 可使用 HTTP。不要为通过测试而关闭地址过滤或放宽速率限制。
- 只在同一目标、方向、协议和地址族下比较。下载服务独立选择。失败影响可用率，缺测不算失败，未知数值不得填零。模拟与生产库不得混用。
