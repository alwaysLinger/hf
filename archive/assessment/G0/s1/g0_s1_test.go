package model

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// The oracle reads persisted data with database/sql. Both the key set and the
// priority of each key must match. The third table is a local sync intent.
type g0Snapshot struct {
	Channels  map[int]int64    `json:"channels"`
	Abilities map[string]int64 `json:"abilities"`
	Tasks     int              `json:"sync_channels"`
	Total     int              `json:"all_tasks"`
}

func g0Require(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func g0Read(t *testing.T, db *sql.DB) g0Snapshot {
	t.Helper()
	out := g0Snapshot{Channels: map[int]int64{}, Abilities: map[string]int64{}}
	rows, err := db.Query("SELECT id, priority FROM channels ORDER BY id")
	g0Require(t, err)
	for rows.Next() {
		var id int
		var p int64
		g0Require(t, rows.Scan(&id, &p))
		out.Channels[id] = p
	}
	g0Require(t, rows.Err())
	g0Require(t, rows.Close())
	rows, err = db.Query(`SELECT channel_id,"group",model,priority FROM abilities ORDER BY channel_id,"group",model`)
	g0Require(t, err)
	for rows.Next() {
		var id int
		var group, model string
		var p int64
		g0Require(t, rows.Scan(&id, &group, &model, &p))
		out.Abilities[fmt.Sprintf("%d/%s/%s", id, group, model)] = p
	}
	g0Require(t, rows.Err())
	g0Require(t, rows.Close())
	g0Require(t, db.QueryRow("SELECT COUNT(*) FROM system_tasks WHERE type='sync_channels' AND status=?", SystemTaskStatusPending).Scan(&out.Tasks))
	g0Require(t, db.QueryRow("SELECT COUNT(*) FROM system_tasks").Scan(&out.Total))
	return out
}

func g0Want(moving int64, tasks int) g0Snapshot {
	return g0Snapshot{Channels: map[int]int64{1: 100, 2: 80, 3: moving}, Abilities: map[string]int64{
		"1/a/m": 100, "1/b/m": 100, "2/a/m": 80, "2/b/m": 80, "3/a/m": moving, "3/b/m": moving,
	}, Tasks: tasks, Total: tasks}
}

var g0Injected = errors.New("g0_forced_second_write")

func g0Result(err error) string {
	switch {
	case err == nil:
		return "ok"
	case errors.Is(err, ErrChannelPriorityConflict):
		return "stale_revision"
	case errors.Is(err, g0Injected):
		return "callback_failure"
	case strings.Contains(err.Error(), "g0_sql_abort"):
		return "trigger_failure"
	case strings.Contains(strings.ToLower(err.Error()), "locked") || strings.Contains(err.Error(), "SQLITE_BUSY"):
		return "sqlite_lock"
	default:
		return "other_error"
	}
}

func g0Record(t *testing.T, db *sql.DB, name string, err error, expect string, want g0Snapshot, replyOK bool) bool {
	t.Helper()
	got := g0Read(t, db)
	actual := g0Result(err)
	message := ""
	if err != nil {
		message = err.Error()
	}
	stateOK := reflect.DeepEqual(got, want)
	pass := stateOK && actual == expect && replyOK
	line, marshalErr := json.Marshal(map[string]any{
		"case": name, "expected": expect, "actual": actual, "error": message,
		"state": got, "expected_state": want, "state_ok": stateOK, "reply_ok": replyOK,
		"pass": pass,
	})
	g0Require(t, marshalErr)
	fmt.Printf("G0JSON %s\n", line)
	if !pass {
		t.Errorf("%s: expected %s, observed %s, state_ok=%t, reply_ok=%t", name, expect, actual, stateOK, replyOK)
	}
	return pass
}

func TestG0S1(t *testing.T) {
	// Separate fresh databases keep earlier failures from changing rollback checks.
	for _, scenario := range []string{"preview", "apply", "callback_failure", "trigger_failure"} {
		t.Run(scenario, func(t *testing.T) {
			file := url.URL{Scheme: "file", Path: filepath.Join(t.TempDir(), "priority.sqlite")}
			db, err := gorm.Open(sqlite.Open(file.String()+"?_pragma=busy_timeout(75)"), &gorm.Config{
				Logger: logger.Default.LogMode(logger.Silent),
			})
			g0Require(t, err)
			pool, err := db.DB()
			g0Require(t, err)
			pool.SetMaxOpenConns(2)
			pool.SetMaxIdleConns(2)
			old, oldType := DB, common.MainDatabaseType()
			DB = db
			common.SetMainDatabaseType(common.DatabaseTypeSQLite)
			initCol()
			t.Cleanup(func() {
				DB = old
				common.SetMainDatabaseType(oldType)
				initCol()
				if e := pool.Close(); e != nil {
					t.Error(e)
				}
			})
			var mode string
			g0Require(t, pool.QueryRow("PRAGMA journal_mode=WAL").Scan(&mode))
			if mode != "wal" {
				t.Fatal("expected WAL, got", mode)
			}
			// Ensure the driver's busy policy is in effect on both connections.
			var conns []*sql.Conn
			for range 2 {
				conn, e := pool.Conn(t.Context())
				g0Require(t, e)
				var ms int
				g0Require(t, conn.QueryRowContext(t.Context(), "PRAGMA busy_timeout").Scan(&ms))
				if ms != 75 {
					t.Fatal("busy timeout", ms)
				}
				conns = append(conns, conn)
			}
			for _, conn := range conns {
				g0Require(t, conn.Close())
			}
			g0Require(t, db.AutoMigrate(&Channel{}, &Ability{}, &SystemTask{}))
			for i, p := range []int64{100, 80, 0} {
				id := i + 1
				g0Require(t, db.Create(&Channel{Id: id, Name: fmt.Sprint("c", id), Priority: &p, Status: 1}).Error)
				for _, group := range []string{"a", "b"} {
					g0Require(t, db.Create(&Ability{Group: group, Model: "m", ChannelId: id, Priority: &p, Enabled: true}).Error)
				}
			}
			if !reflect.DeepEqual(g0Read(t, pool), g0Want(0, 0)) {
				t.Fatal("unexpected fixture")
			}
			order, err := GetChannelPriorityOrder()
			g0Require(t, err)
			move := ChannelPriorityMove{ID: 3, TargetID: 2, Position: "before", Revision: order.Revision, Preview: scenario == "preview"}
			switch scenario {
			case "callback_failure":
				g0Require(t, db.Callback().Update().Before("gorm:update").Register("g0:fail_ability", func(tx *gorm.DB) {
					if tx.Statement.Table == "abilities" {
						tx.AddError(g0Injected)
					}
				}))
			case "trigger_failure":
				_, err = pool.Exec(`CREATE TRIGGER g0_stop BEFORE UPDATE OF priority ON abilities
                    WHEN NEW.channel_id=3 BEGIN SELECT RAISE(ABORT,'g0_sql_abort'); END`)
				g0Require(t, err)
			}
			result, err := ReorderChannelPriority(move)
			switch scenario {
			case "preview", "apply":
				valid := len(result.Changes) == 1 && result.Changes[0].ID == 3 && result.Changes[0].Priority != nil && *result.Changes[0].Priority == 90
				if scenario == "preview" {
					g0Record(t, pool, scenario, err, "ok", g0Want(0, 0), valid)
				} else if g0Record(t, pool, scenario, err, "ok", g0Want(90, 1), valid) {
					_, retryErr := ReorderChannelPriority(move)
					g0Record(t, pool, "replay", retryErr, "stale_revision", g0Want(90, 1), true)
				} else {
					fmt.Println(`G0JSON {"case":"replay","pass":null,"actual":"not_run_apply_failed"}`)
				}
			default:
				g0Record(t, pool, scenario, err, scenario, g0Want(0, 0), true)
			}
		})
	}
}
