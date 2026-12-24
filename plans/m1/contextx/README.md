# contextx · 请求上下文

移植 Hyperf 3.2.9 的 `Hyperf\Context\Context` 协程分支。上游实现见 `src/context/src/Context.php`，生命周期见 `docs/zh-cn/coroutine.md` 的「协程上下文」，按键复制示例见 `docs/zh-cn/annotation.md`。

每次请求调用 `ctx := contextx.New(r.Context())`。在新 goroutine 中需要独立作用域时，先调用 `child := contextx.New(ctx)`。需要传递请求标识时，再调用 `contextx.Copy(child, ctx, "request_id")` 并检查错误。直接传入同一个 ctx 或通过 `context.WithCancel` 派生时，调用方共享同一个作用域。新作用域仍继承 Go 原有的上下文值、取消信号和截止时间。

| Go API | 可观察行为 |
| --- | --- |
| `Set(ctx, key, value)` | 写入或覆盖，返回 error。缺少作用域时返回 `ErrNoScope`。PHP 返回写入值。 |
| `Get(ctx, key, fallback)`、`Has(ctx, key)` | 缺失、无作用域和 nil（含带类型的 nil）均返回默认值或 false。零、false、空字符串均保留。 |
| `Destroy(ctx, key)` | 删除指定键，重复调用安全。 |
| `Copy(dst, src, keys...)` | 以来源快照**替换**目标全部内容。省略键时复制全部，指定键但没有匹配项时清空目标。无来源作用域时保持原样，有来源但目标无作用域时返回 `ErrNoScope`。 |

锁保护键表。跨作用域复制先读取来源快照，再整体替换目标。两步之间允许其他写入。引用值采用浅复制，共享可变对象的同步由调用方负责。Go 作用域在上下文引用释放后由 GC 回收，取消不会清空数据。本阶段未实现协程 ID 查找、非协程全局存储、自动识别 goroutine、`override`、`getOrSet`、`getContainer` 或宏。

## 验证

在 Go 模块根目录执行。PHP 端需要启用 Swoole，并指向已安装 Hyperf 依赖的 Composer 自动加载文件。两个探针分别在父子协程和父子 goroutine 中执行相同操作，输出有序 JSON 数组。

~~~sh
go test -race ./contextx/...
php -d swoole.use_shortname=Off contextx/probe.php /path/to/vendor/autoload.php
go run ./contextx/cmd/probe
~~~
