# 新建一个最小 HF 应用

准备好 `hf` 和 Go 1.26.0 或更高版本，在工作区外的空目录运行。`shop` 必须是新目录。这里使用 CLI 随附的 `framework/`，不启动服务，也不连接数据库。

```sh
hf new --preset minimal shop example.org/shop
cd shop
hf check .
go test -count=1 -v ./...
hf run app info
```

`hf new` 已生成装配代码。`TestApp` 应通过，默认配置下最后一行是 `name=app-local env=local features=http`。若结果不同，先检查 `go.mod` 的 `replace`、`HF_ENV` 和 `HF_CONFIG_DIR`。

后续示例都从 `shop/` 运行，可按需选读。已有项目先核对[项目约定](hf-project.md)，添加接口见[请求校验示例](example-http.md)。
