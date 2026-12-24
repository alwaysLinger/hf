# M19 · 跨字段校验和数组条件

沿用 [M8 表单与授权](../../m8/docs/validation-resource.md) 的 `Validate`、`FormRequest` 和 `*validation.Errors`。新增 [12 个规则](../../../src/validation/relations.go)，可和旧规则一起使用。以下示例只要求发货行提供地址，同时校验订单确认码。

~~~go
fields := []validation.Field{
    {Path: "rows", Rules: []validation.Rule{validation.Required(), validation.Array()}},
    {Path: "rows.*.mode", Rules: []validation.Rule{validation.Required(), validation.String()}},
    {Path: "rows.*.address", Rules: []validation.Rule{
        validation.RequiredIf("rows.*.mode", "ship", "courier"),
        validation.String(),
    }},
    {Path: "pin", Rules: []validation.Rule{validation.Required(), validation.Confirmed()}},
}
err := validation.Validate(input, fields...)
~~~

`rows.2.mode` 等于 `"ship"` 且该行缺少 `address` 时，`Fields["rows.2.address"]` 包含 `required_if`。其他行不会触发这一行的条件。

| 规则 | 通过条件 |
| --- | --- |
| `Present()` / `Missing()` | 键存在 / 键不存在。显式 `null` 算存在 |
| `Filled()` | 键缺失，或者值非空 |
| `Same(path)` / `Different(paths...)` | 对方存在且值相等 / 每个引用都存在且值均与当前字段不同 |
| `Confirmed()` | 展开后的字段路径加 `_confirmation` 指向存在且相等的值 |
| `RequiredIf(path, values...)` / `RequiredUnless(path, values...)` | 对方命中任一候选值时 / 未命中时，当前值必须非空 |
| `RequiredWith(paths...)` / `RequiredWithAll(paths...)` | 任一 / 全部引用非空时，当前值必须非空 |
| `RequiredWithout(paths...)` / `RequiredWithoutAll(paths...)` | 任一 / 全部引用缺失或为空时，当前值必须非空 |

- 非空沿用 `Required` 的定义。`null`、去除 Unicode 空白后为空的字符串、空数组和空对象为空，`false` 和 `0` 非空。存在性、`Filled` 和所有必填规则在字段缺失或设置 `Nullable` 且值为 `null` 时仍执行，失败即停止该字段。`Same`、`Different`、`Confirmed` 可搭配 `Required` 防止字段缺失。
- 引用从根对象开始。`groups.*.lines.*.qty` 引用 `groups.*.enabled` 时只绑定第一层索引，引用 `groups.*.lines.*.sku` 时绑定两层。目标路径的星号只展开数组。引用路径先替换成对应索引，再按键访问。比如第一个目标引用 `flags.*.required`，既能读取数组首项，也能读取对象的字面键 `"0"`。要求引用必须为列表时，请另配 `Array()`。空数组或缺少父数组时不展开，需在父字段单独校验。引用的星号多于目标、无效路径、空参数列表或非标量候选值会返回 `ErrRules`。
- 比较基于 JSON 归一化后的类型与值。数字按 `json.Number` 文本比较，`1` 和 `1.0` 可能不同。条件候选值可用字符串、布尔、数字和 `nil`。缺失键不命中 `nil`，显式 `null` 会命中。要保留字段存在性，请使用 `json.RawMessage` 或 `UseNumber` 解码得到的对象。

## 同输入验证

[Go 用例](../../../src/validation/relations_test.go) 将相同输入传给 [PHP 入口](../../../src/validation/testdata/relations.php)，对两端分别断言展开后的失败路径、规则码和顺序。42 例中 37 例一致，含多层索引、零值、可空字段和 PHP 的 `integer:strict`、`boolean:strict`。另 5 例固定保留以下差异。

| 输入及规则 | Go | Hyperf v3.2.9 |
| --- | --- | --- |
| `x="7"`，`integer` | 失败 | 通过 |
| `x=1`，`boolean` | 失败 | 通过 |
| `id="1"`，`x` 缺失，Go 候选值为数字 `1`，PHP 用 `required_if:id,1` | 通过 | 失败 |
| `x=null`，`y` 缺失，`same:y` | 失败 | 通过 |
| `x="  "`，`y="a"`，`same:y` | 失败 | 略过空白值，通过 |

差分只覆盖表中规则及样本，不保证 PHP 的宽松类型转换、关联数组键顺序、对象通配符、键名转义或空白定义一致。未覆盖数据库、文件上传、翻译消息和完整规则字符串解析。表单授权仍由调用者显式配置。

在仓库根运行。第一条不需 PHP。第二条要求 `HYPERF_PHP_HOME` 指向已准备的隔离运行时绝对目录，包含 `bin/php`、`root/vendor/autoload.php` 和 `hyperf` 源码。开启后 PHP 加载或断言失败会直接报错。

~~~sh
GOWORK=off go test -race -mod=readonly -count=1 -run '^TestM19' ./src/validation
GOWORK=off M19_PHP=1 go test -race -mod=readonly -count=1 -v -run '^TestM19' ./src/validation
~~~

基线为 Hyperf v3.2.9 的 [验证器文档](https://github.com/hyperf/hyperf/blob/v3.2.9/docs/zh-cn/validation.md)、[Validator.php](https://github.com/hyperf/hyperf/blob/v3.2.9/src/validation/src/Validator.php) 和 [ValidatesAttributes.php](https://github.com/hyperf/hyperf/blob/v3.2.9/src/validation/src/Concerns/ValidatesAttributes.php)。
