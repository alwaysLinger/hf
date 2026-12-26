# Redis 拨号失败后的对象留存

[准入复验](../README.md) · [连接池回归](../../../src/cache/dial_retention_test.go) · [两提交回放](../../../scripts/m42-dials.sh) · [Go 1.26.12](go1.26.12.txt) · [Go 1.27.0](go1.27.0.txt)

## 用真实故障定位分配栈

另用 Go 1.26.12 的独立应用作诊断，启用完整堆采样，未用这组请求计算延迟。先在线运行一轮，再连续四轮停止和恢复 Redis，最后一轮保持在线。每轮开始和结束各 2 秒，中间 6 秒停机或保持在线，每秒 12 线程。每个版本共 2,880 次请求、432 个成功入账。以第一次在线轮结束时为基准，在每一轮恢复并结束后统计累计包含 `github.com/redis/go-redis/v9/internal/pool.(*ConnPool).queuedNewConn` 的存活对象数增量。

| go-redis | 第一次恢复 | 第二次恢复 | 第三次恢复 | 第四次恢复 | 再跑一轮在线 |
| --- | ---: | ---: | ---: | ---: | ---: |
| v9.17.2 | 780 | 1,560 | 2,340 | 3,120 | 3,120 |
| v9.17.3 | 35 | 35 | 20 | 10 | 10 |

这些值取自 `go tool pprof` 的 cum 列，表示可归到该调用栈的对象数差值。一个等待者可能对应多个对象。计数受采样时机、运行时及并发影响，不能作为每次复跑的预期精确值。未保留二进制堆文件。

诊断复测时在临时检出中操作，避免修改长测夹具。仍用[原入口](../../../src/fixtures/m42/entry.go.tmpl)，在 init 中设置 `runtime.MemProfileRate = 1`，在 Sample 的 GC 分支连续执行两次 `runtime.GC()`，随后用 `runtime/pprof.WriteHeapProfile` 顺序写入 `heap.001.pb` 至 `heap.036.pb` 并关闭文件。用 [构建脚本](../../../scripts/m42-build.sh)分别带和不带 `--baseline` 构建。将[负载脚本](../../../scripts/m42-run.py)的 schedule 仅在临时副本中改为以下六轮。四池、分区和消息键逻辑保持不变。

~~~python
def schedule(reverse, smoke):
    for cycle in range(6):
        yield cycle, "pre12", 2, 12
        yield cycle, "online" if cycle in (0, 5) else "offline", 6, 12
        yield cycle, "post12", 2, 12
~~~

使用 `python3 -B scripts/m42-run.py smoke "$dist" "$work/diagnostic"` 在新输出目录运行。每窗两次采样，以下命令在该次构建的 service 目录内执行。这个诊断时序不会通过长测或 CI 短测的标准复算，正式证据另见[长测对照](../comparison.md)。

~~~bash
for end in 012 018 024 030 036; do
  go tool pprof -top -nodecount=0 -nodefraction=0 -sample_index=inuse_objects \
    -base heap.006.pb app "heap.$end.pb" | grep 'ConnPool.*queuedNewConn$'
done
~~~

## 日常回归

从仓库根目录运行 `bash scripts/m42-dials.sh`，需要完整 Git 历史和两个版本的模块。测试用单连接池和注入的拒绝错误，避免依赖监控端口和外部服务。在 HTTP 压力外单独检查分配栈，可区分已完成的拨号对象与普通 HTTP 缓冲、协程和客户端长期保留的连接。CI 在三版 Go 上复查旧版失败原因和补丁版通过状态。
