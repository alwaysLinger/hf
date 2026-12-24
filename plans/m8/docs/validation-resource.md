# M8-B · 请求校验与 JSON 资源

[校验源码](../../../src/validation) · [资源源码](../../../src/resource) · [Hyperf 验证器](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/docs/zh-cn/validation.md) · [Hyperf API 资源](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/docs/zh-cn/db/resource.md)

## 校验已解码的请求

在 HTTP 层先限制请求大小、核对媒体类型、解码一个 JSON 对象并拒绝不允许的字段。然后把 DTO 交给 `FormRequest`。下面的公开接口显式允许访问，受保护接口应传入自己的授权函数。

~~~go
type OrderInput struct {
    ID string `json:"id"`
    Lines []struct {
        SKU string `json:"sku"`
    } `json:"lines"`
}

var form = validation.FormRequest[OrderInput]{
    Authorize: validation.Allow,
    Fields: []validation.Field{
        {Path: "id", Rules: []validation.Rule{
            validation.Required(),
            validation.Match(regexp.MustCompile("^[1-9][0-9]*$")),
        }},
        {Path: "lines", Rules: []validation.Rule{validation.Required(), validation.Array()}},
        {Path: "lines.*.sku", Bail: true, Rules: []validation.Rule{
            validation.Required(), validation.Length(1, 32),
            validation.Custom("reserved", func(v any) bool { return v != "ADMIN" }),
        }},
    },
}

func check(ctx context.Context, in OrderInput) error {
    return form.Validate(ctx, in)
}
~~~

- `Authorize(ctx)` 在规则之前执行。缺少授权函数或返回 `false, nil` 得到 `validation.ErrUnauthorized`，HTTP 可映射到 403。授权过程自身的错误和上下文取消原样返回。只校验数据时可调用 `validation.Validate(input, fields...)`。
- 字段失败返回 `*validation.Errors`，HTTP 可映射到 422。用 `errors.As` 提取后按 `Order` 遍历首次失败的字段，再读取 `Fields[path]`。同一字段按规则顺序保留不同错误码。错误中没有原始输入。自定义规则应使用固定公开错误码，文案由调用方翻译。`ErrRules` 代表错误的规则定义，`ErrInput` 代表输入无法编码成 JSON 对象。
- 路径支持 `lines.0.sku` 和 `lines.*.sku`。星号按数组索引展开。缺少或空的数组没有元素，因此需要在父字段另设 `Required`。不支持键名内的点号、星号或对象通配符。
- M8 的缺失值只运行 `Required`。从 [M19](../../m19/docs/validation.md) 起，缺失与 `Nullable` 的 null 也会执行存在性及条件必填等隐式规则。`Required` 拒绝 null、空白字符串、空数组和空对象，允许零和 false。该规则失败时停止同字段检查。`Bail` 在任一规则失败时停止当前字段，保留其他字段的错误。
- 规则看到的是按 JSON 标签重新编码后的值。数字以 `json.Number` 传入，`Integer` 要求可按十进制解析成 int64。`Length` 度量字符串 Unicode 码点数或数组项数。结构体零值和 `omitempty` 可能改变字段是否存在。需要区分缺失、零、null 或数字原始格式时，优先用 `json.Decoder.UseNumber()` 解码到 `map[string]any`。校验不会删除额外字段，不应直接透传整个输入执行写入。

## 选择可公开字段

~~~go
type Row struct {
    ID string
    Amount int
    PrivateNote string
}

type Receipt struct {
    ID string `json:"id"`
    Amount *int `json:"amount,omitempty"`
}

func receipts(rows []Row, page, size, total int, showAmount bool) (resource.Page[Receipt], error) {
    project := func(r Row) Receipt {
        return Receipt{
            ID: r.ID,
            Amount: resource.When(showAmount, func() int { return r.Amount }),
        }
    }
    p, err := resource.Paginate(rows, page, size, total, project)
    if err != nil { return p, err }
    return p.WithLinks(func(n int) string {
        return fmt.Sprintf("/receipts?page=%d&size=%d", n, size)
    }), nil
}
~~~

`Project(row, project)` 直接返回 DTO。`One` 和 `Collection` 包装为 `data`，可另设 `Meta`。空集合输出 `[]`。`When` 在条件为真时才调用取值函数，允许显示金额 0，同时用 nil 和 `omitempty` 隐去无权查看的字段。

`Paginate` 接收当前页的数据与同一快照的总数。页码从 1 开始，总数为 0 时只有空的第 1 页。页码越界、页大小非正、条数不匹配等返回 `resource.ErrPage`，不会执行投影。只有显式使用 `WithLinks` 才生成导航链接，边界上的前一页或后一页为 null。

## 对照与复测

在仓库根目录运行。第二条需要将 `HYPERF_PHP_HOME` 设为已准备好的隔离 Hyperf 运行目录绝对路径，包含 `bin/php`、`root/vendor` 和固定源码 `hyperf/src`。

~~~bash
GOWORK=off go test -race -count=1 ./src/validation ./src/resource
GOWORK=off M8_PHP=1 go test -race -v -count=1 ./src/validation -run '^TestHyperfValidationResource$'
~~~

[PHP 对照程序](../../../src/validation/testdata/reference.php) 直接运行 Hyperf Validator 和 JsonResource 集合，Go 测试解析结果逐项断言。

| 场景 | 对照结果 |
| --- | --- |
| 商品 ID 依序为零、空格、缺少字段，另有布尔值 false | 两端的 required 失败顺序均为 `lines.1.id`、`lines.2.id` |
| `integer` 检查字符串 `"7"` | PHP 默认接受。Go 拒绝，需明确选择字段类型或在转换层做兼容 |
| 两条收据的金额分别隐藏和允许查看 | 两端都省略隐藏字段，保留可见的 0，空集合均为 `[]` |

对照覆盖上述数据分支。授权失败、分页链接和配置异常使用 Go 单测。未移植全部 PHP 规则、场景、数据库存在性检查、文件上传、自动注入、分页器及 gRPC 资源响应。
