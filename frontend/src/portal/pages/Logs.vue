<script setup lang="ts">
import { h, onMounted, reactive, ref } from 'vue'
import { api } from '@/shared/api'
import { showError } from '@/shared/ui'
import { fmtBytes, fmtTime } from '@/shared/format'
import PageHeader from '@/shared/components/PageHeader.vue'
import StatusTag from '@/shared/components/StatusTag.vue'
import type { Paged, SubscriptionLog } from '@/shared/types'

const loading = ref(false)
const rows = ref<SubscriptionLog[]>([])
const total = ref(0)
const page = ref(1)
const pageSize = ref(20)
const result = ref('')

async function load() {
  loading.value = true
  try {
    const data = await api.get<Paged<SubscriptionLog>>('/api/v1/me/subscription-logs', {
      result: result.value,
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

const columns = [
  { title: '时间', key: 'created_at', width: 160, render: (row: SubscriptionLog) => fmtTime(row.created_at) },
  { title: '结果', key: 'result', width: 100, render: (row: SubscriptionLog) => h(StatusTag, { status: row.result }) },
  { title: 'IP', key: 'ip', width: 150, render: (row: SubscriptionLog) => row.ip || '-' },
  { title: '格式', key: 'format', width: 100, render: (row: SubscriptionLog) => row.format || '-' },
  { title: '下发字节', key: 'bytes_sent', width: 110, render: (row: SubscriptionLog) => fmtBytes(row.bytes_sent) },
  { title: '客户端', key: 'user_agent', render: (row: SubscriptionLog) => row.user_agent || '-' },
]

onMounted(load)
</script>

<template>
  <div>
    <PageHeader title="订阅访问记录" description="记录每次拉取订阅的时间、来源 IP 与结果。">
      <template #actions>
        <n-button :loading="loading" @click="load">刷新</n-button>
      </template>
    </PageHeader>

    <n-card size="small" :bordered="false">
      <div class="toolbar">
        <n-select
          v-model:value="result"
          placeholder="结果"
          clearable
          style="width: 140px"
          :options="[
            { label: '成功', value: 'ok' },
            { label: '已过期', value: 'expired' },
            { label: '流量用尽', value: 'depleted' },
            { label: '已停用', value: 'disabled' },
            { label: 'Token 无效', value: 'invalid_token' },
            { label: 'UA 受限', value: 'ua_blocked' },
          ]"
        />
        <n-button @click="() => { page = 1; load() }">查询</n-button>
        <n-button text @click="() => { result = ''; page = 1; load() }">重置</n-button>
      </div>

      <n-data-table
        remote
        :columns="columns"
        :data="rows"
        :loading="loading"
        :bordered="false"
        size="small"
        :row-key="(row: SubscriptionLog) => row.id"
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
        <template #empty><div class="muted">暂无访问记录</div></template>
      </n-data-table>
    </n-card>
  </div>
</template>
