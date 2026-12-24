# M21 · HTTP 请求、响应和资源回收

[迁移基线 ed7a84b](https://github.com/hyperf/hyperf-go/commit/ed7a84b3822de430732cc00f51b6b816d2ff071c) · [108 组件矩阵](Hyperf_Go_M21_108组件迁移进度.csv) · [前一阶段](../m20/README.md)

## 验收范围

本轮覆盖 [Beta 准入清单](../m19/docs/beta.md) 第二组的 6 个组件。其余 102 个组件保留原记录。框架仍为 Alpha。

| 场景 | 可复核断言 | 实现和测试 |
| --- | --- | --- |
| JSON 和表单 | 5 组差异各走两个 HTTP 入口。拒绝时只返回 x 对应的规则码，业务调用为 0。放行时调用一次 | [入口测试](../../src/web/strict_http_test.go) · [输入约定](../../docs/web/request.md) |
| 写出中断 | 写入首字节后注入错误、短写和 panic，另测业务异常已映射到 409 后写失败。只发送一次状态，保留错误，终止后释放一次 | [写出测试](../../src/web/delivery_test.go) · [错误语义](../../docs/web/response.md) |
| 上传与停机 | 真实 TCP 连接发送未完成的 multipart 请求，确认磁盘已有数据后断开客户端，或取消服务并等宽限期耗尽。检查未进入业务、先删临时目录再终止请求、释放作用域后才关闭应用 | [中断测试](../../src/web/upload_lifecycle_test.go) |

PHP 侧使用固定 Hyperf 3.2.9 的 Validator 校验同一组 JSON 和经 `parse_str` 解析的表单。仅 Go 侧通过真实 HTTP 发送这 10 个请求。表单的空串与 JSON 的 null 不等价。保留严格类型差异，不推断两端完全兼容。

## 复测

分别在 Go 1.26.12 和 1.27.0 运行。第二条命令要求已按[固定环境脚本](../../src/archive/m2/verify/php-runtime/setup.sh)配置 `HYPERF_PHP_HOME`。

~~~sh
make http-boundaries
make http-boundaries-php
bash scripts/check.sh
~~~

[专项脚本](../../scripts/m21-http.sh)在核心检查中开启竞态检测并重复三轮。有 `[m20-live]` 标记的提交沿用已有上游对照任务，单独复测 PHP 校验结果。缺少测试、跳过用例或没有 PHP 对照标记均会失败。

## 限制

写入故障由可控的 ResponseWriter 注入，实际网络中已经进入系统缓冲区的字节无法逐一确认。未覆盖多监听器协同停机、HTTP/2 流重置、磁盘故障与数据库唯一性规则。公开 API 沿用迁移后的 1,259 项声明与字段，未引入新依赖。
