# M11 · 按来源绑定 HTTP 参数

[实现](../../../src/web/bind.go) · [测试](../../../src/web/bind_test.go) · [Hyperf 请求文档](https://github.com/hyperf/hyperf/blob/v3.2.9/docs/zh-cn/request.md)

当路径、查询串与正文都可能出现同名参数时，用 `web.Bind` 显式选择来源。例如在 `POST /users/{id}?notify=false` 的处理器中，从路径读用户编号，从查询串读通知开关，从 JSON 正文读姓名。

~~~go
type Rename struct {
    ID     uint64 `bind:"path,id" json:"id"`
    Notify bool   `bind:"query,notify,optional" json:"notify"`
    Name   string `bind:"json,name" json:"name"`
}

func rename(r *http.Request) (web.Response, error) {
    input, err := web.Bind(r, 4096, validation.FormRequest[Rename]{
        Authorize: validation.Allow,
        Fields: []validation.Field{
            {Path: "name", Rules: []validation.Rule{
                validation.Required(), validation.Length(2, 40),
            }},
        },
    })
    if err != nil {
        return web.Response{}, err
    }
    return web.JSON(http.StatusOK, input)
}
~~~

示例仅回显输入。使用 `net/http`、主模块的 `src/web` 和 `src/validation`。`validation.Allow` 显式放行表单校验，真实写操作还要检查调用者能否修改指定用户。省略 `Authorize` 时表单默认拒绝。需要在绑定前拦截请求时，把鉴权放到路由中间件。`NewServer` 会先按全局配置解析 JSON。

## 输入约定

- 使用扁平结构体。每个导出字段标注 `bind:"来源,键名"`，缺少键时报 `required`。加 `,optional` 允许省略。出现空字符串与省略键含义不同，需要非空时添加 `validation.Required()`。可选字段未提供时返回 Go 零值，校验时仍保留缺失与显式 `0`、`false` 的区别。
- `path` 对本框架路由保存的转义路径段解码一次，保留 `+`。`query` 与 `form` 按 URL 编码规则解析，`+` 表示空格。`form` 接受 `application/x-www-form-urlencoded`，`json` 接受 `application/json`，正文只选其中一种。仅绑定路径和查询串时要求正文为空。绑定会消费正文。
- 支持字符串、布尔值、十进制有符号及无符号整数。布尔值仅接受 `true` 和 `false`。JSON 数字和布尔值不能加引号。`[]string` 可接收查询串或表单的重复键、JSON 的字符串数组。其他类型不接收重复键。禁止 JSON 空值、嵌套对象及未知键，键名区分大小写。
- 输入键及校验字段名以 ASCII 字母或下划线开头，后续可加数字和连字符。校验路径取 `json` 标签名称，缺省时使用 Go 字段名。同一个来源内的输入键和最终校验字段名分别保持唯一。同名跨来源参数须绑定到不同字段。`json` 仅支持改名及 `omitempty`。
- 限额按原始查询串、正文分别计算字节数。JSON 同时受 `NewServer` 的 `MaxJSONBytes` 限制。应用使用 `web.JSONExceptions(nil)` 时，解析失败返回 400，超出正文上限返回 413，查询串过长返回 414，正文媒体类型不符返回 415，授权拒绝返回 403，缺失字段或业务规则失败返回 422。绑定失败时只返回结构体零值。

## PHP 对照

[TestHyperfBinding](../../../src/web/testdata/bind.php) 用真实 Hyperf 请求对象读取预先设置的路由、查询串和表单。同名 `id` 分别得到 `1`、`2`、`3`，Go 显式绑定与三个来源逐项一致。Hyperf 的 `input('id')` 返回查询串的 `2`。对 `tag=one&tag=two`，PHP `parse_str` 保留 `two`，Go 绑定到标量时返回 400。这项对照使用 PHP 解析的表单及 PSR 请求对象，未模拟 Swoole 收包。

保留查询优先读取语义可继续使用 `web.Inputs(r).Get`。需要嵌套 JSON 时继续使用原有 `web.BindJSON`，注意其字段名匹配及重复键处理沿用 `encoding/json`。
