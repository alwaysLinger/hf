# Gotify 项目内 Go 直接断言

沿用上级目录冻结的业务条件、15 组输入和三种程序。临时解压核对过的 Gotify 归档，三个后台循环和原测试保持一致。每种情形独立运行一次，执行 HTTP、后台投递和 SQLite 读回后，测试进程直接调用 check。它只解析内存中的 HTTP 响应正文，不加载采集文件和预期 JSON。外层脚本读取 plan.json 选取输入，测试结束后才核对预定退出码。

[结果](../../../../plans/g0f/gotify/inline/raw/results.tsv) 记录程序类型与实际返回。4 项通过，11 项由明确的 contract 断言拦截。原后台循环在 [通知数](../../../../plans/g0f/gotify/inline/raw/original.log) 上失败，提前通知在 [第三次回调的 present 字段](../../../../plans/g0f/gotify/inline/raw/early.log) 上失败。超时、缺少屏障、panic 或无明确断言的退出均不能算命中。源码摘要见 [inputs.sha256](../../../../plans/g0f/gotify/inline/raw/inputs.sha256)。

## 计量边界

按格式化后的非空、非纯注释 Go 行计算。下列数字是本实验的实现规模，未测工时。

- 共有部分包括 capture.go.in 去掉 export 和对应三个导入后 50 行，scenario.go.in 去掉末尾两次 export 调用后 54 行，bridge.go.in 6 行。另有 85 行 fault.go.in 及 patch.py 用于制造测试条件。
- 项目内对照另加 [check.go.in](../../../../src/archive/assessment/G0F/gotify/inline/check.go.in) 的 57 行与一次调用 1 行。替换后的 scenario 共 55 行。检查请求和响应、可见数据、回调通知的顺序与现场状态。按首次失败中止并打印预期与实际。
- 导出路径另加 12 行 export 及其导入，还有 2 个调用行。上级 baseline.go 是单独的离线 Go 对照，86 行，未链接到本试验。原有代码未改动。

## 复查

在当前目录运行。依赖与归档要求同上级 README。第一次为离线核验，第二次从固定上游归档重新采样至新目录。

~~~bash
python3 verify.py
bash run.sh "$(mktemp -d)/results"
~~~

项目内程序适用于同进程测试。离线比对所需的跨版本复核、归档和独立回放不是它的职责。
