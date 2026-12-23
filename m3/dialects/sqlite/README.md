# SQLite 专项

在本目录执行，需先按上级项目的 PHP 安装说明准备运行时，并设置 HYPERF_PHP_HOME。另需 Go 1.26+、C 编译器、Python 3、Bash。首次运行会下载 go.sum 固定的驱动，已有模块缓存时可以设置 GOPROXY=off 离线运行。输出目录需尚不存在。

~~~bash
bash run.sh /tmp/m3-sqlite-results
~~~

PHP 端使用 Hyperf Database SQLite 3.2.9 的 SQLiteConnector、SQLiteConnection、查询构建器和事务方法。Go 端用 database/sql 和 mattn/go-sqlite3 v1.14.32。各自创建独立 SQLite 文件，随后交换文件读取，比较整数、引号、汉字、SQL NULL、空字符串以及行顺序。每个数据库句柄限制为一个连接，第二个句柄提供独立的并发观察点。

| 实测 | 判据 |
| --- | --- |
| 两个内存连接 | 首个建表，另一个看不到 |
| 缺失文件 | Hyperf 拒绝。Go 默认会创建文件，改用 mode=rw 后同样拒绝。原始差异单独保存在 go.json |
| 表结构与写入回滚 | 事务中 4 列 2 行，回滚后 3 列 1 行 |
| 两连接争写 | 第二个连接读到原值，等待上限 35ms 时写入报 SQLITE_BUSY 5。释放锁后重试成功 |
| 双向读取 | 双方都读到相同 2 行，保留 NULL 和空字符串的区别 |

evidence 对应 Go 1.26.12，evidence-go127 对应 Go 1.27.0，后者运行使用 CGO_CFLAGS=-O0。每个版本均为 7 项双端比较加 2 个方向的文件交换，合计 9 项。两端 SQLite 引擎版本分别为 3.43.2 和 3.50.4。未测试共享缓存、WAL、多进程锁或大规模 DDL。该子模块独立于框架主链。
