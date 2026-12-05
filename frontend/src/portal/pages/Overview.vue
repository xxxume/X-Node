<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import { api, copyText } from '@/shared/api'
import { message, showError } from '@/shared/ui'
import { fmtBytes, fmtPercent, fmtTime } from '@/shared/format'
import PageHeader from '@/shared/components/PageHeader.vue'
import StatusTag from '@/shared/components/StatusTag.vue'
import type { MeNode, MePlanView, MeProfile, MeSubscription } from '@/shared/types'

const router = useRouter()
const loading = ref(false)
const profile = ref<MeProfile | null>(null)
const planData = ref<MePlanView | null>(null)
const subscription = ref<MeSubscription | null>(null)
const nodes = ref<MeNode[]>([])

const plan = computed(() => planData.value?.plan || null)
const usedPercent = computed(() => {
  if (planData.value?.used_percent !== undefined) return planData.value.used_percent
  if (!plan.value) return 0
  return fmtPercent(plan.value.traffic_used_bytes, plan.value.traffic_limit_bytes)
})
const remainingBytes = computed(() => {
  if (planData.value?.remaining_bytes !== undefined) return planData.value.remaining_bytes
  if (!plan.value) return 0
  return Math.max(0, plan.value.traffic_limit_bytes - plan.value.traffic_used_bytes)
})
const remainingDays = computed(() => {
  if (planData.value?.remaining_days !== undefined) return planData.value.remaining_days
  if (!plan.value) return 0
  return Math.max(0, Math.ceil((plan.value.expires_at - Date.now() / 1000) / 86400))
})

async function load() {
  loading.value = true
  try {
    const [p, pl, sub, n] = await Promise.all([
      api.get<MeProfile>('/api/v1/me/profile'),
      api.get<MePlanView>('/api/v1/me/plan'),
      api.get<MeSubscription>('/api/v1/me/subscription').catch(() => null),
      api.get<{ items: MeNode[] }>('/api/v1/me/nodes').catch(() => ({ items: [] })),
    ])
    profile.value = p
    planData.value = pl
    subscription.value = sub
    nodes.value = n.items || []
  } catch (err) {
    showError(err)
  } finally {
    loading.value = false
  }
}

async function copySub() {
  if (!subscription.value?.url) return
  try {
    await copyText(subscription.value.url)
    message.success('订阅链接已复制')
  } catch {
    message.error('复制失败')
  }
}

onMounted(load)
</script>

<template>
  <div>
    <PageHeader :title="`你好，${profile?.user?.username || '用户'}`" description="查看套餐用量、到期时间与订阅链接。">
      <template #actions>
        <n-button :loading="loading" @click="load">刷新</n-button>
        <n-button type="primary" @click="router.push('/portal/nodes')">查看我的节点</n-button>
      </template>
    </PageHeader>

    <n-spin :show="loading">
      <n-alert v-if="planData?.expired" type="error" :bordered="false" style="margin-bottom: 16px">
        套餐已过期，节点凭据不再下发。请联系管理员续费。
      </n-alert>
      <n-alert v-else-if="planData?.over_quota" type="warning" :bordered="false" style="margin-bottom: 16px">
        流量已超出额度，当前策略：{{ planData.over_quota_policy || '由管理员设置' }}。
      </n-alert>

      <n-card size="small" :bordered="false" class="section-card" title="当前套餐">
        <template v-if="plan">
          <div class="stat-grid" style="margin-bottom: 16px">
            <div>
              <div class="stat-label">套餐</div>
              <div class="stat-value" style="font-size: 18px">{{ plan.plan_name || `#${plan.plan_id}` }}</div>
              <div class="stat-sub"><StatusTag :status="plan.status" /></div>
            </div>
            <div>
              <div class="stat-label">已用流量</div>
              <div class="stat-value">{{ fmtBytes(plan.traffic_used_bytes) }}</div>
              <div class="stat-sub">总额度 {{ fmtBytes(plan.traffic_limit_bytes) }}</div>
            </div>
            <div>
              <div class="stat-label">剩余流量</div>
              <div class="stat-value">{{ fmtBytes(remainingBytes) }}</div>
              <div class="stat-sub">使用 {{ usedPercent }}%</div>
            </div>
            <div>
              <div class="stat-label">到期时间</div>
              <div class="stat-value" style="font-size: 18px">{{ fmtTime(plan.expires_at) }}</div>
              <div class="stat-sub">剩余 {{ remainingDays }} 天</div>
            </div>
          </div>
          <n-progress
            type="line"
            :percentage="usedPercent"
            :status="plan.traffic_limit_bytes > 0 && plan.traffic_used_bytes >= plan.traffic_limit_bytes ? 'error' : 'default'"
            :indicator-placement="'outside'"
          />
        </template>
        <div v-else class="muted">尚未开通套餐，请联系管理员分配。</div>
      </n-card>

      <n-card size="small" :bordered="false" class="section-card" title="订阅链接">
        <template v-if="subscription?.url">
          <div class="muted" style="margin-bottom: 6px">
            将链接导入客户端即可获取 base64 编码的节点列表；请勿泄露给他人。
          </div>
          <n-input :value="subscription.url" readonly type="textarea" :rows="2" class="mono" />
          <div style="margin-top: 8px; display: flex; gap: 8px; align-items: center">
            <n-button type="primary" size="small" @click="copySub">复制订阅链接</n-button>
            <StatusTag :status="subscription.enabled ? 'active' : 'disabled'" :label="subscription.enabled ? '订阅已启用' : '订阅已停用'" />
          </div>
        </template>
        <div v-else class="muted">暂无订阅链接，请联系管理员或等待套餐分配。</div>
      </n-card>

      <n-card size="small" :bordered="false" title="节点概览">
        <div style="display: flex; align-items: center; justify-content: space-between; flex-wrap: wrap; gap: 12px">
          <div>
            <div class="stat-label">当前可见节点</div>
            <div class="stat-value">{{ nodes.length }} 个</div>
          </div>
          <n-button @click="router.push('/portal/nodes')">查看节点与链接</n-button>
        </div>
      </n-card>
    </n-spin>
  </div>
</template>
