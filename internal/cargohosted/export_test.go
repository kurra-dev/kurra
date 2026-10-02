package cargohosted

import "time"

// SetEverHostedRetry replaces how often and how long apart a publish tries to
// record its name, and returns a function that restores the defaults.
func SetEverHostedRetry(retries int, delay time.Duration) (restore func()) {
	oldRetries, oldDelay := everHostedRetries, everHostedRetryDelay
	everHostedRetries, everHostedRetryDelay = retries, delay
	return func() { everHostedRetries, everHostedRetryDelay = oldRetries, oldDelay }
}

// Spellings exposes the index-file spellings the prober asks for.
func Spellings(name string) []string { return spellings(name) }
