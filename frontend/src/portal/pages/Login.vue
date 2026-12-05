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

const tab = ref<'login' | 'register'>('login')
const loading = ref(false)
const meta = ref<Meta | null>(null)
const formRef = ref<FormInst | null>(null)
const loginForm = ref({ username: '', password: '' })
const registerForm = ref({ username: '', password: '', confirm: '', email: '', invite_code: '' })

const siteName = computed(() => meta.value?.site_name || 'X-Node')
const allowRegister = computed(() => meta.value?.allow_register !== false)
const inviteRequired = computed(() => !!meta.value?.invite_required)

const loginRules: FormRules = {
  username: { required: true, message: '请输入用户名', trigger: ['input', 'blur'] },
  password: { required: true, message: '请输入密码', trigger: ['input', 'blur'] },
}

const registerRules: FormRules = {
  username: [
    { required: true, message: '请输入用户名', trigger: ['input', 'blur'] },
    { pattern: /^[A-Za-z0-9_-]{3,32}$/, message: '3-32 位字母、数字、下划线或短横线', trigger: ['input', 'blur'] },
  ],
  password: [
    { required: true, message: '请输入密码', trigger: ['input', 'blur'] },
    { min: 6, message: '密码至少 6 位', trigger: ['input', 'blur'] },
  ],
  confirm: {
    validator: (_r, value: string) => value === registerForm.value.password,
    message: '两次输入的密码不一致',
    trigger: ['input', 'blur'],
  },
  invite_code: {
    validator: (_r, value: string) => !inviteRequired.value || !!value,
    message: '请输入邀请码',
    trigger: ['input', 'blur'],
  },
}

onMounted(async () => {
  try {
    meta.value = await api.get<Meta>('/api/v1/meta')
    document.title = `${siteName.value} · 用户中心`
    if (!meta.value.allow_register) tab.value = 'login'
  } catch {
    // 忽略元信息错误
  }
})

async function doLogin() {
  try {
    await formRef.value?.validate()
  } catch {
    return
  }
  loading.value = true
  try {
    await auth.login(loginForm.value.username.trim(), loginForm.value.password)
    await auth.refreshMe().catch(() => undefined)
    router.replace((route.query.redirect as string) || '/portal')
  } catch (err) {
    showError(err)
  } finally {
    loading.value = false
  }
}

async function doRegister() {
  try {
    await formRef.value?.validate()
  } catch {
    return
  }
  loading.value = true
  try {
    await auth.register({
      username: registerForm.value.username.trim(),
      password: registerForm.value.password,
      email: registerForm.value.email,
      invite_code: inviteRequired.value ? registerForm.value.invite_code.trim() : undefined,
    })
    await auth.refreshMe().catch(() => undefined)
    router.replace('/portal')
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
      <div class="login-title">{{ siteName }} 用户中心</div>
      <div class="login-sub">登录后查看套餐、节点与订阅链接</div>

      <n-tabs v-model:value="tab" type="line">
        <n-tab-pane name="login" tab="登录">
          <n-form ref="formRef" :model="loginForm" :rules="loginRules" label-placement="top" @keyup.enter="doLogin">
            <n-form-item label="用户名" path="username">
              <n-input v-model:value="loginForm.username" placeholder="请输入用户名" autofocus />
            </n-form-item>
            <n-form-item label="密码" path="password">
              <n-input v-model:value="loginForm.password" type="password" show-password-on="click" placeholder="请输入密码" />
            </n-form-item>
            <n-button type="primary" block :loading="loading" @click="doLogin">登录</n-button>
          </n-form>
        </n-tab-pane>

        <n-tab-pane name="register" tab="注册" :disabled="!allowRegister">
          <n-form ref="formRef" :model="registerForm" :rules="registerRules" label-placement="top" @keyup.enter="doRegister">
            <n-form-item label="用户名" path="username">
              <n-input v-model:value="registerForm.username" placeholder="3-32 位字母/数字/下划线" />
            </n-form-item>
            <n-form-item label="密码" path="password">
              <n-input v-model:value="registerForm.password" type="password" show-password-on="click" />
            </n-form-item>
            <n-form-item label="确认密码" path="confirm">
              <n-input v-model:value="registerForm.confirm" type="password" show-password-on="click" />
            </n-form-item>
            <n-form-item label="邮箱（可选）">
              <n-input v-model:value="registerForm.email" />
            </n-form-item>
            <n-form-item v-if="inviteRequired" label="邀请码" path="invite_code">
              <n-input v-model:value="registerForm.invite_code" placeholder="请输入邀请码" />
            </n-form-item>
            <n-button type="primary" block :loading="loading" @click="doRegister">注册并登录</n-button>
          </n-form>
          <div v-if="!allowRegister" class="muted" style="margin-top: 8px">当前未开放注册，请联系管理员创建账号。</div>
        </n-tab-pane>
      </n-tabs>

      <div style="margin-top: 16px; text-align: center">
        <n-button text tag="a" href="/admin/login">管理员入口</n-button>
      </div>
    </n-card>
  </div>
</template>
