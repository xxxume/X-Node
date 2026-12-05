<script setup lang="ts">
import { computed, h, onMounted, reactive, ref } from 'vue'
import type { FormInst, FormRules } from 'naive-ui'
import { NButton, NDropdown } from 'naive-ui'
import { api, copyText } from '@/shared/api'
import { message, showError } from '@/shared/ui'
import { fmtTime } from '@/shared/format'
import PageHeader from '@/shared/components/PageHeader.vue'
import StatusTag from '@/shared/components/StatusTag.vue'
import ConfirmModal from '@/shared/components/ConfirmModal.vue'
import type { Paged, Server, ServerDetail, PushResult } from '@/shared/types'

const loading = ref(false)
const rows = ref<Server[]>([])
const total = ref(0)
const page = ref(1)
const pageSize = ref(20)
const filters = reactive({ q: '', status: '', sync_state: '' })

const formRef = ref<FormInst | null>(null)
const editShow = ref(false)
const editMode = ref<'create' | 'edit'>('create')
const editId = ref(0)
const saving = ref(false)
const form = reactive({ name: '', address: '', public_ip: '', region: '', remark: '' })

const secretShow = ref(false)
const secretValue = ref('')
const secretNotice = ref('')

const detailShow = ref(false)
const detail = ref<ServerDetail | null>(null)
const detailLoading = ref(false)

const deleteShow = ref(false)
const deleteTarget = ref<Server | null>(null)
const deleting = ref(false)
const busyId = ref(0)

const rules: FormRules = {
  name: { required: true, message: '请输入机器名称', trigger: ['input', 'blur'] },
  address: [
    { required: true, message: '请输入 Agent 地址', trigger: ['input', 'blur'] },
    {
      validator: (_rule, value: string) => /^https?:\/\/.+/.test(value || ''),
      message: '需以 http:// 或 https:// 开头并包含端口',
      trigger: ['input', 'blur'],
    },
  ],
  public_ip: { required: true, message: '请输入对外地址', trigger: ['input', 'blur'] },
}

