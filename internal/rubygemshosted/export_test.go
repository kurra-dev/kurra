package rubygemshosted

import "time"

// SetEverHostedRetry replaces how often and how long apart a push tries to
// record its name, and returns a function that restores the defaults.
func SetEverHostedRetry(retries int, delay time.Duration) (restore func()) {
	oldRetries, oldDelay := everHostedRetries, everHostedRetryDelay
	everHostedRetries, everHostedRetryDelay = retries, delay
	return func() { everHostedRetries, everHostedRetryDelay = oldRetries, oldDelay }
}

// Spellings exposes the names the prober asks the upstream for.
func Spellings(name string) []string { return spellings(name) }
