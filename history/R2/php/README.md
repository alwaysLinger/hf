# PHP 对照服务与行为探针

本目录可单独复制到新机器。实验使用真实的 Hyperf 启动、扫描、依赖注入、HTTP 请求链和连接池。性能样本与组件行为探针分开运行，后者的缓存、重试、事务切面等开销没有计入接口压测。

## 安装与核验

需要 Linux x86-64、Bash、curl、tar、xz、gzip、sha256sum、cmp、Python 3（含 sqlite3）和有效的 CA 证书。安装时需能访问 GitHub 发布页、codeload.github.com、getcomposer.org 和 Composer 锁文件引用的依赖源。安装不依赖系统 PHP、Composer 或全局扩展。以下命令在本目录执行。

~~~bash
export HYPERF_PHP_HOME="$(mktemp -d)/runtime"
bash setup.sh
bash probe.sh > "$HYPERF_PHP_HOME/behavior-new.json"
python3 smoke.py > "$HYPERF_PHP_HOME/smoke-new.json"
cmp behavior.json "$HYPERF_PHP_HOME/behavior-new.json"
cmp smoke.json "$HYPERF_PHP_HOME/smoke-new.json"
~~~

`HYPERF_PHP_HOME` 须为绝对路径，默认 `/tmp/hfphp-app`。安装脚本创建此目录，遇到已有目录会停止。若安装中途失败，修复网络等原因后选新目录重试。同一个 shell 内继续执行启动命令。安装脚本将服务源码与配置复制到安装目录的 `root`，此后修改当前目录的业务代码需要用新目录重新安装才能生效。探针在独立临时目录中运行，HTTP 冒烟脚本自行分配回环端口和临时数据库。两个脚本在断言失败时返回非零状态。仓库内两个 JSON 文件保留本次实测的逐项期望值、观测值与判定结果。

