package api

import (
	"os"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/policy"
)

// The gate names the API documents come from comments and a struct tag that no
// compiler checks against policy.Gates, so a new gate would be accepted by the
// filter and missing from the published schema.
func TestBlockedArtifacts_DocumentedGatesMatchPolicyGates(t *testing.T) {
	field, ok := reflect.TypeFor[blockedArtifactResponse]().FieldByName("Gate")
	if !ok {
		t.Fatal("blockedArtifactResponse has no Gate field")
	}
	if got := strings.Split(field.Tag.Get("enums"), ","); !slices.Equal(got, policy.Gates) {
		t.Errorf("Gate's enums tag lists %v, policy.Gates is %v", got, policy.Gates)
	}

	src, err := os.ReadFile("blocked_artifacts.go")
	if err != nil {
		t.Fatal(err)
	}
	params := regexp.MustCompile(`@Param\s+gate\s.*Enums\(([^)]*)\)`).FindAllStringSubmatch(string(src), -1)
	if len(params) == 0 {
		t.Fatal("found no documented gate query parameter")
	}
	for _, p := range params {
		if got := strings.Split(p[1], ","); !slices.Equal(got, policy.Gates) {
			t.Errorf("a gate query parameter documents %v, policy.Gates is %v", got, policy.Gates)
		}
	}
}
