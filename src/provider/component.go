package provider

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// Component is a data provider registered by the generated assembly. Path
// mounts a component's defaults under a dotted configuration namespace.
// Name identifies the declaration, not the configuration namespace.
type Component struct {
	Name string
	Path string
	Load func(context.Context) (map[string]any, error)
}

// A provider's own error may include configuration values. Keep it available
// to errors.Is/As without putting its text in application startup diagnostics.
type loadFailure struct {
	name  string
	cause error
}

func (e *loadFailure) Error() string { return e.name + ": config provider failed" }
func (e *loadFailure) Unwrap() error { return e.cause }

var mountName = regexp.MustCompile(`^[a-z][a-z0-9]*(_[a-z0-9]+)*(\.[a-z][a-z0-9]*(_[a-z0-9]+)*)*$`)

// ValidMount checks a nonempty dotted configuration path used by hf and the runtime.
func ValidMount(path string) bool {
	root, _, _ := strings.Cut(path, ".")
	return mountName.MatchString(path) && strings.Count(path, ".") < 32 && !slices.Contains(executableKeys, root)
}

// AssembleContext validates all registrations before executing them, then
// merges in argument order. Repeated scalar keys become lists. No partial
// result is returned on failure. Load must observe ctx and own its resources.
func AssembleContext(ctx context.Context, components ...Component) (map[string]any, error) {
	if ctx == nil {
		return nil, errors.New("provider: missing startup context")
	}
	names := make(map[string]bool, len(components))
	for i, c := range components {
		if c.Load == nil || strings.TrimSpace(c.Name) == "" {
			return nil, fmt.Errorf("provider: invalid component %d", i)
		}
		if names[c.Name] {
			return nil, fmt.Errorf("provider: duplicate component %s", c.Name)
		}
		names[c.Name] = true
		if c.Path != "" {
			if !ValidMount(c.Path) {
				return nil, fmt.Errorf("%s: invalid config path", c.Name)
			}
		}
	}
	out := make(map[string]any)
	for _, c := range components {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		data, err := callComponent(ctx, c)
		if err != nil {
			return nil, err
		}
		if err = ctx.Err(); err != nil {
			return nil, err
		}
		if c.Path != "" {
			parts := strings.Split(c.Path, ".")
			for i := len(parts) - 1; i >= 0; i-- {
				data = map[string]any{parts[i]: data}
			}
		}
		for _, k := range executableKeys {
			if _, found := data[k]; found {
				return nil, fmt.Errorf("%s: unsupported executable configuration %q: use generated declarations instead", c.Name, k)
			}
		}
		if err = mergeMap(out, data, 0); err != nil {
			return nil, fmt.Errorf("%s: %w", c.Name, err)
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

func callComponent(ctx context.Context, c Component) (data map[string]any, err error) {
	defer func() {
		if recover() != nil {
			data = nil
			err = fmt.Errorf("%s: config provider panicked", c.Name)
		}
	}()
	data, err = c.Load(ctx)
	if err != nil {
		return nil, &loadFailure{c.Name, err}
	}
	return data, nil
}
