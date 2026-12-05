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
  { label: '概览', key: '/portal' },
  { label: '我的节点', key: '/portal/nodes' },
  { label: '订阅访问记录', key: '/portal/logs' },
  { label: '个人信息', key: '/portal/profile' },
]

const activeKey = computed(() => route.path)
const pageTitle = computed(() => (route.meta.title as string) || '用户中心')

const userMenu = computed(() => {
  const items = [{ label: '退出登录', key: 'logout' }]
  if (auth.user?.role === 'admin') items.unshift({ label: '管理后台', key: 'admin' })
  return items
})

function onMenu(key: string) {
  if (key !== route.path) router.push(key)
}

function onUserMenu(key: string) {
  if (key === 'admin') {
    window.location.href = '/admin'
    return
  }
  dialog.warning({
    title: '退出登录',
    content: '确认退出当前账号？',
    positiveText: '退出',
    negativeText: '取消',
    onPositiveClick: () => {
      auth.logout()
      router.replace('/portal/login')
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
        <span v-if="!collapsed" class="brand-sub">用户中心</span>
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
