package compiler

import (
	"fmt"
	"go/types"
	"strconv"
	"strings"
)

// injectFields is opt-in on both the type and its fields. Generate a keyed
// struct literal instead of mutating a value returned by a constructor.
func (a *item) injectFields(st *types.Struct) error {
	if len(a.Arguments) != 0 {
		return fmt.Errorf("inject takes no arguments")
	}
	for i := 0; i < st.NumFields(); i++ {
		f := st.Field(i)
		selected, err := injectTag(st.Tag(i))
		if err != nil {
			return fmt.Errorf("%s.%s: %w", a.name, f.Name(), err)
		}
		if !selected {
			continue
		}
		if !f.Exported() || f.Embedded() {
			return fmt.Errorf("%s.%s: expected explicit exported field", a.name, f.Name())
		}
		if _, ok := types.Unalias(f.Type()).(*types.Pointer); !ok && !types.IsInterface(f.Type()) {
			return fmt.Errorf("%s.%s: expected pointer or interface dependency", a.name, f.Name())
		}
		a.fields = append(a.fields, f)
	}
	if len(a.fields) == 0 {
		return fmt.Errorf("inject needs at least one field with hf:\"inject\"")
	}
	return nil
}

// Reflect's StructTag.Lookup silently stops at malformed input and ignores
// duplicate names. A misspelled injection should never yield a partial service.
func injectTag(raw string) (bool, error) {
	found := false
	for raw = strings.TrimLeft(raw, " "); raw != ""; raw = strings.TrimLeft(raw, " ") {
		name, rest, ok := strings.Cut(raw, ":")
		if !ok || name == "" || strings.ContainsAny(name, " \t\r\n\"") || !strings.HasPrefix(rest, "\"") {
			return false, fmt.Errorf("invalid struct tag")
		}
		quoted, err := strconv.QuotedPrefix(rest)
		if err != nil {
			return false, fmt.Errorf("invalid struct tag")
		}
		raw = rest[len(quoted):]
		if raw != "" && raw[0] != ' ' {
			return false, fmt.Errorf("invalid struct tag")
		}
		if name != "hf" {
			continue
		}
		if found || quoted != "\"inject\"" {
			return false, fmt.Errorf("expected exactly one hf:\"inject\" tag")
		}
		found = true
	}
	return found, nil
}
