<script setup lang="ts">
import { computed, h, onMounted, reactive, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import type { FormInst, FormRules } from 'naive-ui'
import { NButton } from 'naive-ui'
import { api, copyText } from '@/shared/api'
import { dialog, message, showError } from '@/shared/ui'
import { fmtBytes, fmtPercent, fmtTime, fromUnixToInput, toUnix } from '@/shared/format'
import PageHeader from '@/shared/components/PageHeader.vue'
import StatusTag from '@/shared/components/StatusTag.vue'
import ConfirmModal from '@/shared/components/ConfirmModal.vue'
import type {
  AdminSubscription,
  Inbound,
  Plan,
  TrafficPoint,
  UserCategories,
  UserDetail,
  UserPlan,
} from '@/shared/types'

const route = useRoute()
const router = useRouter()
const userId = Number(route.params.id)

const loading = ref(false)
const detail = ref<UserDetail | null>(null)
const categories = ref<UserCategories | null>(null)
const subscription = ref<AdminSubscription | null>(null)
const plans = ref<Plan[]>([])
const inbounds = ref<Inbound[]>([])
const traffic = ref<TrafficPoint[]>([])
const selectedCategories = ref<number[]>([])
const savingCategories = ref(false)
const revealSubscription = ref(false)
const actionLoading = ref('')

const editShow = ref(false)
const editForm = reactive({ role: 'user', status: 'active', email: '', remark: '' })
const editSaving = ref(false)

const resetPwdShow = ref(false)
const resetPwdValue = ref('')
const resettingPwd = ref(false)
const passwordShow = ref(false)
const generatedPassword = ref('')

const assignShow = ref(false)
const assignForm = reactive<{ plan_id: number | null; inbound_ids: number[] }>({ plan_id: null, inbound_ids: [] })
const assigning = ref(false)

const renewShow = ref(false)
const renewForm = reactive<{ plan_id: number | null; days: number; mode: 'extend' | 'reset'; reset_traffic: boolean }>({
  plan_id: null,
  days: 30,
  mode: 'extend',
  reset_traffic: false,
})
const renewing = ref(false)

const adjustShow = ref(false)
const adjustForm = reactive({ traffic_gb: 0, expires_at: '', remark: '' })
const adjusting = ref(false)

const subResetShow = ref(false)
const subResetting = ref(false)
const newSubUrl = ref('')
const newSubShow = ref(false)

const deleteUserShow = ref(false)
const deletingUser = ref(false)

const plan = computed<UserPlan | null>(() => detail.value?.plan || null)
const savedCategories = computed(() => detail.value?.categories || [])
const categoriesLoaded = computed(() => savedCategories.value.length > 0)

const visibleInbounds = computed(() =>
  inbounds.value.filter((i) => i.enabled && savedCategories.value.includes(i.node_category_id)),
)

const categoryOptions = computed(() =>
  (categories.value?.categories || []).map((c) => ({
    label: `${c.name}${c.enabled ? '' : '（已停用）'}`,
    value: c.id,
  })),
)

const planOptions = computed(() =>
  plans.value.filter((p) => p.enabled).map((p) => ({
    label: `${p.name}（${fmtBytes(p.traffic_limit_bytes)} / ${p.duration_days} 天）`,
    value: p.id,
  })),
)

async function load() {
  loading.value = true
  try {
    const [d, c, s, p, i, t] = await Promise.all([
      api.get<UserDetail>(`/api/v1/admin/users/${userId}`),
      api.get<UserCategories>(`/api/v1/admin/users/${userId}/categories`),
      api.get<AdminSubscription>(`/api/v1/admin/users/${userId}/subscription`),
      api.get<{ items: Plan[] }>('/api/v1/admin/plans', { include_disabled: 1 }),
      api.get<{ items: Inbound[] }>('/api/v1/admin/inbounds'),
      api.get<{ items: TrafficPoint[] }>(`/api/v1/admin/users/${userId}/traffic`, { days: 30 }),
    ])
    detail.value = d
    categories.value = c
    subscription.value = s
    plans.value = p.items || []
    inbounds.value = i.items || []
    traffic.value = t.items || []
    selectedCategories.value = [...(c.category_ids || [])]
  } catch (err) {
    showError(err)
  } finally {
    loading.value = false
  }
}

async function saveCategories() {
  savingCategories.value = true
  try {
    await api.put(`/api/v1/admin/users/${userId}/categories`, { category_ids: selectedCategories.value })
    message.success('分类授权已保存；如有生效套餐，受影响机器将在数秒内合并推送')
    await load()
  } catch (err) {
    showError(err)
  } finally {
    savingCategories.value = false
  }
}

function openEdit() {
  if (!detail.value) return
  Object.assign(editForm, {
    role: detail.value.user.role,
    status: detail.value.user.status,
    email: detail.value.user.email,
    remark: detail.value.user.remark,
  })
  editShow.value = true
}

async function saveEdit() {
  editSaving.value = true
  try {
    await api.put(`/api/v1/admin/users/${userId}`, { ...editForm })
    message.success('用户资料已更新')
    editShow.value = false
    await load()
  } catch (err) {
    showError(err)
  } finally {
    editSaving.value = false
  }
}

function toggleStatus() {
  if (!detail.value) return
  const next = detail.value.user.status === 'active' ? 'disabled' : 'active'
  dialog.warning({
    title: next === 'disabled' ? '停用用户' : '启用用户',
    content: `确认${next === 'disabled' ? '停用' : '启用'}用户「${detail.value.user.username}」？`,
    positiveText: '确认',
    negativeText: '取消',
    onPositiveClick: async () => {
      try {
        await api.put(`/api/v1/admin/users/${userId}`, { status: next })
        message.success('状态已更新')
        await load()
      } catch (err) {
        showError(err)
      }
    },
  })
}

function openResetPwd() {
  resetPwdValue.value = ''
  resetPwdShow.value = true
}

async function doResetPwd() {
  resettingPwd.value = true
  try {
    const res = await api.post<{ ok: boolean; password?: string }>(`/api/v1/admin/users/${userId}/password/reset`, {
      password: resetPwdValue.value,
    })
    if (res.password) {
      generatedPassword.value = res.password
      passwordShow.value = true
    }
    message.success('密码已重置，旧登录状态已失效')
    resetPwdShow.value = false
  } catch (err) {
    showError(err)
  } finally {
    resettingPwd.value = false
  }
}

function openAssign() {
  assignForm.plan_id = plans.value.find((p) => p.enabled)?.id ?? null
  assignForm.inbound_ids = visibleInbounds.value.map((i) => i.id)
  assignShow.value = true
}

async function doAssign() {
  if (!assignForm.plan_id) {
    message.warning('请选择套餐')
    return
  }
  assigning.value = true
  try {
    const res = await api.post<{ clients: unknown[]; affected_servers: number[] }>(`/api/v1/admin/users/${userId}/plan`, {
      plan_id: assignForm.plan_id,
      inbound_ids: assignForm.inbound_ids,
    })
    message.success(`套餐已分配，生成/复用 ${res.clients?.length ?? 0} 个凭据`)
    assignShow.value = false
    await load()
  } catch (err) {
    showError(err)
  } finally {
    assigning.value = false
  }
}

function openRenew() {
  renewForm.plan_id = plan.value?.plan_id ?? null
  renewForm.days = plans.value.find((p) => p.id === plan.value?.plan_id)?.duration_days ?? 30
  renewForm.mode = 'extend'
  renewForm.reset_traffic = false
  renewShow.value = true
}

async function doRenew() {
  renewing.value = true
  try {
    await api.post(`/api/v1/admin/users/${userId}/plan/renew`, {
      plan_id: renewForm.plan_id || 0,
      days: renewForm.days,
      mode: renewForm.mode,
      reset_traffic: renewForm.reset_traffic,
    })
    message.success('续费完成')
    renewShow.value = false
    await load()
  } catch (err) {
    showError(err)
  } finally {
    renewing.value = false
  }
}

function openAdjust() {
  if (!plan.value) return
  adjustForm.traffic_gb = Math.round((plan.value.traffic_limit_bytes / 1024 / 1024 / 1024) * 100) / 100
  adjustForm.expires_at = fromUnixToInput(plan.value.expires_at)
  adjustForm.remark = plan.value.remark
  adjustShow.value = true
}

async function doAdjust() {
  adjusting.value = true
  try {
    await api.put(`/api/v1/admin/users/${userId}/plan`, {
      traffic_limit_bytes: Math.round((adjustForm.traffic_gb || 0) * 1024 * 1024 * 1024),
      expires_at: toUnix(adjustForm.expires_at),
      remark: adjustForm.remark,
    })
    message.success('套餐已调整')
    adjustShow.value = false
    await load()
  } catch (err) {
    showError(err)
  } finally {
    adjusting.value = false
  }
}

function resetTraffic() {
  dialog.warning({
    title: '重置流量',
    content: '仅清零当前周期用量，不会修改到期时间。确认继续？',
    positiveText: '重置',
    negativeText: '取消',
    onPositiveClick: async () => {
      try {
        await api.post(`/api/v1/admin/users/${userId}/plan/reset-traffic`)
        message.success('流量已重置')
        await load()
      } catch (err) {
        showError(err)
      }
    },
  })
}

function cancelPlan() {
  dialog.warning({
    title: '取消套餐',
    content: '取消后全部凭据会停用并推送，用户将无法使用节点。确认取消？',
    positiveText: '取消套餐',
    negativeText: '返回',
    onPositiveClick: async () => {
      try {
        await api.del(`/api/v1/admin/users/${userId}/plan`)
        message.success('套餐已取消')
        await load()
      } catch (err) {
        showError(err)
      }
    },
  })
}

async function copySubUrl() {
  if (!subscription.value?.url) return
  try {
    await copyText(subscription.value.url)
    message.success('订阅链接已复制')
  } catch {
    message.error('复制失败')
  }
}

async function doResetSub() {
  subResetting.value = true
  try {
    const res = await api.post<{ url: string; token: string; notice: string }>(
      `/api/v1/admin/users/${userId}/subscription/reset`,
    )
    newSubUrl.value = res.url
    subResetShow.value = false
    newSubShow.value = true
    subscription.value = { has_subscription: true, url: res.url, token_tail: `****${res.token.slice(-4)}` }
  } catch (err) {
    showError(err)
  } finally {
    subResetting.value = false
  }
}

async function doDeleteUser() {
  if (!detail.value) return
  deletingUser.value = true
  try {
    await api.del(`/api/v1/admin/users/${userId}`, { confirm: detail.value.user.username })
    message.success('用户已删除')
    deleteUserShow.value = false
    router.replace('/admin/users')
  } catch (err) {
    showError(err)
  } finally {
    deletingUser.value = false
  }
}

const clientColumns = [
  { title: '节点', key: 'inbound_name', render: (row: any) => row.inbound_name || `#${row.inbound_id}` },
  { title: '服务器', key: 'server_name', width: 130, render: (row: any) => row.server_name || '-' },
  { title: '凭据标识', key: 'email_tag', width: 130, render: (row: any) => h('span', { class: 'mono' }, row.email_tag) },
  { title: '启用', key: 'enabled', width: 80, render: (row: any) => (row.enabled ? '是' : '否') },
  { title: '最近流量', key: 'last_traffic_at', width: 160, render: (row: any) => fmtTime(row.last_traffic_at) },
]

const trafficColumns = [
  { title: '日期', key: 'day', width: 120 },
  { title: '上行', key: 'uplink_bytes', width: 130, render: (row: TrafficPoint) => fmtBytes(row.uplink_bytes) },
  { title: '下行', key: 'downlink_bytes', width: 130, render: (row: TrafficPoint) => fmtBytes(row.downlink_bytes) },
  { title: '合计', key: 'total_bytes', render: (row: TrafficPoint) => fmtBytes(row.total_bytes) },
]

onMounted(load)
</script>

<template>
  <div>
    <PageHeader
      :title="detail ? `用户：${detail.user.username}` : '用户详情'"
      description="管理分类授权、套餐分配、订阅链接与凭据。"
    >
      <template #actions>
        <n-button @click="router.push('/admin/users')">返回列表</n-button>
        <n-button :loading="loading" @click="load">刷新</n-button>
        <n-button @click="openEdit">编辑资料</n-button>
        <n-button @click="openResetPwd">重置密码</n-button>
        <n-button type="error" ghost @click="deleteUserShow = true">删除用户</n-button>
      </template>
    </PageHeader>

    <n-spin :show="loading">
      <template v-if="detail">
        <n-card size="small" :bordered="false" class="section-card" title="基本资料">
          <n-descriptions :column="3" size="small" bordered>
            <n-descriptions-item label="用户名">{{ detail.user.username }}</n-descriptions-item>
            <n-descriptions-item label="角色">{{ detail.user.role === 'admin' ? '管理员' : '普通用户' }}</n-descriptions-item>
            <n-descriptions-item label="状态">
              <StatusTag :status="detail.user.status === 'active' ? 'active' : 'disabled'" />
            </n-descriptions-item>
            <n-descriptions-item label="邮箱">{{ detail.user.email || '-' }}</n-descriptions-item>
            <n-descriptions-item label="最近登录">{{ fmtTime(detail.user.last_login_at) }}</n-descriptions-item>
            <n-descriptions-item label="最近登录 IP">{{ detail.user.last_login_ip || '-' }}</n-descriptions-item>
            <n-descriptions-item label="注册时间">{{ fmtTime(detail.user.created_at) }}</n-descriptions-item>
            <n-descriptions-item label="备注" :span="2">{{ detail.user.remark || '-' }}</n-descriptions-item>
          </n-descriptions>
          <div style="margin-top: 12px; display: flex; gap: 8px">
            <n-button size="small" @click="toggleStatus">{{ detail.user.status === 'active' ? '停用账号' : '启用账号' }}</n-button>
          </div>
        </n-card>

        <n-card size="small" :bordered="false" class="section-card" title="分类授权">
          <n-alert v-if="!categoriesLoaded" type="warning" :bordered="false" style="margin-bottom: 12px">
            该用户尚未被授权任何分类，分配套餐后不会生成任何凭据，用户端也看不到节点。
          </n-alert>
          <div style="display: flex; gap: 12px; align-items: center; flex-wrap: wrap">
            <n-select
              v-model:value="selectedCategories"
              multiple
              :options="categoryOptions"
              placeholder="选择可见分类"
              style="min-width: 360px; flex: 1"
            />
            <n-button type="primary" :loading="savingCategories" @click="saveCategories">保存授权</n-button>
          </div>
          <div class="muted" style="margin-top: 8px">
            保存后：新增分类会补齐凭据，移除分类会停用对应凭据，受影响机器将在数秒内合并推送。
          </div>
        </n-card>

        <n-card size="small" :bordered="false" class="section-card" title="当前套餐">
          <template #header-extra>
            <div style="display: flex; gap: 8px">
              <n-button v-if="!plan" size="small" type="primary" @click="openAssign">分配套餐</n-button>
              <template v-else>
                <n-button size="small" @click="openRenew">续费</n-button>
                <n-button size="small" @click="openAdjust">调整额度/到期</n-button>
                <n-button size="small" @click="resetTraffic">重置流量</n-button>
                <n-button size="small" type="error" ghost @click="cancelPlan">取消套餐</n-button>
              </template>
            </div>
          </template>
          <template v-if="plan">
            <n-descriptions :column="3" size="small" bordered>
              <n-descriptions-item label="套餐">{{ plan.plan_name || `#${plan.plan_id}` }}</n-descriptions-item>
              <n-descriptions-item label="状态"><StatusTag :status="plan.status" /></n-descriptions-item>
              <n-descriptions-item label="到期时间">{{ fmtTime(plan.expires_at) }}</n-descriptions-item>
              <n-descriptions-item label="已用流量">{{ fmtBytes(plan.traffic_used_bytes) }}</n-descriptions-item>
              <n-descriptions-item label="流量额度">{{ fmtBytes(plan.traffic_limit_bytes) }}</n-descriptions-item>
              <n-descriptions-item label="使用比例">
                {{ fmtPercent(plan.traffic_used_bytes, plan.traffic_limit_bytes) }}%
              </n-descriptions-item>
              <n-descriptions-item label="周期开始">{{ fmtTime(plan.period_start) }}</n-descriptions-item>
              <n-descriptions-item label="周期结束">{{ fmtTime(plan.period_end) }}</n-descriptions-item>
              <n-descriptions-item label="开始时间">{{ fmtTime(plan.started_at) }}</n-descriptions-item>
            </n-descriptions>
            <n-progress
              type="line"
              :percentage="fmtPercent(plan.traffic_used_bytes, plan.traffic_limit_bytes)"
              :status="plan.traffic_used_bytes >= plan.traffic_limit_bytes && plan.traffic_limit_bytes > 0 ? 'error' : 'default'"
              style="margin-top: 12px"
            />
          </template>
          <div v-else class="muted">该用户当前没有生效套餐。</div>
        </n-card>

        <n-card size="small" :bordered="false" class="section-card" title="订阅链接">
          <template #header-extra>
            <div style="display: flex; gap: 8px">
              <n-button size="small" @click="revealSubscription = !revealSubscription">
                {{ revealSubscription ? '隐藏完整链接' : '显示完整链接' }}
              </n-button>
              <n-button size="small" :disabled="!subscription?.url" @click="copySubUrl">复制链接</n-button>
              <n-button size="small" type="warning" ghost @click="subResetShow = true">重置订阅</n-button>
            </div>
          </template>
          <template v-if="subscription?.has_subscription">
            <div class="muted" style="margin-bottom: 6px">完整 token 默认掩码显示，复制时使用完整链接。</div>
            <div class="mono" style="word-break: break-all">
              {{ revealSubscription ? subscription.url : subscription.url?.replace(/\/sub\/.*/, `/sub/${subscription.token_tail}`) }}
            </div>
          </template>
          <div v-else class="muted">尚未生成订阅链接。</div>
        </n-card>

        <n-card size="small" :bordered="false" class="section-card" title="节点凭据">
          <n-data-table :columns="clientColumns" :data="detail.clients || []" size="small" :bordered="false" :pagination="{ pageSize: 10 }">
            <template #empty><div class="muted">暂无凭据，分配套餐或保存分类授权后自动生成。</div></template>
          </n-data-table>
        </n-card>

        <n-card size="small" :bordered="false" title="近 30 天流量">
          <n-data-table :columns="trafficColumns" :data="traffic" size="small" :bordered="false" :pagination="{ pageSize: 10 }">
            <template #empty><div class="muted">暂无流量记录</div></template>
          </n-data-table>
        </n-card>
      </template>
    </n-spin>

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
        <n-form-item label="邮箱"><n-input v-model:value="editForm.email" /></n-form-item>
        <n-form-item label="备注"><n-input v-model:value="editForm.remark" type="textarea" :rows="2" /></n-form-item>
      </n-form>
      <template #footer>
        <div style="display: flex; justify-content: flex-end; gap: 8px">
          <n-button @click="editShow = false">取消</n-button>
          <n-button type="primary" :loading="editSaving" @click="saveEdit">保存</n-button>
        </div>
      </template>
    </n-modal>

    <n-modal v-model:show="resetPwdShow" preset="card" title="重置密码" style="width: 460px">
      <n-form label-placement="top">
        <n-form-item label="新密码（留空自动生成）">
          <n-input v-model:value="resetPwdValue" type="password" show-password-on="click" />
        </n-form-item>
      </n-form>
      <template #footer>
        <div style="display: flex; justify-content: flex-end; gap: 8px">
          <n-button @click="resetPwdShow = false">取消</n-button>
          <n-button type="primary" :loading="resettingPwd" @click="doResetPwd">重置</n-button>
        </div>
      </template>
    </n-modal>

    <n-modal v-model:show="passwordShow" preset="card" title="一次性密码" style="width: 460px">
      <n-alert type="warning" :bordered="false" style="margin-bottom: 12px">密码只显示一次，请立即复制。</n-alert>
      <n-input :value="generatedPassword" readonly class="mono" />
      <template #footer>
        <div style="display: flex; justify-content: flex-end; gap: 8px">
          <n-button @click="passwordShow = false">关闭</n-button>
          <n-button
            type="primary"
            @click="copyText(generatedPassword).then(() => message.success('已复制')).catch(() => message.error('复制失败'))"
          >
            复制
          </n-button>
        </div>
      </template>
    </n-modal>

    <n-modal v-model:show="assignShow" preset="card" title="分配套餐" style="width: 560px">
      <n-alert v-if="!categoriesLoaded" type="warning" :bordered="false" style="margin-bottom: 12px">
        该用户没有分类授权，分配后不会生成任何凭据。请先在上方「分类授权」中至少选择一个分类。
      </n-alert>
      <n-form label-placement="top">
        <n-form-item label="套餐">
          <n-select v-model:value="assignForm.plan_id" :options="planOptions" placeholder="选择套餐" />
        </n-form-item>
        <n-form-item :label="`开通节点（当前分类下可见 ${visibleInbounds.length} 个）`">
          <n-select
            v-model:value="assignForm.inbound_ids"
            multiple
            :options="visibleInbounds.map((i) => ({ label: `${i.name}（${i.server_name || ''}）`, value: i.id }))"
            placeholder="选择要开通的节点"
          />
        </n-form-item>
      </n-form>
      <div class="muted">分配后按用户分类在所有选中节点创建凭据；同一用户同时只有一条生效分配。</div>
      <template #footer>
        <div style="display: flex; justify-content: flex-end; gap: 8px">
          <n-button @click="assignShow = false">取消</n-button>
          <n-button type="primary" :loading="assigning" @click="doAssign">确认分配</n-button>
        </div>
      </template>
    </n-modal>

    <n-modal v-model:show="renewShow" preset="card" title="续费 / 重置周期" style="width: 500px">
      <n-form label-placement="top">
        <n-form-item label="套餐">
          <n-select v-model:value="renewForm.plan_id" :options="planOptions" placeholder="保持当前套餐" clearable />
        </n-form-item>
        <n-form-item label="天数">
          <n-input-number v-model:value="renewForm.days" :min="1" style="width: 100%" />
        </n-form-item>
        <n-form-item label="方式">
          <n-radio-group v-model:value="renewForm.mode">
            <n-radio-button value="extend">延长到期</n-radio-button>
            <n-radio-button value="reset">重置周期</n-radio-button>
          </n-radio-group>
        </n-form-item>
        <n-form-item label="同时清零流量">
          <n-switch v-model:value="renewForm.reset_traffic" />
        </n-form-item>
      </n-form>
      <template #footer>
        <div style="display: flex; justify-content: flex-end; gap: 8px">
          <n-button @click="renewShow = false">取消</n-button>
          <n-button type="primary" :loading="renewing" @click="doRenew">确认续费</n-button>
        </div>
      </template>
    </n-modal>

    <n-modal v-model:show="adjustShow" preset="card" title="调整额度 / 到期时间" style="width: 480px">
      <n-form label-placement="top">
        <n-form-item label="流量额度（GB）">
          <n-input-number v-model:value="adjustForm.traffic_gb" :min="0" :step="10" style="width: 100%" />
        </n-form-item>
        <n-form-item label="到期时间">
          <n-date-picker v-model:formatted-value="adjustForm.expires_at" type="datetime" value-format="yyyy-MM-ddTHH:mm" style="width: 100%" />
        </n-form-item>
        <n-form-item label="备注"><n-input v-model:value="adjustForm.remark" /></n-form-item>
      </n-form>
      <template #footer>
        <div style="display: flex; justify-content: flex-end; gap: 8px">
          <n-button @click="adjustShow = false">取消</n-button>
          <n-button type="primary" :loading="adjusting" @click="doAdjust">保存</n-button>
        </div>
      </template>
    </n-modal>

    <ConfirmModal
      v-model:show="subResetShow"
      title="重置订阅链接"
      message="重置后旧订阅链接立即失效，客户端需更新为新链接。确认继续？"
      :loading="subResetting"
      positive-text="重置"
      @confirm="doResetSub"
    />

    <n-modal v-model:show="newSubShow" preset="card" title="新的订阅链接" style="width: 560px">
      <n-alert type="warning" :bordered="false" style="margin-bottom: 12px">旧链接已失效，请复制新链接。</n-alert>
      <n-input :value="newSubUrl" readonly type="textarea" :rows="3" class="mono" />
      <template #footer>
        <div style="display: flex; justify-content: flex-end; gap: 8px">
          <n-button @click="newSubShow = false">关闭</n-button>
          <n-button type="primary" @click="copyText(newSubUrl).then(() => message.success('已复制')).catch(() => message.error('复制失败'))">
            复制链接
          </n-button>
        </div>
      </template>
    </n-modal>

    <ConfirmModal
      v-model:show="deleteUserShow"
      title="删除用户"
      :message="`将删除用户「${detail?.user.username || ''}」及其凭据与套餐分配，不可恢复。请输入用户名确认。`"
      :confirm-word="detail?.user.username"
      :loading="deletingUser"
      positive-text="删除"
      @confirm="doDeleteUser"
    />
  </div>
</template>
