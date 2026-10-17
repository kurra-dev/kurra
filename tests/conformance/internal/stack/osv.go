package stack

import (
	"bytes"
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/kurra-dev/kurra/tests/conformance/internal/fixture"
)

// AptOSVRelease and RPMOSVRelease are the releases the suite's apt and rpm
// mirrors declare; advisories for them are seeded under it.
const (
	AptOSVRelease = "Debian:12"
	RPMOSVRelease = "Rocky Linux:9"
)

// distroRelease is the release a distro mirror of the ecosystem declares.
var distroRelease = map[string]string{"apt": AptOSVRelease, "rpm": RPMOSVRelease}

// sql runs statements against kurra's database.
func (s *Stack) sql(ctx context.Context, statements string) error {
	code, out, err := s.postgres.Exec(ctx, []string{"psql", "-U", "kurra", "-d", "kurra", "-v", "ON_ERROR_STOP=1", "-c", statements})
	if err != nil {
		return err
	}
	var msg bytes.Buffer
	_, _ = msg.ReadFrom(out)
	if code != 0 {
		return fmt.Errorf("psql exit %d: %s", code, strings.TrimSpace(msg.String()))
	}
	return nil
}

// cvssVectors give each severity a CVSS v3 base score in its band, which is
// how kurra reads an OSV record's severity.
var cvssVectors = map[string]string{
	"critical": "CVSS:3.1/AV:N/AC:L/PR:N/UI:N/S:C/C:H/I:H/A:H",
	"high":     "CVSS:3.1/AV:N/AC:L/PR:N/UI:N/S:U/C:H/I:N/A:N",
	"moderate": "CVSS:3.1/AV:N/AC:L/PR:N/UI:R/S:U/C:L/I:L/A:N",
	"low":      "CVSS:3.1/AV:L/AC:H/PR:L/UI:R/S:U/C:L/I:N/A:N",
}

func sqlString(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }

// SeedAdvisories stores advisories in kurra's OSV database for packages of
// kurraEcosystem (osvEcosystem is OSV's own name for it), each affecting every
// version, and removes them again when the scope ends.
func (s *Stack) SeedAdvisories(ctx context.Context, kurraEcosystem, osvEcosystem string, byName map[string][]fixture.Advisory) error {
	names := make([]string, 0, len(byName))
	for name := range byName {
		names = append(names, name)
	}
	sort.Strings(names)
	var ids []string
	var stmts strings.Builder
	for _, name := range names {
		for _, adv := range byName[name] {
			id := fmt.Sprint(adv.ID)
			vector, ok := cvssVectors[adv.Severity]
			if !ok {
				return fmt.Errorf("no CVSS vector for severity %q", adv.Severity)
			}
			ids = append(ids, sqlString(id))
			fmt.Fprintf(&stmts, `INSERT INTO osv_vulnerabilities (id, schema_version, summary, modified_at, severity, "references", raw)
VALUES (%s, '1.6.0', %s, now(), '[{"type":"CVSS_V3","score":"%s"}]', '[{"type":"ADVISORY","url":"%s"}]', '{}');
INSERT INTO osv_affected_packages (vulnerability_id, osv_ecosystem, kurra_ecosystem, package_name, ranges)
VALUES (%s, %s, %s, %s, '[{"type":"ECOSYSTEM","events":[{"introduced":"0"}]}]');
`, sqlString(id), sqlString(adv.Title), vector, adv.URL, sqlString(id), sqlString(osvEcosystem), sqlString(kurraEcosystem), sqlString(name))
		}
	}
	if len(ids) == 0 {
		return nil
	}
	if err := s.sql(ctx, stmts.String()); err != nil {
		return fmt.Errorf("seed advisories: %w", err)
	}
	s.OnScopeEnd(func(ctx context.Context) error {
		return s.sql(ctx, "DELETE FROM osv_vulnerabilities WHERE id IN ("+strings.Join(ids, ",")+")")
	})
	return nil
}

// BreakAdvisoryDatabase makes lookups in kurra's OSV database fail, as an
// outage would, until the scope ends.
func (s *Stack) BreakAdvisoryDatabase(ctx context.Context) error {
	if err := s.sql(ctx, "ALTER TABLE osv_affected_packages RENAME TO osv_affected_packages_down"); err != nil {
		return fmt.Errorf("break advisory database: %w", err)
	}
	s.OnScopeEnd(func(ctx context.Context) error {
		return s.sql(ctx, "ALTER TABLE osv_affected_packages_down RENAME TO osv_affected_packages")
	})
	return nil
}
