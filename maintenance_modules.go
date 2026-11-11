package main

import (
	"trashcleanup/internal/maintenance"
	"trashcleanup/internal/maintenance/modules/brokenshortcuts"
	"trashcleanup/internal/maintenance/modules/componentstore"
	"trashcleanup/internal/maintenance/modules/deliveryoptimization"
	"trashcleanup/internal/maintenance/modules/emptyfolders"
	"trashcleanup/internal/maintenance/modules/fontcache"
	"trashcleanup/internal/maintenance/modules/hibernation"
	"trashcleanup/internal/maintenance/modules/oldinstallers"
	"trashcleanup/internal/maintenance/modules/registryresidue"
	"trashcleanup/internal/maintenance/modules/restorepoints"
	"trashcleanup/internal/maintenance/modules/startup"
	"trashcleanup/internal/maintenance/modules/storecache"
	"trashcleanup/internal/maintenance/modules/upgradeleftovers"
	"trashcleanup/internal/maintenance/modules/windowsold"
)

// registerMaintenanceModules returns the maintenance modules enabled in this
// build. Later tasks append their modules here; order is preserved by the
// registry and is the order used for quick scans.
func registerMaintenanceModules(env *maintenance.Env) []maintenance.Module {
	return []maintenance.Module{
		deliveryoptimization.New(),
		storecache.New(),
		fontcache.New(),
		windowsold.New(),
		upgradeleftovers.New(),
		hibernation.New(),
		restorepoints.New(),
		componentstore.New(),
		startup.New(),
		registryresidue.New(),
		emptyfolders.New(),
		brokenshortcuts.New(),
		oldinstallers.New(),
	}
}
