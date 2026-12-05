<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { api, copyText } from '@/shared/api'
import { message, showError } from '@/shared/ui'
import PageHeader from '@/shared/components/PageHeader.vue'
import StatusTag from '@/shared/components/StatusTag.vue'
import type { MeNode, MeSubscription } from '@/shared/types'

const loading = ref(false)
const nodes = ref<MeNode[]>([])
const subscription = ref<MeSubscription | null>(null)

const grouped = computed(() => {
  const map = new Map<string, MeNode[]>()
  nodes.value.forEach((node) => {
    const key = node.server_name || `服务器 #${node.server_id}`
    if (!map.has(key)) map.set(key, [])
    map.get(key)!.push(node)
  })
  return Array.from(map.entries()).map(([name, items]) => ({ name, items }))
})

async function load() {
  loading.value = true
  try {
    const [n, sub] = await Promise.all([
      api.get<{ items: MeNode[] }>('/api/v1/me/nodes'),
      api.get<MeSubscription>('/api/v1/me/subscription').catch(() => null),
    ])
    nodes.value = n.items || []
    subscription.value = sub
  } catch (err) {
    showError(err)
  } finally {
    loading.value = false
  }
}

async function copy(value: string, label = '已复制') {
  if (!value) {
    message.warning('该节点暂无可用链接')
    return
  }
  try {
    await copyText(value)
    message.success(label)
  } catch {
    message.error('复制失败，请手动选择')
  }
}

onMounted(load)
</script>

<template>
  <div>
    <PageHeader title="我的节点" description="仅显示已授权分类下、且套餐开通的节点；链接可单独复制。">
      <template #actions>
        <n-button :loading="loading" @click="load">刷新</n-button>
        <n-button
          v-if="subscription?.url"
          type="primary"
          @click="copy(subscription.url, '订阅链接已复制')"
        >
          复制订阅链接
        </n-button>
      </template>
    </PageHeader>

    <n-spin :show="loading">
      <n-card v-if="subscription?.url" size="small" :bordered="false" class="section-card" title="订阅链接（base64）">
        <div class="muted" style="margin-bottom: 6px">导入以下链接后，客户端会自动拉取全部节点。</div>
        <n-input :value="subscription.url" readonly type="textarea" :rows="2" class="mono" />
        <div style="margin-top: 8px">
          <n-button size="small" @click="copy(subscription.url, '订阅链接已复制')">一键复制</n-button>
        </div>
      </n-card>

      <div v-if="grouped.length === 0" class="muted" style="padding: 24px 0">
        暂无可见节点。请联系管理员授权分类并分配套餐。
      </div>

      <div v-for="group in grouped" :key="group.name" style="margin-bottom: 16px">
        <div style="font-size: 14px; font-weight: 600; margin-bottom: 8px">{{ group.name }}</div>
        <div class="card-list">
          <n-card v-for="node in group.items" :key="node.client_id" size="small" :bordered="false">
            <template #header>
              <div style="display: flex; align-items: center; gap: 8px">
                <span>{{ node.name }}</span>
                <n-tag size="small" :bordered="false">{{ node.protocol }}</n-tag>
                <n-tag v-if="node.tls_mode && node.tls_mode !== 'none'" size="small" type="success" :bordered="false">
                  {{ node.tls_mode }}
                </n-tag>
              </div>
            </template>
            <template #header-extra>
              <StatusTag :status="'active'" label="可用" />
            </template>
            <div class="muted" style="margin-bottom: 6px">
              {{ node.server_name }}{{ node.server_region ? ` · ${node.server_region}` : '' }} · 端口 {{ node.port }}
            </div>
            <div v-if="node.endpoints && node.endpoints.length > 0">
              <div v-for="(ep, idx) in node.endpoints" :key="ep.id" class="node-endpoint">
                <div style="display: flex; align-items: center; gap: 8px; min-width: 0">
                  <n-tag v-if="ep.is_primary" size="tiny" type="success" :bordered="false">主</n-tag>
                  <span class="mono" style="word-break: break-all">{{ ep.host }}:{{ ep.port }}</span>
                </div>
                <n-button size="tiny" text type="primary" @click="copy((node.share_links || [])[idx] || '', '节点链接已复制')">
                  复制
                </n-button>
              </div>
            </div>
            <div v-else class="muted">暂无入口，请联系管理员。</div>
            <div style="margin-top: 10px">
              <n-button size="small" type="primary" @click="copy(node.primary_link, '节点链接已复制')">复制主链接</n-button>
            </div>
          </n-card>
        </div>
      </div>
    </n-spin>
  </div>
</template>
