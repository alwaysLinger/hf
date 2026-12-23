# G0-C 本地 MySQL 实验

实验使用 Oracle MySQL Community Server 8.4.13。服务只监听 `127.0.0.1:33417`，库名和用户名均为 `g0c`，密码为 `localtest`。这些固定凭据只适合隔离的单用户临时环境。实验账号只有 `g0c.*` 范围内的权限。数据库默认使用 InnoDB、REPEATABLE READ 和 `utf8mb4_0900_ai_ci`。

## 运行

从项目根目录执行。已验证的环境是 Debian 13 amd64，使用普通用户、Bash、curl、dpkg-deb、sha256sum、flock 和 openssl。系统需有标准 C/C++、OpenSSL 3、libnuma、zlib、libzstd 和 libtinfo 运行库。首次运行需要访问 MySQL 和 Debian 软件仓库，建议预留 500 MiB 磁盘空间。

~~~bash
# 验证版本、连接目标及授权
bash lab/mysql/mysql.sh run bash lab/mysql/mysql.sh check

# 运行独立的建表、写入、回滚、删表检验
bash lab/mysql/mysql.sh run bash lab/mysql/mysql.sh sql --verbose --batch < lab/mysql/smoke.sql

# 运行整个实验
bash lab/mysql/mysql.sh run bash lab/run.sh
~~~

`run` 在同一个会话内启动数据库，等待实验账号能执行查询后运行所给命令。命令结束时，脚本向自己启动的 mysqld 发送 SIGTERM 并等待进程退出。子命令失败时脚本也会执行停机流程。若要交互查询，执行下列命令，输入 `exit` 即可结束。

~~~bash
bash lab/mysql/mysql.sh run bash lab/mysql/mysql.sh sql
~~~

在 `run` 已启动的子脚本中，直接执行 `bash lab/mysql/mysql.sh sql -e 'SELECT VERSION()'`，避免重复启动实例。默认工作目录是项目根目录旁边的 `../workg0c/mysql`。该目录保留本次数据，供下次启动复用。需要独立的空库时，先执行 `export G0C_MYSQL_HOME="$(mktemp -d)"`，再运行上述命令。工作目录必须归当前用户所有，权限为 700。发生启动错误时检查工作目录中的 `mysql.log`。脚本不会修改系统安装的 MySQL 配置。

## 校验记录与适用范围

- `smoke.sql` 和 `smoke.log` 记录了 SQL 与实际输出。事务内写入一行，回滚后行数从 1 变为 0，删表后查询元数据得到 0 张同名表。
- `packages.sha256` 固定了三份 Debian 包的仓库相对路径与 SHA-256。首次运行自动下载并校验，也可提前执行 `bash lab/mysql/mysql.sh fetch`。文件仅在工作目录内解包。归档版本若已下架，可将清单中同名且摘要一致的包放入工作目录，再执行 `fetch`。
- `verification.log` 记录了本次准备环境时的签名、索引摘要、包摘要校验结果与版本输出。MySQL 的 trixie 仓库使用 [MySQL 发布公钥](https://repo.mysql.com/RPM-GPG-KEY-mysql-2025) 校验 [InRelease](https://repo.mysql.com/apt/debian/dists/trixie/InRelease)，再校验 [MySQL 8.4 LTS 索引](https://repo.mysql.com/apt/debian/dists/trixie/mysql-8.4-lts/binary-amd64/Packages.gz)。Debian 仓库使用系统自带密钥环校验 [InRelease](https://deb.debian.org/debian/dists/trixie/InRelease) 和 [main 索引](https://deb.debian.org/debian/dists/trixie/main/binary-amd64/Packages.xz)。复现实验时 `fetch` 直接校验随附清单中的包摘要，避免仓库索引更新改变测试版本。
- 数据目录初始化阶段禁用网络。首次启动脚本为 root 设置随机密码并锁定账号，随后以实验账号测试。为兼容隔离环境，关闭 Unix 套接字与 MySQL X 协议。本实验也关闭了二进制日志，不能据此推断复制、基于日志的恢复或生产性能表现。
