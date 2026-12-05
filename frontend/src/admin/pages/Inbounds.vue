<script setup lang="ts">
import { computed, h, onMounted, reactive, ref } from 'vue'
import { useRouter } from 'vue-router'
import type { FormInst, FormRules } from 'naive-ui'
import { NButton, NDropdown } from 'naive-ui'
import { api } from '@/shared/api'
import { message, showError } from '@/shared/ui'
import { fmtTime } from '@/shared/format'
import PageHeader from '@/shared/components/PageHeader.vue'
import StatusTag from '@/shared/components/StatusTag.vue'
import ConfirmModal from '@/shared/components/ConfirmModal.vue'
import type { Inbound, NodeCategory, Paged, PushResult, Server, Template } from '@/shared/types'

const router = useRouter()
const loading = ref(false)
const rows = ref<Inbound[]>([])
const servers = ref<Server[]>([])
const categories = ref<NodeCategory[]>([])
const templates = ref<Template[]>([])
const filters = reactive<{ q: string; server_id: number | null; category_id: number | null; enabled: string }>({
  q: '',
  server_id: null,
  category_id: null,
  enabled: '',
})

const formRef = ref<FormInst | null>(null)
const editShow = ref(false)
const editMode = ref<'create' | 'edit'>('create')
const editId = ref(0)
const saving = ref(false)
const form = reactive({
  server_id: null as number | null,
  template_id: null as number | null,
  node_category_id: null as number | null,
  name: '',
  tag: '',
  listen: '::',
  listen_port: 443,
  tls_mode: 'tls',
  params: '{}',
  remark: '',
  enabled: true,
})

const deleteShow = ref(false)
const deleteTarget = ref<Inbound | null>(null)
const deleting = ref(false)
const busyId = ref(0)

const rules: FormRules = {
  server_id: { type: 'number', required: true, message: '请选择服务器', trigger: ['change', 'blur'] },
  template_id: { type: 'number', required: true, message: '请选择模板', trigger: ['change', 'blur'] },
  name: { required: true, message: '请输入节点名称', trigger: ['input', 'blur'] },
  tag: [
    { required: true, message: '请输入 tag', trigger: ['input', 'blur'] },
    { pattern: /^[a-z0-9-]{1,32}$/, message: '仅允许 1-32 位小写字母、数字和短横线', trigger: ['input', 'blur'] },
  ],
  listen_port: { type: 'number', required: true, message: '请输入监听端口', trigger: ['blur'] },
}

async function load() {
  loading.value = true
  try {
    const data = await api.get<{ items: Inbound[] }>('/api/v1/admin/inbounds', {
      q: filters.q,
      server_id: filters.server_id || undefined,
      category_id: filters.category_id || undefined,
      enabled: filters.enabled === '' ? undefined : filters.enabled,
    })
    rows.value = data.items || []
  } catch (err) {
    showError(err)
  } finally {
    loading.value = false
  }
}

async function loadOptions() {
  try {
    const [s, c, t] = await Promise.all([
      api.get<Paged<Server>>('/api/v1/admin/servers', { page: 1, page_size: 200 }),
      api.get<{ items: NodeCategory[] }>('/api/v1/admin/node-categories', { include_disabled: 1 }),
      api.get<{ items: Template[] }>('/api/v1/admin/templates'),
    ])
    servers.value = s.items || []
    categories.value = c.items || []
    templates.value = t.items || []
  } catch (err) {
    showError(err)
  }
}

function openCreate() {
  editMode.value = 'create'
  editId.value = 0
  Object.assign(form, {
    server_id: servers.value[0]?.id ?? null,
    template_id: null,
    node_category_id: categories.value.find((c) => c.is_default)?.id ?? null,
    name: '',
    tag: '',
    listen: '::',
    listen_port: 443,
    tls_mode: 'tls',
    params: '{}',
    remark: '',
    enabled: true,
  })
  editShow.value = true
}

function openEdit(row: Inbound) {
  editMode.value = 'edit'
  editId.value = row.id
  Object.assign(form, {
    server_id: row.server_id,
    template_id: row.template_id,
    node_category_id: row.node_category_id,
    name: row.name,
    tag: row.tag,
    listen: row.listen,
    listen_port: row.listen_port,
    tls_mode: row.tls_mode,
    params: row.params || '{}',
    remark: row.remark,
    enabled: row.enabled,
  })
  editShow.value = true
}

function parseParams(): string | null {
  try {
    const obj = JSON.parse(form.params || '{}')
    if (typeof obj !== 'object' || Array.isArray(obj) || obj === null) {
      message.error('参数必须是 JSON 对象')
      return null
    }
    return JSON.stringify(obj)
  } catch {
    message.error('参数不是合法 JSON')
    return null
  }
}

