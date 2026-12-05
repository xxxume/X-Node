<script setup lang="ts">
import { onMounted, reactive, ref } from 'vue'
import { api } from '@/shared/api'
import { message, showError } from '@/shared/ui'
import PageHeader from '@/shared/components/PageHeader.vue'
import type { SettingGroup, SettingItem } from '@/shared/types'

const loading = ref(false)
const groups = ref<SettingGroup[]>([])
const values = reactive<Record<string, string>>({})
const savingGroup = ref('')

function apply(items: SettingItem[]) {
  items.forEach((item) => {
    values[item.key] = item.value
  })
}

async function load() {
  loading.value = true
  try {
    const data = await api.get<{ groups: SettingGroup[]; items: SettingItem[] }>('/api/v1/admin/settings')
    groups.value = data.groups || []
    apply(data.items || [])
  } catch (err) {
    showError(err)
  } finally {
    loading.value = false
  }
}

function boolValue(key: string): boolean {
  return values[key] === 'true'
}

function intValue(key: string): number {
  const n = Number(values[key])
  return Number.isFinite(n) ? n : 0
}

function secretPlaceholder(item: SettingItem): string {
  return item.key === 'backup.password' && values[item.key] === '******' ? '已设置，留空表示不修改' : '请输入'
}

async function saveGroup(group: SettingGroup) {
  const payload: Record<string, string> = {}
  group.items.forEach((item) => {
    const value = values[item.key] ?? ''
    if (item.type === 'secret' && (value === '******' || value === '')) return
    payload[item.key] = value
  })
  if (Object.keys(payload).length === 0) {
    message.info('没有需要保存的修改')
    return
  }
  savingGroup.value = group.key
  try {
    const data = await api.put<{ groups: SettingGroup[]; items: SettingItem[] }>('/api/v1/admin/settings', { values: payload })
    groups.value = data.groups || groups.value
    apply(data.items || [])
    message.success(`${group.label} 设置已保存`)
  } catch (err) {
    showError(err)
  } finally {
    savingGroup.value = ''
  }
}

onMounted(load)
</script>

<template>
  <div>
    <PageHeader title="设置" description="全部阈值与开关落在 setting 表，按七组分类；保存后按组生效。">
      <template #actions>
        <n-button :loading="loading" @click="load">刷新</n-button>
      </template>
    </PageHeader>

    <n-spin :show="loading">
      <n-card
        v-for="group in groups"
        :key="group.key"
        size="small"
        :bordered="false"
        class="section-card"
        :title="group.label"
      >
        <template #header-extra>
          <n-button size="small" type="primary" :loading="savingGroup === group.key" @click="saveGroup(group)">
            保存本组
          </n-button>
        </template>

        <n-form label-placement="top">
          <div class="editor-grid">
            <n-form-item v-for="item in group.items" :key="item.key" :label="item.label">
              <div style="width: 100%">
                <n-switch
                  v-if="item.type === 'bool'"
                  :value="boolValue(item.key)"
                  @update:value="(v: boolean) => (values[item.key] = String(v))"
                />
                <n-input-number
                  v-else-if="item.type === 'int'"
                  :value="intValue(item.key)"
                  :min="0"
                  style="width: 100%"
                  @update:value="(v: number | null) => (values[item.key] = String(v ?? 0))"
                />
                <n-select
                  v-else-if="item.options && item.options.length > 0"
                  :value="values[item.key]"
                  :options="item.options.map((o) => ({ label: o, value: o }))"
                  @update:value="(v: string) => (values[item.key] = v)"
                />
                <n-input
                  v-else-if="item.type === 'secret'"
                  :value="values[item.key]"
                  type="password"
                  show-password-on="click"
                  :placeholder="secretPlaceholder(item)"
                  @update:value="(v: string) => (values[item.key] = v)"
                />
                <n-input
                  v-else
                  :value="values[item.key]"
                  :placeholder="item.default"
                  @update:value="(v: string) => (values[item.key] = v)"
                />
                <div v-if="item.hint" class="muted" style="margin-top: 4px">{{ item.hint }}</div>
                <div v-if="item.type === 'int'" class="muted" style="margin-top: 2px">默认：{{ item.default }}</div>
              </div>
            </n-form-item>
          </div>
        </n-form>
      </n-card>
    </n-spin>
  </div>
</template>
