<script setup lang="ts">
import { h, onMounted, reactive, ref } from 'vue'
import type { FormInst, FormRules } from 'naive-ui'
import { NButton } from 'naive-ui'
import { api } from '@/shared/api'
import { message, showError } from '@/shared/ui'
import { fmtBytes, fmtPrice } from '@/shared/format'
import PageHeader from '@/shared/components/PageHeader.vue'
import ConfirmModal from '@/shared/components/ConfirmModal.vue'
import type { Plan } from '@/shared/types'

const GB = 1024 * 1024 * 1024

const loading = ref(false)
const rows = ref<Plan[]>([])
const editShow = ref(false)
const editMode = ref<'create' | 'edit'>('create')
const editId = ref(0)
const saving = ref(false)
const formRef = ref<FormInst | null>(null)
const form = reactive({
  name: '',
  description: '',
  traffic_gb: 100,
  duration_days: 30,
  device_limit: 0,
  rate_limit_mbps: 0,
  price_yuan: 0,
  sort_order: 0,
  enabled: true,
})

const deleteShow = ref(false)
const deleteTarget = ref<Plan | null>(null)
const deleting = ref(false)

const rules: FormRules = {
  name: { required: true, message: '请输入套餐名称', trigger: ['input', 'blur'] },
  duration_days: { type: 'number', required: true, message: '请输入有效时长', trigger: ['blur'] },
  traffic_gb: { type: 'number', required: true, message: '请输入流量额度', trigger: ['blur'] },
}

async function load() {
  loading.value = true
  try {
    const data = await api.get<{ items: Plan[] }>('/api/v1/admin/plans', { include_disabled: 1 })
    rows.value = data.items || []
  } catch (err) {
    showError(err)
  } finally {
    loading.value = false
  }
}

function openCreate() {
  editMode.value = 'create'
  editId.value = 0
  Object.assign(form, {
    name: '',
    description: '',
    traffic_gb: 100,
    duration_days: 30,
    device_limit: 0,
    rate_limit_mbps: 0,
    price_yuan: 0,
    sort_order: rows.value.length,
    enabled: true,
  })
  editShow.value = true
}

