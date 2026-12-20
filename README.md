# SingProbe

自托管的分布式 VPS 网络质量监测与评测平台，目标版本为 v0.1.0。

**开发中。** 控制端可将 React 控制台与 Go API 打包为单个可执行文件。Docker Compose、systemd 和正式安装流程仍待交付。详见[开发进度](docs/progress.md)和[交接清单](docs/handoff.md)。

## 在 Linux 上构建带控制台的控制端

需要 Go 1.26、C 编译器、可用的 CGO 环境，以及 Node.js 22.18 以上和 npm。从仓库根目录执行以下命令。修改前端后须重新构建 `web/dist` 和控制端。

```sh
mkdir -p bin
(cd web && npm ci && npm run build)
go test -tags ui -run '^TestEmbeddedUI$' .
CGO_ENABLED=1 go build -tags ui -o bin/singprobe ./cmd/singprobe
CGO_ENABLED=0 go build -o bin/singprobe-agent ./cmd/singprobe-agent
```

`-tags ui` 将前端资源嵌入 `bin/singprobe`，运行时无需 Node.js 或外置 `web/dist`。独立探针 `bin/singprobe-agent` 无需前端资源。

## 在本机查看演示

演示不需要真实 VPS、密码或通知密钥。启动后访问 [本机控制台](http://127.0.0.1:9000/)。

```sh
./bin/singprobe -demo -addr 127.0.0.1:9000 -db ./data/demo.db
```

在另一个终端查看状态和三台模拟节点的统计。

```sh
curl -fsS http://127.0.0.1:9000/healthz
curl -fsS http://127.0.0.1:9000/api/v1/nodes
curl -fsS 'http://127.0.0.1:9000/api/v1/analysis?target_id=1&bandwidth_target_id=2'
```

所有演示值均为模拟数据。仅在本地运行，按 Ctrl+C 停止。生产库与演示库必须分开。不要将数据文件、探针密钥或通知加密密钥提交到 Git。

## 项目资料

- [架构与设计决策](docs/architecture.md)
- [v1 接口契约](docs/contract.md)
- [OpenAPI 3.1 接口定义](docs/openapi.yaml)
- [演示数据与场景](docs/demo.md)
- [告警与通知](docs/alerts.md)
- [Playwright 测试说明](e2e/README.md)
- [交接、已知限制及阶段验收条件](docs/handoff.md)
