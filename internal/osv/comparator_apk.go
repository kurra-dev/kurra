package osv

import (
	"fmt"

	"github.com/kurra-dev/kurra/internal/apkversion"
)

// apkComparator orders Alpine package versions as apk does (1.2.3_rc1-r4).
type apkComparator struct{}

func (apkComparator) Compare(a, b string) (int, error) {
	for _, v := range []string{a, b} {
		if !apkversion.Valid(v) {
			return 0, fmt.Errorf("osv: malformed apk version %q", v)
		}
	}
	return apkversion.Compare(a, b), nil
}
