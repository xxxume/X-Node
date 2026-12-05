<script setup lang="ts">
import { computed, ref, watch } from 'vue'

const props = withDefaults(
  defineProps<{
    show: boolean
    title: string
    message?: string
    confirmWord?: string
    confirmWordLabel?: string
    requireCheck?: string
    positiveText?: string
    loading?: boolean
    danger?: boolean
  }>(),
  {
    positiveText: '确认',
    loading: false,
    danger: true,
  },
)

const emit = defineEmits<{
  (e: 'update:show', value: boolean): void
  (e: 'confirm'): void
}>()

const text = ref('')
const checked = ref(false)

watch(
  () => props.show,
  (visible) => {
    if (visible) {
      text.value = ''
      checked.value = false
    }
  },
)

const canSubmit = computed(() => {
  if (props.loading) return false
  if (props.confirmWord && text.value.trim() !== props.confirmWord) return false
  if (props.requireCheck && !checked.value) return false
  return true
})
</script>

<template>
  <n-modal
    :show="show"
    preset="card"
    style="width: 480px"
    :title="title"
    :bordered="false"
    @update:show="(v: boolean) => emit('update:show', v)"
  >
    <p v-if="message" style="margin-top: 0; line-height: 1.7">{{ message }}</p>
    <n-input
      v-if="confirmWord"
      v-model:value="text"
      :placeholder="confirmWordLabel || `请输入 ${confirmWord} 以确认`"
      style="margin-bottom: 12px"
    />
    <n-checkbox v-if="requireCheck" v-model:checked="checked">{{ requireCheck }}</n-checkbox>
    <template #footer>
      <div style="display: flex; justify-content: flex-end; gap: 8px">
        <n-button @click="emit('update:show', false)">取消</n-button>
        <n-button :type="danger ? 'error' : 'primary'" :loading="loading" :disabled="!canSubmit" @click="emit('confirm')">
          {{ positiveText }}
        </n-button>
      </div>
    </template>
  </n-modal>
</template>
