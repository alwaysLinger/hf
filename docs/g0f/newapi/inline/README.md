# New API · 在项目内直接检查

对同一条五步删除序列，将 [进程内断言](../../../../src/archive/assessment/G0F/newapi/inline/check.go.in) 放到 Gin 处理器旁。每次直接检查状态、Content-Type、JSON 正文，并用独立连接查 SQLite 可见和物理 ID。测试进程只收到变体 ID，不读预期文件，不导出响应快照。用 t.Errorf 记录不符并继续其余步骤。12 个独立测试进程中 3 个正常结束，9 个按预期失败。每组的退出码和首次命中见 [summary.csv](../../../../plans/g0f/newapi/inline/raw/summary.csv)。合法提示改写放行，提示类别变化在 bad/body 拦截。中途删错后又收敛的故障在 first/visible 拦截。

[临时补丁](../../../../src/archive/assessment/G0F/newapi/inline/fixture.patch) 只对原 fixture 副本生效，保留同一测试库构建、五步请求、路由与故障注入。用 checkDelete 代替 observe 及导出，去掉文件读取和写盘。reorder 仍打乱响应对象键序，进程内没有导出行序可改变。输入由测试自己创建，因此不评价外部采集文件的可比性。

| 代码范围 | 进程内 | 导出供快照对照 |
| --- | ---: | ---: |
| 含请求与读库的专用实现 | 59 行 check.go.in，内含预期 | 48 行 capture.go.in，预期另存文件 |
| 测试准备、控制与调用 | 64 行临时 fixture | 91 行原 fixture |
| 故障与合法变化构造 | 共用 68 行 | 共用 68 行 |

均按 gofmt 后剔除空行和整行注释。91 行与 64 行的差异含运行组织和落盘，不能全部计作业务开发收益。评分脚本 score.py 仅运行测试和独立复核，不计为业务断言。

在本目录执行。实跑需上一层说明中的环境及 patch。外层脚本允许预先指定的 9 个失败，逐一核对退出码、首处定位、测试终止标志和异常记录。

~~~bash
python3 score.py
out="$(mktemp -d)"
bash run.sh "$out/replay"
python3 score.py "$out/replay"
~~~
