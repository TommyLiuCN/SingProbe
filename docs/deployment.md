# SingProbe 部署指南

使用一个控制端管理一份生产 SQLite 数据库。浏览器通过同一站点访问控制台、API 和 WebSocket。每台 VPS 运行一个独立探针，由探针主动连接控制端。只想体验界面时，先用 [本机演示](../README.md#用-docker-compose-查看演示)，不要把免登录演示服务接到公网。

## 1. 启动生产控制端

先准备私有的单行管理员口令文件，长度 12–128 字节，首尾无空白。为控制端准备持久磁盘，单独保管通知加密密钥。不要让多个控制端进程或容器同时使用一个库。若从旧实例迁移，先按[恢复步骤](backup.md)准备数据和原密钥。

| 方式 | 安装与启动 | 设置公开访问源 | 本机健康检查 |
| --- | --- | --- | --- |
| Docker Compose | [控制端服务](docker.md#生产控制端) | 项目 `.env` 中的 `SP_PUBLIC_ORIGIN` | `docker compose exec controller /usr/local/bin/singprobe -check` |
| Linux systemd | [控制端服务](systemd.md#控制端) | `/etc/singprobe/controller.env` 中的 `SP_PUBLIC_ORIGIN` | `/usr/local/bin/singprobe -check` |

两种方式默认都在宿主机的 `127.0.0.1:9000` 提供访问。同一主机选择一种即可。初次启动会迁移数据库并生成通知密钥。健康检查成功后，在本机用 `curl -fsS http://127.0.0.1:9000/healthz` 确认返回 `{"status":"ok"}`。如果修改了端口，使用实际地址。

## 2. 通过 HTTPS 访问

只在本机直接访问时可保留默认的空 `SP_PUBLIC_ORIGIN`。跨主机部署时，把域名指向自己的入口，在宿主机配置受信任的 TLS 证书，保持后端端口仅对回环开放。设置 `SP_PUBLIC_ORIGIN=https://panel.example.com`，替换为浏览器实际访问的源。使用非默认端口时写明端口，不含路径、查询参数或末尾斜杠。

以下 [Nginx WebSocket 代理](https://nginx.org/en/docs/http/websocket.html)示例用于已有的 `http` 块内。替换域名、证书路径和后端端口。保留原始 `Origin`，不要把它统一改写成配置值。该实例占用站点根路径。

```nginx
map $http_upgrade $singprobe_connection {
    default upgrade;
    ''      close;
}

server {
    listen 443 ssl;
    server_name panel.example.com;
    ssl_certificate     /etc/nginx/tls/fullchain.pem;
    ssl_certificate_key /etc/nginx/tls/privkey.pem;

    location / {
        proxy_pass http://127.0.0.1:9000;
        proxy_http_version 1.1;
        proxy_set_header Host $http_host;
        proxy_set_header Upgrade $http_upgrade;
        proxy_set_header Connection $singprobe_connection;
        proxy_read_timeout 90s;
    }
}
```

用 `sudo nginx -t` 检查配置，通过后重载代理。修改公开源后，用 `docker compose up -d controller` 或 `sudo systemctl restart singprobe.service` 应用配置。通过 HTTPS 登录，确认显示生产界面，浏览器网络面板中 `/api/v1/ws` 返回 101。若登录返回 403，先核对协议、域名、端口和浏览器发送的 `Origin`。若登录后反复要求输入口令，检查是否仍在用 HTTP 访问启用了安全 Cookie 的站点。

## 3. 登记并验证探针

1. 在「VPS 列表」中添加节点。将一次性显示的节点密钥安全传至对应 VPS，按 [Compose](docker.md#独立探针) 或 [systemd](systemd.md#独立探针) 安装探针。不要复用其他节点的密钥。
2. 将 `SP_AGENT_SERVER` 设置为控制端的 HTTPS 源，不附加 `/api/v1`。仅字面量回环 IP 允许 HTTP。容器内的 `127.0.0.1` 指向该容器自身。保持 `SP_AGENT_ALLOW` 为空，先确认节点上线，约 15 秒后检查「上次心跳」是否更新。
3. 获得目标授权后，才在探针侧填写逗号分隔的精确主机名、IP 或 `主机:端口`。可用端口限定授权范围。非标准 TCP 端口须显式列出，IPv6 带端口时使用方括号。用 `docker compose up -d agent` 或 `sudo systemctl restart singprobe-agent.service` 应用配置，再在「实时网络监测」的「目标管理」中为对应节点添加并启用同一目标。下载测试另行确认流量预算。
4. 检查最新测量和历史趋势。在线但缺测时，核对目标启用状态、节点分配、本地授权和协议权限。不要通过开放内网目标、清除下载限额或启用特权容器消除缺测。

轮换密钥后旧密钥立即失效。按所选安装方式更换密钥文件并确认新的心跳。丢失密钥时重新签发，退役节点时吊销。启用外发渠道前先核对[告警与通知](alerts.md)，避免在代理日志中记录凭据、请求正文或授权头。

若探针刚上报就重启，同一节点在 3 秒内再次上报会收到 HTTP 429。探针会在下一个约 15 秒的周期自动重试。先观察「上次心跳」是否继续更新。若连续多次返回 429，检查是否有多个进程共用同一节点密钥。见[快速重启实测](validation.md#systemd-实测)。

## 4. 升级与回滚

1. 记录现有版本、二进制或镜像标识、Compose 项目名、配置和服务文件，保留可回退的副本。暂停配置修改和探针写入，完成[停机备份及恢复演练](backup.md)。
2. 先升级控制端。Compose 在原项目目录执行 `docker compose up -d --build controller`。systemd 在停服时按原路径安装新程序，若更改了单元文件则先执行 `sudo systemctl daemon-reload`，再启动服务。首次启动会自动应用未执行的数据库迁移。
3. 核对健康、登录、历史记录、渠道配置和 WebSocket，再逐台升级探针。保留各自的密钥文件、授权列表和下载限额状态，确认心跳后再恢复已授权任务。
4. 若升级失败，停止新进程，保留故障现场。使用升级前的程序、配置和配套备份在空目录或新卷中恢复。旧程序可能拒绝较新的数据库版本。回滚会丢失快照之后的写入，恢复前先核对差异。

## 分发前的许可核对

项目代码采用 [MIT 许可证](../LICENSE)，当前署名为 `Copyright (c) 2026 SingProbe contributors`。下表按 v0.1.0 默认 Linux amd64 构建核对 [Go 模块](../go.mod)、[前端锁文件](../web/package-lock.json)和包内声明。项目许可证另行随附。

| 范围 | 组件、版本及声明来源 |
| --- | --- |
| 两个程序 | Go 1.26.5 的 `LICENSE` 和 `PATENTS`。本次工具链自带的 x/crypto、x/net、x/sys、x/text 对应文件与其一致 |
| 控制端 | gorilla/websocket v1.5.3 的 BSD 两条款及 AUTHORS，go-sqlite3 v1.14.55 的 MIT，以及内置 SQLite 3.55.0 在 `sqlite3-binding.h` 中的声明 |
| 探针 | golang.org/x/net v0.65.0 和 golang.org/x/sys v0.51.0 的 `LICENSE` 和 `PATENTS` |
| 控制台 | React 和 React DOM 19.3.1、scheduler 0.28.0 的 MIT，tslib 2.3.0 的 0BSD 和 `CopyrightNotice.txt` |
| 图表 | ECharts 6.1.0 的 Apache-2.0、`NOTICE`、`licenses/LICENSE-d3`，zrender 6.1.0 的 BSD 三条款 |
| 图标与字体 | lucide-react 1.94.0 的 `LICENSE` 同时含 Lucide 的 ISC 和 Feather 的 MIT。@fontsource-variable/inter 5.3.2 的 Inter 字体采用 OFL-1.1 |
| 注入的前端代码 | Vite 8.4.4 的预加载辅助代码及 Rolldown 1.5.1 的运行时。保留两包的许可和附加声明，文件也列出了构建工具使用的组件 |

在干净源码执行 `make build` 后，可用 Python 3.9 以上版本从仓库根目录离线生成应用声明草稿。保留本次构建的 Go 缓存和 `web/node_modules`。

```sh
set -eu
go version -m bin/singprobe bin/singprobe-agent
notice_dir=$(mktemp -d)
python3 scripts/notices.py > "$notice_dir/THIRD-PARTY-NOTICES.txt"
printf '%s\n' "$notice_dir/THIRD-PARTY-NOTICES.txt"
```

[收集脚本](../scripts/notices.py)按两个程序的默认构建条件运行 `go list`，对照锁文件核验列出的前端包版本。缺少声明、遇到未列入清单的 Go 模块或新增非开发前端包时会停止。仅使用成功生成的草稿。最终仍需对照程序模块、嵌入资源和构建选项复核，另查动态链接库和实际容器基础镜像的系统组件。脚本不会修改程序或镜像。详见[发布清单](acceptance.md#发布清单)。
