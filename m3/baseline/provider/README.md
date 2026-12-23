# provider 组件配置合并

对应 Hyperf 3.2.9 的 `ProviderConfig::loadProviders`、`ProviderConfig::merge` 和 `PriorityDefinition`。调用方按组件顺序传入函数，或将已得到的配置直接交给 `Merge`。

~~~go
type M = map[string]any
out, err := provider.LoadProviders(
    func() M { return M{"dependencies": M{"Cache": "Local"}} },
    func() M {
        return M{"dependencies": M{
            "Cache": provider.NewPriorityDefinition("Shared", 10),
        }}
    },
)
if err != nil {
    return err
}
def := out["dependencies"].(M)["Cache"].(provider.PriorityDefinition)
chosen := def.GetDefinition() // "Shared"
~~~

## 合并规则

- `LoadProviders` 按顺序逐个调用非 nil 的函数，重复登记会重复执行。回调抛出的 panic 直接向上传播。
- `Merge` 递归合并映射，顺序追加列表，保留重复项。重复的普通标量键会收集成列表，包括 nil、false 和 0。返回值与输入的映射和列表互相独立。
- 只有根层 `dependencies` 使用依赖规则。同名普通字符串以后者为准。一旦出现优先级定义，后续普通字符串会被忽略，即使优先级为负数。
- 同一类保留历次最高优先级，首次登记位置不变。最高分相同的类中，首次登记更晚的类胜出。例如依次登记 A(1)、B(5)、A(5)，最终选择 B。调用 `GetDependencies()` 可查看各类最高分。
- Go 的 `PriorityDefinition.Merge` 返回新值，须接收返回值。PHP 会修改已有对象。Go 不复现跨配置共享 PHP 对象引用导致的副作用。

## 输入范围

普通配置允许无环的 `map[string]any`、`[]any`、字符串、布尔、有符号整数、浮点和 nil。用列表表达 PHP 连续整数键，映射只接受不会被 PHP 转为整数的字符串键。混合非空字符串键与整数键的数组、深度超过 256 的普通配置和不支持的类型会返回错误及空结果。Go 保留空映射与空列表的类型区别。

根层 `dependencies` 必须是 `map[string]any`。依赖值仅支持类名字符串及 `NewPriorityDefinition` 生成的值，类名应使用非数字标识符。包不解析类名，不创建 DI 实例。

本阶段没有实现 Composer 包扫描、PHP 类反射、`ProviderConfig::load` 的静态缓存及 `clear`。PHP 探针通过子类调用真实受保护方法，使用本地测试类。无效 PHP 提供者在 Go 端对应 nil 函数，仅比较跳过后的结果。

## 上游与复验

上游源码见 `src/config/src/ProviderConfig.php` 和 `src/di/src/Definition/PriorityDefinition.php`。组件登记及配置字段见 `docs/zh-cn/component-guide/configprovider.md`。

从 Go 模块根目录执行。PHP 端使用含上游 config 和 di 包的 Composer 自动加载文件。两端探针按相同顺序输出 JSON 数组，可逐项比较解析后的值。

~~~sh
go test -race ./provider/...
go run ./provider/cmd/probe
php -d swoole.use_shortname=Off provider/probe.php /path/to/vendor/autoload.php
~~~
