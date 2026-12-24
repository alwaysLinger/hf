# Hyperf Go｜G0-F 完整复测包

[评估报告](report.md) · [交互回放](../../plans/g0f/replay.html) · [逐组对照](../../plans/g0f/comparison.csv) · [12 个示例](DEMO.md) · [实验口径](protocol.md)

## 从轻到重

1. 用浏览器打开 replay.html。六张表的同终态反例可从回滚现场逐步切换到最终状态。若预览器不允许脚本，先下载到本地。
2. 在原件目录运行 `python3 -B verify.py`。只依赖 Python 3.10+ 标准库及 SQLite 支持。检查原件摘要、日志、输入、计分、两个 Go 构建的结果摘要、回放和 CSV。不重新调用宿主。不要加 -O。
3. 在原件目录运行 `bash demo.sh`。使用本地 Go 1.26 或 1.27 编译后，复判 12 个示例。
4. 在工作副本执行以下命令，用保留的实际采集结果重新对照。原件摘要不适用于改动后的副本。Go 比较器只使用标准库。

~~~bash
python3 -B score.py
python3 -B assemble.py
~~~

score.py 保留 G0-F 首轮矩阵 matrix.csv。assemble.py 把后补的进程内试验独立加入 comparison.csv，并生成回放。两份表按相同 id 排列。文件探针、同终态见证和删减观测实验不增加主评分样本。raw/versions.json 比较 1.26.12 与 1.27.0 构建比较器后的 47 份结果。版本一致性仅指评分阶段。

## 从固定源码重采

需要 Bash、Python 3、GNU 常用工具、patch、tar、diff、CGO 与 C 编译器。空缓存需要网络访问归档和模块代理。也可将 S1_ARCHIVE、S2_ARCHIVE 分别设置为两个本地 tar.gz 的绝对路径，完整缓存下可设 GOPROXY=off。归档 SHA-256 在各组 run.sh 中固定。不含上游仓库、编译缓存、现成二进制。各脚本只在临时副本上编译和注入。

~~~bash
# 选用 Go 1.26.12
out="$(mktemp -d)"
bash gotify/run.sh "$out/g"
bash gotify/inline/run.sh "$out/gi"
bash newapi/run.sh "$out/n"
bash newapi/inline/run.sh "$out/ni"
diff -r gotify/cases "$out/g/cases"
diff -r newapi/cases "$out/n/cases"
python3 -B newapi/verify.py "$out/n"
# 切换到 Go 1.27.0 后重跑投递程序
bash delivery/run.sh "$out/d"
diff -r delivery/cases "$out/d/cases"
~~~

原程序输入的重新评分以保存的 cases 为准，另行重采并使用 diff 逐字节核对。完整操作与独立重启见 [Gotify](gotify/README.md)、[Gotify 进程内](gotify/inline/README.md)、[New API](newapi/README.md)、[New API 进程内](newapi/inline/README.md)、[投递与同终态验证](delivery/README.md)。

## 证据对照

- 项目 plan.json 中 control 为正常对照，observed 为上轮已知分歧，injected 为人为扰动，benign 为允许变化。want 为独立预期，0 表示符合，1 表示违反。原始采集日志中的测试通过仅代表采集结束。进程内实验中的预期失败须由明确业务断言触发。
- raw/observations 按组保存每条输入摘要、比较器结果与诊断路径。raw/scores.json 中 tp 为拦住违规，tn 为放过合格，fp 为误拦，fn 为漏放。raw/ablations.json 为 106 条减去部分字段的复判，raw/reference.json 为历史基线与规范的对照。
- extra/scope.md 与 probes.py 定义文件级变体。raw/files.json 记录 38 条结果。extra/number.diff 是对共用 Go 快照的精度补强，原版未改。extra 下的 review 属于额外试验，未写入原 hfdiff。golden_rule 和 number_rule 的输入先经 hfdiff 校验，仅可评价有效文件上的文案处理。
- raw/costs.json 记录各文件的行数、预期的顶层记录及标量数量。工具实现不含测试，空行和整行注释排除。HTTP raw 整串算一个值。不以样本行数估算工时。
