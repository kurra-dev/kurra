package api

import (
	"net/http"
	"sort"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/kurra-dev/kurra/internal/ecosystem"
	"github.com/kurra-dev/kurra/internal/registries"
	"github.com/kurra-dev/kurra/internal/signingkeys"
)

// tenantKeyPageSize is the page size the tenant-wide key list reads registries
// with, the most List returns.
const tenantKeyPageSize = 200

// tenantSigningKeyRegistry is one registry a key is registered on.
type tenantSigningKeyRegistry struct {
	RegistryID  string              `json:"registry_id"`
	Kind        registries.Kind     `json:"kind"`
	Ecosystem   ecosystem.Ecosystem `json:"ecosystem" swaggertype:"string"`
	Slug        string              `json:"slug"`
	DisplayName string              `json:"display_name"`
	// KeyID is the id of the key's row on this registry, the one to revoke there.
	KeyID   string    `json:"key_id"`
	Label   string    `json:"label"`
	AddedAt time.Time `json:"added_at"`
	// RevokedAt is set when the key was revoked on this registry only.
	RevokedAt *time.Time `json:"revoked_at" extensions:"x-nullable"`
} //@name TenantSigningKeyRegistry

// tenantSigningKey is one public key as the tenant holds it: the same
// fingerprint registered on several registries is one entry.
type tenantSigningKey struct {
	Fingerprint  string     `json:"fingerprint"`
	KeyID        string     `json:"key_id"`
	KeyType      string     `json:"key_type"`
	Algorithm    string     `json:"algorithm"`
	Bits         int        `json:"bits"`
	ExpiresAtKey *time.Time `json:"expires_at_key" extensions:"x-nullable"`
	// Registries lists where the key is registered, revoked rows included,
	// ordered by registry name.
	Registries []tenantSigningKeyRegistry `json:"registries"`
} //@name TenantSigningKey

// groupTenantSigningKeys folds the rows of every registry into one entry per
// key. A key is the same key when its type and fingerprint match; entries are
// ordered by the first label they carry, then fingerprint, and each entry's
// registries by display name.
func groupTenantSigningKeys(regs map[string]registries.Registry, rows []signingkeys.Key) []tenantSigningKey {
	type id struct{ keyType, fingerprint string }
	byKey := map[id]*tenantSigningKey{}
	var order []id
	for _, k := range rows {
		reg, ok := regs[k.RegistryID]
		if !ok {
			continue
		}
		keyType := k.KeyType
		if keyType == "" {
			keyType = signingkeys.KeyTypeOpenPGP
		}
		key := id{keyType, k.Fingerprint}
		entry, seen := byKey[key]
		if !seen {
			entry = &tenantSigningKey{
				Fingerprint: k.Fingerprint, KeyID: k.KeyID, KeyType: keyType,
				Algorithm: k.Algorithm, Bits: k.Bits, ExpiresAtKey: k.ExpiresAtKey,
				Registries: []tenantSigningKeyRegistry{},
			}
			byKey[key] = entry
			order = append(order, key)
		}
		entry.Registries = append(entry.Registries, tenantSigningKeyRegistry{
			RegistryID: reg.ID, Kind: reg.Kind, Ecosystem: reg.Ecosystem, Slug: reg.Slug, DisplayName: reg.DisplayName,
			KeyID: k.ID, Label: k.Label, AddedAt: k.AddedAt, RevokedAt: k.RevokedAt,
		})
	}
	out := make([]tenantSigningKey, 0, len(order))
	for _, key := range order {
		entry := byKey[key]
		sort.SliceStable(entry.Registries, func(i, j int) bool {
			a, b := entry.Registries[i], entry.Registries[j]
			if a.DisplayName != b.DisplayName {
				return a.DisplayName < b.DisplayName
			}
			return a.RegistryID < b.RegistryID
		})
		out = append(out, *entry)
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := firstLabel(out[i]), firstLabel(out[j])
		if a != b {
			return a < b
		}
		return out[i].Fingerprint < out[j].Fingerprint
	})
	return out
}

func firstLabel(k tenantSigningKey) string {
	for _, r := range k.Registries {
		if r.Label != "" {
			return r.Label
		}
	}
	return ""
}

// listTenantSigningKeysHandler lists every signing key the tenant has registered, one entry per key.
//
// @Summary		List a tenant's signing keys
// @Description	Requires the `registries:admin` permission on `tenant_id`. Each entry is one public key
// @Description	(a key type and fingerprint) with every active registry it is registered on, so a key reused
// @Description	across registries is listed once. Revoked registrations stay listed with `revoked_at` set,
// @Description	and the key of a removed registry is left out. Revoke a key on a registry with the registry's
// @Description	signing-key revoke endpoint, using that registry's `key_id`.
// @Tags			registries
// @Produce		json
// @Security		BearerAuth
// @Param			tenant_id	path	string	true	"Tenant ID"
// @Success		200	{object}	object{data=[]tenantSigningKey}
// @Failure		403	{object}	ErrorEnvelope	"forbidden: tenant mismatch or insufficient permission"
// @Failure		500	{object}	ErrorEnvelope	"internal_error"
// @Router			/api/v1/tenants/{tenant_id}/signing-keys [get]
func listTenantSigningKeysHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenantID := c.Param("tenant_id")
		if !SameAdminTenant(c, tenantID) {
			return
		}
		ctx := c.Request.Context()
		regs := map[string]registries.Registry{}
		var rows []signingkeys.Key
		filter := registries.ListFilter{State: registries.StateActive, Limit: tenantKeyPageSize}
		for {
			page, err := deps.Registries.List(ctx, tenantID, filter)
			if err != nil {
				WriteInternalError(c, err, "list registries")
				return
			}
			for _, reg := range page.Records {
				if !signingKeysApply(reg) {
					continue
				}
				keys, err := deps.SigningKeys.List(ctx, tenantID, reg.ID)
				if err != nil {
					writeSigningKeyError(c, err, "list signing keys")
					return
				}
				regs[reg.ID] = reg
				rows = append(rows, keys...)
			}
			if !page.HasMore {
				break
			}
			filter.Cursor = page.NextCursor
		}
		c.JSON(http.StatusOK, gin.H{"data": groupTenantSigningKeys(regs, rows)})
	}
}
