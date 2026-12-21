# SingProbe

SingProbe 是轻量、自托管的分布式 VPS 网络质量监测与评测平台。一个 Go 控制端提供 React 控制台、API 和 SQLite 存储，每台 VPS 上的独立 Linux 探针主动连接控制端，无需为探针开放入站端口。

**v0.1.0 已通过本机隔离验收，尚未发布。** 真实 VPS、外发通知与生产部署尚未验证。详见[验收报告与发布清单](docs/acceptance.md)和[开发记录](docs/progress.md)。

- 查看延迟、丢包、可用率、网络路径和受限下载吞吐量。探针只对明确授权的目标发起测量。
- 按同一目标和时间窗口比较节点，查看高峰表现与评分。缺测单独展示，不计为失败。
- 配置事件、恢复通知与历史保留策略，导出 CSV、JSON 或 HTML 报告。

## 用 Docker Compose 查看演示

在仓库根目录运行 `docker compose up -d --build demo`，服务健康后访问 [本机演示](http://127.0.0.1:9001/)。该实例只显示模拟数据，无需管理员密码。用 `docker compose stop demo` 停止演示。

演示首次启动会为三个节点生成 30 天[模拟记录](docs/demo.md)，不会执行实际网络测量。只想试用时请明确指定 `demo`，省略服务名会选择生产控制端。没有 Docker 时可[从源码构建](#在-linux-上构建带控制台的控制端)。

## 部署自托管实例

1. 按[部署指南](docs/deployment.md)选择 [Docker Compose](docs/docker.md) 或 [Linux systemd](docs/systemd.md)。生产控制端需要独立的管理员口令文件和数据目录，默认只在宿主机回环地址提供服务。
2. 为远程管理和探针接入配置 HTTPS 与 WebSocket。登录后在「VPS 列表」添加节点，把一次性显示的密钥交给对应探针。
3. 先保持探针授权列表为空，确认心跳上线。只对有权测量的目标配置本地授权和控制端任务。上线或升级前演练[备份与恢复](docs/backup.md)。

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

## 用本机构建的程序查看演示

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
- [安全审查与验证边界](docs/security.md)
- [初始交接快照与阶段验收条件](docs/handoff.md)

## 许可证

SingProbe 项目代码采用 [MIT 许可证](LICENSE)。第三方组件保留各自的许可证和版权声明。分发嵌入控制台的程序或镜像时，请一并核对[第三方许可清单](docs/deployment.md#分发前的许可核对)。
