# Pipeline 同步调用链

对照 `hyperf/pipeline` 3.2.9 的 `Hyperf\Pipeline\Pipeline`。只迁移可直接调用的处理函数，使用 Go 泛型传递同一类型的输入和结果。零值可以直接使用。

~~~go
var p pipeline.Pipeline[int]
double := func(v int, next pipeline.Next[int]) (int, error) {
    return next(v * 2)
}
result, err := p.Send(3).Through(double).ThenReturn() // 6, nil
~~~

- `Send` 替换输入，保留已设置的处理函数和收尾函数。`Through` 复制并替换整个处理函数列表。`Finally` 替换上一次设置的收尾函数。
- `Then` 从后向前组装，首个处理函数最先进入。每层可以跳过 `next`、改变传入参数、处理下游错误或多次执行后续整条链。多次调用会重复执行下游的副作用。`ThenReturn` 使用原样返回参数的终点。
- 一次运行只执行一次收尾函数。它读取 `Send` 保存的值，不使用下游返回值。若输入含指针，修改仍可见。收尾函数返回错误时，替换运行结果或先前的错误。PHP 可能保留原异常链，此处只对照最终错误消息。
- Go 的 panic 会继续向上抛出，收尾函数仍会运行。空终点在运行前报错，空处理函数仅在走到该层时报错。可顺序复用实例，多请求并发时请分别创建。暂不包含字符串解析、通过容器取类、`via` 动态方法、宏及异步回调。

## 验证

从模块根目录执行。PHP 探针的第一个参数是 Composer 自动加载器，使用本机安装的 Hyperf 类。传入的 PSR 容器会拒绝取类，以限定对照范围。

~~~bash
go test -race ./pipeline
go run ./pipeline/cmd/probe
"$HYPERF_PHP_HOME/bin/php" -d swoole.use_shortname=Off pipeline/probe.php.inc "$HYPERF_PHP_HOME/root/vendor/autoload.php"
~~~

[PHP 探针](../../../src/archive/m2/pipeline/probe.php.inc) 和 [Go 探针](../../../src/archive/m2/pipeline/cmd/probe/main.go) 输出 16 个有序样本，分别记录返回值、错误消息和完整调用序列。包含空链、普通终点、双层嵌套、短路、两次调用、处理函数失败、终点失败、捕获错误、收尾失败、收尾覆盖错误、替换处理函数、替换收尾函数、重复发送、零值、返回阶段报错和出错后重新调用。`pipeline_retry` 可直接看到第一个终点失败后，内层与终点重新进入，而外层和收尾函数只执行一次。
