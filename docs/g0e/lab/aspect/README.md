# G0-E · Hyperf 方法自调用是否触发切面

**本例会触发。** 在 PHP 8.4.27、hyperf/di 3.2.9 上，给公开方法 `step` 配置一个环绕切面。无论从外部直接调用，还是进入同一对象未配置切面的 `outer` 再执行 `$this->step()`，切面均恰好运行一次。异常路径记录捕获和清理，调用方接到原异常对象。

| 调用方式 | 未配置切面 | 只匹配 step 的切面 |
| --- | --- | --- |
| 直接调用，正常 | body | before:step → body → after:ok → finally |
| 内部调用，正常 | outer → body | outer → before:step → body → after:ok → finally |
| 直接调用，异常 | body | before:step → body → catch:abort → finally |
| 内部调用，异常 | outer → body | outer → before:step → body → catch:abort → finally |

[原方法](../../../../src/archive/assessment/G0E/lab/aspect/src/Target.php) 与 [实际生成的代理](../../../../src/archive/assessment/G0E/lab/aspect/raw/generated.php) 显示，Hyperf 保留了 `outer` 中的自调用，并在 `step` 方法体内引入 `self::__proxyCall`。[切面](../../../../src/archive/assessment/G0E/lab/aspect/src/StepAspect.php) 自行记录 before、after、catch 和 finally，异常保持原样也由该切面显式重抛实现。迁移到 Go 时，如果只用对象外围的装饰器，内部直接调用原接收者方法可能漏掉这些步骤。对依赖切面的事务、重试或审计代码，需要逐条验证内部调用路径。

## 实验和边界

两组各启动一个新的 PHP CLI 进程，使用独立应用目录、扫描配置和运行时目录，共用安装好的 vendor。两组都执行 ClassLoader::init 并初始化容器，唯一配置差异是是否把 StepAspect.php 放入扫描路径。通过反射记录真正加载的文件名和摘要。无切面组加载应用源码，切面组加载生成文件。

[对照](../../../../plans/g0e/lab/aspect/raw/plain.json) 和 [代理组](../../../../plans/g0e/lab/aspect/raw/woven.json) 各执行 8 次调用。上述 4 种情形先用容器取得的对象，再用类已加载后在同一进程中直接 new 的对象复测。在这两种创建方式下，4 次内部调用中对照 0 次、代理组 4 次进入切面。不能由此推断初始化前直接 new、私有方法、静态方法、继承、多切面或生产缓存场景。此探针没有运行 Go 代码或测量性能。

## 离线核验和实跑

在本目录执行。第一条命令只需 Python 3 标准库，核对 16 次执行的完整轨迹、结果、异常身份、版本、源文件及实际代理摘要，并与 [汇总](../../../../src/archive/assessment/G0E/lab/aspect/summary.json) 比对。

~~~bash
python3 verify.py | cmp - summary.json
~~~

实跑复用 [相邻 PHP 安装说明](../event/README.md) 中的依赖，默认目录为 /tmp/hfphp-app。其他同结构安装可设置环境变量 HYPERF_PHP_HOME 为绝对路径。脚本核对依赖锁文件，在独立临时目录执行并清理，不修改原应用。传入的新输出目录包含两份记录、生成代理和汇总。本机两次实跑的这四个文件逐字节一致。

~~~bash
out="$(mktemp -d)/replay"
bash run.sh "$out"
for f in plain.json woven.json generated.php; do cmp "raw/$f" "$out/$f" || exit 1; done
cmp summary.json "$out/summary.json"
~~~

参考 Hyperf v3.2.9 的 [AOP 文档](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/docs/zh-cn/aop.md)、[类加载器](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/di/src/ClassLoader.php) 和 [代理生成逻辑](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/di/src/Aop/ProxyManager.php)。
