<script setup lang="ts">
import { computed, h, onBeforeUnmount, onMounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import { NButton } from 'naive-ui'
import { api } from '@/shared/api'
import { message, showError } from '@/shared/ui'
import { fmtBytes, fmtPercent, fmtTime } from '@/shared/format'
import PageHeader from '@/shared/components/PageHeader.vue'
import StatusTag from '@/shared/components/StatusTag.vue'
import type { DashboardSummary, QueueItem, Server, TrafficPoint, UserPlan } from '@/shared/types'

const router = useRouter()
const loading = ref(false)
const summary = ref<DashboardSummary | null>(null)
const traffic = ref<TrafficPoint[]>([])
const expiring = ref<UserPlan[]>([])
const syncServers = ref<Server[]>([])
const queue = ref<QueueItem[]>([])
const syncingId = ref(0)

const trafficMax = computed(() => Math.max(1, ...traffic.value.map((p) => p.total_bytes)))

const stats = computed(() => {
  const s = summary.value
  if (!s) return []
  return [
    { label: '机器在线', value: `${s.servers_online} / ${s.servers_total}`, sub: `离线 ${s.servers_offline} 台` },
    { label: '待同步机器', value: String(s.pending_sync), sub: `同步失败 ${s.failed_sync} 台` },
    { label: '24h 推送失败', value: String(s.push_failures_24h), sub: '可在推送日志重试' },
    { label: '用户数', value: String(s.users), sub: `生效套餐 ${s.active_plans}` },
    { label: '7 天内到期', value: String(s.expiring_7d), sub: '请及时续费' },
    { label: '今日流量', value: fmtBytes(s.today_traffic?.total_bytes || 0), sub: `上行 ${fmtBytes(s.today_traffic?.uplink_bytes || 0)}` },
    { label: '节点数', value: String(s.inbounds), sub: `凭据 ${s.clients} 个` },
    { label: '模板数', value: String(s.templates), sub: '含内置模板' },
  ]
})

let timer: number | undefined

async function loadAll(silent = false) {
  if (!silent) loading.value = true
  try {
    const [s, t, e, sync] = await Promise.all([
      api.get<DashboardSummary>('/api/v1/admin/dashboard/summary'),
      api.get<{ items: TrafficPoint[] }>('/api/v1/admin/dashboard/traffic', { days: 7 }),
      api.get<{ items: UserPlan[] }>('/api/v1/admin/dashboard/expiring', { days: 7 }),
      api.get<{ servers: Server[]; queue: QueueItem[] }>('/api/v1/admin/dashboard/sync'),
    ])
    summary.value = s
    traffic.value = t.items || []
    expiring.value = e.items || []
    syncServers.value = sync.servers || []
    queue.value = sync.queue || []
  } catch (err) {
    if (!silent) showError(err)
  } finally {
    loading.value = false
  }
}

async function syncServer(id: number) {
  syncingId.value = id
  try {
    const res = await api.post<{ ok: boolean; message: string; skipped: boolean }>(`/api/v1/admin/servers/${id}/sync`)
    if (res.skipped) message.info(res.message)
    else if (res.ok) message.success(res.message || '推送成功')
    else message.warning(res.message || '推送未成功')
    await loadAll(true)
  } catch (err) {
    showError(err)
  } finally {
    syncingId.value = 0
  }
}

function onVisibility() {
  if (document.visibilityState === 'visible') loadAll(true)
}

onMounted(() => {
  loadAll()
  timer = window.setInterval(() => {
    if (document.visibilityState === 'visible') loadAll(true)
  }, 15000)
  document.addEventListener('visibilitychange', onVisibility)
})

onBeforeUnmount(() => {
  if (timer) window.clearInterval(timer)
  document.removeEventListener('visibilitychange', onVisibility)
})

const expiringColumns = [
  { title: '用户', key: 'username', width: 140 },
  { title: '套餐', key: 'plan_name', width: 160 },
  {
    title: '已用 / 总量',
    key: 'traffic',
    width: 220,
    render: (row: UserPlan) =>
      `${fmtBytes(row.traffic_used_bytes)} / ${fmtBytes(row.traffic_limit_bytes)}（${fmtPercent(
        row.traffic_used_bytes,
        row.traffic_limit_bytes,
      )}%）`,
  },
  { title: '到期时间', key: 'expires_at', width: 160, render: (row: UserPlan) => fmtTime(row.expires_at) },
  {
    title: '操作',
    key: 'actions',
    width: 100,
    render: (row: UserPlan) =>
      h(NButton, { text: true, type: 'primary', onClick: () => router.push(`/admin/users/${row.user_id}`) }, { default: () => '查看用户' }),
  },
]

const syncColumns = computed(() => [
  { title: '机器', key: 'name', width: 160 },
  { title: '同步状态', key: 'sync_state', width: 120, render: (row: Server) => h(StatusTag, { status: row.sync_state }) },
  { title: '最近错误', key: 'last_error', render: (row: Server) => row.last_error || '-' },
  { title: '最近心跳', key: 'last_seen_at', width: 160, render: (row: Server) => fmtTime(row.last_seen_at) },
  {
    title: '操作',
    key: 'actions',
    width: 100,
    render: (row: Server) =>
      h(
        NButton,
        { text: true, type: 'primary', loading: syncingId.value === row.id, onClick: () => syncServer(row.id) },
        { default: () => '立即同步' },
      ),
  },
])
</script>

<template>
  <div>
    <PageHeader title="仪表盘" description="机器在线状态、待同步告警与流量概览，每 15 秒自动刷新。">
      <template #actions>
        <n-button :loading="loading" @click="loadAll()">刷新</n-button>
        <n-button type="primary" @click="router.push('/admin/servers')">管理服务器</n-button>
      </template>
    </PageHeader>

    <n-spin :show="loading">
      <div class="stat-grid" style="margin-bottom: 16px">
        <n-card v-for="item in stats" :key="item.label" class="stat-card" size="small" :bordered="false">
          <div class="stat-label">{{ item.label }}</div>
          <div class="stat-value">{{ item.value }}</div>
          <div class="stat-sub">{{ item.sub }}</div>
        </n-card>
      </div>

      <n-card title="近 7 天流量" size="small" class="section-card" :bordered="false">
        <div v-if="traffic.length === 0" class="muted">暂无流量数据</div>
        <div v-for="point in traffic" :key="point.day" class="bar-row">
          <div class="bar-day">{{ point.day }}</div>
          <div class="bar-track">
            <div class="bar-fill" :style="{ width: `${Math.max(2, (point.total_bytes / trafficMax) * 100)}%` }" />
          </div>
          <div class="bar-value">{{ fmtBytes(point.total_bytes) }}</div>
        </div>
      </n-card>

      <n-card title="7 天内到期" size="small" class="section-card" :bordered="false">
        <n-data-table
          :columns="expiringColumns"
          :data="expiring"
          :bordered="false"
          size="small"
          :row-key="(row: UserPlan) => row.id"
          :pagination="{ pageSize: 10 }"
        >
          <template #empty>
            <div class="muted">暂无即将到期的套餐</div>
          </template>
        </n-data-table>
      </n-card>

      <n-card title="待同步 / 失败机器" size="small" :bordered="false">
        <n-alert v-if="queue.length > 0" type="warning" :bordered="false" style="margin-bottom: 12px">
          同步队列中有 {{ queue.length }} 台机器等待重试，最近错误：{{ queue[0].last_error || '无' }}
        </n-alert>
        <n-data-table
          :columns="syncColumns"
          :data="syncServers"
          :bordered="false"
          size="small"
          :row-key="(row: Server) => row.id"
          :pagination="{ pageSize: 10 }"
        >
          <template #empty>
            <div class="muted">所有机器均已同步</div>
          </template>
        </n-data-table>
      </n-card>
    </n-spin>
  </div>
</template>
