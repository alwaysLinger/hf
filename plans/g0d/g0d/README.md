# G0-D 验证包

解压后从 g0d 目录执行。其同级 g0c 为上一轮的已验证输入副本。根目录的 SHA256SUMS 覆盖两个目录的全部文件。此包保留故障、无效输入和初始失败样例，CI 应根据预期退出码判定。

## 只读复核

~~~bash
# 从解压根目录
sha256sum -c --quiet SHA256SUMS
cd g0d
python3 -B lab/verify.py
~~~

无需数据库、Go 或网络。先看 [结论](report.md) 和 [回放](../../../plans/g0d/g0d/dashboard.html)。交互页面内嵌全部展示数据。原始预设在 protocol.md、lab/plan.json、lab/hosts/plan.json；摘要 preflight.sha256 和时间 freeze.utc 用于记录本地实验顺序，非外部时间认证。CSV 为 raw/matrix.csv。

## 重新计算

~~~bash
# 以下从 g0d 目录执行
bash lab/check.sh
bash lab/install.sh
~~~

实测为 Linux amd64、Bash、Go 1.27.0、jq 1.7、Python 3.12。check.sh 先验证原始记录，再在临时目录编译独立命令，重跑 48 组 × 3 种方法、15 组运行数据、示例和页面构建。无须服务账号。install.sh 使用当前 PATH 上的 Go 在两个独立目录安装、测试、移除，关闭 Go 代理并使用空模块缓存。另用 Go 1.26.12 复测过安装流程。仅需要候选工具时，详见 [product/README.md](product/README.md)。

## 重新采集真实运行记录

建议在解压副本中执行，下列命令会刷新对应结果。所有实验均使用合成数据和本地隔离服务。首次准备需要公开依赖下载，包中不含运行时、上游服务归档或应用数据。请勿使用生产配置。G0-C 的演示脚本固定使用测试口令和本机回环端口，须在独占的临时环境以普通用户运行。

1. 工程骨架的构建、变更、去除参见 lab/starter/README.md。该节的构建试验无需 MySQL。另行启动两份独立导出模块并各跑 102 项检查，用下面的 standalone.sh。Redis 日志中的拒绝连接对应主动停服回源试验。
2. 迁移对照使用 G0-C 的 PHP、MySQL 脚本和 Go 源码。PHP 运行时安装参见 ../g0c/lab/php/README.md，MySQL 依赖见 ../g0c/lab/mysql/README.md。准备好运行环境后执行下面的 collect.sh。它校验原观测、执行旧版与修订版、在临时工程应用 lab/idroute/key.patch 并采集 19 个键。独立数据库端口改为 33419，目录默认在 ../workg0d/source-mysql。可通过 G0D_MYSQL_HOME 指定独立、归自己所有且权限 700 的目录。
3. 库存试验使用端口 33417，见 lab/queue/README.md。采集 SQL 回执后按 sku 与版本组合为字符串键。事件表和库存流水都留在本地试验库。
4. 两个实际项目处理函数的重新采集见 lab/hosts/README.md。使用 Go 1.26.12、CGO、GCC、临时 SQLite。核验全部记录只需 python3 -B lab/hosts/verify.py。

~~~bash
export GOTOOLCHAIN=local GOWORK=off
export REDIS_BIN="$(command -v redis-server)"
bash lab/standalone.sh
bash lab/collect.sh
bash lab/queue/run.sh
bash lab/check.sh
~~~

lab/check.sh 在临时副本重算。若要就地刷新 CSV、试验日志和 HTML，先在备份副本中执行以下命令。更新后不要再用初始清单校验新输出。

~~~bash
tmp="$(mktemp -d)"
(cd product && go build -trimpath -buildvcs=false -o "$tmp/hfdiff" .)
python3 -B lab/experiment.py "$tmp/hfdiff"
python3 -B lab/page.py
python3 -B lab/verify.py
~~~

## 资料导航

| 资料 | 路径 |
| --- | --- |
| 独立试用命令、说明、8 个正反例 | product/ |
| 独立 AI 的订单试题与首次构建日志 | product/reader/ 和 raw/trial/ |
| 预设样例、Python 与 jq 对照 | lab/samples.py、lab/baseline.py、lab/compare.jq |
| 三方案分类与逐条诊断 | raw/mutations.json、raw/metrics.json、raw/practical.json |
| 初次 jq 空响应头假设及结果 | lab/compare-first.jq、raw/practical-jq-first.json |
| PHP、MySQL、迁入键与独立模块 | raw/bridge/、raw/standalone/ |
| 开源项目撤出摘要与恢复测试 | lab/hosts/*-tree.json、*-before.log、*-after.log |
| 骨架与队列实验的完整说明 | lab/starter/README.md、lab/queue/README.md |
| 后续真人试用的待填表 | pilot/ |

G0-C、G0-D 各自保留当轮结论。下载版工具没有后台进程，未上传到代码托管平台，未指派开源许可证。名称和模块地址仅供本地试用。
