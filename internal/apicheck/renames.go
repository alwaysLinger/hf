package main

import (
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"
)

// migrateBaseline is only for explicit comparisons with archived Go surfaces.
// Keep snapshots and ordinary -base-root comparisons literal. A match here
// does not mean that an application using the old imports will compile.
func migrateBaseline(base *surface) error {
	moves := map[string]string{
		"provider":         "config/provider",
		"orm/modelcache":   "modelcache",
		"session":          "web/session",
		"scout":            "elasticsearch/projection",
		"application":      "httpserver",
		"memory":           "counter",
		"swagger":          "openapi",
		"protocol":         "rpc/wire",
		"serializer":       "codec/json",
		"viewengine":       "view/blade",
		"queue/reliable":   "queue/redisjob",
		"macroable":        "macro",
		"data":             "interop/orderstore",
		"async":            "interop/orderqueue",
		"data/transaction": "database/transaction",
	}
	for old, target := range moves {
		name, exists := base.contracts[old+"\tpackage name"]
		if !exists {
			continue
		}
		if name != path.Base(old) || base.contracts[target+"\tpackage name"] != "" {
			return fmt.Errorf("ambiguous historical package move %s -> %s", old, target)
		}
	}
	if err := splitTransactions(base); err != nil {
		return err
	}
	if base.contracts["cache/lru\tpackage name"] == "" {
		splitLocalCache(base)
	}
	for i, line := range base.lines {
		pkg, decl, _ := strings.Cut(line, "\t")
		if target, ok := moves[pkg]; ok {
			if pkg == "viewengine" && strings.HasPrefix(decl, "func Blade(") {
				decl = "func New(" + strings.TrimPrefix(decl, "func Blade(")
			}
			base.lines[i] = target + "\t" + decl
		}
	}
	contracts := make(map[string]string, len(base.contracts))
	for key, value := range base.contracts {
		pkg, kind, _ := strings.Cut(key, "\t")
		if target, ok := moves[pkg]; ok {
			key = target + "\t" + kind
			if kind == "package name" {
				value = path.Base(target)
			}
		}
		contracts[key] = value
	}
	base.contracts = contracts
	// Both historical paths exposed the ORM adapter. Applications now
	// call Forget from their own hook. Keep checking Forget itself.
	const hook = "modelcache\tfunc (*Model[T, K]).AfterCommit(ctx context.Context, _ orm.Event, v T) error"
	const forget = "modelcache\tfunc (*Model[T, K]).Forget(ctx context.Context, id K) error"
	if i := slices.Index(base.lines, hook); i >= 0 {
		if !slices.Contains(base.lines, forget) {
			return fmt.Errorf("historical modelcache.AfterCommit requires %q", forget)
		}
		base.lines = slices.Delete(base.lines, i, i+1)
	}
	return nil
}

// Early snapshots define transactions in data. Later ones define them in
// data/transaction and expose a second spelling via aliases in data.
// Project the duplicate spellings onto the same declarations, retaining
// the fields, method sets and the values of the state constants.
var transactionMember = regexp.MustCompile(`^(?:type (?:Scope|State|Outcome|Hook)\b|field Outcome\.|func (?:Within\(|\(\*Scope\)\.)|const (?:Committed|NotStarted|RolledBack|Unknown) )`)
var transactionRef = regexp.MustCompile(`(^|[^[:alnum:]_./"])(?:data|data/transaction)\.(Scope|Outcome|Hook|State)\b`)

func splitTransactions(base *surface) error {
	if base.contracts["data\tpackage name"] == "" && base.contracts["data/transaction\tpackage name"] == "" {
		return nil
	}
	const pkg = "data/transaction\t"
	rewrite := func(s string) string {
		return transactionRef.ReplaceAllString(s, "${1}database/transaction.$2")
	}
	var lines []string
	for _, line := range base.lines {
		owner, decl, _ := strings.Cut(line, "\t")
		if owner != "data" || !transactionMember.MatchString(decl) {
			lines = append(lines, owner+"\t"+rewrite(decl))
			continue
		}
		if base.contracts[pkg+"package name"] != "" {
			// Only remove a forwarder if its target also exists.
			equivalent := strings.Replace(decl, " data/transaction.State = ", " State = ", 1)
			match := func(target string) bool {
				if name, alias := strings.CutPrefix(decl, "type "); alias {
					name, _, _ = strings.Cut(name, " ")
					return decl == "type "+name+" = data/transaction."+name && strings.HasPrefix(target, pkg+"type "+name+" ")
				}
				return target == pkg+equivalent
			}
			if !slices.ContainsFunc(base.lines, match) {
				return fmt.Errorf("unexpected transaction forwarder %q", decl)
			}
			continue
		}
		lines = append(lines, pkg+decl)
	}
	base.lines = lines
	for key, value := range base.contracts {
		switch key {
		case "data\tcomparable Outcome", "data\tpositional fields Outcome", "data\tcomparable Scope", "data\tpositional fields Scope":
			delete(base.contracts, key)
			key = pkg + strings.TrimPrefix(key, "data\t")
		}
		base.contracts[key] = rewrite(value)
	}
	base.contracts[pkg+"package name"] = "transaction"
	return nil
}

// Only the in-process cache moved. Store and Lock still belong to cache.
func splitLocalCache(base *surface) {
	for i, line := range base.lines {
		decl, ok := strings.CutPrefix(line, "cache\t")
		if !ok {
			continue
		}
		switch {
		case strings.HasPrefix(decl, "func NewLocal("):
			decl = strings.Replace(decl, "NewLocal(", "New(", 1)
		case strings.HasPrefix(decl, "type Local "), strings.HasPrefix(decl, "func (*Local)."):
		default:
			continue
		}
		base.lines[i] = "cache/lru\t" + strings.Replace(decl, "Local", "Cache", 1)
		base.contracts["cache/lru\tpackage name"] = "lru"
	}
}
