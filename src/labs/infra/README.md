# M3 本地数据库环境

本目录仅含安装、启动、停止脚本和下载清单。安装时从 MySQL 官方 Debian 仓库、Debian 软件仓库及 PingCAP TiUP 镜像下载固定版本，校验 SHA-256 后解包到新目录。使用 Debian 13 x86-64 普通用户，准备 Bash、Python 3.10+、curl、dpkg-deb、tar、sha256sum 和约 1.5 GiB 空间。无需系统级安装。停止脚本依赖 Linux 的 /proc 和 pidfd。

| 实例 | 地址 | 说明 |
| --- | --- | --- |
| MySQL Community Server 8.4.13 | 127.0.0.1:13306 | Debian 包 8.4.13.1，InnoDB，关闭 binlog，时区 +00:00 |
| Redis 8.0.2 | 127.0.0.1:16379 | 关闭持久化，无认证，限定在隔离测试机的回环网络 |
| TiDB Community v8.5.4 | 127.0.0.1:14000 | 可选，单进程 unistore。只验证 SQL 接口，未覆盖 PD、TiKV、多节点一致性、故障转移 |

两套 SQL 实例均使用测试库 `m3test`，用户 `m3`，口令 `m3test`，仅授权该库。本地测试账号与 Redis 适合独立沙箱，勿在共享宿主或面向公网的环境使用。端口已被占用时脚本会退出。请勿指向现有数据目录。测试库的初始字符集为 utf8mb4，排序规则为 utf8mb4_bin。

## 复测

在本目录执行。仅测试 MySQL 和 Redis 时，省略安装参数 `--tidb` 和 TiDB 启动行。第一次安装使用全新目录。之后可重复启动和停止，SQL 数据保留，Redis 数据随实例退出清空。

~~~bash
set -eu
lab="$(mktemp -d)/m3db"
bash setup.sh "$lab" --tidb
trap 'bash stop.sh "$lab"' EXIT
bash start.sh "$lab"
bash tidb-start.sh "$lab"
export PATH="$lab/base/usr/bin:$PATH"
export LD_LIBRARY_PATH="$lab/base/usr/lib/x86_64-linux-gnu"
redis-cli -h 127.0.0.1 -p 16379 ping
for port in 13306 14000
do
    MYSQL_PWD=m3test mysql --no-defaults --protocol=tcp -h127.0.0.1 -P"$port" -um3 m3test -N -e 'SELECT version(), database(), current_user()'
done
~~~

在退出当前 shell 前运行项目验证命令。在每次命令都隔离网络的环境中，请将启动、测试、停止放在同一个 Bash 脚本里。手动停止时运行 `bash stop.sh "$lab"`。停止脚本检查进程对应的可执行文件和工作目录后发送 SIGTERM，保留目录供查看日志。下载失败或首次启动中断时使用新的目录重试。

安装清单固定版本和校验值。若上游下架对应包，需自行准备相同文件或重建并复核清单。无需把临时目录或安装包加入应用源码中。