async function load() {
  loading.value = true
  try {
    const data = await api.get<Paged<Server>>('/api/v1/admin/servers', {
      q: filters.q,
      status: filters.status,
      sync_state: filters.sync_state,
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

function openCreate() {
  editMode.value = 'create'
  editId.value = 0
  Object.assign(form, { name: '', address: '', public_ip: '', region: '', remark: '' })
  editShow.value = true
}

function openEdit(row: Server) {
  editMode.value = 'edit'
  editId.value = row.id
  Object.assign(form, {
    name: row.name,
    address: row.address,
    public_ip: row.public_ip,
    region: row.region,
    remark: row.remark,
  })
  editShow.value = true
}

async function save() {
  try {
    await formRef.value?.validate()
  } catch {
    return
  }
  saving.value = true
  try {
    if (editMode.value === 'create') {
      const res = await api.post<{ server: Server; agent_secret: string; notice: string }>('/api/v1/admin/servers', {
        name: form.name.trim(),
        address: form.address.trim(),
        public_ip: form.public_ip.trim(),
        region: form.region,
        remark: form.remark,
      })
      secretValue.value = res.agent_secret
      secretNotice.value = res.notice || '密钥只显示一次，请写入节点 Agent 配置'
      secretShow.value = true
      message.success('服务器已创建')
    } else {
      await api.put(`/api/v1/admin/servers/${editId.value}`, {
        name: form.name.trim(),
        address: form.address.trim(),
        public_ip: form.public_ip.trim(),
        region: form.region,
        remark: form.remark,
      })
      message.success('服务器已更新')
    }
    editShow.value = false
    await load()
  } catch (err) {
    showError(err)
  } finally {
    saving.value = false
  }
}

async function testServer(row: Server) {
  busyId.value = row.id
  try {
    const res = await api.post<{ ok: boolean; latency_ms: number; agent: Record<string, unknown> }>(
      `/api/v1/admin/servers/${row.id}/test`,
    )
    message.success(`连接正常，耗时 ${res.latency_ms} ms，版本 ${(res.agent?.version as string) || '未知'}`)
    await load()
  } catch (err) {
    showError(err)
  } finally {
    busyId.value = 0
  }
}

async function syncServer(row: Server) {
  busyId.value = row.id
  try {
    const res = await api.post<PushResult>(`/api/v1/admin/servers/${row.id}/sync`)
    if (res.skipped) message.info(res.message)
    else if (res.ok) message.success(res.message || '推送成功')
    else message.warning(res.message || '推送未成功')
    await load()
  } catch (err) {
    showError(err)
  } finally {
    busyId.value = 0
  }
}

async function rotateKey(row: Server) {
  busyId.value = row.id
  try {
    const res = await api.post<{ agent_secret: string; key_version: number; notice: string }>(
      `/api/v1/admin/servers/${row.id}/rotate-key`,
    )
    secretValue.value = res.agent_secret
    secretNotice.value = `${res.notice}（新密钥版本 ${res.key_version}）`
    secretShow.value = true
    await load()
  } catch (err) {
    showError(err)
  } finally {
    busyId.value = 0
  }
}

async function openDetail(row: Server) {
  detailShow.value = true
  detailLoading.value = true
  detail.value = null
  try {
    detail.value = await api.get<ServerDetail>(`/api/v1/admin/servers/${row.id}`)
  } catch (err) {
    showError(err)
  } finally {
    detailLoading.value = false
  }
}

async function confirmDelete() {
  if (!deleteTarget.value) return
  deleting.value = true
  try {
    await api.del(`/api/v1/admin/servers/${deleteTarget.value.id}`, { confirm: deleteTarget.value.name })
    message.success('服务器已删除')
    deleteShow.value = false
    deleteTarget.value = null
    await load()
  } catch (err) {
    showError(err)
  } finally {
    deleting.value = false
  }
}

async function copySecret() {
  try {
    await copyText(secretValue.value)
    message.success('已复制到剪贴板')
  } catch {
    message.error('复制失败，请手动选择')
  }
}

const columns = computed(() => [
  { title: '名称', key: 'name', width: 150 },
  { title: 'Agent 地址', key: 'address', render: (row: Server) => h('span', { class: 'mono' }, row.address) },
  { title: '对外 IP', key: 'public_ip', width: 140, render: (row: Server) => h('span', { class: 'mono' }, row.public_ip) },
  { title: '地区', key: 'region', width: 100, render: (row: Server) => row.region || '-' },
  { title: '在线', key: 'status', width: 90, render: (row: Server) => h(StatusTag, { status: row.status }) },
  { title: '同步', key: 'sync_state', width: 100, render: (row: Server) => h(StatusTag, { status: row.sync_state }) },
  { title: '节点数', key: 'inbound_count', width: 80, render: (row: Server) => String(row.inbound_count ?? 0) },
  { title: '最近心跳', key: 'last_seen_at', width: 150, render: (row: Server) => fmtTime(row.last_seen_at) },
  {
    title: '操作',
    key: 'actions',
    width: 240,
    render: (row: Server) =>
      h('div', { style: 'display:flex;gap:8px;align-items:center' }, [
        h(NButton, { text: true, type: 'primary', onClick: () => openDetail(row) }, { default: () => '详情' }),
        h(
          NButton,
          { text: true, type: 'primary', loading: busyId.value === row.id, onClick: () => testServer(row) },
          { default: () => '测试' },
        ),
        h(
          NButton,
          { text: true, type: 'primary', loading: busyId.value === row.id, onClick: () => syncServer(row) },
          { default: () => '同步' },
        ),
        h(
          NDropdown,
          {
            trigger: 'click',
            options: [
              { label: '编辑', key: 'edit' },
              { label: '轮换密钥', key: 'rotate' },
              { label: '删除', key: 'delete' },
            ],
            onSelect: (key: string) => {
              if (key === 'edit') openEdit(row)
              if (key === 'rotate') rotateKey(row)
              if (key === 'delete') {
                deleteTarget.value = row
                deleteShow.value = true
              }
            },
          },
          { default: () => h(NButton, { text: true, type: 'primary' }, { default: () => '更多' }) },
        ),
      ]),
  },
])

const detailInboundColumns = [
  { title: '名称', key: 'name' },
  { title: '协议', key: 'protocol', width: 110 },
  { title: '端口', key: 'listen_port', width: 90 },
  { title: '启用', key: 'enabled', width: 80, render: (row: any) => (row.enabled ? '是' : '否') },
]

const detailLogColumns = [
  { title: '时间', key: 'created_at', width: 150, render: (row: any) => fmtTime(row.created_at) },
  { title: '动作', key: 'action', width: 110 },
  { title: '结果', key: 'result', width: 100, render: (row: any) => h(StatusTag, { status: row.result }) },
  { title: '耗时', key: 'duration_ms', width: 90, render: (row: any) => `${row.duration_ms} ms` },
  { title: '信息', key: 'message', render: (row: any) => row.error_detail || row.message || '-' },
]

onMounted(load)
</script>

<template>
  <div>
    <PageHeader title="服务器" description="每台服务器运行独立 Agent，创建后请立即保存一次性密钥。">
      <template #actions>
        <n-button :loading="loading" @click="load">刷新</n-button>
        <n-button type="primary" @click="openCreate">新建服务器</n-button>
      </template>
    </PageHeader>

    <n-card size="small" :bordered="false" class="section-card">
      <div class="toolbar">
        <n-input v-model:value="filters.q" placeholder="搜索名称 / 地址" clearable style="width: 220px" @keyup.enter="load" />
        <n-select
          v-model:value="filters.status"
          placeholder="在线状态"
          clearable
          style="width: 130px"
          :options="[
            { label: '在线', value: 'online' },
            { label: '离线', value: 'offline' },
            { label: '未知', value: 'unknown' },
          ]"
        />
        <n-select
          v-model:value="filters.sync_state"
          placeholder="同步状态"
          clearable
          style="width: 130px"
          :options="[
            { label: '已同步', value: 'in_sync' },
            { label: '待同步', value: 'pending' },
            { label: '同步失败', value: 'failed' },
          ]"
        />
        <n-button @click="() => { page = 1; load() }">查询</n-button>
        <n-button text @click="() => { filters.q = ''; filters.status = ''; filters.sync_state = ''; page = 1; load() }">
          重置
        </n-button>
      </div>

      <n-data-table
        remote
        :columns="columns"
        :data="rows"
        :loading="loading"
        :bordered="false"
        size="small"
        :row-key="(row: Server) => row.id"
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
        <template #empty>
          <div class="muted">还没有服务器，点击右上角「新建服务器」添加一台。</div>
        </template>
      </n-data-table>
    </n-card>

    <n-modal v-model:show="editShow" preset="card" :title="editMode === 'create' ? '新建服务器' : '编辑服务器'" style="width: 520px">
      <n-form ref="formRef" :model="form" :rules="rules" label-placement="top">
        <n-form-item label="名称" path="name">
          <n-input v-model:value="form.name" placeholder="如 香港-01" />
        </n-form-item>
        <n-form-item label="Agent 地址" path="address">
          <n-input v-model:value="form.address" placeholder="http://203.0.113.10:10086" />
        </n-form-item>
        <n-form-item label="对外 IP" path="public_ip">
          <n-input v-model:value="form.public_ip" placeholder="节点入口使用的公网地址" />
        </n-form-item>
        <n-form-item label="地区">
          <n-input v-model:value="form.region" placeholder="可选，如 HK / JP" />
        </n-form-item>
        <n-form-item label="备注">
          <n-input v-model:value="form.remark" type="textarea" :rows="2" placeholder="可选" />
        </n-form-item>
      </n-form>
      <template #footer>
        <div style="display: flex; justify-content: flex-end; gap: 8px">
          <n-button @click="editShow = false">取消</n-button>
          <n-button type="primary" :loading="saving" @click="save">保存</n-button>
        </div>
      </template>
    </n-modal>

    <n-modal v-model:show="secretShow" preset="card" title="Agent 密钥" style="width: 560px">
      <n-alert type="warning" :bordered="false" style="margin-bottom: 12px">{{ secretNotice }}</n-alert>
      <n-input :value="secretValue" readonly type="textarea" :rows="3" class="mono" />
      <template #footer>
        <div style="display: flex; justify-content: flex-end; gap: 8px">
          <n-button @click="secretShow = false">关闭</n-button>
          <n-button type="primary" @click="copySecret">复制密钥</n-button>
        </div>
      </template>
    </n-modal>

    <n-drawer v-model:show="detailShow" :width="760" placement="right">
      <n-drawer-content title="服务器详情" closable>
        <n-spin :show="detailLoading">
          <template v-if="detail">
            <n-descriptions :column="2" size="small" bordered label-placement="left">
              <n-descriptions-item label="名称">{{ detail.server.name }}</n-descriptions-item>
              <n-descriptions-item label="状态"><StatusTag :status="detail.server.status" /></n-descriptions-item>
              <n-descriptions-item label="Agent 地址"><span class="mono">{{ detail.server.address }}</span></n-descriptions-item>
              <n-descriptions-item label="对外 IP"><span class="mono">{{ detail.server.public_ip }}</span></n-descriptions-item>
              <n-descriptions-item label="同步状态"><StatusTag :status="detail.server.sync_state" /></n-descriptions-item>
              <n-descriptions-item label="密钥版本">{{ detail.server.key_version }}</n-descriptions-item>
              <n-descriptions-item label="Agent 版本">{{ detail.server.agent_version || '-' }}</n-descriptions-item>
              <n-descriptions-item label="sing-box 版本">{{ detail.server.singbox_version || '-' }}</n-descriptions-item>
              <n-descriptions-item label="最近心跳">{{ fmtTime(detail.server.last_seen_at) }}</n-descriptions-item>
              <n-descriptions-item label="最近推送">{{ fmtTime(detail.server.last_push_at) }}</n-descriptions-item>
              <n-descriptions-item label="desired hash" :span="2">
                <span class="mono">{{ detail.server.desired_hash || '-' }}</span>
              </n-descriptions-item>
              <n-descriptions-item label="applied hash" :span="2">
                <span class="mono">{{ detail.server.applied_hash || '-' }}</span>
              </n-descriptions-item>
            </n-descriptions>

            <n-tabs type="line" style="margin-top: 16px">
              <n-tab-pane name="inbounds" tab="节点">
                <n-data-table :columns="detailInboundColumns" :data="detail.inbounds || []" size="small" :bordered="false" :pagination="{ pageSize: 10 }">
                  <template #empty><div class="muted">暂无节点</div></template>
                </n-data-table>
              </n-tab-pane>
              <n-tab-pane name="logs" tab="推送历史">
                <n-data-table :columns="detailLogColumns" :data="detail.push_logs || []" size="small" :bordered="false" :pagination="{ pageSize: 10 }">
                  <template #empty><div class="muted">暂无推送记录</div></template>
                </n-data-table>
              </n-tab-pane>
            </n-tabs>
          </template>
        </n-spin>
      </n-drawer-content>
    </n-drawer>

    <ConfirmModal
      v-model:show="deleteShow"
      title="删除服务器"
      :message="`将级联删除该机器下的节点与凭据，且不可恢复。请输入机器名称「${deleteTarget?.name || ''}」确认。`"
      :confirm-word="deleteTarget?.name"
      :loading="deleting"
      positive-text="删除"
      @confirm="confirmDelete"
    />
  </div>
</template>
