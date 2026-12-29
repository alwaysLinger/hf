package mysqlmeta

type Column struct {
	Name, DataType, ColumnType, Nullable, Extra string
	Primary                                     bool
}
