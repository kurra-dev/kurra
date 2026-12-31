package postgres

import "context"

// CountLive implements osv.LiveCounter from the running count that
// osv_vulnerabilities' triggers keep, without counting the table.
func (s *Store) CountLive(ctx context.Context) (int, error) {
	var n int
	err := s.db.NewRaw("SELECT coalesce(sum(live), 0) FROM osv_live_counts").Scan(ctx, &n)
	return n, err
}
