# Docker Compose 部署

在仓库根目录使用 Docker Engine、BuildKit 和 Compose v2。默认服务为生产控制端，演示和探针需显式选择。三个服务分别使用独立网络，容器以 UID/GID 10001 运行，根文件系统只读。首次构建需要获取基础镜像和项目依赖。只构建镜像可执行 `docker compose build controller agent`，Dockerfile 默认目标为 `controller`。

以下变量可在项目根目录的 `.env` 中设置。口令和令牌只填写宿主机文件路径。切换目录或设置 `COMPOSE_PROJECT_NAME` 会影响卷的选择。接入 HTTPS、登记节点和升级见[部署指南](deployment.md)。

## 本地演示

```sh
docker compose up -d --build demo
docker compose ps demo
```

等待状态变为 `healthy` 后访问 [本机演示](http://127.0.0.1:9001/)。只需演示时，在 `up` 命令中明确指定 `demo`。演示不挂载生产密钥，模拟数据保存在 `demo-data` 卷。用 `docker compose stop demo` 停止演示。

## 生产控制端

1. 将 12 至 128 字节的单行管理员口令存入 `secrets/admin_password`。可用 `SP_ADMIN_PASSWORD_FILE` 指定其他宿主机文件。口令首尾不能有空白。
2. 使用私有目录保存凭据。Compose 按文件挂载密钥，须让容器内 UID 10001 可读。在未启用用户命名空间映射的 Linux Docker 上，可将文件所有者设为 10001，权限设为 `0400`。启用映射时按实际宿主机 UID 设置权限。
3. 如通过 HTTPS 反向代理访问，将 `SP_PUBLIC_ORIGIN` 设为浏览器访问的完整源，例如 `https://panel.example.com`，不带路径和末尾斜杠。代理需转发 WebSocket。

```sh
docker compose up -d --build controller
docker compose ps controller
docker compose exec controller /usr/local/bin/singprobe -check
```

生产控制端默认只发布到 [127.0.0.1:9000](http://127.0.0.1:9000/)。宿主机端口分别用 `SP_PORT` 和 `SP_DEMO_PORT` 设置。远程探针应通过 HTTPS 接入。

SQLite 和通知加密密钥分别保存在 `production-data` 和 `notification-keys` 卷。按[停机备份与恢复](backup.md)配对保存。保留原 Compose 项目名以复用原有卷。普通 `docker compose down` 保留命名卷，附加 `-v` 会删除卷和持久数据。替换管理员口令文件后用 `docker compose up -d --force-recreate controller` 重新挂载。

## 独立探针

在已授权的探针主机上，将节点密钥写入 `secrets/agent_token` 或 `SP_AGENT_TOKEN_FILE` 指定的宿主机文件。权限要求同管理员口令。将 `SP_AGENT_SERVER` 设为控制端 HTTPS 源。仅把获授权的主机名或 `主机:端口` 填入逗号分隔的 `SP_AGENT_ALLOW`，默认留空时只上报心跳与缺测。

```sh
docker compose up -d --build agent
```

替换密钥文件后运行 `docker compose up -d --force-recreate agent` 重新挂载。保留 `agent-state` 卷以延续下载限额。探针使用容器网络，资源统计和路径可能与宿主机不同。受限网络功能按缺测处理，无需特权容器。
