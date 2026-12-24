# G0-E · 两个原生事件分发器的行为对照

**结论。** 迁移已有事件时，先把必须在写库前后同步完成的校验、允许提前结束的流程、提交后通知分开。两个实现都能按注册顺序执行同级监听器。直接替换分发器可能改变短路条件、错误反馈和通知时机。优先把这些规则写成业务验收用例，现有证据不足以支持另建通用事件框架。

## 范围和证据

[Hyperf 原始记录](../../../../plans/g0e/lab/event/raw/hyperf.json) 包含 15 组观测，[Laravel Go 原始记录](../../../../plans/g0e/lab/event/raw/laravel.json) 包含 19 组。共同的 6 组非事务题都符合预期。其余题按各自接口设计，不能按组数比较优劣。[核验结果](../../../../src/archive/assessment/G0E/lab/event/summary.json) 中的 41 项检查包括版本、源码或模块摘要、用例清单等 7 项元数据核对。本机重新采集一次，两份原始 JSON 和汇总均与首轮逐字节相同。

PHP 直接实例化 Hyperf 3.2.9 的 EventDispatcher 和 ListenerProvider，在 Swoole 协程内运行。Go 直接调用 go.laravel.com v0.5.0 的 event.New 和 Dispatcher.Dispatch。A、B 为具体类型监听器，I 监听其接口。未经过容器、自动发现、HTTP、异步队列或外部系统。

| 业务问题 | Hyperf | Laravel Go |
| --- | --- | --- |
| 相同输入的基础结果 | 空列表正常返回。同级注册 A、I、B 和 A、B、I 均按原序。重复注册 A、A、B 全部执行 | 三种顺序及空列表结果相同。Go 传入指针，换成值后本例不再匹配指针监听器和指针方法集定义的接口 |
| 修改和失败 | 后续回调和调用者均看到修改，返回同一对象。A 抛出异常后跳过 B，调用者接到同一异常 | 指针修改同样可见。A 返回错误后跳过 B，errors.Is 匹配。两处启用 ContinueOnError 后 A、B、I 全部执行，返回错误同时匹配 A、B |
| 优先级和成功停止 | A、I、B 优先级为 −1、10、10 时执行 I、B、A。A 设停止标记后跳过 B。预先设停止仍调用 A。A 返回 false 会继续执行 B | 本版本 Listen 没有对应优先级或 PSR 停止接口。仅修改或预设业务字段 Stopped 都执行 A、B。用普通错误代替成功停止会改变调用者判断 |
| 追加注册 | 首次分发后调用 on 追加 B，同名具体类再次分发仍只有 A。首次分发新子类和重建 provider 后可见 A、B | New 后替换输入切片中的 A 为 B，再追加 I，旧实例两次均只有 A，重建得到 B、I。这里测试构造参数复制，两端没有相同的动态注册 API |
| 请求上下文 | 在同一协程读到请求标记，监听器仅接收事件对象 | 已取消的 ctx 仍传到监听器，可读到请求标记和 context canceled。传 event.Muted(ctx) 无回调。取消和静音是不同操作 |

## 事务边界

两侧分别使用全新内存 SQLite 数据库。PHP 是裸 PDO 事务内调用 Hyperf 分发器，Go 是框架 db.Transaction 内传入回调提供的上下文。两组结果反映各自接线方式，不代表对两个 ORM 的全面测试。

- PHP 普通监听器在提交和主动回滚前都已执行。异常路径由调用者捕获后主动回滚，表中剩 0 行。
- Go 先注册 Listen、再注册 ListenAtDispatch。提交路径中后者在事务内先执行，前者在提交后、Transaction 返回前执行。回滚只执行后者。将后者的错误从事务回调返回后，表中剩 0 行。
- Go 提交后监听器失败，独立连接的日志中记录了失败，Dispatch 和 Transaction 都返回 nil，表中保留 1 行。传错事务外层上下文时两个监听器都会立即执行，即使随后回滚。分发指针后、提交前把值从 before 改为 after，提交后的回调读到 after。

**迁移建议。** 对要求顺序和成功停止的步骤使用显式调用链。需要保留分发时数据的监听器应收到不可变值或深拷贝。需要可靠重试的通知仍须单独验证事务内写入待发记录、幂等和补偿。此处没有测进程崩溃恢复或跨服务送达。

## 复核和复跑

在本目录执行。离线核验只需 Python 3 标准库。脚本会按固定预期独立核对两个 JSON，再输出包含原始摘要的汇总。

~~~bash
python3 verify.py | cmp - summary.json
~~~

实跑使用 Linux x86-64、Go 1.27.0、PHP 8.4.27、Swoole 6.3.2 和 PDO SQLite。默认复用 G0-C 的 /tmp/hfphp-app，也可通过 HYPERF_PHP_HOME 指向同结构的绝对路径。若需要准备独立 PHP 环境，以下两行会下载依赖并校验四个主归档，要求 Bash、curl、tar、xz、gzip、sha256sum 和 CA 证书。安装器沿用 G0-C 锁文件，省略业务文件与服务启动步骤。本轮复用了已安装环境，未重新联网安装。

~~~bash
export HYPERF_PHP_HOME="$(mktemp -d)/runtime"
bash php-runtime/setup.sh
~~~

运行 [PHP 探针](../../../../src/archive/assessment/G0E/lab/event/probe.php) 和 [Go 探针](../../../../src/archive/assessment/G0E/lab/event/main.go)。首次构建 Go 需要依赖下载网络或已填充的模块缓存。运行脚本要求新的输出目录，不覆盖现有证据。相同工具链下可进一步逐字节比对。

~~~bash
out="$(mktemp -d)/replay"
bash run.sh "$out"
diff -r raw "$out/raw"
cmp summary.json "$out/summary.json"
~~~

## 依据

- Hyperf v3.2.9 的 [事件说明](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/docs/zh-cn/event.md)、[EventDispatcher](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/event/src/EventDispatcher.php)、[ListenerProvider](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/event/src/ListenerProvider.php)。[3.1 在线文档](https://hyperf.wiki/3.1/#/zh-cn/event) 仅作概念索引。
- Laravel Go v0.5.0 的 [事件说明](https://github.com/laravel/go-framework/blob/3d3bdf82ab65f12043e4e67ca4ea929e4edaf9aa/docs/events.md)、[分发实现](https://github.com/laravel/go-framework/blob/3d3bdf82ab65f12043e4e67ca4ea929e4edaf9aa/event/event.go)、[事务处理](https://github.com/laravel/go-framework/blob/3d3bdf82ab65f12043e4e67ca4ea929e4edaf9aa/db/tx.go) 和 [在线事务说明](https://laravel.com/go/docs/events#database-transactions)。以锁定源码和实际结果为准。
