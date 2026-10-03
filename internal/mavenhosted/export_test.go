package mavenhosted

import "time"

// SetEverHostedRetry replaces how often and how long apart a deploy tries to
// record its artifact, and returns a function that restores the defaults.
func SetEverHostedRetry(retries int, delay time.Duration) (restore func()) {
	oldRetries, oldDelay := everHostedRetries, everHostedRetryDelay
	everHostedRetries, everHostedRetryDelay = retries, delay
	return func() { everHostedRetries, everHostedRetryDelay = oldRetries, oldDelay }
}
