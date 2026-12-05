<script setup lang="ts">
import { computed, h, onBeforeUnmount, onMounted, reactive, ref } from 'vue'
import { NButton } from 'naive-ui'
import { api } from '@/shared/api'
import { dialog, message, showError } from '@/shared/ui'
import { fmtBytes, fmtDuration, fmtTime } from '@/shared/format'
import PageHeader from '@/shared/components/PageHeader.vue'
import StatusTag from '@/shared/components/StatusTag.vue'
import ConfirmModal from '@/shared/components/ConfirmModal.vue'
import type { BackupRecord, Paged, RemoteBackup, WebDAVConfigView } from '@/shared/types'

type BackupRow = BackupRecord & { local_exists?: boolean }

const activeTab = ref('backups')
const loading = ref(false)
const rows = ref<BackupRow[]>([])
const total = ref(0)
const page = ref(1)
const pageSize = ref(20)
const statusFilter = ref('')

const createShow = ref(false)
const createNote = ref('')
const creating = ref(false)

const restoreShow = ref(false)
const restoreTarget = ref<BackupRow | null>(null)
const restoring = ref(false)
const restoreDone = ref(false)
const restoreNotice = ref('')

const deleteShow = ref(false)
const deleteTarget = ref<BackupRow | null>(null)
const deleteRemoteFile = ref(false)
const deleting = ref(false)

const webdavLoading = ref(false)
const webdavSaving = ref(false)
const webdavTesting = ref(false)
const hasPassword = ref(false)
const webdav = reactive({
  url: '',
  username: '',
  password: '',
  remote_dir: '',
  enabled: false,
  retention_count: 7,
  schedule: '0 3 * * *',
  timeout_sec: 60,
})

const remoteLoading = ref(false)
const remoteError = ref('')
const remoteItems = ref<RemoteBackup[]>([])

let pollTimer: number | undefined

async function loadBackups() {
  loading.value = true
  try {
    const data = await api.get<Paged<BackupRow>>('/api/v1/admin/backups', {
      status: statusFilter.value,
      page: page.value,
      page_size: pageSize.value,
    })
    rows.value = data.items || []
    total.value = data.total || 0
    if (rows.value.some((r) => r.status === 'running')) startPolling()
    else stopPolling()
  } catch (err) {
    showError(err)
  } finally {
    loading.value = false
  }
}

function startPolling() {
  if (pollTimer) return
  pollTimer = window.setInterval(() => loadBackups(), 3000)
}

function stopPolling() {
  if (pollTimer) {
    window.clearInterval(pollTimer)
    pollTimer = undefined
  }
}

async function createBackup() {
  creating.value = true
  try {
    await api.post('/api/v1/admin/backups', { note: createNote.value })
    message.success('备份任务已启动')
    createShow.value = false
    createNote.value = ''
    await loadBackups()
  } catch (err) {
    showError(err)
  } finally {
    creating.value = false
  }
}

function openRestore(row: BackupRow) {
  restoreTarget.value = row
  restoreDone.value = false
  restoreShow.value = true
}

async function doRestore() {
  if (!restoreTarget.value) return
  restoring.value = true
  try {
    const res = await api.post<{ ok: boolean; restarting: boolean; notice: string }>(
      `/api/v1/admin/backups/${restoreTarget.value.id}/restore`,
      { confirm: true, filename: restoreTarget.value.filename },
    )
    restoreDone.value = true
    restoreNotice.value = res.notice
    message.success('恢复完成，面板进程即将重启')
    restoreShow.value = false
  } catch (err) {
    showError(err)
  } finally {
    restoring.value = false
  }
}

async function doDelete() {
  if (!deleteTarget.value) return
  deleting.value = true
  try {
    await api.del(`/api/v1/admin/backups/${deleteTarget.value.id}`, {
      delete_remote: deleteRemoteFile.value ? 1 : undefined,
    })
    message.success('备份记录已删除')
    deleteShow.value = false
    deleteTarget.value = null
    await loadBackups()
  } catch (err) {
    showError(err)
  } finally {
    deleting.value = false
  }
}

