# HTTP 双端复测

在模块根目录执行。需要 Python 3.10+、Go 1.26+ 和支持 `-race` 的本机 C 工具链。实时模式复用 [PHP 环境安装器](../../../src/archive/m2/verify/php-runtime/setup.sh) 的目录布局，`HYPERF_PHP_HOME` 默认为 `/tmp/hfphp-app`。脚本只在临时目录复制依赖、替换应用和配置，两个服务都绑定随机回环端口。每次指定全新输出目录。

~~~bash
go test -race ./web
python3 requestlab/verify.py /tmp/request-live
python3 requestlab/verify.py /tmp/request-replay --offline /tmp/request-live
~~~

离线模式检查存档输入、相关 PHP 夹具及依赖锁的摘要、实时来源标记和 `php.json` 摘要。它只读取 PHP 记录，仍重新编译 Go 服务并发起真实 TCP 请求。摘要用于发现意外变更，不能证明存档真实性。发生非预期差异、宿主异常或关键证据缺失时，命令返回非零。

## 核对口径

[requestcases.py](../../../src/archive/m2/requestlab/requestcases.py) 独立给出输入和两端预期。[PHP 控制器](../../../src/archive/m2/requestlab/php/app/Probe.php) 调用 Hyperf 的 `has/input/query/post` 和路由接口。[Go 服务](../../../src/archive/m2/requestlab/cmd/server/main.go) 使用 [web](../web/README.md) 的公开接口。两个应用均记录请求事件、中间件和控制器顺序，返回时逐层附加 `X-Layer`。脚本从 TCP 连接读取到 EOF，核对状态、原始正文、按顺序返回的 `X-Layer`、JSON 响应标志及完整步骤。HEAD 的正文也逐字节验证。另存全部响应头，未比较日期、宿主标识、非 JSON 媒体类型和传输头。

| 分类 | 请求数 | 验证内容 |
| --- | ---: | --- |
| 路由 | 17 | 内外分组、转义变量、静态与动态重叠、反向注册、HEAD、404 和 405 |
| 执行链 | 15 | 各层进入与返回失败、短路、控制器异常、异常处理器二次失败、三个生命周期回调失败及后续请求 |
| 输入 | 32 | 缺失和零值、查询覆盖、嵌套数组、媒体类型、坏 JSON 在路由前失败及后续请求 |

共 64 个 HTTP 请求用例。固定环境下预期 62 项观察结果相同，2 项差异保留并单独验值。另有 7 个直接构造路由的用例，通过 [PHP RouteCollector](../../../src/archive/m2/requestlab/register.php) 和 [Go NewServer](../../../src/archive/m2/requestlab/cmd/routes/main.go) 比较是否接受注册，原始错误文本保留但不做跨语言逐字比较。这 7 项不计入 HTTP 请求数。Go 取消测试、PHP 独立进程退出检查和 Go 出错后的额外存活探测也不计入该数字。

| 差异用例 | PHP 8.4.27、Swoole 6.3.2、Hyperf 3.2.9 | Go |
| --- | --- | --- |
| `empty_object` | `{"v":{}}` 中的字段经关联数组解码再编码成 `[]` | 字段保持 `{}` |
| `fail_handled` | 在本实验使用的协程服务器里，`RequestHandled` 监听器抛出未捕获异常。客户端收到空正文 500，临时进程退出。事件仍记录原 200 | 同一阶段监听器返回错误，记录日志，保留 200 和原正文。随后再发一个请求核对服务可用性 |

`fail_handled` 专门启动第二个独立 PHP 进程，必须同时看到指定的未捕获异常和非零退出码。该结果只适用于当前协程服务器和运行时组合。`RequestTerminated` 抛错在此环境中没有改变已发送正文，下一次请求也成功。不要将上述观测直接推广到其他服务器进程模型。

## 输出文件

- `inputs.json`、`expected.json` 和 `php-sources.json` 分别保存请求及构造输入、两端预期和夹具摘要。
- `php.json` 与 `go.json` 包含每项原始状态、响应头、正文、顺序轨迹、注册结果、版本和宿主记录。PHP 的 `host.handled` 记录独立异常进程的退出码和诊断片段。Go 的 `host.after_handled` 保存存活探测。
- `differences.json` 保存按上述口径投影后实际不同的两端记录。`unexpected.json` 保存偏离预期的项目。`summary.json` 的 `cases`、`matched` 和 `expected_differences` 只计 HTTP，`registration` 单列路由构造数，`unexpected_mismatches` 包含两类非预期结果。
