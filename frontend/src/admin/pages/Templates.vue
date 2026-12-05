<script setup lang="ts">
import { h, onMounted, reactive, ref } from 'vue'
import { useRouter } from 'vue-router'
import type { FormInst, FormRules } from 'naive-ui'
import { NButton } from 'naive-ui'
import { api } from '@/shared/api'
import { message, showError } from '@/shared/ui'
import { fmtTime } from '@/shared/format'
import PageHeader from '@/shared/components/PageHeader.vue'
import ConfirmModal from '@/shared/components/ConfirmModal.vue'
import type { Template } from '@/shared/types'

const router = useRouter()
const loading = ref(false)
const rows = ref<Template[]>([])
const filters = reactive({ q: '', protocol: '', enabled: '' })

const cloneShow = ref(false)
const cloneSource = ref<Template | null>(null)
const cloneName = ref('')
const cloning = ref(false)

const deleteShow = ref(false)
const deleteTarget = ref<Template | null>(null)
const deleting = ref(false)

async function load() {
  loading.value = true
  try {
    const data = await api.get<{ items: Template[] }>('/api/v1/admin/templates', {
      q: filters.q,
      protocol: filters.protocol,
      enabled: filters.enabled === '' ? undefined : filters.enabled,
    })
    rows.value = data.items || []
  } catch (err) {
    showError(err)
  } finally {
    loading.value = false
  }
}

function openClone(row: Template) {
  cloneSource.value = row
  cloneName.value = `${row.name}-copy`
  cloneShow.value = true
}

async function doClone() {
  if (!cloneSource.value) return
  cloning.value = true
  try {
    await api.post(`/api/v1/admin/templates/${cloneSource.value.id}/clone`, { name: cloneName.value.trim() })
    message.success('模板已复制')
    cloneShow.value = false
    await load()
  } catch (err) {
    showError(err)
  } finally {
    cloning.value = false
  }
}

async function confirmDelete() {
  if (!deleteTarget.value) return
  deleting.value = true
  try {
    await api.del(`/api/v1/admin/templates/${deleteTarget.value.id}`)
    message.success('模板已删除')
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
  { title: '名称', key: 'name', width: 200 },
  { title: '协议', key: 'protocol', width: 110 },
  { title: '版本', key: 'version', width: 80, render: (row: Template) => `v${row.version}` },
  { title: '类型', key: 'is_builtin', width: 90, render: (row: Template) => (row.is_builtin ? '内置' : '自定义') },
  { title: '引用节点', key: 'inbound_count', width: 90, render: (row: Template) => String(row.inbound_count ?? 0) },
  { title: '启用', key: 'enabled', width: 80, render: (row: Template) => (row.enabled ? '是' : '否') },
  { title: '更新时间', key: 'updated_at', width: 150, render: (row: Template) => fmtTime(row.updated_at) },
  {
    title: '操作',
    key: 'actions',
    width: 200,
    render: (row: Template) =>
      h('div', { style: 'display:flex;gap:8px' }, [
        h(
          NButton,
          { text: true, type: 'primary', onClick: () => router.push(`/admin/templates/${row.id}`) },
          { default: () => '编辑' },
        ),
        h(NButton, { text: true, onClick: () => openClone(row) }, { default: () => '克隆' }),
        row.is_builtin
          ? h('span', { class: 'muted' }, '内置不可删')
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
    <PageHeader title="模板" description="模板包含整份 sing-box 服务端配置与单条分享链接；修改不会自动下发。">
      <template #actions>
        <n-button :loading="loading" @click="load">刷新</n-button>
        <n-button type="primary" @click="router.push('/admin/templates/new')">新建模板</n-button>
      </template>
    </PageHeader>

    <n-card size="small" :bordered="false">
      <div class="toolbar">
        <n-input v-model:value="filters.q" placeholder="搜索名称" clearable style="width: 200px" @keyup.enter="load" />
        <n-select
          v-model:value="filters.protocol"
          placeholder="协议"
          clearable
          style="width: 150px"
          :options="[
            { label: 'vless', value: 'vless' },
            { label: 'vmess', value: 'vmess' },
            { label: 'trojan', value: 'trojan' },
            { label: 'hysteria2', value: 'hysteria2' },
            { label: 'tuic', value: 'tuic' },
            { label: 'anytls', value: 'anytls' },
            { label: 'shadowsocks', value: 'shadowsocks' },
            { label: 'mixed', value: 'mixed' },
          ]"
        />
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
        <n-button text @click="() => { filters.q = ''; filters.protocol = ''; filters.enabled = ''; load() }">重置</n-button>
      </div>

      <n-data-table
        :columns="columns"
        :data="rows"
        :loading="loading"
        :bordered="false"
        size="small"
        :row-key="(row: Template) => row.id"
        :pagination="{ pageSize: 10, showSizePicker: true, pageSizes: [10, 20, 50] }"
      >
        <template #empty><div class="muted">暂无模板</div></template>
      </n-data-table>
    </n-card>

    <n-modal v-model:show="cloneShow" preset="card" title="克隆模板" style="width: 420px">
      <n-form label-placement="top">
        <n-form-item label="新模板名称">
          <n-input v-model:value="cloneName" placeholder="请输入名称" />
        </n-form-item>
      </n-form>
      <template #footer>
        <div style="display: flex; justify-content: flex-end; gap: 8px">
          <n-button @click="cloneShow = false">取消</n-button>
          <n-button type="primary" :loading="cloning" @click="doClone">创建副本</n-button>
        </div>
      </template>
    </n-modal>

    <ConfirmModal
      v-model:show="deleteShow"
      title="删除模板"
      :message="`确认删除模板「${deleteTarget?.name || ''}」？被节点引用时后端会拒绝删除。`"
      :loading="deleting"
      positive-text="删除"
      @confirm="confirmDelete"
    />
  </div>
</template>
