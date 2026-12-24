# 组件开发

[开发手册](../README.md) · [配置](config.md) · [依赖注入](di.md) · [切面](aop.md)

当一个功能需要组合默认配置、共享服务、每次调用独立的对象和多个入口时，可以把它们放进同一个组件。下面从一个能通过命令与 HTTP 调用的本地组件开始。

## 生成本地组件

在最小应用的根目录执行。

~~~sh
hf make component welcome
hf explain component:welcome
go run . component:welcome 42
~~~

命令返回 `welcome:42`。运行 `go run . serve 127.0.0.1:9501`，再从另一终端访问 `http://127.0.0.1:9501/components/welcome/42`，可以得到同样的正文。

打开 `modules/component_welcome/entry.go`，可以按请求进入应用的顺序阅读。

1. `ConfigProvider` 提供长度上限。`NewPolicy` 在启动时检查配置，`Register` 注册启停钩子。
2. `NewService` 将实现绑定到 `Renderer` 接口。应用只需依赖该接口。
3. `NewInvocation` 为每次请求或命令准备独立的输入对象。共享服务不保留调用者数据。
4. `Show` 和 `Run` 调用同一个 `Render` 方法。生成的包装方法执行 `guard`，随后进入 `render`。超过默认长度限制时，HTTP 入口返回 422，命令返回错误。

需要更改业务行为时修改 `entry.go`。修改绑定、配置声明或切面后执行 `hf generate .` 和 `hf check .`。

## 接入独立 Go 包

先通过 Go 模块依赖使应用能够导入组件包。组件位于同一代码库的其他模块时，也可以在开发环境通过指向本地目录的 `replace` 引入。下面以 `example.org/acme/audit` 代指实际可导入的包路径。

~~~sh
hf component add example.org/acme/audit
hf component list
hf inspect .
go test ./...
~~~

`add` 写入一个带标记的空白导入并重新装配。`list` 只列出显式引入的外部包。应用 `modules/` 下的本地业务包会自动进入装配，无需重复导入。

移除时执行 `hf component remove example.org/acme/audit`。工具只会移除自己生成且未经修改的导入文件。如果仍有入口依赖该组件，先调整注入和调用位置。最后再检查模块依赖与测试结果。
