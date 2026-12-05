<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import type { FormInst, FormRules } from 'naive-ui'
import { api } from '@/shared/api'
import { message, showError } from '@/shared/ui'
import PageHeader from '@/shared/components/PageHeader.vue'
import type { TemplateDetail } from '@/shared/types'

const route = useRoute()
const router = useRouter()
const id = computed(() => (route.params.id ? Number(route.params.id) : 0))
const isEdit = computed(() => id.value > 0)

const loading = ref(false)
const saving = ref(false)
const formRef = ref<FormInst | null>(null)
const variables = ref<string[]>([])
const showClientTemplate = ref(false)

const form = reactive({
  name: '',
  protocol: 'vless',
  description: '',
  enabled: true,
  content: '',
  share_link: '',
  client_content: '',
})

const defaultVariables = [
  '.Server.ID / .Server.Name / .Server.PublicIP / .Server.Region',
  '.Inbound.ID / .Inbound.Name / .Inbound.Tag / .Inbound.Protocol / .Inbound.Listen / .Inbound.ListenPort / .Inbound.TLSMode',
  '.Clients（.ID / .UserID / .Email / .UUID / .Password / .Flow）',
  '.Client.UUID / .Client.Password / .Client.Email / .Client.Flow',
  '.Endpoint.ID / .Endpoint.Host / .Endpoint.Port / .Endpoint.Remark',
  '.Params.xxx（节点参数 JSON）',
  '.Stats.Listen',
  '.Address / .Port / .Name / .UUID / .Password / .PublicKey / .ShortID / .SNI（分享链接便捷变量）',
]

const rules: FormRules = {
  name: { required: true, message: '请输入模板名称', trigger: ['input', 'blur'] },
  protocol: { required: true, message: '请选择协议', trigger: ['change', 'blur'] },
  content: { required: true, message: '服务端配置模板不能为空', trigger: ['blur'] },
}

async function load() {
  if (!isEdit.value) {
    variables.value = defaultVariables
    return
  }
  loading.value = true
  try {
    const data = await api.get<TemplateDetail>(`/api/v1/admin/templates/${id.value}`)
    variables.value = data.variables?.length ? data.variables : defaultVariables
    Object.assign(form, {
      name: data.template.name,
      protocol: data.template.protocol,
      description: data.template.description,
      enabled: data.template.enabled,
      content: data.template.content,
      share_link: data.template.share_link,
      client_content: data.template.client_content,
    })
    showClientTemplate.value = !!data.template.client_content
  } catch (err) {
    showError(err)
  } finally {
    loading.value = false
  }
}

async function save() {
  try {
    await formRef.value?.validate()
  } catch {
    return
  }
  saving.value = true
  try {
    const payload = { ...form, name: form.name.trim() }
    if (isEdit.value) {
      const res = await api.put<{ inbound_count: number; notice: string }>(`/api/v1/admin/templates/${id.value}`, payload)
      message.success(`模板已保存，当前引用 ${res.inbound_count ?? 0} 个节点。${res.notice || ''}`)
    } else {
      const created = await api.post<{ id: number }>('/api/v1/admin/templates', payload)
      message.success('模板已创建')
      router.replace(`/admin/templates/${created.id}`)
    }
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
    <PageHeader
      :title="isEdit ? '编辑模板' : '新建模板'"
      description="左侧编辑整份 sing-box 服务端配置，右侧编辑单条分享链接；保存时只做模板语法校验。"
    >
      <template #actions>
        <n-button @click="router.push('/admin/templates')">返回列表</n-button>
        <n-button type="primary" :loading="saving" @click="save">保存模板</n-button>
      </template>
    </PageHeader>

    <n-spin :show="loading">
      <n-card size="small" :bordered="false" class="section-card">
        <n-form ref="formRef" :model="form" :rules="rules" label-placement="top">
          <div class="editor-grid">
            <n-form-item label="模板名称" path="name">
              <n-input v-model:value="form.name" placeholder="如 VLESS + Reality" />
            </n-form-item>
            <n-form-item label="协议" path="protocol">
              <n-select
                v-model:value="form.protocol"
                :options="[
                  { label: 'vless', value: 'vless' },
                  { label: 'vmess', value: 'vmess' },
                  { label: 'trojan', value: 'trojan' },
                  { label: 'hysteria2', value: 'hysteria2' },
                  { label: 'tuic', value: 'tuic' },
                  { label: 'anytls', value: 'anytls' },
                  { label: 'shadowsocks', value: 'shadowsocks' },
                  { label: 'mixed', value: 'mixed' },
                ]"
              />
            </n-form-item>
          </div>
          <n-form-item label="说明">
            <n-input v-model:value="form.description" type="textarea" :rows="2" />
          </n-form-item>
          <n-form-item label="启用">
            <n-switch v-model:value="form.enabled" />
          </n-form-item>

          <div class="editor-grid">
            <n-form-item label="sing-box 服务端配置（Go template）" path="content" style="display: block">
              <n-input
                v-model:value="form.content"
                type="textarea"
                :rows="24"
                class="mono"
                placeholder="整份 sing-box 服务端配置，可使用 {{ .Server.Name }} 等变量"
              />
            </n-form-item>
            <n-form-item label="share_link 分享链接（Go template）" style="display: block">
              <n-input
                v-model:value="form.share_link"
                type="textarea"
                :rows="24"
                class="mono"
                placeholder="vless://{{ .UUID }}@{{ .Address }}:{{ .Port }}..."
              />
            </n-form-item>
          </div>

          <n-collapse style="margin-top: 8px">
            <n-collapse-item title="用户端出站模板（可选）" name="client">
              <n-alert type="info" :bordered="false" style="margin-bottom: 8px">
                留空时用户端按协议自动生成 sing-box 出站配置。
              </n-alert>
              <n-input v-model:value="form.client_content" type="textarea" :rows="12" class="mono" />
            </n-collapse-item>
            <n-collapse-item title="可用变量" name="vars">
              <n-tag v-for="v in variables" :key="v" size="small" style="margin: 0 6px 6px 0">{{ v }}</n-tag>
            </n-collapse-item>
          </n-collapse>
        </n-form>
      </n-card>

      <n-alert type="warning" :bordered="false">
        模板修改不会自动下发，请到节点详情页手动推送；内置模板不可删除，可通过「克隆」创建自定义模板。
      </n-alert>
    </n-spin>
  </div>
</template>
