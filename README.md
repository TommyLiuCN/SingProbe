# SingProbe

自托管的分布式 VPS 网络质量监测与评测平台，目标版本为 v0.1.0。

**开发中。** 控制端可将 React 控制台与 Go API 打包为单个可执行文件。可使用 [Docker Compose](docs/docker.md) 启动隔离演示、生产控制端或独立探针，也可在 Linux 上用 [systemd](docs/systemd.md) 分别管理控制端和探针。详见[开发进度](docs/progress.md)和[交接清单](docs/handoff.md)。

## 用 Docker Compose 查看演示

在仓库根目录运行 `docker compose up -d --build demo`，服务健康后访问 [本机演示](http://127.0.0.1:9001/)。该实例只显示模拟数据，无需管理员密码。用 `docker compose stop demo` 停止演示。

## 在 Linux 上构建带控制台的控制端

需要 Go 1.26、C 编译器、可用的 CGO 环境，以及 Node.js 22.18 以上和 npm。安装 GNU Make 后，在仓库根目录执行 `make` 即可构建控制端和探针。首次构建前端或依赖清单、锁文件更新后，Make 会自动执行 `npm ci`。

| 命令 | 用途 |
| --- | --- |
| `make controller` | 构建前端、验证嵌入资源并生成 `bin/singprobe` |
| `make agent` | 单独构建 `bin/singprobe-agent`，无需 Node.js 或 CGO |
| `make test` | 运行 Go 和前端单测，也可分别用 `make test-go`、`make test-web` |
| `make test-go PKGS=./internal/api TEST_FLAGS='-run TestWebSocket'` | 指定 Go 包及测试。测试包选项也适用于 `make race` 和 `make vet` |
| `make e2e` | 重新构建两个程序并运行 [Playwright 验收](e2e/README.md)，可加 `E2E_ARGS=--list` 仅列出用例 |
| `make clean` | 只清除上述两个程序和 `web/dist`，保留数据和依赖 |

[GitHub Actions](.github/workflows/ci.yml) 在向 `work` 或 `main` 推送以及提交或更新拉取请求时运行。Ubuntu 上依次执行 `make vet`、`make test`、`make race`，再安装 Playwright 配套的 Chromium，执行 `make e2e` 构建两个程序并做回环验收。工作流不发布产物或部署服务。

也可在仓库根目录手动执行以下命令。修改前端后须重新构建 `web/dist` 和控制端。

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
- [本机资源占用与性能基线](docs/performance.md)
- [交接、已知限制及阶段验收条件](docs/handoff.md)
