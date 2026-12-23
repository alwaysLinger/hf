# Hyperf 对照服务与停写快照

本目录沿用第二轮的业务类、配置、SQL、初始化代码、Composer 清单和锁文件、启动脚本。安装脚本仅去掉了复制第二轮组件探针的命令。没有打包 PHP 可执行文件或依赖目录。实际请求走 Hyperf 的属性路由、控制器和连接池，后台是单进程 Swoole 协程 HTTP 服务及 SQLite WAL。

## 复跑

从本目录执行。已有同版本的安装可直接运行第二段命令。新安装需要 Linux x86-64、Bash、curl、tar、xz、gzip、sha256sum、cmp、有效的 CA 证书和依赖下载网络。安装脚本会拒绝覆盖已有目录，所选路径须为绝对路径。

~~~bash
export HYPERF_PHP_HOME="$(mktemp -d)/runtime"
bash setup.sh
~~~

使用带 sqlite3 的 Python 3.9 或更新版本。默认安装目录是 `/tmp/hfphp-app`。本次复跑使用已有安装，未重新下载依赖。探针先逐字节对比安装目录下的业务源码、配置、SQL、初始化代码、依赖清单和锁文件。

~~~bash
out="$(mktemp -d)"
python3 probe.py --out "$out"
for file in replay.json final.json snapshot.json raw.json; do
    cmp "observed/$file" "$out/$file" || exit 1
done
~~~

首次独立采集的四份输出在 `observed/`。在相同安装上再次执行，四份文件逐字节相同。探针在临时目录中复用已安装的依赖，分两次启停服务，各自拥有独立缓存、PID、动态回环端口和全新数据库。确认本次 PID 和监听日志匹配后才向 127.0.0.1 请求 /ping。异常退出也会终止并等待服务进程，清理临时目录。状态、响应、表记录或汇总不符时以非零状态退出。

安装脚本固定 Hyperf v3.2.9、hyperf-skeleton v3.2.0、Swoole CLI v6.3.2.0 和 Composer 2.11.4，校验四份下载文件的 SHA-256。骨架许可证见 `LICENSE.hyperf-skeleton`。本次运行读到 PHP 8.4.27、Swoole 6.3.2、PDO SQLite 3.43.2。

## 回放与核验

| 文件 | 内容 |
| --- | --- |
| `replay.json` | 按顺序发送 51 个 POST。请求头为 `Content-Type: application/json`，将 body 字符串直接按 UTF-8 发送。/consume 使用空请求体。status 和 response 分别是实测状态码和解析后的 JSON 对象。 |
| `final.json` | 第一套数据库停服后从 outbox 提取的 14 个键，done 均为 true。 |
| `snapshot.json` | 第二套数据库停服后从 outbox 提取的 5 个键，已完成 2 个，待处理 3 个。 |
| `raw.json` | 运行时版本、摘要、每条业务请求的原始请求和响应正文、响应类型、状态码、各表行数与待处理数、两库停服后的三表数据投影。另录两条返回文本的请求。 |

每条请求的预期取自 `probe.py` 的固定用例和按插入顺序推进的消费状态。逐条核验状态码与 JSON 字段、值和类型，并用单独的 SQLite 只读事务核验外键、WAL、leads 与 outbox 的全部键、notifications 与已完成键的一致性。每行 outbox 还核对版本、租约和尝试次数。停服后再查一遍。原始记录的 leads 与 notifications 按 tenant、id 排列，outbox 依次为 tenant、id、done、version、lease_us、attempts。导出按 tenant、id 排序，排除时间戳、临时路径和端口。

第一轮 36 次提交有 14 次创建、2 次重复、18 次参数错误和 2 次写入失败。失败用例让第二次写入违反 CHECK 约束，一条随后重试成功，另一条在三表中始终不存在。消费 14 次均返回 handled=true，第 15 次返回 false。

- PHP 按原始字节限制两个键各不超过 128 字节。trim 只用于判空，写入和回显都保留原值，大小写及首尾空格可区分。纯 NUL、垂直制表符会判空，纯换页符和不换行空格可通过。
- `fail:null` 与缺省等效。字符串或数字类型的 fail 返回 400。重复键带 `fail:true` 时跳过第二次写入，返回 200 和 created=false。
- 截断 JSON 与连续两个 JSON 对象由 Hyperf 提前拒绝，两次均返回 400 和 `text/html`，正文为 `Invalid JSON data in request body: Syntax error`。两条均在 PHP 侧独立核验并保存于 `raw.json` 的 `baseline.non_json`，不计入 51 条 JSON 回放。

## 离线迁移边界

第二套库按 t1/1、t2/1、t1/2、租户甲/订单-42、t3/3 的顺序提交，再消费两次，等待 PHP 进程退出后执行只读导出。已处理键为 t1/1 和 t2/1，余下三键均未尝试、无租约。导出只保留 tenant、id 和布尔值 done。按键排序会丢失原始入队顺序，不保留创建和送达时间、重试历史或进行中的租约。此实验只验证静止状态下的键和完成标记，未覆盖在线切换、并发写入和外部通知投递。
