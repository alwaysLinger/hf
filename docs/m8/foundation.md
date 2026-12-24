# M8-A · 日志、字符串、宏与 JSON

[应用示例](../../src/templates/modules/transport/ledger.go.tmpl) · [上游对照](../../src/php/foundation.php) · [原始输出](../../plans/m8/foundation-php.json) · [Go 断言](../../src/internal/acceptance/foundation_test.go)

## 命名日志

[logger](../../src/logger) 使用 `log/slog`。工厂按通道和名称缓存实例。将有限的组件名作为缓存键，用派生的 `With` 附加请求字段。调用方持有输出流，并负责在所有请求结束后关闭它。

~~~go
factory, err := logger.New(map[string]logger.Channel{
    "main": {Writer: os.Stderr, Level: slog.LevelInfo, Redact: []string{"token"}},
})
if err != nil {
    return err
}
log, err := factory.Get("orders", "main")
if err != nil {
    return err
}
log.With("order_id", "42").InfoContext(ctx, "order created")
~~~

同一工厂内的通道共用写锁。将 `*slog.LevelVar` 作为 Level 可动态调整过滤级别。Redact 匹配属性和分组名，忽略大小写。日志消息、序列化后的任意对象、其他工厂的输出不会自动过滤。请勿传入原始请求体、凭据或数据库连接信息。

## 字符串和扩展

[stringable.Value](../../src/stringable) 是字符串值类型。`Length` 与 `Substr` 按 Unicode 码点计数。负起点从末尾向前数，负长度表示排除末尾若干码点。组合字符或带修饰符的 emoji 可能占多个码点。`Before` 和 `After` 使用第一次匹配，找不到时返回原值。

[macroable.Registry](../../src/macroable) 的三个类型参数依次为接收者、参数和结果。下面的注册表应由当前应用持有。多个参数可组成一个结构体。

~~~go
var tags macroable.Registry[stringable.Value, string, string]
err := tags.Register("tagged", func(v stringable.Value, prefix string) (string, error) {
    return prefix + ":" + v.Trim().After("-").String(), nil
})
if err != nil {
    return "", err
}
return tags.Call("tagged", " 订单-A42 ", "receipt")
~~~

结果为 `receipt:A42`。同名注册会替换后续调用使用的函数，已开始的调用保留原函数。回调运行时不持有注册表锁。缺失方法可用 `errors.Is(err, macroable.ErrMissing)` 识别。Go 调用显式传递接收者，不修改全局类型或绑定 PHP 私有作用域。

## JSON 约定

[serializer.Encode](../../src/serializer) 使用标准 JSON 编码。`serializer.Decode[T]` 读取一个完整文档，拒绝非法 UTF-8、额外文档和未知结构体字段。动态数值保留为 `json.Number`，业务金额与大整数 ID 建议先约定字符串格式。错误时返回零值。字段名大小写、重复键及 null 按 `encoding/json` 处理。需要区分缺失字段与零值时请用 map 或合适的 DTO。

PHP 对照运行 `LoggerFactory`、`Stringable`、`Macroable`、`JsonPacker` 和 `JsonDeNormalizer`。两个日志通道用空处理器验证对象复用，实际写入、日志过滤、并发和属性处理由 Go 单测覆盖。比对的 JSON 范围为数组与标量，PHP 将字符串 `"42"` 转为整数，Go 直接解码到 int 会失败。没有全量移植 Symfony 归一化器、Monolog 处理器或 PHP 动态调用。

参考 [Hyperf 日志文档](https://hyperf.wiki/3.1/#/zh-cn/logger)、[固定版本源码](https://github.com/hyperf/hyperf/tree/v3.2.9/src) 和 [M8 复测说明](../../plans/m8/README.md)。
