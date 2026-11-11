package main

import "trashcleanup/internal/maintenance"

// registerMaintenanceModules returns the maintenance modules enabled in this
// build. Later tasks append their modules here; order is preserved by the
// registry and is the order used for quick scans.
func registerMaintenanceModules(env *maintenance.Env) []maintenance.Module {
	return []maintenance.Module{}
}
