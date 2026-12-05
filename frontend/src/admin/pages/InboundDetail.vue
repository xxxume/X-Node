<script setup lang="ts">
import { computed, h, onMounted, reactive, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import type { FormInst, FormRules } from 'naive-ui'
import { NButton } from 'naive-ui'
import { api, copyText, downloadFile } from '@/shared/api'
import { dialog, message, showError } from '@/shared/ui'
import { fmtTime, maskTail } from '@/shared/format'
import PageHeader from '@/shared/components/PageHeader.vue'
import StatusTag from '@/shared/components/StatusTag.vue'
import type { Client, Endpoint, InboundDetail, PushResult, RenderResult } from '@/shared/types'

const route = useRoute()
const router = useRouter()
const inboundId = Number(route.params.id)
const loading = ref(false)
const detail = ref<InboundDetail | null>(null)
const activeTab = ref('endpoints')
const busy = ref(false)

const endpointShow = ref(false)
const endpointMode = ref<'create' | 'edit'>('create')
const endpointId = ref(0)
const endpointFormRef = ref<FormInst | null>(null)
const endpointSaving = ref(false)
const endpointForm = reactive({ host: '', port: 443, remark: '', enabled: true, is_primary: false })

const clientShow = ref(false)
const clientJson = ref('')
const clientNotice = ref('')

const renderLoading = ref(false)
const rendered = ref<RenderResult | null>(null)

const endpointRules: FormRules = {
  host: { required: true, message: '请输入入口地址', trigger: ['input', 'blur'] },
  port: [
    { type: 'number', required: true, message: '请输入端口', trigger: ['blur'] },
    {
      validator: (_r, v: number) => v >= 1 && v <= 65535,
      message: '端口需在 1-65535 之间',
      trigger: ['blur'],
    },
  ],
}

async function load() {
  loading.value = true
  try {
    detail.value = await api.get<InboundDetail>(`/api/v1/admin/inbounds/${inboundId}`)
  } catch (err) {
    showError(err)
  } finally {
    loading.value = false
  }
}

async function toggleInbound() {
  if (!detail.value) return
  busy.value = true
  try {
    await api.post(`/api/v1/admin/inbounds/${inboundId}/toggle`, { enabled: !detail.value.inbound.enabled })
    message.success('状态已更新')
    await load()
  } catch (err) {
    showError(err)
  } finally {
    busy.value = false
  }
}

async function push() {
  busy.value = true
  try {
    const res = await api.post<PushResult>(`/api/v1/admin/inbounds/${inboundId}/push`)
    if (res.skipped) message.info(res.message)
    else if (res.ok) message.success(res.message || '推送成功')
    else message.warning(res.message || '推送未成功')
    await load()
  } catch (err) {
    showError(err)
  } finally {
    busy.value = false
  }
}

async function download() {
  if (!detail.value) return
  try {
    await downloadFile(`/api/v1/admin/inbounds/${inboundId}/config`, `${detail.value.inbound.tag}-config.json`)
  } catch (err) {
    showError(err)
  }
}

function openEndpointCreate() {
  endpointMode.value = 'create'
  endpointId.value = 0
  Object.assign(endpointForm, {
    host: '',
    port: detail.value?.inbound?.listen_port || 443,
    remark: '',
    enabled: true,
    is_primary: (detail.value?.endpoints?.length || 0) === 0,
  })
  endpointShow.value = true
}

function openEndpointEdit(ep: Endpoint) {
  endpointMode.value = 'edit'
  endpointId.value = ep.id
  Object.assign(endpointForm, {
    host: ep.host,
    port: ep.port,
    remark: ep.remark,
    enabled: ep.enabled,
    is_primary: ep.is_primary,
  })
  endpointShow.value = true
}

async function saveEndpoint() {
  try {
    await endpointFormRef.value?.validate()
  } catch {
    return
  }
  endpointSaving.value = true
  try {
    if (endpointMode.value === 'create') {
      await api.post(`/api/v1/admin/inbounds/${inboundId}/endpoints`, { ...endpointForm })
      message.success('入口已添加（复制节点不会触发推送）')
    } else {
      await api.put(`/api/v1/admin/endpoints/${endpointId.value}`, { ...endpointForm })
      message.success('入口已更新')
    }
    endpointShow.value = false
    await load()
  } catch (err) {
    showError(err)
  } finally {
    endpointSaving.value = false
  }
}

function deleteEndpoint(ep: Endpoint) {
  dialog.warning({
    title: '删除入口',
    content: `确认删除入口 ${ep.host}:${ep.port}？至少需要保留一个入口。`,
    positiveText: '删除',
    negativeText: '取消',
    onPositiveClick: async () => {
      try {
        await api.del(`/api/v1/admin/endpoints/${ep.id}`)
        message.success('入口已删除')
        await load()
      } catch (err) {
        showError(err)
      }
    },
  })
}

function showClientSecret(client: Client, notice = '凭据只显示一次，请妥善保存') {
  clientJson.value = JSON.stringify(
    { email_tag: client.email_tag, uuid: client.uuid || undefined, password: client.password || undefined },
    null,
    2,
  )
  clientNotice.value = notice
  clientShow.value = true
}

async function toggleClient(client: Client) {
  busy.value = true
  try {
    await api.put(`/api/v1/admin/clients/${client.id}`, { enabled: !client.enabled })
    message.success('凭据状态已更新')
    await load()
  } catch (err) {
    showError(err)
  } finally {
    busy.value = false
  }
}

async function resetClient(client: Client) {
  busy.value = true
  try {
    const res = await api.post<Client>(`/api/v1/admin/clients/${client.id}/reset-credential`)
    showClientSecret(res, '凭据已重置，推送后旧凭据立即失效')
    await load()
  } catch (err) {
    showError(err)
  } finally {
    busy.value = false
  }
}

function deleteClient(client: Client) {
  dialog.warning({
    title: '删除凭据',
    content: `确认删除 ${client.email_tag} 的凭据？该用户将立即失去此节点。`,
    positiveText: '删除',
    negativeText: '取消',
    onPositiveClick: async () => {
      try {
        await api.del(`/api/v1/admin/clients/${client.id}`)
        message.success('凭据已删除')
        await load()
      } catch (err) {
        showError(err)
      }
    },
  })
}

async function loadRender() {
  renderLoading.value = true
  try {
    rendered.value = await api.get<RenderResult>(`/api/v1/admin/inbounds/${inboundId}/render`, { pretty: 1 })
  } catch (err) {
    showError(err)
  } finally {
    renderLoading.value = false
  }
}

function onTabChange(name: string) {
  if (name === 'render' && !rendered.value) loadRender()
}

async function copyClientJson() {
  try {
    await copyText(clientJson.value)
    message.success('已复制')
  } catch {
    message.error('复制失败')
  }
}

const endpointColumns = computed(() => [
  { title: '地址', key: 'host', render: (row: Endpoint) => h('span', { class: 'mono' }, row.host) },
  { title: '端口', key: 'port', width: 90, render: (row: Endpoint) => h('span', { class: 'mono' }, String(row.port)) },
  { title: '备注', key: 'remark', render: (row: Endpoint) => row.remark || '-' },
  {
    title: '主入口',
    key: 'is_primary',
    width: 90,
    render: (row: Endpoint) => (row.is_primary ? h(StatusTag, { status: 'active', label: '主入口' }) : '-'),
  },
  { title: '启用', key: 'enabled', width: 80, render: (row: Endpoint) => (row.enabled ? '是' : '否') },
  {
    title: '操作',
    key: 'actions',
    width: 140,
    render: (row: Endpoint) =>
      h('div', { style: 'display:flex;gap:8px' }, [
        h(NButton, { text: true, type: 'primary', onClick: () => openEndpointEdit(row) }, { default: () => '编辑' }),
        h(NButton, { text: true, type: 'error', onClick: () => deleteEndpoint(row) }, { default: () => '删除' }),
      ]),
  },
])

const clientColumns = computed(() => [
  { title: '凭据标识', key: 'email_tag', width: 130, render: (row: Client) => h('span', { class: 'mono' }, row.email_tag) },
  { title: '用户', key: 'username', width: 130, render: (row: Client) => row.username || `#${row.user_id}` },
  { title: 'UUID', key: 'uuid', width: 150, render: (row: Client) => h('span', { class: 'mono' }, maskTail(row.uuid)) },
  {
    title: '密码',
    key: 'password',
    width: 150,
    render: (row: Client) => h('span', { class: 'mono' }, maskTail(row.password)),
  },
  { title: 'flow', key: 'flow', width: 90, render: (row: Client) => row.flow || '-' },
  { title: '启用', key: 'enabled', width: 80, render: (row: Client) => (row.enabled ? '是' : '否') },
  { title: '最近流量', key: 'last_traffic_at', width: 150, render: (row: Client) => fmtTime(row.last_traffic_at) },
  {
    title: '操作',
    key: 'actions',
    width: 220,
    render: (row: Client) =>
      h('div', { style: 'display:flex;gap:8px' }, [
        h(NButton, { text: true, loading: busy.value, onClick: () => toggleClient(row) }, { default: () => (row.enabled ? '停用' : '启用') }),
        h(NButton, { text: true, type: 'primary', loading: busy.value, onClick: () => resetClient(row) }, { default: () => '重置凭据' }),
        h(NButton, { text: true, type: 'error', onClick: () => deleteClient(row) }, { default: () => '删除' }),
      ]),
  },
])

const logColumns = [
  { title: '时间', key: 'created_at', width: 150, render: (row: any) => fmtTime(row.created_at) },
  { title: '动作', key: 'action', width: 110 },
  { title: '结果', key: 'result', width: 100, render: (row: any) => h(StatusTag, { status: row.result }) },
  { title: '耗时', key: 'duration_ms', width: 90, render: (row: any) => `${row.duration_ms} ms` },
  { title: '操作者', key: 'operator', width: 110 },
  { title: '信息', key: 'message', render: (row: any) => row.error_detail || row.message || '-' },
]

onMounted(load)
</script>

<template>
  <div>
    <PageHeader
      :title="detail?.inbound?.name || '节点详情'"
      :description="detail ? `${detail.inbound.protocol} · ${detail.inbound.tag} · 端口 ${detail.inbound.listen_port}` : ''"
    >
      <template #actions>
        <n-button @click="router.push('/admin/inbounds')">返回列表</n-button>
        <n-button :loading="loading" @click="load">刷新</n-button>
        <n-button :loading="busy" @click="toggleInbound">{{ detail?.inbound?.enabled ? '停用' : '启用' }}</n-button>
        <n-button @click="download">下载配置</n-button>
        <n-button type="primary" :loading="busy" @click="push">立即推送</n-button>
      </template>
    </PageHeader>

    <n-spin :show="loading">
      <n-card v-if="detail" size="small" :bordered="false" class="section-card">
        <n-descriptions :column="3" size="small" bordered>
          <n-descriptions-item label="服务器">{{ detail.inbound.server_name || `#${detail.inbound.server_id}` }}</n-descriptions-item>
          <n-descriptions-item label="模板">
            {{ detail.template?.name || `#${detail.inbound.template_id}` }}（v{{ detail.template?.version ?? '-' }}）
          </n-descriptions-item>
          <n-descriptions-item label="分类">{{ detail.inbound.category_name || '-' }}</n-descriptions-item>
          <n-descriptions-item label="监听地址">
            <span class="mono">{{ detail.inbound.listen }}:{{ detail.inbound.listen_port }}</span>
          </n-descriptions-item>
          <n-descriptions-item label="TLS 模式">{{ detail.inbound.tls_mode }}</n-descriptions-item>
          <n-descriptions-item label="启用">{{ detail.inbound.enabled ? '是' : '否' }}</n-descriptions-item>
          <n-descriptions-item label="最近推送">
            <StatusTag v-if="detail.inbound.last_push_status" :status="detail.inbound.last_push_status" />
            <span v-else>-</span>
          </n-descriptions-item>
          <n-descriptions-item label="最近渲染">{{ fmtTime(detail.inbound.last_render_at) }}</n-descriptions-item>
          <n-descriptions-item label="最近推送时间">{{ fmtTime(detail.inbound.last_push_at) }}</n-descriptions-item>
        </n-descriptions>
      </n-card>

      <n-card v-if="detail" size="small" :bordered="false">
        <n-tabs v-model:value="activeTab" type="line" @update:value="onTabChange">
          <n-tab-pane name="endpoints" tab="入口">
            <div class="toolbar">
              <n-button type="primary" @click="openEndpointCreate">新增入口（复制节点）</n-button>
              <span class="muted">入口只记录地址、不参与转发；新增入口不会触发节点重载。</span>
            </div>
            <n-data-table :columns="endpointColumns" :data="detail.endpoints || []" size="small" :bordered="false" :pagination="{ pageSize: 10 }">
              <template #empty><div class="muted">暂无入口，请新增至少一个入口。</div></template>
            </n-data-table>
          </n-tab-pane>

          <n-tab-pane name="clients" tab="凭据">
            <n-data-table :columns="clientColumns" :data="detail.clients || []" size="small" :bordered="false" :pagination="{ pageSize: 10 }">
              <template #empty><div class="muted">暂无凭据，可在用户详情分配套餐或为节点批量添加。</div></template>
            </n-data-table>
          </n-tab-pane>

          <n-tab-pane name="render" tab="渲染配置">
            <div class="toolbar">
              <n-button :loading="renderLoading" @click="loadRender">重新渲染</n-button>
              <span v-if="rendered" class="mono">hash: {{ rendered.hash }}</span>
            </div>
            <n-alert v-if="rendered?.warnings?.length" type="warning" :bordered="false" style="margin-bottom: 12px">
              <div v-for="w in rendered.warnings" :key="w">{{ w }}</div>
            </n-alert>
            <pre v-if="rendered" class="code-block">{{ rendered.config }}</pre>
            <div v-else class="muted">点击「重新渲染」查看整机配置。</div>
          </n-tab-pane>

          <n-tab-pane name="logs" tab="推送历史">
            <n-data-table :columns="logColumns" :data="detail.push_logs || []" size="small" :bordered="false" :pagination="{ pageSize: 10 }">
              <template #empty><div class="muted">暂无推送记录</div></template>
            </n-data-table>
          </n-tab-pane>
        </n-tabs>
      </n-card>
    </n-spin>

    <n-modal
      v-model:show="endpointShow"
      preset="card"
      :title="endpointMode === 'create' ? '新增入口（复制节点）' : '编辑入口'"
      style="width: 480px"
    >
      <n-alert v-if="endpointMode === 'create'" type="info" :bordered="false" style="margin-bottom: 12px">
        复制节点 = 为同一节点新增入口，凭据与配置不变；分享链接会按入口地址分别渲染。
      </n-alert>
      <n-form ref="endpointFormRef" :model="endpointForm" :rules="endpointRules" label-placement="top">
        <n-form-item label="入口地址（host）" path="host">
          <n-input v-model:value="endpointForm.host" placeholder="如 203.0.113.10 或 example.com" />
        </n-form-item>
        <n-form-item label="端口" path="port">
          <n-input-number v-model:value="endpointForm.port" :min="1" :max="65535" style="width: 100%" />
        </n-form-item>
        <n-form-item label="备注">
          <n-input v-model:value="endpointForm.remark" placeholder="如 中转 A" />
        </n-form-item>
        <n-form-item label="启用">
          <n-switch v-model:value="endpointForm.enabled" />
        </n-form-item>
        <n-form-item label="设为主入口">
          <n-switch v-model:value="endpointForm.is_primary" />
        </n-form-item>
      </n-form>
      <template #footer>
        <div style="display: flex; justify-content: flex-end; gap: 8px">
          <n-button @click="endpointShow = false">取消</n-button>
          <n-button type="primary" :loading="endpointSaving" @click="saveEndpoint">保存</n-button>
        </div>
      </template>
    </n-modal>

    <n-modal v-model:show="clientShow" preset="card" title="凭据明文" style="width: 520px">
      <n-alert type="warning" :bordered="false" style="margin-bottom: 12px">{{ clientNotice }}</n-alert>
      <pre class="code-block">{{ clientJson }}</pre>
      <template #footer>
        <div style="display: flex; justify-content: flex-end; gap: 8px">
          <n-button @click="clientShow = false">关闭</n-button>
          <n-button type="primary" @click="copyClientJson">复制</n-button>
        </div>
      </template>
    </n-modal>
  </div>
</template>
