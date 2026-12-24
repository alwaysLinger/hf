# config 配置仓库

移植 Hyperf 3.2.9 的内存配置读写。调用方将已合并的配置传给 `config.New`，零值 `Repository` 也可使用。

~~~go
cfg := config.New(nil)
cfg.Set("client.request.timeout", 10)
timeout := cfg.Get("client.request.timeout", 3) // int(10)
cfg.Set("client.request.token", nil)
exists := cfg.Has("client.request.token") // true
~~~

## 行为

- `Get`、`Set` 始终按点分段，保留空段。写入时会把路径中间的标量或 nil 替换成容器。已有值为 nil、false 或 0 时仍返回原值。仅在缺失时求值 `func() any` 类型的默认参数，执行时已释放锁。
- `Has` 先检查根层完整字面量键，再逐段检查，星号按普通字符处理。因此只有根键 `"a.b"` 时，`Has("a.b")` 为真，`Get("a.b", 3)` 返回 3。
- `Get("servers.*.port", -1)` 按列表顺序取端口，缺少端口的位置为 nil，多层星号合并结果。`Set("servers.*.port", 80)` 一次更新已有成员。列表索引从 0 开始，`01` 与 `1` 不同。稀疏写入转为字符串键映射，跳过的键保持缺失。

## 边界

配置树限于无环的 `map[string]any`、`[]any`、标量和 nil。`New`、`Set` 复制输入，`Get` 命中后返回快照。单次操作并发安全，调用方应避免在传入期间修改输入。其他容器类型或指针不提供深拷贝及路径访问保证。Go 映射没有插入顺序，星号读取映射时按键的字典序排列。需按 PHP 数组顺序读取时传入 `[]any`。空映射与空列表在 Go 中保持区分。

范围不含 ConfigFactory 扫描文件和合并、环境变量加载、注解注入、全局容器助手及 PHP 对象属性访问。

## 对照与复验

Hyperf 仓库中的相关路径如下。

- `src/config/src/Config.php` 和 `src/contract/src/ConfigInterface.php` 定义入口。
- `src/collection/src/Functions.php` 的 `data_get`、`data_set` 和 `value` 实现读写和默认值处理。`src/collection/src/Arr.php` 的 `has`、`exists` 和 `collapse` 处理存在性及结果合并。
- `docs/zh-cn/config.md` 介绍配置文件结构和访问方式。

从 Go 模块根目录执行。PHP 探针需要已安装上游 `hyperf/config` 的 Composer 自动加载文件。两端按相同顺序输出 JSON 观测数组，比较解析后的值，忽略对象字段顺序。

~~~sh
go test -race ./config/...
go run ./config/cmd/probe
php -d swoole.use_shortname=Off config/probe.php /path/to/vendor/autoload.php
~~~
