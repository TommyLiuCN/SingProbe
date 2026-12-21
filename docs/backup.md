# 停机备份与恢复

适用于仓库随附的 [systemd 服务](systemd.md) 和 [Compose 配置](docker.md) 的默认路径。自定义了 `SP_DB` 或 `SP_KEY_FILE` 时先核对实际路径。直接运行二进制时，通知密钥默认在数据库路径后追加 `.key`，应单独备份，不能套用下方分目录命令。

| 内容 | systemd 主机 | Compose 卷与卷内文件 |
| --- | --- | --- |
| 生产数据库及附属文件 | `/var/lib/singprobe/data/` | `production-data` 中的 `singprobe.db` 及附属文件 |
| 32 字节通知密钥 | `/var/lib/singprobe/keys/notifications.key` | `notification-keys` 中的 `notifications.key` |
| 探针下载限额状态 | `/var/lib/singprobe-agent/singprobe-agent-state.json` | `agent-state` 中的 `singprobe-agent-state.json` |

管理员口令文件、各节点令牌、服务配置和代理配置应另行安全保管。数据库不能找回节点明文密钥。不要把凭据和备份提交到仓库。演示卷 `demo-data` 不参与生产恢复。

## 1. 停止写入并选择访问方式

先安排停机窗口，记录程序版本、实际路径、卷名和 Compose 项目名，停止向该实例写入的探针。确认没有其他进程使用数据库。本项目使用 SQLite 的 [WAL 模式](https://sqlite.org/wal.html)，仅复制运行中的主库可能遗漏事务。下面的命令在停机后归档整个数据目录，保留同一时刻的附属文件，避免手工拼接不同快照。参见 [SQLite 备份说明第 1.2 节](https://sqlite.org/howtocorrupt.html)。

在独立的 Linux shell 中执行。选择一种方式，后续步骤沿用同一个 `controller_fs` 函数。它只在服务账户下执行指定的文件操作。任一命令失败时，停止操作并检查原因，不要启动不完整的实例。

**systemd** 需要已有的服务账户和状态目录。

```sh
set -eu
sudo systemctl stop singprobe.service
controller_fs() {
    sudo -u singprobe /bin/sh -ec "$1"
}
```

**Compose** 在原项目目录中执行，保持项目名不变。需要已经构建的控制端镜像和可挂载的口令文件。使用[一次性容器](https://docs.docker.com/reference/cli/docker/compose/run/)读取挂载卷，`-T` 保持二进制流完整。

```sh
set -eu
docker compose stop controller
controller_fs() {
    docker compose run --rm --no-deps -T --entrypoint /bin/sh controller -ec "$1"
}
```

## 2. 生成同一批次的两份备份

将 `DB_BACKUPS`、`KEY_BACKUPS` 设为两个已有的私有绝对目录，分别控制访问权限，放在仓库及服务目录之外。使用同一批次号对应数据库和密钥。另存到受保护的备份介质，不应只留在原主机。

```sh
set -eu
umask 077
batch=$(date -u +%Y%m%dT%H%M%SZ)
db_save="${DB_BACKUPS:?请设置数据库备份根目录}/$batch"
key_save="${KEY_BACKUPS:?请设置密钥备份根目录}/$batch"
mkdir -m 0700 "$db_save" "$key_save"
controller_fs 'cd /var/lib/singprobe/data; test -s singprobe.db; tar -cf - .' > "$db_save/data.tar"
controller_fs 'cat /var/lib/singprobe/keys/notifications.key' > "$key_save/notifications.key"
test "$(wc -c < "$key_save/notifications.key")" -eq 32
(cd "$db_save" && sha256sum data.tar > SHA256SUMS)
(cd "$key_save" && sha256sum notifications.key > SHA256SUMS)
printf '备份批次 %s\n' "$batch"
```

## 3. 验证快照

需要宿主机上的 `tar`、`sha256sum` 和 `sqlite3`。恢复已有备份时，将 `db_save`、`key_save` 分别设为同一批次的完整目录路径。仅解包来自可信位置的归档。校验和可发现传输损坏，不能证明备份来源。

```sh
set -eu
umask 077
(cd "${db_save:?}" && sha256sum -c SHA256SUMS)
(cd "${key_save:?}" && sha256sum -c SHA256SUMS)
test "$(wc -c < "$key_save/notifications.key")" -eq 32
check_dir=$(mktemp -d "$db_save/check.XXXXXXXX")
tar -xf "$db_save/data.tar" -C "$check_dir"
test -s "$check_dir/singprobe.db"
test "$(sqlite3 -readonly "$check_dir/singprobe.db" 'PRAGMA integrity_check;')" = ok
printf '完整性检查通过，临时副本位于 %s\n' "$check_dir"
```

检查后清理本次生成的 `check_dir` 临时副本。仅做日常备份时，按第 5 节启动原实例，跳过第 4 节。数据库完整性检查无法确认密钥是否配对，还需定期隔离恢复。

## 4. 恢复到空目录或新卷

使用与备份匹配的程序版本。保留旧库和原卷，先隔离探针、管理入口及通知出口，避免旧的待发消息重复投递。不要通过删除原卷、清空目录或替换错误密钥来通过检查。

- systemd 在新的恢复主机上完成用户、程序、口令文件和单元安装，暂不启动。仅在新位置执行 `sudo install -d -o singprobe -g singprobe -m 0700 /var/lib/singprobe /var/lib/singprobe/data /var/lib/singprobe/keys`。
- Compose 在独立 shell 中设置新的 `COMPOSE_PROJECT_NAME` 和未占用的 `SP_PORT`，导出这两个变量。准备对应版本的镜像、配置和口令文件，用 `docker compose config` 确认项目名、端口和卷均与原实例隔离。不要执行 `docker compose down -v`。

在目标环境重新执行第 1 节对应的停服和函数定义，完成第 3 节验证后执行以下命令。第一次调用只写入原密钥，第二次解包数据库。若中途失败，保留现场，在新的空位置重新恢复。

```sh
set -eu
controller_fs '
    cd /var/lib/singprobe
    test -d data && test -d keys || exit 1
    test -z "$(ls -A data)"
    test -z "$(ls -A keys)"
    umask 077
    cat > keys/notifications.key
    test "$(wc -c < keys/notifications.key)" -eq 32
' < "${key_save:?}/notifications.key"
controller_fs '
    cd /var/lib/singprobe/data
    test -z "$(ls -A)"
    tar -xf -
    test -s singprobe.db
' < "${db_save:?}/data.tar"
```

## 5. 启动与核对

1. 执行 `sudo systemctl start singprobe.service` 或 `docker compose up -d controller`。按[部署指南](deployment.md)检查健康、登录、节点和历史时间范围。已配置加密渠道时，缺少原密钥或密钥不匹配会阻止启动。
2. 恢复旧快照可能撤销后续的密钥轮换或吊销操作。对照变更记录重新吊销或轮换，检查通知渠道和待发事件，再开放接入与通知出口。恢复演练结束后关闭隔离实例。
3. 探针主机迁移前，停止探针并单独保存最新的限额状态文件（若存在）、令牌和授权配置。在新探针第一次启动前恢复，确保运行账户独占读写。不要回退到更早的限额状态。若原状态丢失，先停用下载任务，核实原限额窗口后再决定何时恢复下载。
4. 按节点逐一恢复探针，确认心跳和已有授权任务的状态。避免新旧探针同时使用同一密钥。
