# 数据库迁移

[开发者手册](../README.md) · [数据库与查询](database.md) · [ORM 模型](orm.md) · [缓存](cache.md)

将结构变更写成有序的 `database.Migration` 列表。部署工具或独立的应用命令负责执行。升级时传入完整列表，框架核对已执行的版本和 SQL 摘要后，只应用剩余版本。

## 生成建表文件

本页接续[商品应用](database.md)的 MySQL 示例。确认 `config/local.json` 指向空的开发库，在 `inventory` 项目根目录运行以下命令。

~~~bash
hf make migration 1 products id:uint64,category_id:uint64,title:string,deleted_at:nulltime
~~~

命令生成 `migrations/v1.go` 中的 `V1()`，不会连接数据库。第一列是主键，支持 `int64`、`uint64` 或 `string`。后续还可使用 `bool`、`time`、`nulltime`、`bytes`。生成的建表语句使用 MySQL InnoDB 和 utf8mb4。版本须为递增正整数，已有文件会保留。

**首次执行前先检查回退 SQL。** 生成的 `Down` 会删除整张表。下面的示例在组装计划时明确将其清空，避免自动删除商品数据。已经上线的版本不能再改动任一方向的 SQL。

## 从 MySQL 现有表生成迁移

在独立应用中设置只读的 `HF_MYSQL_DSN`，用 `hf make migration --from-db 27 products` 生成 `migrations/v27.go`。临时探测程序需要 Go 和 MySQL 驱动缓存。命令只读取表定义并编译生成的文件，不执行迁移。已有同名文件或版本倒退会被拒绝。

适用于由可信团队维护的 InnoDB 基表。保留 SHOW CREATE TABLE 返回的列、默认值及索引，移除当前自增计数。视图、分区、自定义存储选项以及包含分号或特殊注释的定义可能被拒绝。检查列注释、默认值、外键依赖和回退语句，避免将敏感信息写入源码。先在空库复核，不要把建表迁移直接应用到已有同名表的库。

## 添加一个升级命令

在 `modules/app/schema.go` 中加入以下代码。版本 1 建表，版本 2 添加分类索引。示例只公开升级命令，回退入口由部署方单独管理。

~~~go
package app

import (
    "context"
    "database/sql"
    "time"

    "example.com/inventory/migrations"
    "github.com/hyperf/hyperf-go/src/database"
)

func productPlan() []database.Migration {
    initial := migrations.V1()
    initial.Down = ""
    return []database.Migration{
        initial,
        {
            Version: 2,
            Up: "CREATE INDEX products_category_idx ON products (category_id)",
            Down: "DROP INDEX products_category_idx ON products",
        },
    }
}

//hyperf:command products:migrate
func MigrateProducts(ctx context.Context, _ []string, pool *sql.DB) (string, error) {
    db, err := database.New(pool)
    if err != nil {
        return "", err
    }
    ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
    defer cancel()
    if err := db.Migrate(ctx, "products_history", productPlan()); err != nil {
        return "", err
    }
    return "products ready", nil
}
~~~

在开发库执行升级。首次会创建历史表、商品表和索引。原计划再运行时会跳过已完成的步骤。

~~~bash
hf generate .
go run . products:migrate
~~~

看到 `products ready` 后，可以在 MySQL 中检查 `SELECT version, state FROM products_history ORDER BY version`。应有两行，状态均为 `applied`。以后增加版本 3 时保留前两项，只在 `productPlan` 末尾追加。与手写版本并用时，自行确保生成文件的版本号也不重复。

## 单步回退与错误恢复

回退前先核对目标数据库、备份和依赖该结构的应用版本。使用同一历史表和**完整原计划**调用 `db.Rollback(ctx, "products_history", productPlan())`。每次只撤销最后一条。此例第一次回退仅删除索引，第二次会返回 `database.ErrIrreversible`，商品表仍保留。历史为空时回退无操作。

可以用 `errors.Is` 识别以下错误。

| 错误 | 含义与处理 |
| --- | --- |
| `database.ErrMigrationBusy` | 迁移锁被占用。检查并行部署任务，确认先前任务完成后再运行 |
| `database.ErrDrift` | 历史版本或摘要与计划不符。恢复原始 SQL，通过新版本修正结构。只改空格也可能改变摘要 |
| `database.ErrDirty` | 发现未完成标记。暂停部署，对照实际表结构、备份和执行日志判断 DDL 是否已生效 |
| `database.ErrIrreversible` | 版本未提供回退语句。需要另行规划恢复或向前修复 |

历史表只能核对已保存的记录。人为删掉末尾记录、手动改表或数据库连接在提交时中断，都需要另外核查真实结果。不要直接清空历史或反复执行不确定是否成功的 DDL。

## 方言和事务边界

| 方言 | 执行方式 | 失败边界 |
| --- | --- | --- |
| MySQL | `Migrate`、`Rollback` 或传 `database.MySQL`。使用会话命名锁，要求自动提交 | DDL 可能隐式提交。执行前写入 `up` 或 `down` 标记，中断后需要核对真实状态 |
| PostgreSQL | `MigrateFor`、`RollbackFor` 配合 `database.PostgreSQL` 和事务级咨询锁 | 一次升级中的所有待执行版本和历史写入共用事务 |
| SQLite | `MigrateFor`、`RollbackFor` 配合 `database.SQLite`，在核对历史前取得写锁 | 一次升级共用事务，可能与其他写操作争用锁 |
| SQL Server | 当前没有迁移执行器 | 使用应用自己的结构部署流程 |

例如为 PostgreSQL 调用 `db.MigrateFor(ctx, database.PostgreSQL, "products_history", plan)` 时，应单独编写该方言的 `plan`。生成器的 MySQL 语句含无符号类型和引擎选项，不能直接复用。

每个方向只使用一条可信的 DDL。PostgreSQL 和 SQLite 的执行器接受建表、改表、删表以及创建或删除索引，拒绝多语句与显式事务控制。MySQL 连接请关闭多语句选项。生产环境建议为部署命令使用独立连接与权限，避免让普通请求执行 DDL。
