# Linux systemd 服务

控制端与探针可部署在不同主机。以下命令用于从仓库根目录首次安装，只执行本机需要的部分。先按 [构建说明](../README.md) 准备工具。服务使用独立的无登录账户，systemd 自动创建权限为 `0700` 的状态目录。

每台主机先运行一次 `sudo install -d -o root -g root -m 0711 /etc/singprobe`。将凭据源文件保存在仓库外，以下变量只填写文件路径。不要将口令或令牌写入服务文件或环境变量。

## 控制端

将 `ADMIN_FILE` 设为管理员口令文件路径。口令为 12 至 128 字节的单行文本，首尾无空白。安装 [singprobe.service](../deploy/systemd/singprobe.service)。

```sh
make controller
sudo useradd --system --user-group --no-create-home --home-dir /var/lib/singprobe --shell /usr/sbin/nologin singprobe
sudo install -m 0755 bin/singprobe /usr/local/bin/singprobe
sudo install -o root -g singprobe -m 0440 "${ADMIN_FILE:?请设置管理员口令文件路径}" /etc/singprobe/admin_password
sudo install -m 0644 deploy/systemd/singprobe.service /etc/systemd/system/
sudo systemctl daemon-reload
sudo systemctl enable --now singprobe.service
```

默认只监听 `127.0.0.1:9000`。待控制端完成初始化后，用 `/usr/local/bin/singprobe -check` 检查健康状态。通过 HTTPS 反向代理访问时，在 `/etc/singprobe/controller.env` 中设置 `SP_PUBLIC_ORIGIN` 为实际公开源，包含协议、域名和可选端口，不带路径。代理需转发 WebSocket。若修改 `SP_ADDR`，健康检查也要传入对应的 `-addr`。

生产库位于 `/var/lib/singprobe/data/singprobe.db`，通知加密密钥位于 `/var/lib/singprobe/keys/notifications.key`。迁移已有实例时，在首次启动前按[停机备份与恢复](backup.md)恢复配套的库和原密钥，确保只有服务账户可读写。不要复用演示库。代理示例、节点登记和升级见[部署指南](deployment.md)。

## 独立探针

在控制端创建节点，将一次性显示的密钥保存到探针主机的私有文件，将 `TOKEN_FILE` 设为该文件路径。准备 `/etc/singprobe/agent.env`，由 root 持有，权限为 `0600`。下面是同机回环配置。

```ini
SP_AGENT_SERVER=http://127.0.0.1:9000
SP_AGENT_ALLOW=
```

跨主机时使用自己的 HTTPS 控制端源。授权列表默认为空，只上报心跳与缺测。仅将已获授权的主机或 `主机:端口` 用逗号分隔后填入 `SP_AGENT_ALLOW`。安装 [singprobe-agent.service](../deploy/systemd/singprobe-agent.service)。

```sh
make agent
sudo useradd --system --user-group --no-create-home --home-dir /var/lib/singprobe-agent --shell /usr/sbin/nologin singprobe-agent
sudo install -m 0755 bin/singprobe-agent /usr/local/bin/singprobe-agent
sudo install -o root -g singprobe-agent -m 0440 "${TOKEN_FILE:?请设置探针密钥文件路径}" /etc/singprobe/agent_token
sudo install -m 0644 deploy/systemd/singprobe-agent.service /etc/systemd/system/
sudo systemctl daemon-reload
sudo systemctl enable --now singprobe-agent.service
```

在控制端确认节点已上线。探针将下载限额保存在 `/var/lib/singprobe-agent/singprobe-agent-state.json`。换钥时把 `TOKEN_FILE` 指向新密钥文件，执行以下命令。探针会在下次心跳前重新读取密钥。

```sh
sudo install -o root -g singprobe-agent -m 0440 "${TOKEN_FILE:?请设置新密钥文件路径}" /etc/singprobe/.agent_token.new
sudo mv -T /etc/singprobe/.agent_token.new /etc/singprobe/agent_token
```

## 启停与检查

修改环境文件或管理员口令后，用 `sudo systemctl restart singprobe.service` 或 `sudo systemctl restart singprobe-agent.service` 重启对应实例。修改服务文件还需先执行 `sudo systemctl daemon-reload`。用 `systemctl status` 和 `journalctl -u` 加服务名检查状态和日志。使用 `sudo systemctl stop` 加服务名停止，状态目录会保留。
