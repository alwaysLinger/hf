package reliable

import "time"

// WithHyperfRetries returns a copy using Hyperf's failure retry count, not
// the total execution count. One delay is a constant; an empty list follows
// RedisDriver's empty-array fallback of ten seconds. New validates the result.
func (c Config) WithHyperfRetries(maxRetries int, delays ...time.Duration) Config {
	c.Attempts = 0
	if maxRetries >= 0 && maxRetries < 10000 {
		c.Attempts = maxRetries + 1
	}
	c.Backoff = 10 * time.Second
	c.RetryDelays = append([]time.Duration(nil), delays...)
	return c
}
