# M11-C · 文件上传

[中间件](../../../src/web/upload.go) · [HTTP 与清理测试](../../../src/web/upload_test.go) · [Hyperf v3.2.9 请求文档](https://github.com/hyperf/hyperf/blob/v3.2.9/docs/zh-cn/request.md) · [UploadedFile 源码](https://github.com/hyperf/hyperf/blob/v3.2.9/src/http-message/src/Upload/UploadedFile.php)

把 `web.Upload` 放在需要上传的路由上，排在认证、授权和限流之后。中间件读取一次 `multipart/form-data` 请求体，处理器通过 `web.Uploads(r)` 取值。查询参数独立保留，同名字段按出现顺序存入切片。

~~~go
func photoRoute() (web.Route, error) {
    upload, err := web.Upload(web.UploadLimits{
        MaxBytes:     2 << 20,
        MaxFileBytes: 1 << 20,
        MaxFiles:     1,
        AllowedTypes: []string{"image/jpeg", "image/png"},
    })
    if err != nil {
        return web.Route{}, err
    }
    return web.Route{
        Method: "POST", Pattern: "/photos",
        Middleware: []web.Middleware{upload},
        Handle: func(r *http.Request) (web.Response, error) {
            form, ok := web.Uploads(r)
            if !ok || len(form.Files["photo"]) != 1 {
                return web.Response{}, &web.HTTPError{Status: 400, Message: "expected photo"}
            }
            file := form.Files["photo"][0]
            stream, err := file.Open()
            if err != nil {
                return web.Response{}, err
            }
            defer stream.Close()
            // 只读取图片头。业务需要保存时，应在处理器返回前读取并校验完整内容。
            cfg, _, err := image.DecodeConfig(stream)
            if err != nil {
                return web.Response{}, &web.HTTPError{Status: 400, Message: "invalid image header"}
            }
            return web.JSON(200, map[string]int{"width": cfg.Width, "height": cfg.Height})
        },
    }, nil
}
~~~

示例需要导入 `image`、`net/http`、`github.com/huangdijia/hyperf-go/src/web`，并用空白标识符导入 `image/jpeg` 和 `image/png` 注册解码器。只返回尺寸，不持久化文件。示例路由本身未设置认证。

## 资源上限

| 选项 | 默认值 | 检查范围 |
| --- | --- | --- |
| `MaxBytes` | 8 MiB | 整个请求体，包括分隔符、各部分的头和结束分隔符后的数据。声明长度超限立即拒绝，流式请求仍检查实际字节数 |
| `MaxFileBytes` | 4 MiB | 单个文件，流式写入临时文件 |
| `MaxFieldBytes` | 64 KiB | 单个普通表单值，保留在内存 |
| `MaxFiles` / `MaxFields` | 4 / 32 | 同名部分也分别计数，默认合计最多 36 个部分 |
| `AllowedTypes` | 必填 | 按内容检测出的基础媒体类型精确匹配，拒绝通配符与类型参数 |
| `TempDir` | 系统临时目录 | 可指定已有的可写目录，每个请求使用独立子目录 |

数值设为零采用默认值，负数导致构建中间件失败。总上限与各部分的上限同时生效。文件字段需要非空的 `filename`，其值不参与保存路径或类型判断。无 `filename` 的部分按普通字段处理。业务需要自行约束文件字段名、必填项、重复值以及空文件。

文件类型通过 [http.DetectContentType](https://pkg.go.dev/net/http#DetectContentType) 最多读取前 512 字节。该判断无法证明完整内容有效。处理图片时仍需校验尺寸、限制解码资源并按业务要求验证内容。上述上限按请求生效，部署时还需配置服务器读取超时、并发上限和磁盘容量。

## 与 PHP 的对应关系

- [Request::file 与 hasFile](https://github.com/hyperf/hyperf/blob/v3.2.9/src/http-server/src/Request.php) 对应 `form.Files[key]` 和切片长度检查。Go 直接保留字段名，不展开 PHP 数组下标或点路径。
- `getSize`、`getMimeType`、`getStream` 分别对应 `Size`、`ContentType` 和 `Open()`。检测算法与 PHP 的 `mime_content_type` 有差异。Go 不公开客户端原名、扩展名和临时路径，也未实现 `moveTo`。持久化时应由服务端决定目标键，在当前请求内将内容复制到业务存储。
- 处理器返回、报错或触发 panic 时，中间件关闭本次请求的全部临时文件并删除临时目录。取消请求会在读取间隙检查上下文。已进入处理器时，处理器仍需响应上下文取消并及时返回。不要把读取器传给后台任务。

错误由应用异常链处理。无效表单或不支持的分段传输编码返回 400，超限返回 413，非 multipart 请求或未获允许的文件类型返回 415。默认异常映射将上下文取消映射为 408，临时文件系统故障映射为 500。

## 复测

~~~sh
go test -race -count=1 -run '^TestUpload' ./src/web
~~~

回环 HTTP 测试覆盖已知长度、分块发送、并发同名文件、类型伪报与各类上限。请求内测试覆盖读取中途取消和处理器退出后的资源释放。

使用[隔离环境](../../../src/archive/m2/verify/php-runtime/setup.sh)时，将 `HYPERF_PHP_HOME` 设为该运行时的绝对路径，再运行[双端对照](../../../src/web/upload_php_test.go)。

~~~sh
M11_PHP=1 go test -race -count=1 -v -run '^TestHyperfUpload$' ./src/web
~~~

[PHP 脚本](../../../src/web/testdata/upload.php)在 CLI 中将临时文件包装成真实的 Hyperf `UploadedFile` 并放入 `Request`，Go 侧读取同一内容的 multipart 请求。两端对有无文件、18 字节的长度与实际读取结果一致。样本声明为 `image/png`，两端均识别为 `text/plain`。PHP 调用 `moveTo` 后目标文件存在，原上传对象拒绝再次读取。Go 处理器返回后，临时文件已清理，旧对象无法重新打开。该对照未覆盖 Swoole HTTP 接收和解析 multipart 的过程。
