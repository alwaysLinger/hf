package queue

import "errors"

// ErrPublishUnknown means writing started but the final delivery outcome is
// unknown. Check the underlying error as well. Retrying can duplicate a job.
var ErrPublishUnknown = errors.New("queue: publication outcome unknown")