| 来源 | 本次固定版本与用途 |
| --- | --- |
| [hyperf/hyperf](https://github.com/hyperf/hyperf/tree/111f4122bbd2551726df980a01c040e88bdb4d09) | v3.2.9，33 个本地组件通过 Composer 的 path 仓库指向同一份主仓源码。版本标记统一设为 3.2.9，单组件在 Packagist 的最新标签可能不同。 |
| [hyperf/hyperf-skeleton](https://github.com/hyperf/hyperf-skeleton/tree/855dd7ef145d9e1e3d0500d958ac55d51cbf6ef0) | v3.2.0，沿用入口、容器初始化与 AbstractController。覆盖服务配置、业务类、依赖清单，删去未使用的直接依赖与开发依赖，加入 retry 和 database-sqlite。骨架许可文本见 LICENSE.hyperf-skeleton。 |
| [swoole-cli](https://github.com/swoole/swoole-cli/releases/tag/v6.3.2.0) | v6.3.2.0 静态 Linux x64 包，实测 PHP 8.4.27、Swoole 6.3.2、PDO SQLite 3.43.2。 |
| [Composer](https://getcomposer.org/download/2.11.4/composer.phar) | 2.11.4，按 composer.lock 安装 75 个包，禁用开发依赖、插件与脚本。独立仓库的 hyperf/engine 为 v2.15.1。 |

`setup.sh` 对四份下载文件校验 SHA-256。若相邻目录存在 Go 版 `../lead/schema.sql` 和 `../lead/queries.sql`，安装时逐字节比较本目录 `sql/` 的副本。生成自动加载文件时能看到骨架 `installer/resources` 中模板不符合 PSR-4 的跳过提示。服务与探针均从各自的 app 目录加载。

## 运行 HTTP 服务

~~~bash
PORT=19501 DB_PATH="$HYPERF_PHP_HOME/demo.sqlite" bash start.sh
~~~

服务在前台运行，仅监听 127.0.0.1。端口默认 19501。数据库默认位于安装目录的 `lead.sqlite`，相对路径按启动命令的当前目录解析。启动时创建缺失的表，已有记录保留，重复实验应选新的数据库文件。另开终端执行下列请求。

~~~bash
curl -i http://127.0.0.1:19501/ping
curl -i -H 'Content-Type: application/json' -d '{"tenant":"t1","id":"1","fail":false}' http://127.0.0.1:19501/submit
curl -i -H 'Content-Type: application/json' -d '{"tenant":"t1","id":"1"}' http://127.0.0.1:19501/submit
curl -i -H 'Content-Type: application/json' -d '{"tenant":"t1","id":"2","fail":true}' http://127.0.0.1:19501/submit
curl -i -X POST http://127.0.0.1:19501/consume
curl -i -X POST http://127.0.0.1:19501/consume
~~~

在新库上，ping 返回 `{"ok":true}`。同一租户、同一 ID 的两次提交依次返回 `created=true`、`created=false`，都回显原始 tenant 与 id。二者必须为字符串，按 PHP trim 判空，最长各 128 字节，写入时保留原值。PHP trim 与 Go strings.TrimSpace 对部分空白字符的判断有差异。新 ID 传 `fail=true` 会触发第二次写入的 CHECK 约束错误并返回 500，两次写入均回滚。重复 ID 跳过第二次写入。最后两次消费依次得到 `handled=true`、`handled=false`。

## 结果及可比范围

- 本环境中 Swoole 常规服务器初始化网卡时 `getifaddrs()` 返回 `Operation not permitted`。实际运行的是 Hyperf 的单进程 `CoroutineServer`，底层为 `Swoole\Coroutine\Http\Server`，使用 `Hyperf\HttpServer\Server::onRequest`、属性路由与骨架基类注入。结果只代表此运行模式，多进程、进程管理及默认部署性能待另测。
- HTTP 控制器从 Hyperf 连接池取得 PDO，连接数限为 1，SQLite 采用 WAL、NORMAL、busy_timeout 5000 毫秒和外键约束。提交显式执行 `BEGIN IMMEDIATE`，各条 SQL 按次准备。Go 侧 SQLite 为 3.50.4，驱动和引擎版本均有差异。吞吐差异无法单独归因于语言或框架。
- 每次 `POST /consume` 最多领取一条到期事件，租期 5 秒。领取、按租户与 ID 幂等插入本地 notifications、按尝试次数确认分别提交。这里模拟了落库通知，未接入外部消息系统，也未证明外部副作用只执行一次。
- `smoke.json` 的 17 项断言全部通过。真实 HTTP 请求覆盖 ping、HEAD、404、405、400、新建、重复、跨租户、强制失败、两次消费和空队列。另查 WAL 模式、三张表精确键集合与待消费数量。两条成功记录均留下完整数据，失败键在三张表中均不存在。
- `behavior.json` 的 23 项断言全部通过，覆盖下表的自定义探针。它们只验证所列样例，未运行 Hyperf 官方全量测试。

| 组件 | 直接观测 | 对 Go 实现的约束 |
| --- | --- | --- |
| 代理与容器 | 加载代理文件，get 重用对象，make 得到新对象，构造注入与属性注入得到同一 CacheManager，Value 读取 sqlite | 明确区分共享依赖与工厂，并保留依赖身份测试。 |
| 切面顺序 | 优先级 30 和 10 的两个切面依次记录 outer+、inner+、method、inner-、outer- | 较高优先级在外层，退出顺序反转。 |
| 事务自调用 | 仅 save 标注 Transactional。外层通过 `$this->save(...)` 的成功、失败与直接调用失败三条路径，方法内事务深度均为 1。失败后两表只保留成功键，最终深度为 0 | 只在外部接口包装事务容易漏掉内部调用。显式拆分事务入口并测试第二次写入失败。 |
| 内存缓存 | Cacheable 连续读值得到 1、1、2。两个 CacheEvict 键在进入方法前都已删除，抛异常后重读得到 3、4 | 删除发生在方法体之前，失败也未恢复。需固定失效时机。 |
| 重试 | maxAttempts=2、base=0，第二次调用成功 | 该样例仅验证尝试次数，未覆盖退避与并发。 |
| 路由 | DispatcherFactory 读取 A5、B9、A7 三个中间件声明，注册结果为 B、A，HEAD 回退 GET | 检查去重与排序。此处读取路由注册结果，未通过 HTTP 执行这两个测试中间件。 |
| 协程上下文 | create 子协程未获取两个父值，fork 指定 tenant 后只复制 t1，子协程改写后父值仍为 t1 | 子任务显式决定复制哪些值。只验证标量，未验证对象深拷贝。 |
