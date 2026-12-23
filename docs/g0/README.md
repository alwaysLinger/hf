# Hyperf Go · G0 复跑与复核

从 [技术结论](Hyperf_Go_G0验证报告.md) 和 [19 项矩阵](../../plans/g0/matrix.csv) 开始。工作包只含本次测试、规则、适配脚本和原始记录。两套应用按公开版本在临时目录获取，无须提供生产凭据。

## 先看哪些文件

| 想确认的事项 | 证据 |
| --- | --- |
| 开始看 S2 结果前固定了什么 | [口径](protocol.md)、[冻结清单](../../plans/g0/freeze.sha256)、[UTC 时间](../../plans/g0/freeze_utc.txt)、[预设变体](../../src/archive/assessment/G0/holdout/cases.json) |
| 哪些错误能在编译前后被看到 | [单独原函数名扫描](../../plans/g0/raw/named/tx.json)、[New API 范围](../../plans/g0/raw/static-s1/ranges.json)、[Gotify 范围](../../plans/g0/raw/static-s2/ranges.json) 及同目录中 vet、rg、tx 日志 |
| 哪些是原测超时 | raw/s1/ 与 raw/static-s2/ 各自的 *.official.log。超时仅在日志含连接等待栈时计入现有信号 |
| 哪些回滚留下了记录 | [New API 测试设计](s1/README.md) 和 raw/s1/ 的 *.oracle.log、*.watch.log。[Gotify 测试设计](holdout/README.md) 和 [逐例结果](../../plans/g0/holdout/watch.csv) |
| 有没有更便宜的处理办法 | [小补丁](../../src/archive/assessment/G0/s1minimal/reference/sync-count.patch)、[三轮结果](../../plans/g0/s1minimal/reference/comparison.csv) 及 [复现说明](s1minimal/README.md) |
| 人工工时与预算 | [空白记录表](../../plans/g0/economics/paired.csv)、[说明](economics/README.md)、[情景表](../../plans/g0/economics/thresholds.csv)、[当前状态](../../src/archive/assessment/G0/economics/status.json) |
| 卸载是否干净 | [S1 移除记录](../../plans/g0/raw/s1/recovery.json)、[S1 原生回归](../../plans/g0/raw/s1/uninstall.log)、[S2 校验](../../src/archive/assessment/G0/holdout/watch.json) 的文件树与前后编译结果 |

## 不联网复核

使用 Python 3.12，在解压的目录中先检查完整性。汇总命令会用已收录的记录重建矩阵，不会运行上游服务。不要加 Python 的 -O 参数，以保留内部断言。

~~~bash
sha256sum -c SHA256SUMS
python3 -B summarize.py
cd economics
python3 -B -m unittest -v test_evaluate
python3 -B evaluate.py
~~~

矩阵中“命中”按改动计，不按重复次数计。脚本交叉核对 19 项命名不变的 txbypass 检查、批量检查、业务预期、失败栈、观察开关对照、源码摘要与最小补丁。各行“专属契约新增检出”相对原测试和三项静态检查的并集，“专属契约相对基线和补丁新增检出”还扣除在已知案例上确认有效的局部补丁。补丁只测了原版和 3 种同步时机改动。未测栏没有被当成通过。编译日志为空时配合退出码和结果文件读取。

## 从固定源码重跑

复测环境 Linux amd64、Go 1.26.12、CGO、GCC、Python 3.12、Bash、curl、sha256sum。Go 模块依赖由上游和 tools 子目录的 go.mod、go.sum 锁定。首次准备需访问公开源码与 Go 模块源。若本地产物缓存完整，可指定两个压缩包的绝对路径，并设置 GOPROXY=off。避免高并发编译。上游较大的依赖曾在并发编译时被终止，串行构建成功。txbypass 采用 go vet 的 vettool 接口，对原方法也逐项复测。

~~~bash
bash reproduce.sh /tmp/hyperf-g0-new-run
~~~

输出目录必须尚不存在，脚本不覆盖已有目录。只检查准备环节可在命令末尾加 `prepare`。离线方式如下。

~~~bash
export S1_ARCHIVE=/path/to/new-api-v1.0.0-rc.53.tgz
export S2_ARCHIVE=/path/to/gotify-server-v3.2.0.tgz
GOPROXY=off bash reproduce.sh /tmp/hyperf-g0-offline
~~~

校验压缩包摘要后才解压。若上游重新打包导致摘要变化，先核实版本和内容。脚本在运行测试前关闭 Go 模块下载，主实验使用临时 SQLite 文件与本地测试进程。建议在无生产配置的隔离容器内运行。主线不启动线上进程，不使用真实通知商。固定 5 秒的上游包内测试时限不含编译，负载较高时先复核等待栈，再解释超时。单项故障样例的非零退出是预期情形，构建失败和未执行均不能计为命中。

- `static.py` 和 `baseline_s2.py` 在同包中给每个变体单独命名，保持原函数体和相同导入，批量加载依赖，并在 ranges.json 写下映射。Ruleguard 的 DSL 通过独立的临时 mod 文件接入。未编辑上游 go.mod 及 go.sum。另用 `check_named.py` 把每个版本恢复到原方法名，逐个执行 txbypass。
- `run_s1.py` 在单独源码副本中先跑上游选定测试，再对每个变体编译测试二进制，先执行上游方法，再运行关闭和开启观察的独立测试，各重复三次。最后删除测试及观察代码、恢复方法，复跑原测。未经改写的初始独立对照另存于 s1/reference 目录。
- `holdout/replay.py` 是独立的 S2 预期验证。`holdout/watch.py` 同时核对归档的 runtime.json 与新产生的开关对照。默认构建是主结果，附带的 tagged 目录仅作排除构建差异的补充。S2 的原项目用例由 `baseline_s2.py` 运行。
- 在 `s1minimal` 验证的是事后针对性方案。补丁仅供固定版的项目测试参考。可把补丁放在本地副本之外，用 `git apply --check` 检查适用性。本轮没有向上游仓库推送任何改动。

## 正式试点仍然缺什么

两个独立使用方分别提供待验版本、隔离测试入口、脱敏业务期望和历史任务频次。按同一验收标准交叉分配不同但难度相近的任务。记录采用者、复核者、真实投入和上线时间。脚本无法确认人员身份或判断工时是否可以兑现。即使经济模型显示回本，也要复核共同需求、已有工具是否足够、维护责任、发布预算和两位试用者能否独立卸载。
