package provider

import "fmt"

var executableKeys = []string{"dependencies", "listeners", "commands", "aspects", "annotations", "publish"}

// Source gives application startup diagnostics the same path:line as the plan.
type Source struct {
	Name string
	Load func() map[string]any
}

// Assemble is the generated app's data configuration path. PHP's executable
// entries cannot be honored by Go maps and must be migrated to declarations.
func Assemble(sources ...Source) (map[string]any, error) {
	out := map[string]any{}
	for _, s := range sources {
		if s.Load == nil {
			return nil, fmt.Errorf("%s: nil config provider", s.Name)
		}
		input := s.Load()
		if err := mergeMap(out, input, 0); err != nil {
			return nil, fmt.Errorf("%s: %w", s.Name, err)
		}
	}
	for _, k := range executableKeys {
		if _, exists := out[k]; exists {
			return nil, fmt.Errorf("unsupported executable configuration %q: use generated declarations instead", k)
		}
	}
	return out, nil
}
