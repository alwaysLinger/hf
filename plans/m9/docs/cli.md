# M9-F · 生成模型与 MySQL 迁移

[生成器](../../../src/cmd/hf/schema.go) · [用例](../../../src/cmd/hf/schema_test.go) · [MySQL 迁移与恢复](../../m8/docs/database.md)

## 从新项目开始

在仓库根目录执行。下面两条生成命令共享同一份字段声明，均可在最后追加项目根目录。运行命令只会写入 Go 源文件和编译检查所需的临时文件，不访问数据库。

~~~bash
work=$(mktemp -d)
export GOWORK=off
go build -o "$work/hf" ./src/cmd/hf
export PATH="$work:$PATH"
hf new "$work/shop" example.org/shop
cd "$work/shop"

columns='id:int64,title:string,enabled:bool'
hf make model Product products "$columns"
hf make migration 1 products "$columns"
hf check .
go test ./...
~~~

| 输出 | 使用方式 |
| --- | --- |
| `models/product_model.go` | `models.Product` 定义 ID、Title 和 Enabled。用 `models.ProductModel()` 取得字段映射，或直接用 `models.ProductRepository()` 构建 MySQL 仓储 |
| `migrations/v1.go` | `migrations.V1()` 返回一条带有 Version、Up 和 Down 的 `database.Migration`。Up 创建表，Down **删除整张表及数据** |

两个包都在项目根目录，业务代码通过 `example.org/shop/models` 和 `example.org/shop/migrations` 导入。添加到业务模块的构造器、命令或路由声明仍需执行 `hf generate .`。生成独立映射和迁移本身不改变装配清单。

## 字段约定

模型名以大写英文字母开头，仅允许英文字母和数字。表名与列名为小写蛇形命名，首字符须为英文字母，允许数字，最长 64 个字符。Go 字段中的 id、api、url、uuid 对应 ID、API、URL、UUID。第一列是应用提供的主键，只接受 int64、uint64 或 string。至少再指定一个普通字段。请按逗号分隔，不含空格。

| 声明 | Go 字段 | MySQL 列 |
| --- | --- | --- |
| int64 | int64 | BIGINT |
| uint64 | uint64 | BIGINT UNSIGNED |
| string | string | VARCHAR(255) |
| bool | bool | BOOLEAN |
| time | time.Time | DATETIME(6) |
| nulltime | sql.NullTime | DATETIME(6) NULL |
| bytes | []byte | BLOB |

除 nulltime 外的列均为 NOT NULL。日期类型需要对应驱动的时间解析支持，例如 MySQL 的 parseTime=true。使用 `deleted_at:nulltime` 时仍需显式设置 ORM 的软删除选项。生成器不会推断自动增长、唯一索引、外键、模型关系或业务校验。不要直接将内部字段作为对外响应，按用途选择可见字段。

## 与仓储、ORM 和迁移配合

下面的示例假定调用方已提供 MySQL 连接池。先由独立迁移命令运行 `migrate`，再在业务中调用 `createProduct`。后者返回事务状态，遇到提交结果未知或提交后回调失败时先查证数据库，避免重复写入。

~~~go
package catalog

import (
    "context"
    "database/sql"

    "example.org/shop/migrations"
    "example.org/shop/models"
    "github.com/huangdijia/hyperf-go/src/data"
    "github.com/huangdijia/hyperf-go/src/database"
    "github.com/huangdijia/hyperf-go/src/orm"
)

func migrate(ctx context.Context, db *database.Database) error {
    plan := []database.Migration{migrations.V1()}
    return db.Migrate(ctx, "shop_schema", plan)
}

func createProduct(ctx context.Context, db *sql.DB) data.Outcome {
    repo, err := models.ProductRepository()
    if err != nil {
        return data.Outcome{State: data.NotStarted, Err: err}
    }
    model, err := orm.New(repo, orm.Options[models.Product, int64]{
        Key: func(v models.Product) int64 { return v.ID },
    })
    if err != nil {
        return data.Outcome{State: data.NotStarted, Err: err}
    }
    return data.Within(ctx, db, func(tx *data.Scope) error {
        return model.Create(ctx, tx, models.Product{ID: 42, Title: "深圳", Enabled: true})
    })
}
~~~

驱动和连接池由应用选择。其他方言的仓储可用 `database.NewRepositoryFor(database.PostgreSQL, models.ProductModel())` 等显式构造，需确认目标表字段、类型与方言限制。此处生成的迁移 SQL 仅适用于 MySQL。

## 重复执行和故障恢复

- 版本号为无前导零的正十进制 uint64，须大于同一目录已有 `v数字.go` 的版本。应用维护按升序排列的完整计划。已执行的迁移保留原样，表结构调整另建版本，不能用第二次 CREATE 代替 ALTER。
- 在 `models/` 或 `migrations/` 内临时建立独占的 `.hf-make` 目录，通过 Go overlay 预编译目标包。检查通过后使用同目录树中的硬链接发布文件，目标已存在时拒绝替换。目标文件系统须支持硬链接。生成目录不能是符号链接。
- 生成失败时检查报错和原文件。若进程被强制终止，先确认没有其他生成任务，再检查残留 `.hf-make` 目录。单次命令只创建一个目标文件。模型和迁移分两次生成，需人工核对两边的字段一致性和实际数据库约束。
- 对照上游 [gen:model](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/database/src/Commands/ModelCommand.php)、[gen:migration](https://github.com/hyperf/hyperf/blob/111f4122bbd2551726df980a01c040e88bdb4d09/src/database/src/Commands/Migrations/GenMigrateCommand.php) 和 [M3 固定表复测](../../../src/archive/m3/cmd/extended/main.go)。本轮覆盖显式字段输入及 MySQL 建表迁移，未提供已有数据库反向扫描、AST 增量更新或自动执行迁移。
