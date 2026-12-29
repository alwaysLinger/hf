// Package fake provides per-test queue, HTTP and event collaborators.
// Pass them explicitly to the code under test. They do not rebind an existing
// application or intercept unrelated clients.
package fake

import "errors"

// ErrUnexpectedCall indicates a request with no matching expectation or
// a call that exhausted a preset sequence of results.
var ErrUnexpectedCall = errors.New("fake: unexpected call")
