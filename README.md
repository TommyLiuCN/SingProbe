# SingProbe

自托管的分布式 VPS 网络质量监测与评测平台，目标版本为 v0.1.0。

**当前为开发暂停快照。** Go 控制端可以提供 API 和独立的模拟数据。React 控制台尚未构建通过，Docker Compose、systemd 和正式安装流程仍待交付。请先阅读[交接清单与阶段计划](docs/handoff.md)。

## 在 Linux 上查看模拟 API

需要 Go 1.26、C 编译器和可用的 CGO 环境。以下命令从仓库根目录执行。演示不需要真实 VPS、密码或通知密钥。

```sh
mkdir -p bin
CGO_ENABLED=1 go build -o bin/singprobe ./cmd/singprobe
CGO_ENABLED=0 go build -o bin/singprobe-agent ./cmd/singprobe-agent
./bin/singprobe -demo -addr 127.0.0.1:9000 -db ./data/demo.db
```

在另一个终端查看状态和三台模拟节点的统计。

```sh
curl -fsS http://127.0.0.1:9000/healthz
curl -fsS http://127.0.0.1:9000/api/v1/nodes
curl -fsS 'http://127.0.0.1:9000/api/v1/analysis?target_id=1&bandwidth_target_id=2'
```

所有演示值均为模拟数据。仅在本地运行，按 Ctrl+C 停止。该构建不嵌入控制台，当前应从 API 路径访问。生产库与演示库必须分开。不要将数据文件、探针密钥或通知加密密钥提交到 Git。

## 项目资料

- [架构与设计决策](docs/architecture.md)
- [v1 接口契约](docs/contract.md)
- [OpenAPI 3.1 接口定义](docs/openapi.yaml)
- [演示数据与场景](docs/demo.md)
- [告警与通知](docs/alerts.md)
- [Playwright 测试说明](e2e/README.md)
- [交接、已知限制及阶段验收条件](docs/handoff.md)
