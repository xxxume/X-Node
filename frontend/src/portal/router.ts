import { createRouter, createWebHistory } from 'vue-router'
import type { RouteRecordRaw } from 'vue-router'
import { useAuthStore } from '@/shared/auth'
import PortalLayout from '@/shared/layouts/PortalLayout.vue'

const routes: RouteRecordRaw[] = [
  {
    path: '/portal/login',
    name: 'portal-login',
    component: () => import('./pages/Login.vue'),
    meta: { public: true, title: '登录' },
  },
  {
    path: '/portal',
    component: PortalLayout,
    children: [
      { path: '', name: 'portal-overview', component: () => import('./pages/Overview.vue'), meta: { title: '概览' } },
      { path: 'nodes', name: 'portal-nodes', component: () => import('./pages/Nodes.vue'), meta: { title: '我的节点' } },
      { path: 'logs', name: 'portal-logs', component: () => import('./pages/Logs.vue'), meta: { title: '订阅访问记录' } },
      { path: 'profile', name: 'portal-profile', component: () => import('./pages/Profile.vue'), meta: { title: '个人信息' } },
    ],
  },
  { path: '/portal/:pathMatch(.*)*', redirect: '/portal' },
  { path: '/', redirect: '/portal' },
]

const router = createRouter({
  history: createWebHistory(),
  routes,
})

router.beforeEach(async (to) => {
  const auth = useAuthStore()
  if (to.meta.public) {
    if (auth.token) {
      try {
        if (!auth.user) await auth.refreshMe()
        return '/portal'
      } catch {
        auth.logout()
      }
    }
    return true
  }
  if (!auth.token) {
    return { path: '/portal/login', query: { redirect: to.fullPath } }
  }
  if (!auth.user) {
    try {
      await auth.refreshMe()
    } catch {
      auth.logout()
      return { path: '/portal/login', query: { redirect: to.fullPath } }
    }
  }
  return true
})

export default router
