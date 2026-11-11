import { createRouter, createWebHashHistory } from "vue-router";
import OverviewView from "./views/OverviewView.vue";
import CategoryView from "./views/CategoryView.vue";
import LargeFilesView from "./views/LargeFilesView.vue";
import DuplicatesView from "./views/DuplicatesView.vue";
import SystemMaintenanceView from "./views/SystemMaintenanceView.vue";
import StartupView from "./views/StartupView.vue";
import RegistryView from "./views/RegistryView.vue";
import FileOrganizerView from "./views/FileOrganizerView.vue";
import SettingsView from "./views/SettingsView.vue";

export default createRouter({
  history: createWebHashHistory(),
  routes: [
    { path: "/", name: "overview", component: OverviewView },
    { path: "/category/:id", name: "category", component: CategoryView, props: true },
    { path: "/large-files", name: "large-files", component: LargeFilesView },
    { path: "/duplicates", name: "duplicates", component: DuplicatesView },
    { path: "/maintenance", name: "maintenance", component: SystemMaintenanceView },
    { path: "/startup", name: "startup", component: StartupView },
    { path: "/registry", name: "registry", component: RegistryView },
    { path: "/file-organizer", name: "file-organizer", component: FileOrganizerView },
    { path: "/settings", name: "settings", component: SettingsView },
  ],
});