async function save() {
  try {
    await formRef.value?.validate()
  } catch {
    return
  }
  const params = parseParams()
  if (params === null) return
  saving.value = true
  try {
    const payload = {
      server_id: form.server_id,
      template_id: form.template_id,
      node_category_id: form.node_category_id || undefined,
      name: form.name.trim(),
      tag: form.tag.trim(),
      listen: form.listen.trim() || '::',
      listen_port: form.listen_port,
      tls_mode: form.tls_mode,
      params: JSON.parse(params),
      remark: form.remark,
      enabled: form.enabled,
    }
    if (editMode.value === 'create') {
      await api.post('/api/v1/admin/inbounds', payload)
      message.success('节点已创建，可在详情页添加入口')
    } else {
      await api.put(`/api/v1/admin/inbounds/${editId.value}`, payload)
      message.success('节点已更新')
    }
    editShow.value = false
    await load()
  } catch (err) {
    showError(err)
  } finally {
    saving.value = false
  }
}

async function toggle(row: Inbound) {
  busyId.value = row.id
  try {
    await api.post(`/api/v1/admin/inbounds/${row.id}/toggle`, { enabled: !row.enabled })
    message.success(row.enabled ? '节点已停用' : '节点已启用')
    await load()
  } catch (err) {
    showError(err)
  } finally {
    busyId.value = 0
  }
}

