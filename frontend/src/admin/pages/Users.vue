<script setup lang="ts">
import { computed, h, onMounted, reactive, ref } from 'vue'
import { useRouter } from 'vue-router'
import type { FormInst, FormRules } from 'naive-ui'
import { NButton, NDropdown } from 'naive-ui'
import { api, copyText } from '@/shared/api'
import { dialog, message, showError } from '@/shared/ui'
import { fmtBytes, fmtPercent, fmtTime } from '@/shared/format'
import PageHeader from '@/shared/components/PageHeader.vue'
import StatusTag from '@/shared/components/StatusTag.vue'
import ConfirmModal from '@/shared/components/ConfirmModal.vue'
import type { Paged, User, UserPlan } from '@/shared/types'

type UserRow = User & { plan?: UserPlan | null }

const router = useRouter()
const loading = ref(false)
const rows = ref<UserRow[]>([])
const total = ref(0)
const page = ref(1)
const pageSize = ref(20)
const filters = reactive({ q: '', role: '', status: '', has_plan: '' })

const createShow = ref(false)
const createFormRef = ref<FormInst | null>(null)
const creating = ref(false)
const createForm = reactive({ username: '', password: '', role: 'user', email: '', remark: '' })

const editShow = ref(false)
const editId = ref(0)
const editForm = reactive({ role: 'user', status: 'active', email: '', remark: '' })
const editSaving = ref(false)

const resetShow = ref(false)
const resetTarget = ref<UserRow | null>(null)
const resetPassword = ref('')
const resetting = ref(false)

const passwordShow = ref(false)
const generatedPassword = ref('')
const generatedUser = ref('')

const deleteShow = ref(false)
const deleteTarget = ref<UserRow | null>(null)
const deleting = ref(false)
const busyId = ref(0)

const createRules: FormRules = {
  username: [
    { required: true, message: '请输入用户名', trigger: ['input', 'blur'] },
    { pattern: /^[A-Za-z0-9_-]{3,32}$/, message: '3-32 位字母、数字、下划线或短横线', trigger: ['input', 'blur'] },
  ],
}

