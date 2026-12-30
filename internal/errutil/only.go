// Package errutil checks errors returned by cooperating background workers.
package errutil

import "errors"

// Only reports whether every leaf of a nonempty error tree matches target.
// Use it before suppressing a cancellation that may include cleanup errors.
func Only(err, target error) bool {
	if err == nil || target == nil {
		return false
	}
	if group, ok := err.(interface{ Unwrap() []error }); ok {
		causes := group.Unwrap()
		for _, cause := range causes {
			if !Only(cause, target) {
				return false
			}
		}
		return len(causes) != 0
	}
	if cause := errors.Unwrap(err); cause != nil {
		return Only(cause, target)
	}
	return errors.Is(err, target)
}
