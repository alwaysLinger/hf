# 库存不足时回滚数据库事务

在[最小应用](example-project.md)根目录新建 `reserve_test.go`。扣库存的 SQL 通过 `tx` 执行，受影响行数为零时返回业务错误。提交后才更新通知计数。

```go
package main

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"testing"

	"github.com/hyperf/hf/database/transaction"
)

func TestReserve(t *testing.T) {
	ctx := t.Context()
	db := sql.OpenDB(&stockStub{})
	defer db.Close()
	noStock := errors.New("out of stock")
	sent := 0
	reserve := func() transaction.Outcome {
		return transaction.Within(ctx, db, func(tx *transaction.Scope) error {
			result, err := tx.ExecContext(ctx,
				"UPDATE items SET stock = stock - 1 WHERE id = ? AND stock > 0", 7)
			if err != nil {
				return err
			}
			n, err := result.RowsAffected()
			if err != nil {
				return err
			}
			if n == 0 {
				return noStock
			}
			tx.AfterCommit(func(context.Context) error {
				sent++
				return nil
			})
			return nil
		})
	}
	first := reserve()
	if first.State != transaction.RolledBack || !errors.Is(first.Err, noStock) || sent != 0 {
		t.Fatal(first, sent)
	}
	second := reserve()
	if second.State != transaction.Committed || second.Err != nil || sent != 1 {
		t.Fatal(second, sent)
	}
}

// 测试驱动让两次更新分别影响 0 行和 1 行，不访问数据库。
type stockStub struct{ rows int64 }

func (s *stockStub) Connect(context.Context) (driver.Conn, error) { return s, nil }
func (s *stockStub) Driver() driver.Driver                        { return s }
func (s *stockStub) Open(string) (driver.Conn, error)             { return s, nil }
func (s *stockStub) Prepare(string) (driver.Stmt, error)          { return nil, driver.ErrSkip }
func (s *stockStub) Close() error                                 { return nil }
func (s *stockStub) Begin() (driver.Tx, error)                    { return s, nil }
func (s *stockStub) Commit() error                                { return nil }
func (s *stockStub) Rollback() error                              { return nil }
func (s *stockStub) ExecContext(context.Context, string, []driver.NamedValue) (driver.Result, error) {
	s.rows++
	return driver.RowsAffected(s.rows - 1), nil
}
```

```sh
go test -count=1 -v -run '^TestReserve$' .
```

`TestReserve` 应通过。这里验证事务状态与钩子调用，SQL 语法、锁和持久化仍需用实际[数据库](hf-database.md)验证。回调内只用传入的 `tx`。提交后钩子报错仍可能已提交，遇到 `transaction.Unknown` 要先[核对写入结果](hf-data-recovery.md)，不要直接重试。