function openEdit(row: Plan) {
  editMode.value = 'edit'
  editId.value = row.id
  Object.assign(form, {
    name: row.name,
    description: row.description,
    traffic_gb: Math.round((row.traffic_limit_bytes / GB) * 100) / 100,
    duration_days: row.duration_days,
    device_limit: row.device_limit,
    rate_limit_mbps: row.rate_limit_mbps,
    price_yuan: row.price_cents / 100,
    sort_order: row.sort_order,
    enabled: row.enabled,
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
    const payload = {
      name: form.name.trim(),
      description: form.description,
      traffic_limit_bytes: Math.round((form.traffic_gb || 0) * GB),
      duration_days: form.duration_days,
      device_limit: form.device_limit || 0,
      rate_limit_mbps: form.rate_limit_mbps || 0,
      price_cents: Math.round((form.price_yuan || 0) * 100),
      sort_order: form.sort_order || 0,
      enabled: form.enabled,
    }
    if (editMode.value === 'create') {
      await api.post('/api/v1/admin/plans', payload)
      message.success('套餐已创建')
    } else {
      await api.put(`/api/v1/admin/plans/${editId.value}`, payload)
      message.success('套餐已更新（仅影响后续新分配）')
    }
    editShow.value = false
    await load()
  } catch (err) {
    showError(err)
  } finally {
    saving.value = false
  }
}

async function confirmDelete() {
  if (!deleteTarget.value) return
  deleting.value = true
  try {
    await api.del(`/api/v1/admin/plans/${deleteTarget.value.id}`)
    message.success('套餐已删除')
    deleteShow.value = false
    deleteTarget.value = null
    await load()
  } catch (err) {
    showError(err)
  } finally {
    deleting.value = false
  }
}

const columns = [
  { title: '名称', key: 'name', width: 150 },
  { title: '流量额度', key: 'traffic_limit_bytes', width: 130, render: (row: Plan) => fmtBytes(row.traffic_limit_bytes) },
  { title: '时长', key: 'duration_days', width: 90, render: (row: Plan) => `${row.duration_days} 天` },
  { title: '设备数', key: 'device_limit', width: 90, render: (row: Plan) => (row.device_limit ? String(row.device_limit) : '不限') },
  { title: '限速', key: 'rate_limit_mbps', width: 100, render: (row: Plan) => (row.rate_limit_mbps ? `${row.rate_limit_mbps} Mbps` : '不限') },
  { title: '价格', key: 'price_cents', width: 100, render: (row: Plan) => fmtPrice(row.price_cents) },
  { title: '分配人数', key: 'active_users', width: 100, render: (row: Plan) => String(row.active_users ?? 0) },
  { title: '启用', key: 'enabled', width: 80, render: (row: Plan) => (row.enabled ? '是' : '否') },
  {
    title: '操作',
    key: 'actions',
    width: 140,
    render: (row: Plan) =>
      h('div', { style: 'display:flex;gap:8px' }, [
        h(NButton, { text: true, type: 'primary', onClick: () => openEdit(row) }, { default: () => '编辑' }),
        h(
          NButton,
          {
            text: true,
            type: 'error',
            onClick: () => {
              deleteTarget.value = row
              deleteShow.value = true
            },
          },
          { default: () => '删除' },
        ),
      ]),
  },
]

onMounted(load)
</script>

<template>
  <div>
    <PageHeader title="套餐" description="套餐只决定额度与时长，价格仅记录；修改套餐仅影响后续新分配。">
      <template #actions>
        <n-button :loading="loading" @click="load">刷新</n-button>
        <n-button type="primary" @click="openCreate">新建套餐</n-button>
      </template>
    </PageHeader>

    <n-card size="small" :bordered="false">
      <n-data-table
        :columns="columns"
        :data="rows"
        :loading="loading"
        :bordered="false"
        size="small"
        :row-key="(row: Plan) => row.id"
        :pagination="{ pageSize: 10, showSizePicker: true, pageSizes: [10, 20, 50] }"
      >
        <template #empty><div class="muted">暂无套餐，新建后可在用户详情分配。</div></template>
      </n-data-table>
    </n-card>

    <n-modal v-model:show="editShow" preset="card" :title="editMode === 'create' ? '新建套餐' : '编辑套餐'" style="width: 560px">
      <n-form ref="formRef" :model="form" :rules="rules" label-placement="top">
        <n-form-item label="名称" path="name">
          <n-input v-model:value="form.name" placeholder="如 基础版" />
        </n-form-item>
        <n-form-item label="说明">
          <n-input v-model:value="form.description" type="textarea" :rows="2" />
        </n-form-item>
        <div class="editor-grid">
          <n-form-item label="流量额度（GB）" path="traffic_gb">
            <n-input-number v-model:value="form.traffic_gb" :min="0" :step="10" style="width: 100%" />
          </n-form-item>
          <n-form-item label="有效时长（天）" path="duration_days">
            <n-input-number v-model:value="form.duration_days" :min="1" style="width: 100%" />
          </n-form-item>
          <n-form-item label="设备数上限（0 为不限）">
            <n-input-number v-model:value="form.device_limit" :min="0" style="width: 100%" />
          </n-form-item>
          <n-form-item label="限速 Mbps（0 为不限）">
            <n-input-number v-model:value="form.rate_limit_mbps" :min="0" style="width: 100%" />
          </n-form-item>
          <n-form-item label="价格（元，仅记录）">
            <n-input-number v-model:value="form.price_yuan" :min="0" :precision="2" style="width: 100%" />
          </n-form-item>
          <n-form-item label="排序">
            <n-input-number v-model:value="form.sort_order" :min="0" style="width: 100%" />
          </n-form-item>
        </div>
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
      title="删除套餐"
      :message="`确认删除套餐「${deleteTarget?.name || ''}」？存在分配记录时后端会拒绝删除，建议改为停用。`"
      :loading="deleting"
      positive-text="删除"
      @confirm="confirmDelete"
    />
  </div>
</template>
