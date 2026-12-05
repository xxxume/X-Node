<script setup lang="ts">
import { computed } from 'vue'

const props = defineProps<{ status?: string; label?: string; kind?: 'server' | 'sync' | 'push' | 'backup' | 'remote' | 'plan' }>()

const map: Record<string, { type: 'success' | 'warning' | 'error' | 'info' | 'default'; text: string }> = {
  online: { type: 'success', text: '在线' },
  offline: { type: 'error', text: '离线' },
  unknown: { type: 'default', text: '未知' },
  in_sync: { type: 'success', text: '已同步' },
  pending: { type: 'warning', text: '待同步' },
  failed: { type: 'error', text: '同步失败' },
  success: { type: 'success', text: '成功' },
  ok: { type: 'success', text: '成功' },
  running: { type: 'info', text: '进行中' },
  timeout: { type: 'error', text: '超时' },
  skipped: { type: 'default', text: '已跳过' },
  complete: { type: 'success', text: '完整' },
  tampered: { type: 'error', text: '已篡改' },
  invalid_token: { type: 'error', text: 'Token 无效' },
  ua_blocked: { type: 'warning', text: 'UA 受限' },
  invalid: { type: 'error', text: '无效' },
  active: { type: 'success', text: '生效中' },
  expired: { type: 'default', text: '已过期' },
  depleted: { type: 'error', text: '流量用尽' },
  canceled: { type: 'default', text: '已取消' },
  disabled: { type: 'default', text: '已停用' },
}

const info = computed(() => map[props.status || ''] || { type: 'default' as const, text: props.status || '-' })
</script>

<template>
  <n-tag :type="info.type" size="small" :bordered="false">{{ label || info.text }}</n-tag>
</template>