async function push(row: Inbound) {
  busyId.value = row.id
  try {
    const res = await api.post<PushResult>(`/api/v1/admin/inbounds/${row.id}/push`)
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

async function confirmDelete() {
  if (!deleteTarget.value) return
  deleting.value = true
  try {
    await api.del(`/api/v1/admin/inbounds/${deleteTarget.value.id}`)
    message.success('节点已删除')
    deleteShow.value = false
    deleteTarget.value = null
    await load()
  } catch (err) {
    showError(err)
  } finally {
    deleting.value = false
  }
}

const serverOptions = computed(() => servers.value.map((s) => ({ label: `${s.name}（${s.public_ip}）`, value: s.id })))
const categoryOptions = computed(() => categories.value.map((c) => ({ label: c.name, value: c.id })))
const templateOptions = computed(() =>
  templates.value.filter((t) => t.enabled).map((t) => ({ label: `${t.name}（${t.protocol}）`, value: t.id })),
)

const columns = computed(() => [
  { title: '名称', key: 'name', width: 140 },
  { title: '服务器', key: 'server_name', width: 130, render: (row: Inbound) => row.server_name || '-' },
  { title: '分类', key: 'category_name', width: 110, render: (row: Inbound) => row.category_name || '-' },
  { title: '协议', key: 'protocol', width: 100 },
  { title: 'tag', key: 'tag', width: 120, render: (row: Inbound) => h('span', { class: 'mono' }, row.tag) },
  { title: '端口', key: 'listen_port', width: 80, render: (row: Inbound) => h('span', { class: 'mono' }, String(row.listen_port)) },
  { title: '凭据', key: 'client_count', width: 70, render: (row: Inbound) => String(row.client_count ?? 0) },
  { title: '入口', key: 'endpoint_count', width: 70, render: (row: Inbound) => String(row.endpoint_count ?? 0) },
  { title: '启用', key: 'enabled', width: 80, render: (row: Inbound) => (row.enabled ? '是' : '否') },
  {
    title: '最近推送',
    key: 'last_push_status',
    width: 130,
    render: (row: Inbound) => (row.last_push_status ? h(StatusTag, { status: row.last_push_status }) : '-'),
  },
  {
    title: '操作',
    key: 'actions',
    width: 260,
    render: (row: Inbound) =>
      h('div', { style: 'display:flex;gap:8px;align-items:center' }, [
        h(
          NButton,
          { text: true, type: 'primary', onClick: () => router.push(`/admin/inbounds/${row.id}`) },
          { default: () => '详情' },
        ),
        h(
          NButton,
          { text: true, type: 'primary', loading: busyId.value === row.id, onClick: () => push(row) },
          { default: () => '推送' },
        ),
        h(
          NButton,
          { text: true, loading: busyId.value === row.id, onClick: () => toggle(row) },
          { default: () => (row.enabled ? '停用' : '启用') },
        ),
        h(
          NDropdown,
          {
            trigger: 'click',
            options: [
              { label: '编辑', key: 'edit' },
              { label: '删除', key: 'delete' },
            ],
            onSelect: (key: string) => {
              if (key === 'edit') openEdit(row)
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

function resetFilters() {
  filters.q = ''
  filters.server_id = null
  filters.category_id = null
  filters.enabled = ''
  load()
}

onMounted(async () => {
  await Promise.all([loadOptions(), load()])
})
</script>

<template>
  <div>
    <PageHeader title="节点" description="节点绑定机器、模板与分类；入口用于生成分享链接，凭据决定用户可见性。">
      <template #actions>
        <n-button :loading="loading" @click="load">刷新</n-button>
        <n-button type="primary" @click="openCreate">新建节点</n-button>
      </template>
    </PageHeader>

    <n-card size="small" :bordered="false" class="section-card">
      <div class="toolbar">
        <n-input v-model:value="filters.q" placeholder="搜索名称 / tag" clearable style="width: 200px" @keyup.enter="load" />
        <n-select v-model:value="filters.server_id" :options="serverOptions" placeholder="服务器" clearable filterable style="width: 200px" />
        <n-select v-model:value="filters.category_id" :options="categoryOptions" placeholder="分类" clearable style="width: 150px" />
        <n-select
          v-model:value="filters.enabled"
          placeholder="启用状态"
          clearable
          style="width: 130px"
          :options="[
            { label: '已启用', value: 'true' },
            { label: '已停用', value: 'false' },
          ]"
        />
        <n-button @click="load">查询</n-button>
        <n-button text @click="resetFilters">重置</n-button>
      </div>

      <n-data-table
        :columns="columns"
        :data="rows"
        :loading="loading"
        :bordered="false"
        size="small"
        :row-key="(row: Inbound) => row.id"
        :pagination="{ pageSize: 10, showSizePicker: true, pageSizes: [10, 20, 50] }"
      >
        <template #empty>
          <div class="muted">还没有节点，先创建一台服务器与模板，再新建节点。</div>
        </template>
      </n-data-table>
    </n-card>

    <n-modal
      v-model:show="editShow"
      preset="card"
      :title="editMode === 'create' ? '新建节点' : '编辑节点'"
      style="width: 640px"
    >
      <n-form ref="formRef" :model="form" :rules="rules" label-placement="top">
        <div class="editor-grid">
          <n-form-item label="服务器" path="server_id">
            <n-select v-model:value="form.server_id" :options="serverOptions" filterable placeholder="选择机器" />
          </n-form-item>
          <n-form-item label="模板" path="template_id">
            <n-select v-model:value="form.template_id" :options="templateOptions" filterable placeholder="选择模板" />
          </n-form-item>
          <n-form-item label="分类">
            <n-select v-model:value="form.node_category_id" :options="categoryOptions" placeholder="默认共享" />
          </n-form-item>
          <n-form-item label="名称" path="name">
            <n-input v-model:value="form.name" placeholder="如 香港 VLESS" />
          </n-form-item>
          <n-form-item label="tag" path="tag">
            <n-input v-model:value="form.tag" placeholder="小写字母/数字/短横线" />
          </n-form-item>
          <n-form-item label="监听地址">
            <n-input v-model:value="form.listen" placeholder="::" />
          </n-form-item>
          <n-form-item label="监听端口" path="listen_port">
            <n-input-number v-model:value="form.listen_port" :min="1" :max="65535" style="width: 100%" />
          </n-form-item>
          <n-form-item label="TLS 模式">
            <n-select
              v-model:value="form.tls_mode"
              :options="[
                { label: 'none', value: 'none' },
                { label: 'tls', value: 'tls' },
                { label: 'reality', value: 'reality' },
              ]"
            />
          </n-form-item>
        </div>
        <n-form-item label="参数 JSON">
          <n-input v-model:value="form.params" type="textarea" :rows="5" class="mono" placeholder='{"path":"/ws"}' />
        </n-form-item>
        <n-form-item label="备注">
          <n-input v-model:value="form.remark" />
        </n-form-item>
        <n-form-item label="启用">
          <n-switch v-model:value="form.enabled" />
        </n-form-item>
      </n-form>
      <template #footer>
        <div style="display: flex; justify-content: flex-end; gap: 8px">
          <n-button @click="editShow = false">取消</n-button>
          <n-button type="primary" :loading="saving" @click="save">保存</n-button>
        </div>
      </template>
    </n-modal>

    <ConfirmModal
      v-model:show="deleteShow"
      title="删除节点"
      :message="`将级联删除节点「${deleteTarget?.name || ''}」的凭据与入口，并触发配置同步。`"
      :loading="deleting"
      positive-text="删除"
      @confirm="confirmDelete"
    />
  </div>
</template>
