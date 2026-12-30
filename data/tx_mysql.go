package data

import "github.com/go-sql-driver/mysql"

// Database-enabled offline projects already include this driver. Leave
// driver-free bundles independent of it. MySQLError.Is compares error numbers.
func init() {
	mysqlDeadlock = &mysql.MySQLError{Number: 1213}
}
