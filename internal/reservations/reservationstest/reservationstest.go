// Package reservationstest has in-memory implementations of the reservation,
// ever-hosted and override stores, for tests of code that reads them.
package reservationstest

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"sync"
	"time"

	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/reservations"
)

// Reservations is an in-memory reservations.Store. Every tenant of it
// belongs to one organisation, so overlap is checked across all rows.
type Reservations struct {
	// Regs resolves the registry a reservation is added to.
	Regs registries.Store

	mu     sync.Mutex
	rows   []reservations.Reservation
	nextID int
}

func (f *Reservations) Add(ctx context.Context, tenantID, registryID, pattern, createdBy string) (reservations.Reservation, error) {
	return f.add(ctx, tenantID, registryID, pattern, createdBy, false)
}

func (f *Reservations) AddForTenant(ctx context.Context, tenantID, registryID, pattern, createdBy string) (reservations.Reservation, error) {
	return f.add(ctx, tenantID, registryID, pattern, createdBy, true)
}

func (f *Reservations) add(ctx context.Context, tenantID, registryID, pattern, createdBy string, tenantOnly bool) (reservations.Reservation, error) {
	reg, err := f.Regs.GetAny(ctx, tenantID, registryID)
	if err != nil {
		return reservations.Reservation{}, reservations.ErrNotFound
	}
	if reg.Kind != registries.KindHosted {
		return reservations.Reservation{}, reservations.ErrNotHosted
	}
	normalized, err := reservations.NormalizePattern(reg.Ecosystem, pattern)
	if err != nil {
		return reservations.Reservation{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, e := range f.rows {
		if e.TenantOnly && e.TenantID != tenantID {
			continue
		}
		if e.Ecosystem == reg.Ecosystem && reservations.Overlaps(reg.Ecosystem, normalized, e.NormalizedPattern) {
			return reservations.Reservation{}, &reservations.ConflictError{With: e}
		}
	}
	f.nextID++
	r := reservations.Reservation{
		ID: fmt.Sprintf("res-%d", f.nextID), RegistryID: registryID, TenantID: tenantID, OrganizationID: "org-1",
		Ecosystem: reg.Ecosystem, Pattern: pattern, NormalizedPattern: normalized, CreatedBy: createdBy, CreatedAt: time.Now(),
		TenantOnly: tenantOnly,
	}
	f.rows = append(f.rows, r)
	return r, nil
}

func (f *Reservations) List(_ context.Context, tenantID, registryID string) ([]reservations.Reservation, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := []reservations.Reservation{}
	for _, r := range f.rows {
		if r.TenantID == tenantID && r.RegistryID == registryID {
			out = append(out, r)
		}
	}
	return out, nil
}

func (f *Reservations) Remove(_ context.Context, tenantID, registryID, id string) (reservations.Reservation, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i, r := range f.rows {
		if r.ID == id && r.TenantID == tenantID && r.RegistryID == registryID {
			f.rows = append(f.rows[:i], f.rows[i+1:]...)
			return r, nil
		}
	}
	return reservations.Reservation{}, reservations.ErrNotFound
}

func (f *Reservations) ListForOrgOf(_ context.Context, tenantID string, ecosystem ecosystem.Ecosystem) ([]reservations.Reservation, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []reservations.Reservation
	for _, r := range f.rows {
		if r.Ecosystem == ecosystem && (!r.TenantOnly || r.TenantID == tenantID) {
			out = append(out, r)
		}
	}
	return out, nil
}

var _ reservations.Store = (*Reservations)(nil)

// EverHosted is an in-memory reservations.EverHostedStore that can fail its
// next RecordPublish calls.
type EverHosted struct {
	mu   sync.Mutex
	rows map[[3]string]reservations.EverHosted
	// Fail is how many of the next RecordPublish calls fail.
	Fail int
	// Calls counts the RecordPublish calls; Created those that created a
	// record.
	Calls, Created int
}

func (f *EverHosted) RecordPublish(_ context.Context, tenantID string, ecosystem ecosystem.Ecosystem, name, registryID string) (reservations.EverHosted, bool, error) {
	key, err := reservations.NameKey(ecosystem, name)
	if err != nil {
		return reservations.EverHosted{}, false, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Calls++
	if f.Fail > 0 {
		f.Fail--
		return reservations.EverHosted{}, false, errors.New("database unavailable")
	}
	if f.rows == nil {
		f.rows = map[[3]string]reservations.EverHosted{}
	}
	k := [3]string{tenantID, string(ecosystem), key}
	if rec, ok := f.rows[k]; ok {
		return rec, false, nil
	}
	rec := reservations.EverHosted{TenantID: tenantID, Ecosystem: ecosystem, Name: key, FirstRegistryID: registryID, FirstPublishedAt: time.Now()}
	f.rows[k] = rec
	f.Created++
	return rec, true, nil
}

func (f *EverHosted) Has(_ context.Context, tenantID string, ecosystem ecosystem.Ecosystem, name string) (bool, error) {
	key, err := reservations.NameKey(ecosystem, name)
	if err != nil {
		return false, nil
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	_, ok := f.rows[[3]string{tenantID, string(ecosystem), key}]
	return ok, nil
}

func (f *EverHosted) List(_ context.Context, tenantID string, _ reservations.EverHostedFilter) (reservations.EverHostedPage, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var recs []reservations.EverHosted
	for _, r := range f.rows {
		if r.TenantID == tenantID {
			recs = append(recs, r)
		}
	}
	sort.Slice(recs, func(i, j int) bool { return recs[i].Name < recs[j].Name })
	return reservations.EverHostedPage{Records: recs}, nil
}

func (f *EverHosted) Remove(_ context.Context, tenantID string, ecosystem ecosystem.Ecosystem, name string) (reservations.EverHosted, error) {
	key, err := reservations.NameKey(ecosystem, name)
	if err != nil {
		return reservations.EverHosted{}, reservations.ErrNotFound
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	k := [3]string{tenantID, string(ecosystem), key}
	rec, ok := f.rows[k]
	if !ok {
		return reservations.EverHosted{}, reservations.ErrNotFound
	}
	delete(f.rows, k)
	return rec, nil
}

var _ reservations.EverHostedStore = (*EverHosted)(nil)

// Overrides is an in-memory reservations.OverrideStore.
type Overrides struct {
	mu   sync.Mutex
	rows map[[3]string]reservations.Override
}

func (f *Overrides) Set(_ context.Context, tenantID string, ecosystem ecosystem.Ecosystem, name, by string) (reservations.Override, error) {
	key, err := reservations.NameKey(ecosystem, name)
	if err != nil {
		return reservations.Override{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.rows == nil {
		f.rows = map[[3]string]reservations.Override{}
	}
	k := [3]string{tenantID, string(ecosystem), key}
	if o, ok := f.rows[k]; ok {
		return o, nil
	}
	o := reservations.Override{TenantID: tenantID, Ecosystem: ecosystem, Name: key, OverrideBy: by, OverrideAt: time.Now()}
	f.rows[k] = o
	return o, nil
}

func (f *Overrides) Get(_ context.Context, tenantID string, ecosystem ecosystem.Ecosystem, name string) (reservations.Override, bool, error) {
	key, err := reservations.NameKey(ecosystem, name)
	if err != nil {
		return reservations.Override{}, false, nil
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	o, ok := f.rows[[3]string{tenantID, string(ecosystem), key}]
	return o, ok, nil
}

func (f *Overrides) Remove(_ context.Context, tenantID string, ecosystem ecosystem.Ecosystem, name string) (reservations.Override, error) {
	key, _ := reservations.NameKey(ecosystem, name)
	f.mu.Lock()
	defer f.mu.Unlock()
	k := [3]string{tenantID, string(ecosystem), key}
	o, ok := f.rows[k]
	if !ok {
		return reservations.Override{}, reservations.ErrNotFound
	}
	delete(f.rows, k)
	return o, nil
}

func (f *Overrides) List(_ context.Context, tenantID string, ecosystem ecosystem.Ecosystem) ([]reservations.Override, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []reservations.Override
	for _, o := range f.rows {
		if o.TenantID == tenantID && (ecosystem == "" || o.Ecosystem == ecosystem) {
			out = append(out, o)
		}
	}
	return out, nil
}

var _ reservations.OverrideStore = (*Overrides)(nil)
