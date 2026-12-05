<script setup lang="ts">
import { onMounted, reactive, ref } from 'vue'
import type { FormInst, FormRules } from 'naive-ui'
import { useAuthStore } from '@/shared/auth'
import { api } from '@/shared/api'
import { message, showError } from '@/shared/ui'
import { fmtTime } from '@/shared/format'
import PageHeader from '@/shared/components/PageHeader.vue'
import StatusTag from '@/shared/components/StatusTag.vue'
import type { MeProfile } from '@/shared/types'

const auth = useAuthStore()
const loading = ref(false)
const profile = ref<MeProfile | null>(null)
const formRef = ref<FormInst | null>(null)
const saving = ref(false)
const form = reactive({ old_password: '', new_password: '', confirm: '' })

const rules: FormRules = {
  old_password: { required: true, message: '请输入当前密码', trigger: ['input', 'blur'] },
  new_password: [
    { required: true, message: '请输入新密码', trigger: ['input', 'blur'] },
    { min: 6, message: '密码至少 6 位', trigger: ['input', 'blur'] },
  ],
  confirm: {
    validator: (_r, value: string) => value === form.new_password,
    message: '两次输入的密码不一致',
    trigger: ['input', 'blur'],
  },
}

async function load() {
  loading.value = true
  try {
    profile.value = await api.get<MeProfile>('/api/v1/me/profile')
  } catch (err) {
    showError(err)
  } finally {
    loading.value = false
  }
}

async function changePassword() {
  try {
    await formRef.value?.validate()
  } catch {
    return
  }
  saving.value = true
  try {
    const res = await api.put<{ access_token: string }>('/api/v1/auth/password', {
      old_password: form.old_password,
      new_password: form.new_password,
    })
    if (res?.access_token) auth.updateToken(res.access_token)
    message.success('密码已修改，其他设备需重新登录')
    form.old_password = ''
    form.new_password = ''
    form.confirm = ''
  } catch (err) {
    showError(err)
  } finally {
    saving.value = false
  }
}

onMounted(load)
</script>

<template>
  <div>
    <PageHeader title="个人信息" description="查看账号资料并修改密码；修改后其他设备的登录状态会失效。">
      <template #actions>
        <n-button :loading="loading" @click="load">刷新</n-button>
      </template>
    </PageHeader>

    <n-spin :show="loading">
      <n-card v-if="profile" size="small" :bordered="false" class="section-card" title="账号资料">
        <n-descriptions :column="2" size="small" bordered>
          <n-descriptions-item label="用户名">{{ profile.user.username }}</n-descriptions-item>
          <n-descriptions-item label="状态">
            <StatusTag :status="profile.user.status === 'active' ? 'active' : 'disabled'" />
          </n-descriptions-item>
          <n-descriptions-item label="邮箱">{{ profile.user.email || '-' }}</n-descriptions-item>
          <n-descriptions-item label="订阅状态">
            <StatusTag :status="profile.has_subscription ? 'active' : 'disabled'" :label="profile.has_subscription ? '已开通' : '未开通'" />
          </n-descriptions-item>
          <n-descriptions-item label="注册时间">{{ fmtTime(profile.user.created_at) }}</n-descriptions-item>
          <n-descriptions-item label="最近登录">{{ fmtTime(profile.user.last_login_at) }}</n-descriptions-item>
        </n-descriptions>
      </n-card>

      <n-card size="small" :bordered="false" title="修改密码" style="max-width: 560px">
        <n-form ref="formRef" :model="form" :rules="rules" label-placement="top">
          <n-form-item label="当前密码" path="old_password">
            <n-input v-model:value="form.old_password" type="password" show-password-on="click" />
          </n-form-item>
          <n-form-item label="新密码" path="new_password">
            <n-input v-model:value="form.new_password" type="password" show-password-on="click" />
          </n-form-item>
          <n-form-item label="确认新密码" path="confirm">
            <n-input v-model:value="form.confirm" type="password" show-password-on="click" />
          </n-form-item>
          <n-button type="primary" :loading="saving" @click="changePassword">保存新密码</n-button>
        </n-form>
      </n-card>
    </n-spin>
  </div>
</template>
