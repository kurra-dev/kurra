package db

import (
	"context"
	"strings"
	"testing"
)

// The drivers quote a URL they cannot parse, password included, and startup
// logs the error.
func TestConnect_UnparseableDSNHidesThePassword(t *testing.T) {
	const secret = "s3cr3tPW"
	for name, dsn := range map[string]string{
		"an unescaped percent sign": "postgres://kurra:" + secret + "%zz@127.0.0.1:1/kurra?sslmode=disable",
		"a port that is no number":  "postgres://kurra@127.0.0.1:" + secret + "/kurra?sslmode=disable",
		"another scheme":            "mysql://kurra:" + secret + "@127.0.0.1:1/kurra",
		"a socket without a path":   "unix://kurra:" + secret + "@kurra",
	} {
		t.Run(name, func(t *testing.T) {
			for what, err := range map[string]error{
				"CheckDSN":   CheckDSN(dsn),
				"Connect":    func() error { _, err := Connect(context.Background(), dsn); return err }(),
				"ConnectPGX": func() error { _, err := ConnectPGX(context.Background(), dsn); return err }(),
			} {
				if err == nil {
					t.Errorf("%s accepted the URL", what)
				} else if strings.Contains(err.Error(), secret) {
					t.Errorf("%s: the password is in the error: %v", what, err)
				}
			}
		})
	}
}

func TestCheckDSN(t *testing.T) {
	if err := CheckDSN("postgres://kurra:p%25w@localhost:5432/kurra?sslmode=disable"); err != nil {
		t.Errorf("a valid URL: %v", err)
	}
	if err := CheckDSN("postgres://k:s3cr3tPW@h/k?sslmode=verify-full&sslrootcert=/no/such/ca.pem"); err == nil ||
		!strings.Contains(err.Error(), "/no/such/ca.pem") || strings.Contains(err.Error(), "s3cr3tPW") {
		t.Errorf("a missing sslrootcert: %v, want the file named and the password not", err)
	}
}
