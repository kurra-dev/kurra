//go:build !enterprise

package main

import "github.com/kurra-dev/kurra/internal/registry"

// registerEnterpriseMigrations is a no-op in the OSS build — see the
// enterprise-tagged twin of this file.
func registerEnterpriseMigrations() {}

// registerEnterpriseFeatures is a no-op in the OSS build — see the
// enterprise-tagged twin of this file.
func registerEnterpriseFeatures(reg *registry.Manager) {}
