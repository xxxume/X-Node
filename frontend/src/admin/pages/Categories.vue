<script setup lang="ts">
import { h, onMounted, reactive, ref } from 'vue'
import type { FormInst, FormRules } from 'naive-ui'
import { NButton } from 'naive-ui'
import { api } from '@/shared/api'
import { message, showError } from '@/shared/ui'
import PageHeader from '@/shared/components/PageHeader.vue'
import ConfirmModal from '@/shared/components/ConfirmModal.vue'
import type { NodeCategory } from '@/shared/types'

const loading = ref(false)
const rows = ref<NodeCategory[]>([])
const editShow = ref(false)
const editMode = ref<'create' | 'edit'>('create')
const editId = ref(0)
const saving = ref(false)
const formRef = ref<FormInst | null>(null)
const form = reactive({ name: '', sort_order: 0, remark: '', enabled: true })

const deleteShow = ref(false)
const deleteTarget = ref<NodeCategory | null>(null)
const deleting = ref(false)

const rules: FormRules = {
  name: { required: true, message: '请输入分类名称', trigger: ['input', 'blur'] },
}

async function load() {
  loading.value = true
  try {
    const data = await api.get<{ items: NodeCategory[] }>('/api/v1/admin/node-categories', { include_disabled: 1 })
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
  Object.assign(form, { name: '', sort_order: rows.value.length, remark: '', enabled: true })
  editShow.value = true
}

function openEdit(row: NodeCategory) {
  editMode.value = 'edit'
  editId.value = row.id
  Object.assign(form, { name: row.name, sort_order: row.sort_order, remark: row.remark, enabled: row.enabled })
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
      await api.post('/api/v1/admin/node-categories', { ...form, name: form.name.trim() })
      message.success('分类已创建')
    } else {
      await api.put(`/api/v1/admin/node-categories/${editId.value}`, { ...form, name: form.name.trim() })
      message.success('分类已更新')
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
    await api.del(`/api/v1/admin/node-categories/${deleteTarget.value.id}`)
    message.success('分类已删除，其下节点已回落到「共享」')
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
  { title: '名称', key: 'name', render: (row: NodeCategory) => row.name + (row.is_default ? '（默认）' : '') },
  { title: '排序', key: 'sort_order', width: 90 },
  { title: '备注', key: 'remark', render: (row: NodeCategory) => row.remark || '-' },
  { title: '启用', key: 'enabled', width: 80, render: (row: NodeCategory) => (row.enabled ? '是' : '否') },
  {
    title: '操作',
    key: 'actions',
    width: 160,
    render: (row: NodeCategory) =>
      h('div', { style: 'display:flex;gap:8px' }, [
        h(NButton, { text: true, type: 'primary', onClick: () => openEdit(row) }, { default: () => '编辑' }),
        row.is_default
          ? null
          : h(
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
    <PageHeader title="节点分类" description="用户需被授权分类后才能看到该分类下的节点；删除分类时节点回落到「共享」。">
      <template #actions>
        <n-button :loading="loading" @click="load">刷新</n-button>
        <n-button type="primary" @click="openCreate">新建分类</n-button>
      </template>
    </PageHeader>

    <n-card size="small" :bordered="false">
      <n-data-table
        :columns="columns"
        :data="rows"
        :loading="loading"
        :bordered="false"
        size="small"
        :row-key="(row: NodeCategory) => row.id"
        :pagination="{ pageSize: 10, showSizePicker: true, pageSizes: [10, 20, 50] }"
      >
        <template #empty><div class="muted">暂无分类</div></template>
      </n-data-table>
    </n-card>

    <n-modal v-model:show="editShow" preset="card" :title="editMode === 'create' ? '新建分类' : '编辑分类'" style="width: 460px">
      <n-form ref="formRef" :model="form" :rules="rules" label-placement="top">
        <n-form-item label="名称" path="name">
          <n-input v-model:value="form.name" placeholder="如 高级节点" />
        </n-form-item>
        <n-form-item label="排序">
          <n-input-number v-model:value="form.sort_order" :min="0" style="width: 100%" />
        </n-form-item>
        <n-form-item label="备注">
          <n-input v-model:value="form.remark" type="textarea" :rows="2" />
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
      title="删除分类"
      :message="`删除分类「${deleteTarget?.name || ''}」后，其下节点将回落到「共享」，已授权该分类的用户会失去对应节点。`"
      :loading="deleting"
      positive-text="删除"
      @confirm="confirmDelete"
    />
  </div>
</template>
