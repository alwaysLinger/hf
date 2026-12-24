package di

import "errors"

// ErrResourceScope signals a resource with a release function created outside
// application startup. Its release function has already been called.
var ErrResourceScope = errors.New("di: managed resources require application startup")

// ProvideResource registers a shared constructor with a cleanup function.
// Return a non-nil release even on partial startup failure when cleanup is
// necessary. The container closes all acquired resources in reverse order.
func ProvideResource[T any](r *Registry, open func(*Container) (T, func() error, error)) error {
	if r == nil || open == nil {
		return errors.New("di: missing registry or resource constructor")
	}
	return Provide(r, func(c *Container) (T, error) {
		value, release, err := open(c)
		if release != nil {
			if ownErr := c.Own(release); ownErr != nil {
				var zero T
				return zero, errors.Join(ErrResourceScope, err, ownErr, runCleanup(release))
			}
		}
		return value, err
	})
}
