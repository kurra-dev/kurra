package postgres

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"sync/atomic"

	"github.com/uptrace/bun"
)

// writeWatcher is the bun query hook that invalidates the principal cache
// on every statement that writes a table a verification reads, whichever
// store issues it. A statement outside a transaction invalidates once it
// has run; one inside a transaction invalidates again at that
// transaction's commit, when its change becomes visible.
type writeWatcher struct{ c *principalCache }

type txSeqKey struct{}

type quietWriteKey struct{}

// withoutInvalidation marks ctx's statements as ones that change nothing a
// verification returns, such as recording a token's last use.
func withoutInvalidation(ctx context.Context) context.Context {
	return context.WithValue(ctx, quietWriteKey{}, true)
}

func (w writeWatcher) BeforeQuery(ctx context.Context, e *bun.QueryEvent) context.Context {
	if e.IQuery == nil && e.Query == "BEGIN" {
		return context.WithValue(ctx, txSeqKey{}, w.c.txSeq.Add(1))
	}
	return ctx
}

type oneTokenWriteKey struct{}

// oneTokenWrite tallies the api_tokens rows the statements run under it
// changed; unknown is set when a statement's count could not be read.
type oneTokenWrite struct {
	rows    atomic.Int64
	unknown atomic.Bool
}

// changeOneToken runs write, which changes the api_tokens rows whose hashes
// it returns and nothing else a verification reads, then invalidates only
// that token's cached principal, here and on the other instances. Its
// statements skip the global invalidation, but only while they write
// api_tokens rows alone; any other write they make still empties the cache.
// The invalidation runs once write has returned, so a transaction write
// opens must have committed by then. Unless the database reports exactly one
// row changed and write returns its hash, every principal is invalidated.
func (s *Store) changeOneToken(ctx context.Context, write func(ctx context.Context) (hashes [][]byte, err error)) error {
	tally := new(oneTokenWrite)
	hashes, err := write(context.WithValue(ctx, oneTokenWriteKey{}, tally))
	switch rows := tally.rows.Load(); {
	case tally.unknown.Load() || rows > 1 || (rows == 1 && (err != nil || len(hashes) != 1)):
		s.principals.changed()
	case rows == 1:
		s.principals.changedToken(string(hashes[0]))
	}
	return err
}

func (w writeWatcher) AfterQuery(ctx context.Context, e *bun.QueryEvent) {
	if e.IQuery == nil {
		switch e.Query {
		case "BEGIN", "ROLLBACK":
			return
		case "COMMIT":
			seq, _ := ctx.Value(txSeqKey{}).(uint64)
			if last := w.c.lastWriteTx.Load(); last != 0 && seq <= last {
				w.c.changed()
			}
			return
		}
	}
	if quiet, _ := ctx.Value(quietWriteKey{}).(bool); quiet {
		return
	}
	switch identityWrite(e.Query) {
	case writeNone:
		return
	case writeTokenRows:
		if tally, _ := ctx.Value(oneTokenWriteKey{}).(*oneTokenWrite); tally != nil {
			tally.add(e)
			return
		}
	}
	storeMax(&w.c.lastWriteTx, w.c.txSeq.Load())
	w.c.changed()
}

// add counts the rows e changed.
func (t *oneTokenWrite) add(e *bun.QueryEvent) {
	// A single-row scan that found nothing changed nothing; any other
	// failure may have come after the write.
	if errors.Is(e.Err, sql.ErrNoRows) {
		return
	}
	if e.Err != nil || e.Result == nil {
		t.unknown.Store(true)
		return
	}
	n, err := e.Result.RowsAffected()
	if err != nil {
		t.unknown.Store(true)
		return
	}
	t.rows.Add(n)
}

func storeMax(v *atomic.Uint64, n uint64) {
	for {
		cur := v.Load()
		if n <= cur || v.CompareAndSwap(cur, n) {
			return
		}
	}
}

// sqlOp is the kind of write whose target is being read.
type sqlOp int

const (
	opUpdate sqlOp = iota
	opInsert
	opMerge
	opDelete
)

// identityTables are the tables whose rows a verification reads.
var identityTables = []string{
	"tenants", "roles", "role_permissions", "memberships", "service_principals",
}

// tokenTables are read by a verification too, but a token's scope rows are
// written once, when it is minted, and never changed after (see
// TestTokenScopeRowsAreWrittenOnlyAtMint), and a new token's rows cannot
// change what an existing token verifies as: a plain INSERT into them
// invalidates nothing, so minting tokens (one per CI job, say) does not
// empty every instance's cache.
var tokenTables = []string{"api_tokens", "api_token_permissions", "api_token_registries"}

// tokenRowsTable is the token table whose rows change after minting.
const tokenRowsTable = "api_tokens"

// writeKind is what a statement writes of the tables a verification reads.
type writeKind int

const (
	writeNone      writeKind = iota
	writeTokenRows           // updates or deletes api_tokens rows, and nothing else
	writeOther
)

// cascadeTables are tables whose deletes cascade into the tables above.
var cascadeTables = []string{"organizations", "users", "registries"}

func isOneOf(table string, tables []string) bool {
	for _, t := range tables {
		if strings.EqualFold(table, t) {
			return true
		}
	}
	return false
}

// sqlState is where writesIdentityTables is in a statement.
type sqlState int

const (
	sqlNone       sqlState = iota
	sqlInsert              // after INSERT or MERGE, expecting INTO
	sqlDelete              // after DELETE, expecting FROM
	sqlTarget              // after UPDATE, INTO or DELETE FROM: the next name is written
	sqlTruncating          // after TRUNCATE: every name is written
)

