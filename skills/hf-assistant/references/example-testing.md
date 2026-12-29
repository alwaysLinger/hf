# 排查测试启动时的配置错误

在[最小应用](example-project.md)根目录运行骨架自带的 `TestApp`。先用单条命令的临时环境变量复现失败，不改配置文件。以下语法适用于 POSIX shell。

```sh
HF_HTTP_MAX_JSON_BYTES=bad go test -count=1 -v -run '^TestApp$' .
```

预期测试失败，提示 `HF_HTTP_MAX_JSON_BYTES must be a positive integer`。此时 `wired.Build()` 尚未成功，先检查运行测试的终端或 CI 如何设置 JSON 字节上限。改为正整数字节数后再试。

```sh
HF_HTTP_MAX_JSON_BYTES=1048576 go test -count=1 -v -run '^TestApp$' .
```

应看到 `--- PASS: TestApp`。`[no tests to run]` 说明没选中测试，核对目录、包和测试名。若只有装配检查失败，运行 `hf check .` 查差异，确认声明无误后再运行 `hf generate .`。使用编译期切面的项目按[测试约定](hf-testing.md)选择 `hf go test`。更多线索见[排障](hf-debug.md)。

若使用 `hftest.New(t, wired.Build)` 的测试只提示应用构建失败，可先运行上面的骨架测试定位配置错误。`hftest` 会隐藏底层构建和清理错误中的敏感细节。构建成功后，参考[带校验的 HTTP 接口](example-http.md)核对响应和字段错误码。
