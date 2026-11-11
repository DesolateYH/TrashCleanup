<script setup lang="ts">
import { ref } from "vue";
import { RouterLink, useRoute } from "vue-router";
import {
  AppWindow, Copy, Database, FileSearch, FolderCog, Globe2, LayoutDashboard,
  Rocket, Settings, ShieldAlert, ShieldCheck, Sparkles, Trash2, Wrench,
} from "lucide-vue-next";
import { useAppStore } from "../stores/app";

const store = useAppStore();
const route = useRoute();
const elevateError = ref("");

const groups = [
  {
    title: "清理",
    items: [
      { label: "概览", to: "/", icon: LayoutDashboard, exact: true },
      { label: "系统垃圾", to: "/category/system", icon: Sparkles },
      { label: "浏览器缓存", to: "/category/browser", icon: Globe2 },
      { label: "应用缓存", to: "/category/app", icon: AppWindow },
    ],
  },
  {
    title: "系统",
    items: [
      { label: "系统维护", to: "/maintenance", icon: Wrench },
      { label: "启动项", to: "/startup", icon: Rocket },
      { label: "注册表", to: "/registry", icon: Database },
    ],
  },
  {
    title: "文件",
    items: [
      { label: "文件整理", to: "/file-organizer", icon: FolderCog },
      { label: "大文件", to: "/large-files", icon: FileSearch },
      { label: "重复文件", to: "/duplicates", icon: Copy },
    ],
  },
];

function isActive(to: string, exact = false) {
  return exact ? route.path === to : route.path.startsWith(to);
}

async function elevate() {
  elevateError.value = "";
  try {
    await store.elevate();
  } catch (error) {
    elevateError.value = String(error);
  }
}
</script>

<template>
  <aside class="sidebar">
    <div class="brand">
      <span class="brand-mark"><Trash2 :size="20" /></span>
      <span class="brand-text">
        <strong>TrashCleanup</strong>
        <small>Windows 清理与维护</small>
      </span>
    </div>

    <nav class="nav">
      <div v-for="group in groups" :key="group.title" class="nav-group">
        <p class="nav-title">{{ group.title }}</p>
        <RouterLink
          v-for="item in group.items"
          :key="item.to"
          :to="item.to"
          class="nav-item"
          :class="{ active: isActive(item.to, item.exact) }"
        >
          <component :is="item.icon" :size="17" />
          <span>{{ item.label }}</span>
        </RouterLink>
      </div>
    </nav>

    <div class="sidebar-footer">
      <RouterLink to="/settings" class="nav-item" :class="{ active: route.path === '/settings' }">
        <Settings :size="17" />
        <span>设置</span>
      </RouterLink>
      <div class="admin-badge" :class="{ elevated: store.admin }">
        <component :is="store.admin ? ShieldCheck : ShieldAlert" :size="16" />
        <span>{{ store.admin ? "管理员模式" : "普通权限" }}</span>
        <button v-if="!store.admin" class="btn small ghost" @click="elevate">提权</button>
      </div>
      <p v-if="elevateError" class="tiny muted">{{ elevateError }}</p>
    </div>
  </aside>
</template>