// writesIdentityTables reports whether query writes one of identityTables,
// updates, deletes from or upserts into one of tokenTables, or deletes from
// one of cascadeTables, as the target of an INSERT, UPDATE, DELETE, MERGE or
// TRUNCATE anywhere in it (data-modifying CTEs included). It errs towards
// true: string literals and comments are skipped, and a schema-qualified name
// is judged by its last part.
func writesIdentityTables(query string) bool { return identityWrite(query) != writeNone }

// identityWrite is writesIdentityTables, telling apart a statement whose only
// such writes are plain UPDATEs or DELETEs of api_tokens rows.
func identityWrite(query string) writeKind {
	// A statement that begins with SELECT cannot modify data.
	if trimmed := strings.TrimLeft(query, " \t\r\n"); len(trimmed) >= 6 && strings.EqualFold(trimmed[:6], "select") {
		return writeNone
	}
	kind := writeNone
	state, op := sqlNone, opUpdate
	// tokenInsert is set by a plain INSERT into a token table; an
	// ON CONFLICT ... DO UPDATE after it makes it a write that counts.
	tokenInsert := false
	for i := 0; i < len(query); {
		ch := query[i]
		switch {
		case ch == '\'':
			i = skipQuoted(query, i, '\'')
		case ch == '-' && i+1 < len(query) && query[i+1] == '-':
			if j := strings.IndexByte(query[i:], '\n'); j >= 0 {
				i += j
			} else {
				i = len(query)
			}
		case ch == '/' && i+1 < len(query) && query[i+1] == '*':
			if j := strings.Index(query[i+2:], "*/"); j >= 0 {
				i += j + 4
			} else {
				i = len(query)
			}
		case ch == '$':
			i = skipDollarQuoted(query, i)
		case ch == '"' || isIdentStart(ch):
			var word string
			quoted := ch == '"'
			if quoted {
				end := skipQuoted(query, i, '"')
				word = query[i+1 : max(end-1, i+1)]
				i = end
			} else {
				j := i + 1
				for j < len(query) && isIdentPart(query[j]) {
					j++
				}
				word, i = query[i:j], j
			}
			// A qualified name: the part after the dot is the table.
			if state == sqlTarget || state == sqlTruncating {
				if next := skipSpace(query, i); next < len(query) && query[next] == '.' {
					i = next + 1
					continue
				}
			}
			switch state {
			case sqlTarget:
				if !quoted && strings.EqualFold(word, "only") {
					continue
				}
				switch {
				case isOneOf(word, identityTables):
					return writeOther
				case strings.EqualFold(word, tokenRowsTable) && (op == opUpdate || op == opDelete):
					kind = writeTokenRows
				case isOneOf(word, tokenTables):
					if op != opInsert {
						return writeOther
					}
					tokenInsert = true
				case op == opDelete && isOneOf(word, cascadeTables):
					return writeOther
				}
				state = sqlNone
				continue
			case sqlTruncating:
				if !quoted && (strings.EqualFold(word, "table") || strings.EqualFold(word, "only")) {
					continue
				}
				if isOneOf(word, identityTables) || isOneOf(word, tokenTables) || isOneOf(word, cascadeTables) {
					return writeOther
				}
				continue
			case sqlInsert:
				state = sqlNone
				if !quoted && strings.EqualFold(word, "into") {
					state = sqlTarget
					continue
				}
			case sqlDelete:
				state = sqlNone
				if !quoted && strings.EqualFold(word, "from") {
					state = sqlTarget
					continue
				}
			}
			if quoted {
				continue
			}
			switch {
			case strings.EqualFold(word, "update"):
				if tokenInsert {
					return writeOther
				}
				state, op = sqlTarget, opUpdate
			case strings.EqualFold(word, "insert"):
				state, op = sqlInsert, opInsert
			case strings.EqualFold(word, "merge"):
				state, op = sqlInsert, opMerge
			case strings.EqualFold(word, "delete"):
				state, op = sqlDelete, opDelete
			case strings.EqualFold(word, "truncate"):
				state = sqlTruncating
			}
		case ch == ';':
			state, tokenInsert = sqlNone, false
			i++
		default:
			i++
		}
	}
	return kind
}

// skipQuoted returns the index just past the quoted run starting at i, where
// a doubled quote is an escaped one.
func skipQuoted(s string, i int, quote byte) int {
	for j := i + 1; j < len(s); j++ {
		if s[j] == quote {
			if j+1 < len(s) && s[j+1] == quote {
				j++
				continue
			}
			return j + 1
		}
	}
	return len(s)
}

// skipDollarQuoted returns the index past a $tag$...$tag$ string at i, or
// past the $ alone when it does not open one (a positional parameter).
func skipDollarQuoted(s string, i int) int {
	j := i + 1
	for j < len(s) && isIdentPart(s[j]) && s[j] != '$' {
		j++
	}
	if j >= len(s) || s[j] != '$' || (j > i+1 && s[i+1] >= '0' && s[i+1] <= '9') {
		return i + 1
	}
	tag := s[i : j+1]
	if end := strings.Index(s[j+1:], tag); end >= 0 {
		return j + 1 + end + len(tag)
	}
	return len(s)
}

func skipSpace(s string, i int) int {
	for i < len(s) && (s[i] == ' ' || s[i] == '\t' || s[i] == '\n' || s[i] == '\r') {
		i++
	}
	return i
}

func isIdentStart(c byte) bool {
	return c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c >= 0x80
}

func isIdentPart(c byte) bool {
	return isIdentStart(c) || (c >= '0' && c <= '9') || c == '$'
}
