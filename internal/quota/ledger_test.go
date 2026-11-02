package quota_test

import (
	"testing"

	"github.com/kurra-dev/kurra/internal/quota"
	"github.com/kurra-dev/kurra/internal/quota/quotatest"
)

func TestMemStore_Ledger(t *testing.T) {
	quotatest.Ledger(t, func(*testing.T) quota.Ledger { return quota.NewMemStore() })
}