async function loadWebdav() {
  webdavLoading.value = true
  try {
    const cfg = await api.get<WebDAVConfigView>('/api/v1/admin/webdav')
    Object.assign(webdav, {
      url: cfg.url,
      username: cfg.username,
      password: '',
      remote_dir: cfg.remote_dir,
      enabled: cfg.enabled,
      retention_count: cfg.retention_count,
      schedule: cfg.schedule,
      timeout_sec: cfg.timeout_sec,
    })
    hasPassword.value = cfg.has_password
  } catch (err) {
    showError(err)
  } finally {
    webdavLoading.value = false
  }
}

async function testWebdav() {
  webdavTesting.value = true
  try {
    const res = await api.post<{ ok: boolean; latency_ms: number }>('/api/v1/admin/webdav/test', {
      url: webdav.url,
      username: webdav.username,
      password: webdav.password,
      remote_dir: webdav.remote_dir,
    })
    message.success(`连接成功，往返耗时 ${res.latency_ms} ms`)
  } catch (err) {
    showError(err)
  } finally {
    webdavTesting.value = false
  }
}

async function saveWebdav() {
  webdavSaving.value = true
  try {
    const res = await api.put<WebDAVConfigView>('/api/v1/admin/webdav', {
      url: webdav.url,
      username: webdav.username,
      password: webdav.password || undefined,
      remote_dir: webdav.remote_dir,
      enabled: webdav.enabled,
      retention_count: webdav.retention_count,
      timeout_sec: webdav.timeout_sec,
      schedule: webdav.schedule,
    })
    hasPassword.value = res.has_password
    webdav.password = ''
    message.success('WebDAV 配置已保存')
  } catch (err) {
    showError(err)
  } finally {
    webdavSaving.value = false
  }
}

async function loadRemote() {
  remoteLoading.value = true
  remoteError.value = ''
  try {
    const data = await api.get<{ items: RemoteBackup[] }>('/api/v1/admin/backups/remote')
    remoteItems.value = data.items || []
  } catch (err) {
    remoteError.value = err instanceof Error ? err.message : '远端列表获取失败'
  } finally {
    remoteLoading.value = false
  }
}

function deleteRemote(item: RemoteBackup) {
  dialog.warning({
    title: '删除远端备份',
    content: `确认删除远端文件「${item.name}」？该操作不可恢复。`,
    positiveText: '删除',
    negativeText: '取消',
    onPositiveClick: async () => {
      try {
        await api.del('/api/v1/admin/backups/remote', { name: item.name })
        message.success('远端文件已删除')
        await loadRemote()
        await loadBackups()
      } catch (err) {
        showError(err)
      }
    },
  })
}

function restoreRemote(item: RemoteBackup) {
  if (!item.record_id) {
    message.warning('该文件来源未知，无法直接恢复')
    return
  }
  restoreTarget.value = {
    id: item.record_id,
    filename: item.name,
  } as BackupRow
  restoreDone.value = false
  restoreShow.value = true
}

function onTabChange(name: string) {
  if (name === 'remote') loadRemote()
  if (name === 'webdav') loadWebdav()
}

const columns = computed(() => [
  { title: '文件名', key: 'filename', width: 220, render: (row: BackupRow) => h('span', { class: 'mono' }, row.filename) },
  { title: '触发方式', key: 'trigger', width: 100 },
  { title: '状态', key: 'status', width: 100, render: (row: BackupRow) => h(StatusTag, { status: row.status }) },
  { title: '大小', key: 'size_bytes', width: 100, render: (row: BackupRow) => fmtBytes(row.size_bytes) },
  { title: '加密', key: 'encrypted', width: 80, render: (row: BackupRow) => (row.encrypted ? '是' : '否') },
  { title: '开始时间', key: 'started_at', width: 150, render: (row: BackupRow) => fmtTime(row.started_at) },
  { title: '耗时', key: 'duration_ms', width: 100, render: (row: BackupRow) => fmtDuration(row.duration_ms) },
  {
    title: '本地文件',
    key: 'local_exists',
    width: 90,
    render: (row: BackupRow) => (row.local_exists ? '存在' : '缺失'),
  },
  { title: '错误', key: 'error', render: (row: BackupRow) => row.error || '-' },
  {
    title: '操作',
    key: 'actions',
    width: 150,
    render: (row: BackupRow) =>
      h('div', { style: 'display:flex;gap:8px' }, [
        row.status === 'success'
          ? h(NButton, { text: true, type: 'primary', onClick: () => openRestore(row) }, { default: () => '恢复' })
          : null,
        h(
          NButton,
          {
            text: true,
            type: 'error',
            onClick: () => {
              deleteTarget.value = row
              deleteRemoteFile.value = false
              deleteShow.value = true
            },
          },
          { default: () => '删除' },
        ),
      ]),
  },
])