async function load() {
  loading.value = true
  try {
    const data = await api.get<Paged<UserRow>>('/api/v1/admin/users', {
      q: filters.q,
      role: filters.role,
      status: filters.status,
      has_plan: filters.has_plan === '' ? undefined : filters.has_plan,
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
  Object.assign(createForm, { username: '', password: '', role: 'user', email: '', remark: '' })
  createShow.value = true
}

async function doCreate() {
  try {
    await createFormRef.value?.validate()
  } catch {
    return
  }
  creating.value = true
  try {
    const res = await api.post<{ user: User; password?: string; notice?: string }>('/api/v1/admin/users', {
      username: createForm.username.trim(),
      password: createForm.password,
      role: createForm.role,
      email: createForm.email,
      remark: createForm.remark,
    })
    if (res.password) {
      generatedUser.value = res.user.username
      generatedPassword.value = res.password
      passwordShow.value = true
    }
    message.success('用户已创建')
    createShow.value = false
    await load()
  } catch (err) {
    showError(err)
  } finally {
    creating.value = false
  }
}

function openEdit(row: UserRow) {
  editId.value = row.id
  Object.assign(editForm, { role: row.role, status: row.status, email: row.email, remark: row.remark })
  editShow.value = true
}

async function saveEdit() {
  editSaving.value = true
  try {
    await api.put(`/api/v1/admin/users/${editId.value}`, { ...editForm })
    message.success('用户已更新')
    editShow.value = false
    await load()
  } catch (err) {
    showError(err)
  } finally {
    editSaving.value = false
  }
}

function toggleStatus(row: UserRow) {
  const next = row.status === 'active' ? 'disabled' : 'active'
  dialog.warning({
    title: next === 'disabled' ? '停用用户' : '启用用户',
    content: `确认${next === 'disabled' ? '停用' : '启用'}用户「${row.username}」？${
      next === 'disabled' ? '停用后其凭据会失效且订阅立即返回 403。' : ''
    }`,
    positiveText: '确认',
    negativeText: '取消',
    onPositiveClick: async () => {
      busyId.value = row.id
      try {
        await api.put(`/api/v1/admin/users/${row.id}`, { status: next })
        message.success('状态已更新')
        await load()
      } catch (err) {
        showError(err)
      } finally {
        busyId.value = 0
      }
    },
  })
}

function openReset(row: UserRow) {
  resetTarget.value = row
  resetPassword.value = ''
  resetShow.value = true
}

async function doReset() {
  if (!resetTarget.value) return
  resetting.value = true
  try {
    const res = await api.post<{ ok: boolean; password?: string; notice?: string }>(
      `/api/v1/admin/users/${resetTarget.value.id}/password/reset`,
      { password: resetPassword.value },
    )
    if (res.password) {
      generatedUser.value = resetTarget.value.username
      generatedPassword.value = res.password
      passwordShow.value = true
    }
    message.success('密码已重置')
    resetShow.value = false
  } catch (err) {
    showError(err)
  } finally {
    resetting.value = false
  }
}

async function confirmDelete() {
  if (!deleteTarget.value) return
  deleting.value = true
  try {
    await api.del(`/api/v1/admin/users/${deleteTarget.value.id}`, { confirm: deleteTarget.value.username })
    message.success('用户已删除')
    deleteShow.value = false
    deleteTarget.value = null
    await load()
  } catch (err) {
    showError(err)
  } finally {
    deleting.value = false
  }
}

async function copyPassword() {
  try {
    await copyText(generatedPassword.value)
    message.success('已复制')
  } catch {
    message.error('复制失败')
  }
}

const columns = computed(() => [
  { title: '用户名', key: 'username', width: 140 },
  {
    title: '角色',
    key: 'role',
    width: 90,
    render: (row: UserRow) => (row.role === 'admin' ? '管理员' : '普通用户'),
  },
  {
    title: '状态',
    key: 'status',
    width: 90,
    render: (row: UserRow) => h(StatusTag, { status: row.status === 'active' ? 'active' : 'disabled' }),
  },
  { title: '当前套餐', key: 'plan', width: 140, render: (row: UserRow) => row.plan?.plan_name || '-' },
  {
    title: '已用 / 总量',
    key: 'traffic',
    width: 190,
    render: (row: UserRow) => {
      if (!row.plan) return '-'
      return `${fmtBytes(row.plan.traffic_used_bytes)} / ${fmtBytes(row.plan.traffic_limit_bytes)}（${fmtPercent(
        row.plan.traffic_used_bytes,
        row.plan.traffic_limit_bytes,
      )}%）`
    },
  },
  { title: '到期时间', key: 'expires', width: 150, render: (row: UserRow) => fmtTime(row.plan?.expires_at || 0) },
  { title: '最近登录', key: 'last_login_at', width: 150, render: (row: UserRow) => fmtTime(row.last_login_at) },
  {
    title: '操作',
    key: 'actions',
    width: 250,
    render: (row: UserRow) =>
      h('div', { style: 'display:flex;gap:8px;align-items:center' }, [
        h(
          NButton,
          { text: true, type: 'primary', onClick: () => router.push(`/admin/users/${row.id}`) },
          { default: () => '详情' },
        ),
        h(NButton, { text: true, onClick: () => openEdit(row) }, { default: () => '编辑' }),
        h(
          NButton,
          { text: true, loading: busyId.value === row.id, onClick: () => toggleStatus(row) },
          { default: () => (row.status === 'active' ? '停用' : '启用') },
        ),
        h(
          NDropdown,
          {
            trigger: 'click',
            options: [
              { label: '重置密码', key: 'password' },
              { label: '删除用户', key: 'delete' },
            ],
            onSelect: (key: string) => {
              if (key === 'password') openReset(row)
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

onMounted(load)
</script>

<template>
  <div>
    <PageHeader title="用户" description="管理用户资料、分类授权与套餐；普通用户需被授权分类后才会生成节点凭据。">
      <template #actions>
        <n-button :loading="loading" @click="load">刷新</n-button>
        <n-button type="primary" @click="openCreate">新建用户</n-button>
      </template>
    </PageHeader>

    <n-card size="small" :bordered="false">
      <div class="toolbar">
        <n-input v-model:value="filters.q" placeholder="搜索用户名 / 邮箱" clearable style="width: 220px" @keyup.enter="load" />
        <n-select
          v-model:value="filters.role"
          placeholder="角色"
          clearable
          style="width: 130px"
          :options="[
            { label: '管理员', value: 'admin' },
            { label: '普通用户', value: 'user' },
          ]"
        />
        <n-select
          v-model:value="filters.status"
          placeholder="状态"
          clearable
          style="width: 130px"
          :options="[
            { label: '正常', value: 'active' },
            { label: '已停用', value: 'disabled' },
          ]"
        />
        <n-select
          v-model:value="filters.has_plan"
          placeholder="套餐筛选"
          clearable
          style="width: 150px"
          :options="[
            { label: '有生效套餐', value: 'true' },
            { label: '无生效套餐', value: 'false' },
          ]"
        />
        <n-button @click="() => { page = 1; load() }">查询</n-button>
        <n-button
          text
          @click="() => { filters.q = ''; filters.role = ''; filters.status = ''; filters.has_plan = ''; page = 1; load() }"
        >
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
        :row-key="(row: UserRow) => row.id"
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
        <template #empty><div class="muted">暂无用户</div></template>
      </n-data-table>
    </n-card>

    <n-modal v-model:show="createShow" preset="card" title="新建用户" style="width: 520px">
      <n-form ref="createFormRef" :model="createForm" :rules="createRules" label-placement="top">
        <n-form-item label="用户名" path="username">
          <n-input v-model:value="createForm.username" placeholder="3-32 位字母/数字/下划线" />
        </n-form-item>
        <n-form-item label="密码（留空自动生成）">
          <n-input v-model:value="createForm.password" type="password" show-password-on="click" placeholder="留空则随机生成" />
        </n-form-item>
        <n-form-item label="角色">
          <n-select
            v-model:value="createForm.role"
            :options="[
              { label: '普通用户', value: 'user' },
              { label: '管理员', value: 'admin' },
            ]"
          />
        </n-form-item>
        <n-form-item label="邮箱">
          <n-input v-model:value="createForm.email" />
        </n-form-item>
        <n-form-item label="备注">
          <n-input v-model:value="createForm.remark" type="textarea" :rows="2" />
        </n-form-item>
      </n-form>
      <template #footer>
        <div style="display: flex; justify-content: flex-end; gap: 8px">
          <n-button @click="createShow = false">取消</n-button>
          <n-button type="primary" :loading="creating" @click="doCreate">创建</n-button>
        </div>
      </template>
    </n-modal>

    <n-modal v-model:show="editShow" preset="card" title="编辑用户" style="width: 480px">
      <n-form label-placement="top">
        <n-form-item label="角色">
          <n-select
            v-model:value="editForm.role"
            :options="[
              { label: '普通用户', value: 'user' },
              { label: '管理员', value: 'admin' },
            ]"
          />
        </n-form-item>
        <n-form-item label="状态">
          <n-select
            v-model:value="editForm.status"
            :options="[
              { label: '正常', value: 'active' },
              { label: '停用', value: 'disabled' },
            ]"
          />
        </n-form-item>
        <n-form-item label="邮箱">
          <n-input v-model:value="editForm.email" />
        </n-form-item>
        <n-form-item label="备注">
          <n-input v-model:value="editForm.remark" type="textarea" :rows="2" />
        </n-form-item>
      </n-form>
      <template #footer>
        <div style="display: flex; justify-content: flex-end; gap: 8px">
          <n-button @click="editShow = false">取消</n-button>
          <n-button type="primary" :loading="editSaving" @click="saveEdit">保存</n-button>
        </div>
      </template>
    </n-modal>

    <n-modal v-model:show="resetShow" preset="card" :title="`重置密码：${resetTarget?.username || ''}`" style="width: 460px">
      <n-form label-placement="top">
        <n-form-item label="新密码（留空自动生成）">
          <n-input v-model:value="resetPassword" type="password" show-password-on="click" placeholder="留空则随机生成" />
        </n-form-item>
      </n-form>
      <template #footer>
        <div style="display: flex; justify-content: flex-end; gap: 8px">
          <n-button @click="resetShow = false">取消</n-button>
          <n-button type="primary" :loading="resetting" @click="doReset">重置</n-button>
        </div>
      </template>
    </n-modal>

    <n-modal v-model:show="passwordShow" preset="card" title="一次性密码" style="width: 480px">
      <n-alert type="warning" :bordered="false" style="margin-bottom: 12px">
        用户 {{ generatedUser }} 的密码只显示一次，请立即复制并转交。
      </n-alert>
      <n-input :value="generatedPassword" readonly class="mono" />
      <template #footer>
        <div style="display: flex; justify-content: flex-end; gap: 8px">
          <n-button @click="passwordShow = false">关闭</n-button>
          <n-button type="primary" @click="copyPassword">复制密码</n-button>
        </div>
      </template>
    </n-modal>

    <ConfirmModal
      v-model:show="deleteShow"
      title="删除用户"
      :message="`将删除用户「${deleteTarget?.username || ''}」及其凭据与套餐分配，不可恢复。请输入用户名确认。`"
      :confirm-word="deleteTarget?.username"
      :loading="deleting"
      positive-text="删除"
      @confirm="confirmDelete"
    />
  </div>
</template>
