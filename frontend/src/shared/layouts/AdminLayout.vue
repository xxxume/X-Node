<script setup lang="ts">
import { computed, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useAuthStore } from '@/shared/auth'
import { dialog } from '@/shared/ui'

const route = useRoute()
const router = useRouter()
const auth = useAuthStore()
const collapsed = ref(false)

const menuOptions = [
  { label: '仪表盘', key: '/admin' },
  { label: '服务器', key: '/admin/servers' },
  { label: '节点', key: '/admin/inbounds' },
  { label: '节点分类', key: '/admin/categories' },
  { label: '模板', key: '/admin/templates' },
  { label: '套餐', key: '/admin/plans' },
  { label: '用户', key: '/admin/users' },
  { label: '推送日志', key: '/admin/push-logs' },
  { label: '备份与 WebDAV', key: '/admin/backups' },
  { label: '设置', key: '/admin/settings' },
]

const activeKey = computed(() => (route.meta.menu as string) || route.path)
const pageTitle = computed(() => (route.meta.title as string) || '管理后台')

const userMenu = [
  { label: '用户中心', key: 'portal' },
  { label: '退出登录', key: 'logout' },
]

function onMenu(key: string) {
  if (key !== route.path) router.push(key)
}

function onUserMenu(key: string) {
  if (key === 'portal') {
    window.location.href = '/portal'
    return
  }
  dialog.warning({
    title: '退出登录',
    content: '确认退出当前账号？',
    positiveText: '退出',
    negativeText: '取消',
    onPositiveClick: () => {
      auth.logout()
      router.replace('/admin/login')
    },
  })
}
</script>

<template>
  <n-layout has-sider class="app-shell">
    <n-layout-sider
      bordered
      collapse-mode="width"
      :collapsed-width="64"
      :width="220"
      show-trigger
      @collapse="collapsed = true"
      @expand="collapsed = false"
    >
      <div class="brand">
        X-Node
        <span v-if="!collapsed" class="brand-sub">管理台</span>
      </div>
      <n-menu
        :value="activeKey"
        :options="menuOptions"
        :collapsed="collapsed"
        :collapsed-width="64"
        :collapsed-icon-size="18"
        @update:value="onMenu"
      />
    </n-layout-sider>
    <n-layout>
      <n-layout-header bordered class="topbar">
        <div class="topbar-title">{{ pageTitle }}</div>
        <div class="topbar-right">
          <n-tag size="small" type="success" :bordered="false">管理员</n-tag>
          <n-dropdown :options="userMenu" trigger="click" @select="onUserMenu">
            <n-button text>{{ auth.user?.username || '账号' }}</n-button>
          </n-dropdown>
        </div>
      </n-layout-header>
      <n-layout-content class="content">
        <router-view />
      </n-layout-content>
    </n-layout>
  </n-layout>
</template>