const remoteColumns = [
  { title: '文件名', key: 'name', render: (row: RemoteBackup) => h('span', { class: 'mono' }, row.name) },
  { title: '大小', key: 'size_bytes', width: 110, render: (row: RemoteBackup) => fmtBytes(row.size_bytes) },
  { title: '修改时间', key: 'modified', width: 180 },
  { title: '完整性', key: 'status', width: 110, render: (row: RemoteBackup) => h(StatusTag, { status: row.status }) },
  {
    title: '操作',
    key: 'actions',
    width: 150,
    render: (row: RemoteBackup) =>
      h('div', { style: 'display:flex;gap:8px' }, [
        row.record_id
          ? h(NButton, { text: true, type: 'primary', onClick: () => restoreRemote(row) }, { default: () => '恢复' })
          : null,
        h(NButton, { text: true, type: 'error', onClick: () => deleteRemote(row) }, { default: () => '删除' }),
      ]),
  },
]

onMounted(async () => {
  await loadBackups()
})

onBeforeUnmount(stopPolling)
</script>

<template>
  <div>
    <PageHeader title="备份与 WebDAV" description="本地与远端备份均为加密包；恢复会覆盖整库并重启面板。">
      <template #actions>
        <n-button v-if="activeTab === 'backups'" type="primary" @click="createShow = true">立即备份</n-button>
        <n-button v-if="activeTab === 'backups'" :loading="loading" @click="loadBackups">刷新</n-button>
        <n-button v-if="activeTab === 'remote'" :loading="remoteLoading" @click="loadRemote">刷新远端列表</n-button>
      </template>
    </PageHeader>

    <n-alert v-if="restoreDone" type="warning" :bordered="false" style="margin-bottom: 16px">
      {{ restoreNotice }}
    </n-alert>

    <n-card size="small" :bordered="false">
      <n-tabs v-model:value="activeTab" type="line" @update:value="onTabChange">
        <n-tab-pane name="backups" tab="备份记录">
          <div class="toolbar">
            <n-select
              v-model:value="statusFilter"
              placeholder="状态"
              clearable
              style="width: 140px"
              :options="[
                { label: '成功', value: 'success' },
                { label: '进行中', value: 'running' },
                { label: '失败', value: 'failed' },
              ]"
            />
            <n-button @click="() => { page = 1; loadBackups() }">查询</n-button>
            <span class="muted">备份进行中时会每 3 秒自动刷新。</span>
          </div>
          <n-data-table
            remote
            :columns="columns"
            :data="rows"
            :loading="loading"
            :bordered="false"
            size="small"
            :row-key="(row: BackupRow) => row.id"
            :pagination="{
              page,
              pageSize,
              itemCount: total,
              showSizePicker: true,
              pageSizes: [10, 20, 50],
              onChange: (p: number) => { page = p; loadBackups() },
              onUpdatePageSize: (s: number) => { pageSize = s; page = 1; loadBackups() },
            }"
          >
            <template #empty><div class="muted">暂无备份记录，点击右上角「立即备份」创建一份。</div></template>
          </n-data-table>
        </n-tab-pane>

        <n-tab-pane name="webdav" tab="WebDAV 配置">
          <n-spin :show="webdavLoading">
            <n-form label-placement="top" style="max-width: 720px">
              <n-form-item label="WebDAV 地址">
                <n-input v-model:value="webdav.url" placeholder="https://dav.example.com/remote.php/dav/files/user" />
              </n-form-item>
              <div class="editor-grid">
                <n-form-item label="用户名">
                  <n-input v-model:value="webdav.username" />
                </n-form-item>
                <n-form-item :label="hasPassword ? '密码（已保存，留空表示不修改）' : '密码'">
                  <n-input v-model:value="webdav.password" type="password" show-password-on="click" placeholder="留空表示不修改" />
                </n-form-item>
                <n-form-item label="远端目录">
                  <n-input v-model:value="webdav.remote_dir" placeholder="如 xnode-backups" />
                </n-form-item>
                <n-form-item label="远端保留份数">
                  <n-input-number v-model:value="webdav.retention_count" :min="1" :max="90" style="width: 100%" />
                </n-form-item>
                <n-form-item label="自动备份 cron">
                  <n-input v-model:value="webdav.schedule" placeholder="0 3 * * *" />
                </n-form-item>
                <n-form-item label="超时（秒）">
                  <n-input-number v-model:value="webdav.timeout_sec" :min="5" :max="600" style="width: 100%" />
                </n-form-item>
              </div>
              <n-form-item label="启用 WebDAV 备份">
                <n-switch v-model:value="webdav.enabled" />
              </n-form-item>
              <div style="display: flex; gap: 8px">
                <n-button :loading="webdavTesting" @click="testWebdav">测试连接</n-button>
                <n-button type="primary" :loading="webdavSaving" @click="saveWebdav">保存配置</n-button>
              </div>
              <div class="muted" style="margin-top: 8px">
                测试连接使用上方填写的密码；已保存的密码不会回显，如需测试请重新输入。
                密码仅加密保存；默认禁止内网地址，内网 WebDAV 需在「设置 → 备份」中开启允许内网。
              </div>
            </n-form>
          </n-spin>
        </n-tab-pane>

        <n-tab-pane name="remote" tab="远端备份">
          <n-alert v-if="remoteError" type="error" :bordered="false" style="margin-bottom: 12px">
            {{ remoteError }}
          </n-alert>
          <n-data-table :columns="remoteColumns" :data="remoteItems" :loading="remoteLoading" size="small" :bordered="false">
            <template #empty><div class="muted">远端目录暂无备份文件</div></template>
          </n-data-table>
        </n-tab-pane>
      </n-tabs>
    </n-card>

    <n-modal v-model:show="createShow" preset="card" title="立即备份" style="width: 440px">
      <n-form label-placement="top">
        <n-form-item label="备注（可选）">
          <n-input v-model:value="createNote" placeholder="如：升级前快照" />
        </n-form-item>
      </n-form>
      <template #footer>
        <div style="display: flex; justify-content: flex-end; gap: 8px">
          <n-button @click="createShow = false">取消</n-button>
          <n-button type="primary" :loading="creating" @click="createBackup">开始备份</n-button>
        </div>
      </template>
    </n-modal>

    <ConfirmModal
      v-model:show="restoreShow"
      title="恢复备份"
      :message="`将用备份「${restoreTarget?.filename || ''}」覆盖当前数据库，面板会先做本地预快照，随后进程退出并由守护进程重启。请输入文件名确认。`"
      :confirm-word="restoreTarget?.filename"
      :require-check="'我已了解恢复后面板将自动重启'"
      :loading="restoring"
      positive-text="恢复整库"
      @confirm="doRestore"
    />

    <n-modal v-model:show="deleteShow" preset="card" title="删除备份" style="width: 480px">
      <p style="margin-top: 0">确认删除备份记录「{{ deleteTarget?.filename }}」？</p>
      <n-checkbox v-model:checked="deleteRemoteFile">同时删除远端文件</n-checkbox>
      <template #footer>
        <div style="display: flex; justify-content: flex-end; gap: 8px">
          <n-button @click="deleteShow = false">取消</n-button>
          <n-button type="error" :loading="deleting" @click="doDelete">删除</n-button>
        </div>
      </template>
    </n-modal>
  </div>
</template>
