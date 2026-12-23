# M3 补充验证　分页与模型监听器

## 结果

使用 MySQL 8.4.13 和 Hyperf v3.2.9 的真实 `Model::query()->paginate()`。按 `id` 升序，每页两条，与独立 Go 实现比较分页器的完整 `toArray()` 输出和 `hasMorePages()`。测试专用路径为 `/`，默认页码参数为 `page`。

| 输入 | ID 列表 | 记录位置 | 总数 | 末页 |
| --- | --- | --- | ---: | ---: |
| 第 1 页 | 1、2 | 1–2 | 5 | 3 |
| 第 2 页 | 3、4 | 3–4 | 5 | 3 |
| 第 3 页 | 5 | 5–5 | 5 | 3 |
| 第 4 页 | 空 | null、null | 5 | 3 |
| 过滤后第 1 页 | 空 | null、null | 0 | 1 |

PHP 从 `hyperf/model-listener` 的 `ConfigProvider` 取得两个真实监听器，按其优先级接入事件分发。探针通过反射实例化 `#[ModelListener]` 并两次调用其 `collectClass`，最终收集到 1 个 `StockListener`。未启动全仓注解扫描。Go 端显式注册同一名字两次，按名字去重，比较对应的保存和批量路径。

| 操作 | 两端观察到的回调 |
| --- | --- |
| 模型新增 | `hook.created → listener.created` |
| 模型实例更新 | `hook.updated → listener.updated` |
| 查询构造器直接更新 | 影响一行，无上述回调。分页回读确认数量从 11 变为 12 |

因此，仅依赖模型回调执行的缓存刷新会漏掉本例的批量更新。批量路径需要独立触发刷新，或通过统一的写入入口处理。未覆盖静默保存、游标分页、任意 URL 参数、HTTP 请求页码解析或 TiDB 的分页器专项。

## 复测

使用 M3 根目录说明启动专用 MySQL，固定地址 `127.0.0.1:13306` 和本地测试库 `m3test`。PHP 与 Go 分别使用连接级临时表 `m3_orm_items`，不会改动订单表。设置已有的 `HYPERF_PHP_HOME`，使用新目录保存结果。

~~~bash
bash php/setup.sh
bash ormcheck/run.sh /tmp/hf-orm-check
~~~

脚本在临时目录复用源码包已附带的驱动代码，使用独立 Go 模块执行 `go vet` 和 `go run -race`。Go 1.26.12 的原始结果位于 `evidence/php.json` 和 `evidence/go.json`，Go 1.27.0 的独立复测位于 `evidence-go127/`。PHP 端通过 Composer 加载锁定的模型监听器，从同一固定源码树注册分页器。原始记录含 6 份 PHP 源文件摘要。

[分页器](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/paginator/src/LengthAwarePaginator.php) · [模型监听器](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/model-listener/src/Listener/ModelEventListener.php) · [监听器收集](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/model-listener/src/Collector/ListenerCollector.php)
