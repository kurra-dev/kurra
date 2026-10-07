package jobqueue

import (
	"context"
	"encoding/json"

	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"
)

// TenantMetadataKey is the job metadata key holding the tenant a job belongs
// to. Jobs without it are deployment-wide system jobs.
const TenantMetadataKey = "kurra_tenant_id"

// TenantScoped is implemented by job args that act on a single tenant.
type TenantScoped interface {
	JobTenantID() string
}

// tenantMiddleware stamps TenantMetadataKey on insert so jobs can be listed
// per organization without decoding every kind's args.
type tenantMiddleware struct {
	river.MiddlewareDefaults
}

var _ rivertype.JobInsertMiddleware = (*tenantMiddleware)(nil)

func (*tenantMiddleware) InsertMany(ctx context.Context, manyParams []*rivertype.JobInsertParams, doInner func(context.Context) ([]*rivertype.JobInsertResult, error)) ([]*rivertype.JobInsertResult, error) {
	for _, params := range manyParams {
		scoped, ok := params.Args.(TenantScoped)
		if !ok {
			continue
		}
		id := scoped.JobTenantID()
		if id == "" {
			continue
		}
		raw, err := json.Marshal(id)
		if err != nil {
			continue
		}
		params.Metadata = setMetadataKey(params.Metadata, TenantMetadataKey, raw)
	}
	return doInner(ctx)
}
