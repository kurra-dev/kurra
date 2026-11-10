package config

import (
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
)

// The helpers Load reads every setting with. Each records its fallback as
// the setting's default, and a value that does not parse as a bad value:
// Validate refuses one from a config file, and Warnings reports one from an
// environment variable, which keeps its old meaning of the default. The
// Checked variants also return a sentinel Validate refuses either way.

func getEnv(key, fallback string) string {
	noteDefault(key, fallback)
	if v, ok := Lookup(key); ok {
		return v
	}
	return fallback
}

// getEnvChoice is getEnv for a setting that takes one of a few words.
func getEnvChoice(key, fallback string, choices ...string) string {
	noteDefault(key, fallback)
	v, ok := Lookup(key)
	if !ok {
		return fallback
	}
	if !slices.Contains(choices, v) {
		noteBadValue(key, v, "one of "+strings.Join(choices, ", "))
		return fallback
	}
	return v
}

// getEnvList reads a comma-separated list, dropping blanks.
func getEnvList(key string) []string {
	noteDefault(key, "")
	var out []string
	for item := range strings.SplitSeq(Getenv(key), ",") {
		if item = strings.TrimSpace(item); item != "" {
			out = append(out, item)
		}
	}
	return out
}

func getEnvFloat(key string, fallback float64) float64 {
	noteDefault(key, formatFloat(fallback))
	v, ok := Lookup(key)
	if !ok {
		return fallback
	}
	f, err := strconv.ParseFloat(v, 64)
	if err != nil {
		noteBadValue(key, v, "a number")
		return fallback
	}
	return f
}

// getEnvFloatChecked is getEnvFloat, but an unparseable value is NaN rather
// than the fallback, so validation reports it instead of hiding it.
func getEnvFloatChecked(key string, fallback float64) float64 {
	noteDefault(key, formatFloat(fallback))
	v, ok := Lookup(key)
	if !ok {
		return fallback
	}
	f, err := strconv.ParseFloat(v, 64)
	if err != nil {
		noteBadValue(key, v, "a number")
		return math.NaN()
	}
	return f
}

func getEnvInt(key string, fallback int) int {
	noteDefault(key, strconv.Itoa(fallback))
	v, ok := Lookup(key)
	if !ok {
		return fallback
	}
	i, err := strconv.Atoi(v)
	if err != nil {
		noteBadValue(key, v, "a whole number")
		return fallback
	}
	return i
}

// getEnvIntChecked is getEnvInt that returns -1 for a value that does not
// parse, so Validate can refuse it rather than silently using the default.
func getEnvIntChecked(key string, fallback int) int {
	if fallback != UpstreamMaxInflightTotalFromMemory {
		noteDefault(key, strconv.Itoa(fallback))
	}
	v, ok := Lookup(key)
	if !ok {
		return fallback
	}
	i, err := strconv.Atoi(v)
	if err != nil {
		noteBadValue(key, v, "a whole number")
		return -1
	}
	return i
}

// getEnvInt64Checked is getEnvIntChecked for a 64-bit count.
func getEnvInt64Checked(key string, fallback int64) int64 {
	noteDefault(key, strconv.FormatInt(fallback, 10))
	v, ok := Lookup(key)
	if !ok {
		return fallback
	}
	i, err := strconv.ParseInt(v, 10, 64)
	if err != nil {
		noteBadValue(key, v, "a whole number")
		return -1
	}
	return i
}

// getEnvBytes reads a positive byte count; unset, unparseable or <= 0 falls back.
func getEnvBytes(key string, fallback int64) int64 {
	noteDefault(key, strconv.FormatInt(fallback, 10))
	v, ok := Lookup(key)
	if !ok {
		return fallback
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil || n <= 0 {
		noteBadValue(key, v, "a positive number of bytes")
		return fallback
	}
	return n
}

// getEnvBool defaults to false unset or unparseable — every flag this
// reads is opt-in; use getEnvBoolDefault for one that is on by default.
func getEnvBool(key string) bool {
	return getEnvBoolDefault(key, false)
}

// getEnvBoolDefault returns fallback when key is unset, empty or
// unparseable. Pair it with envBoolValid so a typo is reported rather than
// silently read as the fallback.
func getEnvBoolDefault(key string, fallback bool) bool {
	noteDefault(key, strconv.FormatBool(fallback))
	v, ok := Lookup(key)
	if !ok {
		return fallback
	}
	b, err := strconv.ParseBool(v)
	if err != nil {
		noteBadValue(key, v, "true or false")
		return fallback
	}
	return b
}

// envBoolValid reports whether key is unset, empty or a parseable boolean.
func envBoolValid(key string) bool {
	v, ok := Lookup(key)
	if !ok {
		return true
	}
	_, err := strconv.ParseBool(v)
	return err == nil
}

func getEnvDuration(key string, fallback time.Duration) time.Duration {
	noteDefault(key, formatDuration(fallback))
	v, ok := Lookup(key)
	if !ok {
		return fallback
	}
	d, err := time.ParseDuration(v)
	if err != nil {
		noteBadValue(key, v, "a duration such as 90s, 5m or 24h")
		return fallback
	}
	return d
}

// getEnvDurationChecked is getEnvDuration, but an unparseable value is -1
// rather than the fallback, so validation reports it instead of hiding it.
func getEnvDurationChecked(key string, fallback time.Duration) time.Duration {
	noteDefault(key, formatDuration(fallback))
	v, ok := Lookup(key)
	if !ok {
		return fallback
	}
	d, err := time.ParseDuration(v)
	if err != nil {
		noteBadValue(key, v, "a duration such as 90s, 5m or 24h")
		return -1
	}
	return d
}

// formatDuration writes d the way an operator would: 5m, 1h, 720h.
func formatDuration(d time.Duration) string {
	s := d.String()
	s = strings.TrimSuffix(s, "m0s")
	if s != d.String() {
		s += "m"
	}
	if t := strings.TrimSuffix(s, "h0m"); t != s {
		s = t + "h"
	}
	return s
}

func formatFloat(f float64) string {
	return strconv.FormatFloat(f, 'f', -1, 64)
}
