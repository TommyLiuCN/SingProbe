# SingProbe

SingProbe 是轻量、自托管的分布式 VPS 网络质量监测与评测平台。一个 Go 控制端提供 React 控制台、API 和 SQLite 存储，每台 VPS 上的独立 Linux 探针主动连接控制端，无需为探针开放入站端口。

**[v0.1.0 正式版](https://github.com/TommyLiuCN/SingProbe/releases/tag/v0.1.0)** 已发布。首次部署下载[完整安装包](https://github.com/TommyLiuCN/SingProbe/releases/download/v0.1.0/singprobe-v0.1.0-linux-amd64.tar.gz)，已有控制端则可单独[下载探针](https://github.com/TommyLiuCN/SingProbe/releases/download/v0.1.0/singprobe-agent-v0.1.0-linux-amd64.tar.gz)。

- 查看延迟、丢包、可用率、网络路径和受限下载吞吐量。探针只对明确授权的目标发起测量。
- 按同一目标和时间窗口比较节点，查看高峰表现与评分。缺测单独展示，不计为失败。
- 配置事件、恢复通知与历史保留策略，导出 CSV、JSON 或 HTML 报告。

## 下载安装 v0.1.0

预编译包适用于 **Linux x86-64（amd64）**，无需安装 Go 或 Node.js。完整包包含控制端、Web 控制台和探针。控制端使用 glibc，编译目标为 2.17。独立探针为静态链接程序。两个包均附带 systemd 服务文件、安装文档和许可证。

在空目录中执行以下命令。首次部署保留 `pkg=singprobe`。只安装探针时，将第一行改为 `pkg=singprobe-agent`。命令会下载所选包和 [SHA256SUMS](https://github.com/TommyLiuCN/SingProbe/releases/download/v0.1.0/SHA256SUMS)，校验通过后解压并显示版本。

```sh
pkg=singprobe
base=https://github.com/TommyLiuCN/SingProbe/releases/download/v0.1.0
bundle="${pkg}-v0.1.0-linux-amd64"
curl -fsSL "$base/$bundle.tar.gz" -o "$bundle.tar.gz" &&
curl -fsSL "$base/SHA256SUMS" -o SHA256SUMS &&
sha256sum --check --ignore-missing SHA256SUMS &&
tar -xzf "$bundle.tar.gz" &&
cd "$bundle" &&
"./bin/$pkg" -version
```

看到 `OK` 和版本号 `0.1.0` 后，继续在解压目录操作。校验失败时请停止安装，重新下载安装包和同一版本的校验文件。

### 用完整包试用

```sh
demo_dir=$(mktemp -d) &&
./bin/singprobe -demo -addr 127.0.0.1:9001 -db "$demo_dir/demo.db"
```

在同一台机器打开 [http://127.0.0.1:9001/](http://127.0.0.1:9001/)，按 Ctrl+C 停止。演示无需登录，只显示模拟数据。请勿将演示端口暴露到公网或复用生产数据库。

### 安装为 systemd 服务

预编译包已包含 `bin/` 和 `deploy/systemd/`。从解压目录执行 [systemd 指南](docs/systemd.md)中的安装步骤，先创建 `/etc/singprobe`，**跳过 `make controller` 和 `make agent`**。

1. **控制端主机**准备 12 至 128 字节的单行管理员口令文件，把 `ADMIN_FILE` 设为该文件路径，按[控制端安装步骤](docs/systemd.md#控制端)启用服务。运行 `/usr/local/bin/singprobe -check` 检查健康状态。默认监听 `127.0.0.1:9000`。
2. **探针主机**先在控制台「VPS 列表」添加节点，将一次性显示的密钥保存到探针主机的私有文件。把 `TOKEN_FILE` 设为该文件路径，在 `/etc/singprobe/agent.env` 配置 `SP_AGENT_SERVER`，再按[独立探针安装步骤](docs/systemd.md#独立探针)启用服务。跨主机连接前须先配置[控制端 HTTPS 反向代理](docs/deployment.md)。
3. **验证接入**时先留空 `SP_AGENT_ALLOW`，在控制台确认节点上线。随后只给获准测量的目标配置探针本地授权和控制端任务。

## 用 Docker Compose 查看演示

Compose 需要[下载 v0.1.0 源码](https://github.com/TommyLiuCN/SingProbe/archive/refs/tags/v0.1.0.tar.gz)。在解压后的源码根目录运行 `docker compose up -d --build demo`，服务健康后访问 [本机演示](http://127.0.0.1:9001/)。用 `docker compose stop demo` 停止演示。

演示首次启动会为三个节点生成 30 天[模拟记录](docs/demo.md)，不会执行实际网络测量。只想试用时请明确指定 `demo`，省略服务名会选择生产控制端。没有 Docker 时可[从源码构建](#在-linux-上构建带控制台的控制端)。

正式部署请按 [Compose 指南](docs/docker.md)设置独立的管理员口令文件和数据目录，并为远程管理和探针接入配置 [HTTPS 与 WebSocket](docs/deployment.md)。无论采用哪种安装方式，上线或升级前都应演练[备份与恢复](docs/backup.md)。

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

- [开发进度与正式版验证记录](docs/progress.md) · [发布前验收报告](docs/acceptance.md)。真实 VPS、外发通知与生产部署尚未验证。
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
