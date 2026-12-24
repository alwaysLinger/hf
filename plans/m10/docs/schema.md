# M10-B · 从 MySQL 现有表生成模型

对应 Hyperf 的 [gen:model](https://github.com/hyperf/hyperf/blob/v3.2.9/docs/zh-cn/db/gen.md) 和 [ModelCommand](https://github.com/hyperf/hyperf/blob/v3.2.9/src/database/src/Commands/ModelCommand.php)。给定一个已存在的 MySQL 表，`hf` 读取列定义与主键约束，再复用 [M9 生成器](../../m9/docs/cli.md)输出 Go 结构体和仓储映射。

## 生成

~~~text
hf make model --from-db NAME TABLE [--bool=COLUMN,...] [DIR]
~~~

假设已有一张 `products` 表，包含单列主键 `id`、文本 `title`、仅存储 0 和 1 的 `enabled` 及可空日期时间 `deleted_at`。在 `hf new` 创建的项目下执行。以下 Bash 示例通过终端静默读取连接串，子 Shell 退出后不保留该变量。

~~~bash
(
    read -rs -p 'MySQL DSN ' HF_MYSQL_DSN
    printf '\n'
    export HF_MYSQL_DSN
    hf make model --from-db Product products --bool=enabled
)
hf check .
go test ./...
~~~

使用 Go MySQL 驱动的 DSN 格式，指定库名，连接远程服务时配置可验证的 TLS。建议以只读账号执行，并确保账号可见整张表的列和主键元数据。生成器仅执行固定的元数据查询，不扫描业务行、不执行 DDL，不会自动迁移原有表。普通表名及字段沿用 M9 的小写蛇形命名。命令只处理当前库的一张基表，不能传入 SQL、跨库表名或视图。

输出为 `models/product_model.go`，提供 `models.Product`、`models.ProductModel()`、`models.ProductRepository()`。主键会放在映射首位，其余字段按表中物理顺序排列。写入前通过 Go 编译检查，目标文件存在时命令失败并完整保留旧文件。已有模型需要变更时，先在隔离项目生成，再对比代码并保留自定义方法。

## 映射边界

| MySQL 列 | 默认 Go 类型 | 使用条件 |
| --- | --- | --- |
| TINYINT 至 BIGINT | `int64` 或 `uint64` | 按 UNSIGNED 区分，写入时仍受原列宽度限制 |
| TINYINT 布尔列 | `bool` | 仅显式列入 `--bool` 的非主键、非空列。普通 TINYINT(1) 可能保存 2，因此默认保留整数 |
| CHAR、VARCHAR、各类 TEXT | `string` | 非空，业务自行处理长度、字符集和排序规则 |
| BINARY、VARBINARY、各类 BLOB | `[]byte` | 非空，不能作为本生成器的主键 |
| DATE、DATETIME、TIMESTAMP | `time.Time` 或 `sql.NullTime` | 应用连接启用 `parseTime=true`，约定时区；零日期应先清理 |

- 只支持一个显式整数或字符串主键。无主键、仅唯一索引和复合键都会被拒绝。对于自增主键，应用需显式提供可写的非零 ID，仓储不会自动回填。
- 可空的非时间字段、表达式生成列、自动更新列、DECIMAL、浮点、JSON、枚举等未覆盖的类型会使整次生成失败。生成结果不会推断关联、索引、默认值、软删除策略和数据库迁移文件。提交完整行时应显式赋值。
- `--bool` 属于业务声明。若实际列含 0、1 以外的值，应用扫描可能失败，生成前需自行核实。多列用逗号分隔。

## 构建与复测

[命令实现](../../../src/cmd/hf/introspect.go)在私有临时目录编译内嵌的[查询程序](../../../src/cmd/hf/internal/mysqlprobe/main.go)，依赖固定为 go-sql-driver/mysql v1.9.3 与 filippo.io/edwards25519 v1.1.0。需要本机 Go 工具链和可执行的临时目录。首次使用可能下载依赖，离线环境可提前在框架仓库根目录执行以下命令。

~~~bash
GOWORK=off go mod download github.com/go-sql-driver/mysql filippo.io/edwards25519
~~~

`hf` 通过标准输入将连接串传给查询程序，命令入口移除下游进程环境中的 `HF_MYSQL_DSN`，编译和装配检查均不继承该变量，连接失败时不打印原始驱动错误。临时模块独立于应用的 go.mod 和 go.sum。查询程序使用 TCP 或 Unix 套接字与指定库，不执行 DSN 中的自定义会话语句。生成后的应用仍自行选择驱动与连接池。

在框架仓库根目录复测。第二条命令仅用于全新的隔离环境，会在回环 MySQL 13306 的 m3test 库建表、写入合成数据并清理。

~~~bash
GOWORK=off go test -race -count=1 ./src/cmd/hf -run '^TestIntrospect'
bash scripts/m10-introspect.sh
~~~

[独立项目用例](../../../scripts/m10-introspect.sh)从本地模块代理安装打包后的 hf，移入独立项目，并检查生成和装配时运行的 Go 进程没有接收到连接串。用例验证主键不在首列、超过有符号范围的整数、中文及引号、布尔列和普通 TINYINT(1) 的差别、微秒与空值往返。失败路径包含已有文件、复合主键、只有唯一索引、DECIMAL、找不到表和连接串脱敏。
