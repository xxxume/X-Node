<script setup lang="ts">
import { computed, h, onMounted, reactive, ref } from 'vue'
import { NButton } from 'naive-ui'
import { api } from '@/shared/api'
import { message, showError } from '@/shared/ui'
import { fmtDuration, fmtTime } from '@/shared/format'
import PageHeader from '@/shared/components/PageHeader.vue'
import StatusTag from '@/shared/components/StatusTag.vue'
import type { Paged, PushLog, Server } from '@/shared/types'

const loading = ref(false)
const rows = ref<PushLog[]>([])
const total = ref(0)
const page = ref(1)
const pageSize = ref(20)
const filters = reactive({ server_id: null as number | null, result: '' })
const servers = ref<Server[]>([])
const busyId = ref(0)

const detailShow = ref(false)
const detailLoading = ref(false)
const detail = ref<PushLog | null>(null)

async function load() {
  loading.value = true
  try {
    const data = await api.get<Paged<PushLog>>('/api/v1/admin/push-logs', {
      server_id: filters.server_id || undefined,
      result: filters.result,
      page: page.value,
      page_size: pageSize.value,
    })
    rows.value = data.items || []
    total.value = data.total || 0
  } catch (err) {
    showError(err)
  } finally {
    loading.value = false
  }
}

async function loadServers() {
  try {
    const data = await api.get<Paged<Server>>('/api/v1/admin/servers', { page: 1, page_size: 200 })
    servers.value = data.items || []
  } catch (err) {
    showError(err)
  }
}

async function openDetail(row: PushLog) {
  detailShow.value = true
  detailLoading.value = true
  detail.value = null
  try {
    detail.value = await api.get<PushLog>(`/api/v1/admin/push-logs/${row.id}`)
  } catch (err) {
    showError(err)
  } finally {
    detailLoading.value = false
  }
}

async function retry(row: PushLog) {
  busyId.value = row.id
  try {
    const res = await api.post<{ ok: boolean; skipped: boolean; message: string }>(`/api/v1/admin/push-logs/${row.id}/retry`)
    if (res.skipped) message.info(res.message)
    else if (res.ok) message.success(res.message || '重试成功')
    else message.warning(res.message || '重试未成功')
    await load()
  } catch (err) {
    showError(err)
  } finally {
    busyId.value = 0
  }
}

const serverOptions = computed(() => servers.value.map((s) => ({ label: s.name, value: s.id })))

const columns = computed(() => [
  { title: '时间', key: 'created_at', width: 150, render: (row: PushLog) => fmtTime(row.created_at) },
  { title: '服务器', key: 'server_name', width: 130, render: (row: PushLog) => row.server_name || `#${row.server_id}` },
  { title: '节点', key: 'inbound_id', width: 80, render: (row: PushLog) => (row.inbound_id ? `#${row.inbound_id}` : '整机') },
  { title: '动作', key: 'action', width: 110 },
  { title: '结果', key: 'result', width: 100, render: (row: PushLog) => h(StatusTag, { status: row.result }) },
  { title: 'HTTP', key: 'http_status', width: 80, render: (row: PushLog) => String(row.http_status || '-') },
  { title: '耗时', key: 'duration_ms', width: 90, render: (row: PushLog) => fmtDuration(row.duration_ms) },
  { title: '信息', key: 'message', render: (row: PushLog) => row.message || row.error_detail || '-' },
  {
    title: '操作',
    key: 'actions',
    width: 130,
    render: (row: PushLog) =>
      h('div', { style: 'display:flex;gap:8px' }, [
        h(NButton, { text: true, type: 'primary', onClick: () => openDetail(row) }, { default: () => '详情' }),
        h(
          NButton,
          { text: true, loading: busyId.value === row.id, onClick: () => retry(row) },
          { default: () => '重试' },
        ),
      ]),
  },
])

onMounted(async () => {
  await Promise.all([loadServers(), load()])
})
</script>

<template>
  <div>
    <PageHeader title="推送日志" description="记录每次配置下发的阶段、结果与 Agent 返回；失败可直接重试。">
      <template #actions>
        <n-button :loading="loading" @click="load">刷新</n-button>
      </template>
    </PageHeader>

    <n-card size="small" :bordered="false">
      <div class="toolbar">
        <n-select v-model:value="filters.server_id" :options="serverOptions" placeholder="服务器" clearable filterable style="width: 200px" />
        <n-select
          v-model:value="filters.result"
          placeholder="结果"
          clearable
          style="width: 140px"
          :options="[
            { label: '成功', value: 'success' },
            { label: '失败', value: 'failed' },
            { label: '超时', value: 'timeout' },
            { label: '已跳过', value: 'skipped' },
          ]"
        />
        <n-button @click="() => { page = 1; load() }">查询</n-button>
        <n-button text @click="() => { filters.server_id = null; filters.result = ''; page = 1; load() }">重置</n-button>
      </div>

      <n-data-table
        remote
        :columns="columns"
        :data="rows"
        :loading="loading"
        :bordered="false"
        size="small"
        :row-key="(row: PushLog) => row.id"
        :pagination="{
          page,
          pageSize,
          itemCount: total,
          showSizePicker: true,
          pageSizes: [10, 20, 50],
          onChange: (p: number) => { page = p; load() },
          onUpdatePageSize: (s: number) => { pageSize = s; page = 1; load() },
        }"
      >
        <template #empty><div class="muted">暂无推送记录</div></template>
      </n-data-table>
    </n-card>

    <n-drawer v-model:show="detailShow" :width="620" placement="right">
      <n-drawer-content title="推送详情" closable>
        <n-spin :show="detailLoading">
          <template v-if="detail">
            <n-descriptions :column="1" size="small" bordered label-placement="left">
              <n-descriptions-item label="请求 ID"><span class="mono">{{ detail.request_id }}</span></n-descriptions-item>
              <n-descriptions-item label="服务器">{{ detail.server_name }}（#{{ detail.server_id }}）</n-descriptions-item>
              <n-descriptions-item label="节点">{{ detail.inbound_id ? `#${detail.inbound_id}` : '整机' }}</n-descriptions-item>
              <n-descriptions-item label="动作">{{ detail.action }}</n-descriptions-item>
              <n-descriptions-item label="结果"><StatusTag :status="detail.result" /></n-descriptions-item>
              <n-descriptions-item label="HTTP 状态">{{ detail.http_status || '-' }}</n-descriptions-item>
              <n-descriptions-item label="耗时">{{ fmtDuration(detail.duration_ms) }}</n-descriptions-item>
              <n-descriptions-item label="配置 hash"><span class="mono">{{ detail.config_hash || '-' }}</span></n-descriptions-item>
              <n-descriptions-item label="操作者">{{ detail.operator || '-' }}</n-descriptions-item>
              <n-descriptions-item label="时间">{{ fmtTime(detail.created_at) }}</n-descriptions-item>
              <n-descriptions-item label="信息">{{ detail.message || '-' }}</n-descriptions-item>
            </n-descriptions>
            <div style="margin-top: 12px">
              <div class="muted" style="margin-bottom: 6px">Agent 返回 / 错误详情</div>
              <pre class="code-block">{{ detail.error_detail || '无' }}</pre>
            </div>
          </template>
        </n-spin>
      </n-drawer-content>
    </n-drawer>
  </div>
</template>
