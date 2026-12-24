# M17 · 组件类型化配置

[解码实现](../../../src/config/options.go) · [专项测试](../../../src/config/options_test.go) · [环境配置与加载顺序](../../m16/docs/config.md)

组件可以直接接收 `*Options`。装配器从一个确定的配置路径读取快照，将声明的字段写到结构体，调用可选校验方法，再将结果注入构造器。字段缺失、拼错、类型不符或校验失败都会阻止应用启动。

## 在组件中声明配置

在应用的 `modules/mailer/entry.go` 中放置以下代码，随后执行 `hf generate .` 和 `go run . app:info`。示例适用于 `hf new --preset minimal` 创建的应用。

~~~go
package mailer

import (
    "errors"
    "time"
)

func ConfigProvider() map[string]any {
    return map[string]any{
        "components": map[string]any{
            "mailer": map[string]any{
                "limit": 3,
                "retry": map[string]any{"delay": "250ms"},
            },
        },
    }
}

//hyperf:options components.mailer
type Options struct {
    Limit uint8 `config:"limit"`
    Retry Retry `config:"retry"`
}

type Retry struct {
    Delay time.Duration `config:"delay"`
}

var ErrRetryPolicy = errors.New("invalid mail retry policy")

func (o *Options) Validate() error {
    if o.Limit == 0 || o.Retry.Delay <= 0 {
        return ErrRetryPolicy
    }
    return nil
}

type Mailer struct{ options Options }

func NewMailer(o *Options) *Mailer { return &Mailer{options: *o} }
~~~

应用启用 `profile` 后，`HF_CFG__COMPONENTS__MAILER__LIMIT=5` 将覆盖默认的整数 `3`。值 `256` 超出 `uint8` 的范围，会在启动时报告字段路径。值 `0` 可写入 `uint8`，但会被 `Validate` 拒绝。`hf doctor` 不执行构造器或配置提供者，启动测试仍需覆盖目标环境。

## 手动解码

未使用装配器时，可以在代码里调用 `config.Decode[Options](repo, "components.mailer")`。传入结构体类型，成功返回 `*Options`。每次调用独立读取一次配置，后续对 `Repository` 的更改不会修改上次返回的结构体。自动注入的配置应当视为只读。

| 配置项 | 解码规则 |
| --- | --- |
| 路径及标签 | 每段都要符合小写 snake_case 规则。每个导出字段都需要显式 `config` 标签，同层不得重复。不接受匿名嵌入、未导出字段或通配符 |
| 对象 | 必须是 `map[string]any`，可映射为嵌套结构体。所有字段必填，未知键和 `null` 都会被拒绝 |
| 字符串、布尔值 | 分别接收有效 UTF-8 字符串和布尔值。JSON 字符串 `"true"` 不能直接作为布尔值 |
| 整数 | 接收有符号和无符号整数，按目标位宽校验。拒绝负数转无符号、整数溢出、数字字符串和浮点转整数 |
| 浮点 | 仅接收有限浮点数，按目标位宽检查范围。转为 `float32` 时可能发生舍入 |
| `time.Duration` | 接收 `time.Duration` 或可由 `time.ParseDuration` 解析的字符串。拒绝以普通整数猜测时间单位 |
| 其他类型 | 指针、接口、切片、数组、映射字段和 `uintptr` 等不参与自动转换。特殊结构可使用显式构造器读取配置 |

文件加载和环境变量覆盖发生在解码之前。JSON 整数先按 Go 的 `int` 读取，解码为无符号类型时仍受前一步范围限制。所有字段都装载成功后，仅调用一次顶层 `*Options` 的 `Validate() error`。如需检查嵌套对象之间的关系，将规则放在该方法内。

## 识别错误

失败时返回 `nil` 和一个 `*config.OptionsError`。使用 `errors.Is(err, config.ErrInvalidOptions)` 识别配置错误，使用 `errors.As(err, &detail)` 读取 `var detail *config.OptionsError` 的 `Path` 和 `Reason`。校验函数返回的错误标记仍可通过 `errors.Is(err, ErrRetryPolicy)` 识别。

`Path` 来自程序声明，请使用固定配置路径。遇到未知键时只报告所属对象路径。诊断内容省略原始输入、未知键名、校验错误文本和 panic 文本。校验函数自身不得将敏感值写入日志。

~~~bash
go test -race -count=1 -v ./src/config -run '^TestM17Options'
~~~
