//go:build enterprise && !saas

package main

import "github.com/kurra-dev/kurra/internal/api"

// buildEdition is the edition reported on the entitlements response.
const buildEdition = api.EditionEnterprise
