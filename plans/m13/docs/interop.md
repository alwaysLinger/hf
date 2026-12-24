# PHP 与 Go 强类型 JSON-RPC 双向实测

[Go 测试](../../../src/rpc/typed_php_test.go)与 [PHP 夹具](../../../src/rpc/testdata/typed.php) 在本机随机端口建立 HTTP 连接。PHP 加载 Hyperf v3.2.9 的 [DataFormatter](https://github.com/hyperf/hyperf/blob/v3.2.9/src/json-rpc/src/DataFormatter.php) 和 [PathGenerator](https://github.com/hyperf/hyperf/blob/v3.2.9/src/rpc/src/PathGenerator/PathGenerator.php)，将 `App\PricingService` 的 `quote` 方法映射成 `/pricing/quote`。两端均通过 `POST /rpc` 收发 JSON-RPC 2.0 消息。

## 数据约定与结果

订单 ID 取字符串 `"18446744073709551615"`，金额取字符串 `"1234567890123456.7890"`，分别验证超出 PHP 有符号整数范围的 ID 和金额末尾的零均能保留。业务字段 `params.id` 独立于调用编号 `id` 和追踪字段 `context.request_id`。

| 方向 | 实测内容 | 断言 |
| --- | --- | --- |
| PHP → Go | 颠倒字段顺序的命名参数和按 Go 字段声明顺序排列的位置参数 | 两种形式均保留订单和金额。调用编号分别为整数 `9007199254740993` 与字符串 `php-call`，响应保持原类型 |
| PHP → Go | 用数字 42 代替字符串订单 ID，再调用缺失订单 | 前者得到 `-32602` 且不进入处理器，后者保留业务码 `404`、消息及 `data.reason=absent`。四个请求共触发三次业务处理 |
| Go → PHP | `rpc.Invoke` 发送命名参数，PHP 校验 HTTP 请求头、消息上下文与请求正文 | 请求编号及追踪头一致，调用带截止时间。正常结果逐字段匹配 |
| Go → PHP | `formatErrorResponse` 返回业务错误，另一次 `formatResponse` 故意把金额写成数字 | 前者返回 `*rpc.Error` 并保留业务详情，后者返回 `rpc.ErrProtocol`。两次返回的强类型结果都为零值 |

这里的 `404` 是 JSON-RPC 错误码，HTTP 响应码仍为 200。PHP 发送端用标准流发请求，接收端用 Swoole 协程 HTTP 服务器和真实 Hyperf 格式化器。验证范围限于单次调用、参数、结果、错误和追踪元数据。测试没有启动完整 Hyperf 应用或调用其动态代理、服务发现、鉴权中间件及数据库。

## 复测

在仓库根目录执行。已有隔离运行时时将 `HYPERF_PHP_HOME` 指向对应绝对路径，跳过前两行安装命令。首次安装适用 Linux x86-64，并需下载固定版本的依赖。

~~~bash
export HYPERF_PHP_HOME="$(mktemp -d)/runtime"
bash src/archive/m2/verify/php-runtime/setup.sh
GOWORK=off M13_PHP=1 go test -race -count=1 -v ./src/rpc -run '^TestHyperfTyped$'
~~~

未启用 `M13_PHP=1` 时该项显示 `SKIP`，不启动 PHP 进程。启用后须看到两个方向的日志和 `PASS: TestHyperfTyped`。
