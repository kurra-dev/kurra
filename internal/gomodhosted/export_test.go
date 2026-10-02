package gomodhosted

import "time"

// SetEverHostedRetry replaces how often and how long apart an upload tries to
// record its module path, and returns a function that restores the defaults.
func SetEverHostedRetry(retries int, delay time.Duration) (restore func()) {
	oldRetries, oldDelay := everHostedRetries, everHostedRetryDelay
	everHostedRetries, everHostedRetryDelay = retries, delay
	return func() { everHostedRetries, everHostedRetryDelay = oldRetries, oldDelay }
}

// Spellings exposes the names the prober asks the upstream for.
func Spellings(modulePath string) []string { return spellings(modulePath) }
