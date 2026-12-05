<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import type { FormInst, FormRules } from 'naive-ui'
import { useAuthStore } from '@/shared/auth'
import { api } from '@/shared/api'
import { showError } from '@/shared/ui'
import type { Meta } from '@/shared/types'

const router = useRouter()
const route = useRoute()
const auth = useAuthStore()

const formRef = ref<FormInst | null>(null)
const loading = ref(false)
const meta = ref<Meta | null>(null)
const model = ref({ username: '', password: '' })

const rules: FormRules = {
  username: { required: true, message: '请输入用户名', trigger: ['input', 'blur'] },
  password: { required: true, message: '请输入密码', trigger: ['input', 'blur'] },
}

const siteName = computed(() => meta.value?.site_name || 'X-Node')

onMounted(async () => {
  try {
    meta.value = await api.get<Meta>('/api/v1/meta')
    document.title = `${siteName.value} · 管理后台`
  } catch {
    // 元信息失败不阻塞登录
  }
})

async function submit() {
  try {
    await formRef.value?.validate()
  } catch {
    return
  }
  loading.value = true
  try {
    const user = await auth.login(model.value.username.trim(), model.value.password)
    if (user.role !== 'admin') {
      auth.logout()
      showError(new Error('该账号不是管理员，请使用用户中心登录'))
      return
    }
    await auth.refreshMe().catch(() => undefined)
    const redirect = (route.query.redirect as string) || '/admin'
    router.replace(redirect)
  } catch (err) {
    showError(err)
  } finally {
    loading.value = false
  }
}
</script>

<template>
  <div class="login-wrap">
    <n-card class="login-card" :bordered="false">
      <div class="login-title">{{ siteName }} 管理后台</div>
      <div class="login-sub">请使用管理员账号登录</div>
      <n-form ref="formRef" :model="model" :rules="rules" label-placement="top" @keyup.enter="submit">
        <n-form-item label="用户名" path="username">
          <n-input v-model:value="model.username" placeholder="请输入用户名" autofocus />
        </n-form-item>
        <n-form-item label="密码" path="password">
          <n-input v-model:value="model.password" type="password" show-password-on="click" placeholder="请输入密码" />
        </n-form-item>
        <n-button type="primary" block :loading="loading" @click="submit">登录</n-button>
      </n-form>
      <div style="margin-top: 16px; text-align: center">
        <n-button text tag="a" href="/portal/login">前往用户中心</n-button>
      </div>
    </n-card>
  </div>
</template>
