// Package planlimit enforces numeric ceilings (tenants, mirrors, seats,
// bounded lists) atomically. A ceiling is only sound if the count and the
// write share one transaction that holds the (resource, scope) lock, so every
// writer that can raise count(resource, scope) goes through Insert, or takes
// Lock and calls Check itself before writing.
//
// The count must be re-read after the lock is held, under READ COMMITTED
// (every statement sees what the previous lock holder committed). Callers
// must not compose Insert into a REPEATABLE READ or SERIALIZABLE transaction.
package planlimit

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/uptrace/bun"
	"github.com/uptrace/bun/driver/pgdriver"
)

var (
	mu         sync.Mutex
	registered = map[string]struct{}{}
)

// lockTimeout bounds how long Lock waits for a contended (resource, scope).
var lockTimeout = "5s"

// Resource names one limited thing. Its name is part of the lock key, so it
// is unique and stable across releases.
type Resource struct{ name string }

// New registers a resource. It panics on an empty, malformed or duplicate
// name so two limits can never share a lock key by accident.
func New(name string) Resource {
	if name == "" || strings.ContainsAny(name, ":.") {
		panic(fmt.Sprintf("planlimit: invalid resource name %q", name))
	}
	mu.Lock()
	defer mu.Unlock()
	if _, dup := registered[name]; dup {
		panic("planlimit: duplicate resource " + name)
	}
	registered[name] = struct{}{}
	return Resource{name: name}
}

func (r Resource) String() string { return r.name }

// Declaration order is the lock order for a transaction that needs several.
var (
	DeploymentTenants = New("deployment_tenants") // scope: DeploymentScope
	Tenants           = New("tenants")            // scope: organization id
	Mirrors           = New("mirrors")            // scope: tenant id
	HostedRegistries  = New("hosted_registries")  // scope: tenant id
	RegistryHostnames = New("registry_hostnames") // scope: registry id
	Members           = New("members")            // scope: organization id
)

// DeploymentScope is the one scope of a deployment-wide resource.
const DeploymentScope = "deployment"

// Error reports a claim that does not fit.
type Error struct {
	Resource Resource
	Limit    int // the ceiling
	Used     int // the count before the claim
}

func (e *Error) Error() string {
	return fmt.Sprintf("planlimit: %s limit reached (%d of %d)", e.Resource, e.Used, e.Limit)
}

// ErrBusy is returned when the lock was not granted in time.
var ErrBusy = errors.New("planlimit: busy, retry")

// Claim asks to add Adding rows (default 1) to Resource within Scope under
// Limit (<= 0 means unlimited).
type Claim struct {
	Resource Resource
	Scope    string
	Limit    int
	Adding   int
}

// CountFunc counts the rows the ceiling applies to, on the transaction handle.
type CountFunc func(ctx context.Context, q bun.IDB) (int, error)

// Key is the advisory lock key text for a resource and scope.
func Key(r Resource, scope string) string {
	return "kurra." + r.name + ":" + scope
}

// Lock blocks until tx holds the (resource, scope) lock; it is released when
// tx ends. An empty scope is an error: it would serialise every scope. Scope
// ids are case-folded so one id never yields two keys. A wait longer than the
// lock timeout returns ErrBusy.
func Lock(ctx context.Context, tx bun.IDB, r Resource, scope string) error {
	if r.name == "" || scope == "" {
		return errors.New("planlimit: lock needs a resource and a scope")
	}
	if _, err := tx.NewRaw("SELECT set_config('lock_timeout', ?, true)", lockTimeout).Exec(ctx); err != nil {
		return err
	}
	_, err := tx.NewRaw("SELECT pg_advisory_xact_lock(hashtextextended(?, 0))", Key(r, strings.ToLower(scope))).Exec(ctx)
	var pgErr pgdriver.Error
	if errors.As(err, &pgErr) && pgErr.Field('C') == "55P03" {
		return ErrBusy
	}
	return err
}

// Check returns *Error when used+adding would pass the limit. Call it only
// while holding the lock.
func Check(ctx context.Context, q bun.IDB, c Claim, count CountFunc) error {
	if c.Limit <= 0 {
		return nil
	}
	adding := c.Adding
	if adding <= 0 {
		adding = 1
	}
	used, err := count(ctx, q)
	if err != nil {
		return err
	}
	if used+adding > c.Limit {
		return &Error{Resource: c.Resource, Limit: c.Limit, Used: used}
	}
	return nil
}

// Insert runs do in a READ COMMITTED transaction after taking the lock and
// checking the claim. do must use only the transaction handle it is given.
func Insert(ctx context.Context, db bun.IDB, c Claim, count CountFunc, do func(ctx context.Context, tx bun.Tx) error) error {
	return db.RunInTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted}, func(ctx context.Context, tx bun.Tx) error {
		if err := Lock(ctx, tx, c.Resource, c.Scope); err != nil {
			return err
		}
		if err := Check(ctx, tx, c, count); err != nil {
			return err
		}
		return do(ctx, tx)
	})
}

// Counted is a claim with the count its ceiling applies to.
type Counted struct {
	Claim Claim
	Count CountFunc
}

// InsertAll is Insert for a write that must fit several ceilings at once.
// claims are locked in the order given, which must be the resources'
// declaration order, then all checked before do runs.
func InsertAll(ctx context.Context, db bun.IDB, claims []Counted, do func(ctx context.Context, tx bun.Tx) error) error {
	return db.RunInTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted}, func(ctx context.Context, tx bun.Tx) error {
		for _, c := range claims {
			if err := Lock(ctx, tx, c.Claim.Resource, c.Claim.Scope); err != nil {
				return err
			}
		}
		for _, c := range claims {
			if err := Check(ctx, tx, c.Claim, c.Count); err != nil {
				return err
			}
		}
		return do(ctx, tx)
	})
}
