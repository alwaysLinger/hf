# M16 · 多环境配置

[加载器](../../../src/config/profile.go) · [装配生成](../../../src/internal/compiler/render.go) · [配置测试](../../../src/config/profile_test.go) · [生成测试](../../../src/internal/compiler/profile_test.go) · [运行参数与生命周期](../../m7/docs/runtime.md)

## 在应用中启用

在 `modules/` 下的一个本地配置提供者上声明 `profile`。已有该选项的应用可直接编辑配置文件。

~~~go
//hyperf:config 10 profile
func ConfigProvider() map[string]any {
    return map[string]any{"app": map[string]any{"name": "orders"}}
}
~~~

数字优先级可省略，也可以写成 `//hyperf:config profile 10`。优先级决定各提供者的合并顺序。整个应用只允许一个声明启用此选项，重复声明和外部组件中的声明都会在生成时被拒绝，并报告代码位置。

执行 `hf generate .` 后，`wired.Build()` 先通过 `provider.Assemble` 汇总所有提供者的默认值，再加载一次文件和环境变量，最后交给 `kernel.Build`。加载失败会在创建依赖前返回错误。未声明 `profile` 的应用沿用原生成逻辑，无需配置文件。

`hf generate .` 和 `hf check .` 不读取部署配置。准备好文件后运行 `hf doctor .`，可预检文件、文件中声明的变量和运行参数。此预检不会执行应用配置提供者。仅在 Go 默认值中声明的字段及相应变量，需在应用启动时验证。

## 选择配置文件

应用启动时调用 `config.LoadProfile`。调用方用 `HF_CONFIG_DIR` 选择可信配置目录，用 `HF_ENV` 选择环境。目录为空时使用当前工作目录下的 `config`，环境为空时使用 `local`。例如 `HF_ENV=prod-east` 会依次读取 `app.json` 和 `prod-east.json`。两个文件都必须存在。没有额外设置的环境可写入 `{}`。

如果手动装配应用，可引入 `os` 和 `github.com/huangdijia/hyperf-go/src/config`，在汇总默认值后调用以下函数。

~~~go
func settings(defaults map[string]any) (map[string]any, error) {
    return config.LoadProfile(defaults, os.Getenv("HF_CONFIG_DIR"),
        os.Getenv("HF_ENV"), os.LookupEnv)
}
~~~

加载器只读取传入的目录和查询函数。将第四个参数设为 `nil` 可单独验证默认值和文件。应用可使用 `config.New(values)` 建立自己的快照。后续文件变更在下次加载时生效。

## 逐层覆盖

在 `config/app.json` 写入通用配置。

~~~json
{
  "app": {"name": "orders", "labels": ["api", "worker"], "debug": false},
  "http": {"addr": "127.0.0.1:19503", "max_json_bytes": 1048576}
}
~~~

在 `config/local.json` 写入本地差异。

~~~json
{
  "app": {"labels": ["dev"], "debug": true},
  "http": {"max_json_bytes": 4096}
}
~~~

加载顺序为 Go 默认值、`app.json`、环境文件、`HF_CFG__` 变量。相同路径的对象递归合并，其他值整体替换，显式 `null` 保留该键并将值设为 `nil`。前两份文件合并后，`app.name` 保留 `orders`，`app.labels` 只含 `dev`，`app.debug` 为 `true`。

~~~bash
export HF_CFG__APP__NAME=orders-local
export HF_CFG__HTTP__MAX_JSON_BYTES=8192
export HF_HTTP_MAX_JSON_BYTES=16384
~~~

此时 `LoadProfile` 返回的 `app.name` 为 `orders-local`，`http.max_json_bytes` 为整数 `8192`。内核调用 `LoadRuntime` 后，请求体上限为 `16384` 字节。`HF_HTTP_ADDR`、`HF_HTTP_MAX_JSON_BYTES` 和 `HF_SHUTDOWN_GRACE` 继续按运行参数规则校验并优先使用。`serve HOST:PORT` 仅覆盖本次监听地址。

## 环境变量与类型

将路径分段转为大写，以 `__` 分隔并加上 `HF_CFG__` 前缀。加载器仅查询合并后已声明的标量字段，忽略未知变量、数组及其子项、对象本身和 `null`。按最终字段类型解析，不扫描整个进程环境，也不读取 `.env`。

| 字段类型 | 覆盖规则 |
| --- | --- |
| 字符串 | UTF-8 文本，允许空字符串 |
| 布尔值 | 只接受 `true`、`false` |
| 有符号整数 | 规范十进制，可为负数。拒绝前导零、正号、负零、空白及越界值 |
| 浮点数 | 有限且在对应精度范围内的 JSON 数字 |
| Go 默认值 `time.Duration` | 按 `time.ParseDuration` 解析，例如 `250ms` |

文件中的整数转成 Go `int`，带小数点或指数的数字转成 `float64`。文件中的 `"3s"` 是字符串，`shutdown.grace` 的时长校验由 `LoadRuntime` 完成。需要通过环境注入的密钥可先声明为空字符串，应用启动时另行检查必填项。不要提交真实密钥或打印整个配置。

## 校验与复测

- 环境名最长 64 个字符，须以 ASCII 小写字母开头，后续可用小写字母、数字、下划线和连字符。`app` 为保留名。
- 两个文件都须为常规文件，每个最多 1 MiB，拒绝符号链接。内容必须为单个 UTF-8 JSON 对象，拒绝同一对象内的重复键和尾随数据。根对象深度为 0，最深 32 层。
- 对象键和默认值的键均用小写 `snake_case`，以 ASCII 字母开头，仅允许小写字母、数字及分隔单词的单个下划线。这样可唯一映射到配置路径和环境变量。默认树使用 `map[string]any`、`[]any`、`nil` 及上表中的标量类型，最多访问 65,536 个节点。
- 失败时返回 `nil` 和错误。诊断可包含文件名或变量名及预期类型，不回显配置值。成功和失败均保留输入默认值。

在仓库根目录运行下列测试，覆盖文件优先级、快照隔离、非法输入、变量白名单、运行参数覆盖、生成代码的实际启动和失败时保留原装配结果。

~~~bash
GOWORK=off go test -race -count=1 -v ./src/config ./src/internal/compiler -run '^TestM16(Profile|Compiler)'
~~~
