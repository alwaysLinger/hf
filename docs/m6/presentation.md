# M6 · 时间、常量、计算、翻译与视图

[Go 1.26.12 记录](../../plans/m6/presentation-go126.txt) · [Go 1.27.0 记录](../../plans/m6/presentation-go127.txt) · [PHP 基准](../../src/php/m6-presentation.php) · [跨语言断言](../../src/view/hyperf_test.go)

订单样本在两个 Go 版本上都通过了 6 个包的 11 项竞态检测测试。PHP 8.4.27 在 Hyperf 3.2.9 源码上运行，其中 8 个字段与 Go 相同，4 个字段存在预期差异。任一侧的值变化都会使对应断言失败。

## 接入订单页面

在应用启动时创建常量表、语言包和模板。每次请求显式传递语言、参数和页面数据。模板只接受工程内可信源码，用户输入通过普通字符串传递。

~~~go
codes := constants.New(map[int]string{20: "order.paid"}, "order.unknown")
catalog := translation.New("en", map[string]map[string]string{
    "zh": {"order.paid": ":name 已付款", "order.unknown": "未知状态"},
    "en": {"order.paid": ":Name paid", "order.unknown": "Unknown status"},
})
pages, err := view.New(map[string]string{
    "order": "<p>{{.Message}}</p>",
})
if err != nil {
    return "", err
}
message := catalog.Get("zh_TW", codes.Key(20), map[string]string{"name": "<Ada>"})
return pages.Render("order", map[string]string{"Message": message})
~~~

样本输出 `<p>&lt;Ada&gt; 已付款</p>`。生产接入时应保留外部状态码，按请求翻译对应消息键。`Lookup` 能区分未注册编码与空消息。需要延续 PHP 的未知值行为时，将 `constants.New` 的第二个参数设为空串。

## 四项需要在迁移时确认的差异

| 样本 | Hyperf PHP | Go | 建议 |
| --- | --- | --- | --- |
| 同一日期的别名，加一个自然日 | 别名随对象前进一天 | `AddDays` 保留原值 | 显式保存返回值。夏令时切换日按日历计算 |
| `zh_TW` 缺词，有 `zh` 和后备 `en` | 返回 `paid` | 返回 `已付款` | 地区文本需要精确匹配时提供完整地区词条 |
| 表达式仅含 `[0]`，绑定 -1，精度 2 | 原样返回 `[0]` | 返回 `-1.00` | 对旧公式中的单项占位符单独核对 |
| 链接地址 `legacy:order-1` | Blade 保留地址 | HTML 上下文过滤为 `#ZgotmplZ` | 将旧协议映射为可信的站内路径 |

同值字段包括原日期、次日、消息键、未知编码空串、英文回退及首字母大写、条件复数、逐步截断后的算式和 HTML 文本转义。PHP 使用 `ConstantsCollector` 显式注册元数据，由 `Render::getContents` 同步调用测试适配器和原生 `BladeCompiler`、`CompilerEngine`。没有启动 PHP 注解扫描或任务进程。

## 支持范围

| 入口 | 已实现 | 迁移边界 |
| --- | --- | --- |
| [carbon](../../src/carbon/time.go) | RFC3339 输入、UTC 六位微秒 JSON、自然日运算 | Go 零值写为 `null`，纳秒截到微秒。未实现有序 ID 解时、可变日期及 Carbon 宏 |
| [constants](../../src/constants/constants.go) | 泛型编码表、快照、查找和显式回退 | PHP 注解与动态 getter 需改写为编码表 |
| [rpn](../../src/rpn/calculate.go) | 十进制四则、序号绑定、逐步向零截断。`[0] 3 / 3 *` 绑定 -1 得到 `-0.99` | 传 `map[string]string{"0":"-1"}`，精度 0 至 64。表达式上限 16 KiB、1024 个词元。无中缀转写和自定义算子 |
| [translation](../../src/translation/catalog.go) | 导入 JSON、占位符大小写、区域回退、条件区间 | 先把可信 PHP 语言包导出为 `{"zh":{"order":{"paid":":name 已付款"}}}`。中日韩取第一形态，其余按单复数两形态，复杂规则使用显式区间 |
| [view](../../src/view/render.go) | 原生 `html/template`、具名包含、独立渲染缓冲、并发复用 | 启动时解析，更新时重建。无模板文件监控、跨进程任务渲染或第三方引擎 |
| [viewengine](../../src/viewengine/blade.go) | `Blade` 转写 `{{ $name }}`、`@if($paid)`、`@else`、`@endif` 和单引号具名 `@include('part')` | 条件传布尔值。拒绝 PHP、原样输出、组件、槽位和自定义指令。含 `@` 的邮件地址或 CSS 指令等文本也可能触发拒绝，复杂模板建议直接移植到 Go |

## 复测

在仓库根目录执行。已有同版本 PHP 环境时直接指向其绝对目录，省略安装步骤。未设置 `HYPERF_PHP_HOME` 时，跨语言测试会明确跳过。

~~~bash
export HYPERF_PHP_HOME="$(mktemp -d)/runtime"
bash src/archive/m2/verify/php-runtime/setup.sh
GOWORK=off go test -race -count=1 -v ./src/{carbon,constants,rpn,translation,view,viewengine}
~~~

两份记录均包含 `TestHyperfPresentation`、4 条 `asserted delta` 和 `matched 8 fields`。Go 侧另测 DST 日期、零值、超出浮点整数精度的计算、语言包路径冲突、32 个并发渲染和错误时不泄漏半页输出。
