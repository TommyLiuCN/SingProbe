# SingProbe 开发进度

**[v0.1.0 正式版](https://github.com/TommyLiuCN/SingProbe/releases/tag/v0.1.0) 已于 2026-12-28 发布** · P2 部署与交付完成 · 公开仓库 `TommyLiuCN/SingProbe` · 默认分支 `main` · 开发分支 `work`

- 接管基线 `f8350a3` 已有 Go 控制端、SQLite、独立探针、模拟引擎、分析、告警及六个控制台页面。范围和限制见 [交接清单](handoff.md)。
- **P0、P1、P2 共 24 项均已完成并验证。** 当前无进行中任务。下一版本与任务范围待用户指定。
- 真实 VPS、外发通知、实体手机、生产部署和跨版本回滚仍未验证。[验收报告](acceptance.md)保留发布前记录，发布及远端 CI 结果见下文。
- 续做时先读本页，检查分支与工作区。单代理，每次“继续”只做一项，局部验证、检查差异、更新本页并本地提交后停止。未经授权不推送、不创建 PR、不打标签、不发布、不部署、不外发通知、不访问真实测量目标。

## v0.1.0 下载与安装

- 首次部署下载 [Linux amd64 完整包](https://github.com/TommyLiuCN/SingProbe/releases/download/v0.1.0/singprobe-v0.1.0-linux-amd64.tar.gz)。已有控制端时下载[独立探针包](https://github.com/TommyLiuCN/SingProbe/releases/download/v0.1.0/singprobe-agent-v0.1.0-linux-amd64.tar.gz)。两个包共用 [SHA256SUMS](https://github.com/TommyLiuCN/SingProbe/releases/download/v0.1.0/SHA256SUMS)。
- 按 [README 安装步骤](../README.md#下载安装-v010)校验并解压。完整包可直接运行本机演示。正式安装按 [systemd 指南](systemd.md)操作，跳过两条 `make` 命令。使用 [Compose](docker.md) 时从标签 `v0.1.0` 的源码构建，本次未发布容器镜像。
- [x] 发布标签 `v0.1.0` 指向 [`35aa1e5`](https://github.com/TommyLiuCN/SingProbe/commit/35aa1e531481845a0e8dbf59bc466ff256e76a69)。该提交的 [work CI](https://github.com/TommyLiuCN/SingProbe/actions/runs/50834750398) 和 [main CI](https://github.com/TommyLiuCN/SingProbe/actions/runs/52285661337) 均通过。
- [x] 两个安装包均附许可证和第三方声明。匿名下载三个附件，逐字节比对和 SHA-256 校验通过。WSL Ubuntu 试装验证了 17 个嵌入资源、登录、空授权探针连续心跳及同版本数据库与通知密钥恢复。

状态约定为 `[ ]` 待开始、`[~]` 进行中、`[x]` 已完成并验证、`[!]` 存在阻塞、`[-]` 已实现但尚未验证。

## 任务与验收

| P0 核心功能 | P1 集成与质量保障 | P2 部署与交付 |
| --- | --- | --- |
| [x] P0-01 事件筛选、规则保存与渠道保密输入 | [x] P1-01 构建嵌入前端的控制端并检查资源 | [x] P2-01 Makefile 构建与测试入口可用 |
| [x] P0-02 系统设置可保存高峰时段、权重及保留期 | [x] P1-02 演示环境八页可访问且标明模拟 | [x] P2-02 Dockerfile 与 Compose 可构建、启动 |
| [x] P0-03 基础样式、布局和明暗主题切换 | [x] P1-03 隔离验证节点、注册、轮换与吊销 | [x] P2-03 Linux systemd 服务启停验证 |
| [x] P0-04 图表、页面样式与小屏布局检查 | [x] P1-04 核对监测、分析及评分结果 | [x] P2-04 GitHub Actions 配置及本地检查 |
| [x] P0-05 修复类型错误并通过前端构建 | [x] P1-05 验证告警、恢复通知、冷却与清理 | [x] P2-05 实测资源占用及性能 |
| [x] P0-06 前端时间、空值等核心单测通过 | [x] P1-06 核对 CSV、JSON、HTML 导出 | [x] P2-06 完善 README、部署指南和 MIT 许可证 |
| [x] P0-07 后端 API、认证、WebSocket 测试通过 | [x] P1-07 Playwright 桌面、移动用例通过 | [x] P2-07 全量测试与本机隔离部署验收 |
| [x] P0-08 OpenAPI 与 v1 契约和实现一致 | [x] P1-08 安全审查及必要修复复测 | [x] P2-08 v0.1.0 验收报告和发布清单 |

## 验证与待办

- 最近验证（发布后文档更新）在 WSL Ubuntu 的两个空目录分别按 README 下载完整包和探针包，校验、解压和版本检查均通过。完整包演示显示 3 个模拟节点。标签源码包包含 Compose 配置与 Dockerfile。两份文档的本地链接及锚点检查通过。
- P2-08 核对[验收报告](acceptance.md)、版本、链接和[第三方清单](deployment.md#分发前的许可核对)。离线生成草稿，23 份文件与 SQLite 声明匹配，6 项异常检查通过。
- P2-07 从 `793182f` 干净源码通过 vet、Go 89 项及竞态复测、前端 19 项、嵌入检查和 Linux Playwright 16 项。systemd 重启与 429 自动恢复、仓库镜像 Compose 重建和新项目备份恢复均通过。详见[实测记录及限制](validation.md)。
- P2-06 核对 [MIT 文本](../LICENSE)、文档链接及 14 段 Shell 示例。WSL 隔离实测 Nginx HTTPS 登录、跨源拒绝、WebSocket 101、空授权探针心跳及[备份恢复](backup.md)。原生文件操作与 Compose 测试卷通过完整性、WAL、密钥配对和非空目录保护检查。
- P2-05 见[性能基线与复测命令](performance.md)。WSL 干净构建，空库控制端空闲 RSS 15.80 MiB，空授权探针 7.79 MiB。9 项 Go 基准各 3 组，默认和限单核共 180 次回环查询均通过，30 天 P95 分别为 116.33 和 130.44 ms。临时资源已清理。未测真实 VPS 和多用户并发。
- P2-04 [CI 工作流](../.github/workflows/ci.yml) 通过 actionlint 1.7.12、Shell 语法和 Make 顺序预演。WSL 复核安装、类型检查和用例发现，全套浏览器用例已在 P2-07 本机补验。
- P2-03 两份 [systemd 服务文件](systemd.md) 通过 `systemd-analyze verify`。WSL Ubuntu 的 systemd 259 以临时服务名、独立账户和隔离路径实测非 root 启停、回环心跳、原进程换钥和重启持久化。数据库、通知密钥和探针状态目录保留，日志未出现测试凭据。临时资源已清理，未验证真机开机自启。
- P2-02 在 WSL 隔离环境用 Docker 29.1.3、Compose 2.40.3 构建并启动[控制端、演示和探针](docker.md)。检查健康状态、登录、只读根文件系统、非 root 用户及构建上下文过滤。重建后两库仍隔离，通知密钥未改变，停止并移除容器后四个卷保留。探针经本地测试 HTTPS 代理完成心跳，空授权、无测量目标。临时引擎、凭据和测试卷已清理，未部署至 VPS。
- P2-01 用 WSL GNU Make 4.4.1 调用 Windows Go、Zig 和 npm，在隔离副本离线构建 Linux 控制端和探针。19 项前端单测、嵌入检查、策略模块定向测试、竞态检查及 vet 通过。启动回环演示后 17 个资源逐字节一致。验证了前端失败阻止打包、锁文件更新触发安装、清理保留数据库和依赖。E2E 仅列出 16 项，未重跑全套。
- P1-08 完成[本地安全审查](security.md)，收紧关键请求头校验并补充本地敏感文件忽略规则。WSL Ubuntu 通过 40 项 Go 定向竞态测试，API 模块 `go vet` 通过。重建控制端后，Windows 5 项、Linux 2 项 Playwright 定向用例通过。OpenAPI 解析比对仅两处说明变化。
- P1-07 通过 E2E 类型检查及全部 [16 项 Playwright 用例](../e2e/README.md)。Windows 原生控制端通过 14 项，含 Chrome 在 1440、320、375、820 像素下逐页检查八页导航、节点详情往返和横向溢出。WSL Ubuntu 通过 2 项独立 Linux 探针用例。移动端为触控模拟，未测真机。
- P1-06 通过 6 项 Go 定向测试、E2E 类型检查和 1 项 Playwright 真实下载用例。Windows Chrome 连接 WSL 隔离演示库，核对三种文件的响应头、文件名、模拟标识、区间、JSON 序列和 HTML 汇总。独立解析 ICMP、TCP、吞吐量 CSV 共 969 行，19,380 个字段值与分析接口一致，含空值和零值。生产模式使用临时空库验证。
- P1-05 在 WSL Ubuntu 通过 23 项定向竞态测试，覆盖告警与恢复配对、缺测、冷却、重试和清理。通知仅由内存接收端验证。实际控制端将临时演示库的原始和汇总保留期缩短到 1 天和 7 天，清除 369 条过期事件，保留活动提醒，归档前后评分一致。延长保留期并重启后，已清理数据未重建或计为缺测，SQLite 完整性检查通过。
- P1-04 通过 13 项 Linux 探针测试（含 IPv4/IPv6 回环 ICMP 和路径）、5 项分析测试、3 项 Playwright 用例及 E2E 类型检查。核对成功、失败、缺测、跨午夜分组、六项评分及页面显示。独立复算 3 个节点 24 小时的 4,392 条模拟样本，972 个指标值与接口一致。未测外网。
- P1-03 通过 E2E 类型检查和 [3 项定向用例](../e2e/README.md)。Windows Chrome 在临时生产模式库完成节点增删改、轮换及吊销。WSL Ubuntu 实跑独立 Linux 探针，首次上线、原进程换钥、吊销后重新发放和空授权拒测均通过。轮换、吊销和删除后失效的密钥均返回 401。未访问外部测量目标。
- P1-02 用 WSL Ubuntu 运行 Linux amd64 [演示控制端](demo.md)，Chrome 实查八页的标题、模拟标识和内容，六张图表绘制正常，收到 WebSocket 刷新，无浏览器报错。修正模拟节点误示“密钥有效”，复核三个节点。前端构建、`TestEmbeddedUI`、E2E 类型检查和接入该实例的仪表盘单项测试通过。
- 本机 Windows 直接使用默认临时目录启动演示时仍可能报 SQLite 文件打开失败。同一控制端改用独立可写的 `TEMP`、`TMP` 后启动成功。P1-07 仅隔离测试子进程的临时目录，未改系统设置或控制端行为。默认临时目录失败的具体原因未确认。
- P1-01 通过 `npm run build`、`TestEmbeddedUI` 和 `go vet -tags ui .`。Go 1.26.5、Zig 0.14.1、CGO、`-tags ui` 构建 Windows 与 Linux amd64 控制端。两者分别在 Windows 和 WSL Ubuntu 的空目录中以临时库独立运行，17 个文件逐字节一致，37 处本地引用可解析，健康检查、媒体类型、缓存策略和未登录访问限制通过。未提交构建产物。
- P0-08 [OpenAPI 3.1](openapi.yaml) 通过规范校验，19 条路径、26 个操作与路由一致。核对 41 个模型、17 个 Go 结构体，34 个边界用例和来自隔离 API 测试的 130 条脱敏记录均通过，覆盖所有操作的成功响应。
- P0-07 新增 13 个顶层测试，修复 Windows SQLite 路径及挂载前端时的路由冲突。Windows Go 1.26.5、Zig 0.14.1、CGO 下 `internal/api`、`internal/store`、`cmd/singprobe` 的测试和 `go vet` 通过，API 语句覆盖率 88.6%。
- Windows ThreadSanitizer 启动时分配内存失败。用 Go 和 Zig 交叉编译 Linux amd64 竞态测试程序，在本机 WSL Ubuntu 运行 `TestWebSocket` 通过。未做全量竞态回归。
- P0-06 的 19 项前端单测和含测试的类型检查通过，切换测试进程时区至纽约复测 8 项时间用例通过。
- P0-05 的 `npm run build` 通过，入口、样式和字体引用正常。缺页引起的类型错误已随 P0-01、P0-02 解决。未提交 `dist/`。
- P0-04 使用 Vite、Playwright 和模拟 API 通过 48 个布局场景，覆盖八页、附加页签、320–1440 像素及长文本。
- P0-01 至 P0-03 已分别通过 23、24、33 项隔离界面检查。v1 暂无独立归档字段，事件页依据后端“监控已停用，未确认恢复”后缀区分归档与恢复。
- Vite 仍提示 ECharts 模块超过 500 kB。P2-05 用 Chrome 测 5 轮，设置页未请求该模块，概览按需加载一次（直连 536,201 字节）。保留现有拆分，弱网和反向代理压缩效果未验证。
- 真实 VPS、通知外发与生产部署均未验证。演示数据与生产库须隔离。告警行为见 [告警说明](alerts.md)，API 见 [v1 契约](contract.md)。
