package ocihosted

import "time"

// SetEverHostedRetry replaces how often and how long apart a manifest push
// tries to record its repository, and returns a function that restores the
// defaults.
func SetEverHostedRetry(retries int, delay time.Duration) (restore func()) {
	oldRetries, oldDelay := everHostedRetries, everHostedRetryDelay
	everHostedRetries, everHostedRetryDelay = retries, delay
	return func() { everHostedRetries, everHostedRetryDelay = oldRetries, oldDelay }
}
