import { createRouter, createWebHistory } from 'vue-router'
import type { RouteRecordRaw } from 'vue-router'
import { useAuthStore } from '@/shared/auth'
import { message } from '@/shared/ui'
import AdminLayout from '@/shared/layouts/AdminLayout.vue'

const routes: RouteRecordRaw[] = [
  {
    path: '/admin/login',
    name: 'admin-login',
    component: () => import('./pages/Login.vue'),
    meta: { public: true, title: '登录' },
  },
  {
    path: '/admin',
    component: AdminLayout,
    children: [
      { path: '', name: 'admin-dashboard', component: () => import('./pages/Dashboard.vue'), meta: { title: '仪表盘' } },
      { path: 'servers', name: 'admin-servers', component: () => import('./pages/Servers.vue'), meta: { title: '服务器' } },
      { path: 'inbounds', name: 'admin-inbounds', component: () => import('./pages/Inbounds.vue'), meta: { title: '节点' } },
      {
        path: 'inbounds/:id',
        name: 'admin-inbound-detail',
        component: () => import('./pages/InboundDetail.vue'),
        meta: { title: '节点详情', menu: '/admin/inbounds' },
      },
      { path: 'categories', name: 'admin-categories', component: () => import('./pages/Categories.vue'), meta: { title: '节点分类' } },
      { path: 'templates', name: 'admin-templates', component: () => import('./pages/Templates.vue'), meta: { title: '模板' } },
      {
        path: 'templates/new',
        name: 'admin-template-new',
        component: () => import('./pages/TemplateEdit.vue'),
        meta: { title: '新建模板', menu: '/admin/templates' },
      },
      {
        path: 'templates/:id',
        name: 'admin-template-edit',
        component: () => import('./pages/TemplateEdit.vue'),
        meta: { title: '编辑模板', menu: '/admin/templates' },
      },
      { path: 'plans', name: 'admin-plans', component: () => import('./pages/Plans.vue'), meta: { title: '套餐' } },
      { path: 'users', name: 'admin-users', component: () => import('./pages/Users.vue'), meta: { title: '用户' } },
      {
        path: 'users/:id',
        name: 'admin-user-detail',
        component: () => import('./pages/UserDetail.vue'),
        meta: { title: '用户详情', menu: '/admin/users' },
      },
      { path: 'push-logs', name: 'admin-push-logs', component: () => import('./pages/PushLogs.vue'), meta: { title: '推送日志' } },
      { path: 'backups', name: 'admin-backups', component: () => import('./pages/Backups.vue'), meta: { title: '备份与 WebDAV' } },
      { path: 'settings', name: 'admin-settings', component: () => import('./pages/Settings.vue'), meta: { title: '设置' } },
    ],
  },
  { path: '/admin/:pathMatch(.*)*', redirect: '/admin' },
  { path: '/', redirect: '/admin' },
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
        if (auth.isAdmin) return '/admin'
      } catch {
        auth.logout()
      }
    }
    return true
  }
  if (!auth.token) {
    return { path: '/admin/login', query: { redirect: to.fullPath } }
  }
  if (!auth.user) {
    try {
      await auth.refreshMe()
    } catch {
      auth.logout()
      return { path: '/admin/login', query: { redirect: to.fullPath } }
    }
  }
  if (auth.user?.role !== 'admin') {
    message.warning('当前账号不是管理员，已跳转到用户中心')
    window.location.replace('/portal')
    return false
  }
  return true
})

export default router
