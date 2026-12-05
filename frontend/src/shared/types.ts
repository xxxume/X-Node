// 与 internal/panel 实际返回的 DTO 一一对应的前端类型。

export interface Paged<T> {
  items: T[]
  total: number
  page: number
  page_size: number
}

export interface User {
  id: number
  username: string
  role: 'admin' | 'user' | string
  status: 'active' | 'disabled' | string
  email: string
  remark: string
  last_login_at: number
  last_login_ip: string
  created_at: number
  updated_at: number
}

export interface LoginResult {
  access_token: string
  expires_in: number
  user: { id: number; username: string; role: string }
}

export interface Meta {
  version: string
  initialized: boolean
  allow_register: boolean
  invite_required: boolean
  subscription_enabled: boolean
  site_name: string
}

export interface Server {
  id: number
  name: string
  address: string
  public_ip: string
  region: string
  key_version: number
  status: string
  sync_state: string
  last_seen_at: number
  last_push_at: number
  desired_hash: string
  applied_hash: string
  last_error: string
  agent_version: string
  singbox_version: string
  remark: string
  created_at: number
  updated_at: number
  inbound_count?: number
}

export interface ServerDetail {
  server: Server
  inbounds: Inbound[]
  push_logs: PushLog[]
}

export interface Template {
  id: number
  name: string
  protocol: string
  content: string
  share_link: string
  client_content: string
  description: string
  version: number
  enabled: boolean
  is_builtin: boolean
  created_at: number
  updated_at: number
  inbound_count?: number
}

export interface NodeCategory {
  id: number
  name: string
  sort_order: number
  remark: string
  enabled: boolean
  is_default: boolean
  created_at: number
  updated_at: number
}

export interface Inbound {
  id: number
  server_id: number
  template_id: number
  node_category_id: number
  name: string
  tag: string
  protocol: string
  listen: string
  listen_port: number
  tls_mode: string
  params: string
  enabled: boolean
  remark: string
  last_render_hash: string
  last_render_at: number
  last_push_hash: string
  last_push_at: number
  last_push_status: string
  last_push_error: string
  created_at: number
  updated_at: number
  template_name?: string
  server_name?: string
  category_name?: string
  client_count: number
  endpoint_count: number
}

export interface Endpoint {
  id: number
  inbound_id: number
  host: string
  port: number
  remark: string
  enabled: boolean
  is_primary: boolean
  created_at: number
  updated_at: number
}

export interface Client {
  id: number
  inbound_id: number
  user_id: number
  user_plan_id: number
  email_tag: string
  uuid: string
  password: string
  flow: string
  enabled: boolean
  last_traffic_at: number
  created_at: number
  updated_at: number
  username?: string
  inbound_name?: string
  server_name?: string
  uuid_masked?: string
  password_masked?: string
}

export interface Plan {
  id: number
  name: string
  description: string
  traffic_limit_bytes: number
  duration_days: number
  device_limit: number
  rate_limit_mbps: number
  price_cents: number
  enabled: boolean
  sort_order: number
  created_at: number
  updated_at: number
  active_users?: number
}

export interface UserPlan {
  id: number
  user_id: number
  plan_id: number
  status: string
  traffic_limit_bytes: number
  traffic_used_bytes: number
  period_start: number
  period_end: number
  expires_at: number
  started_at: number
  ended_at: number
  remark: string
  created_at: number
  updated_at: number
  plan_name?: string
  plan_enabled?: boolean
  username?: string
  remaining_days?: number
}

export interface PushLog {
  id: number
  request_id: string
  server_id: number
  server_name: string
  inbound_id: number
  action: string
  config_hash: string
  result: string
  http_status: number
  duration_ms: number
  message: string
  error_detail: string
  operator: string
  created_at: number
}

export interface SubscriptionLog {
  id: number
  user_id: number
  user_plan_id: number
  token_hash: string
  ip: string
  user_agent: string
  format: string
  result: string
  bytes_sent: number
  created_at: number
}

export interface BackupRecord {
  id: number
  filename: string
  size_bytes: number
  sha256: string
  trigger: string
  status: string
  encrypted: boolean
  note: string
  remote_path: string
  local_path: string
  started_at: number
  finished_at: number
  duration_ms: number
  error: string
  created_at: number
  local_exists?: boolean
}

export interface RemoteBackup {
  name: string
  size_bytes: number
  modified: string
  status: 'complete' | 'tampered' | 'unknown' | string
  record_id?: number
}

export interface WebDAVConfigView {
  url: string
  username: string
  remote_dir: string
  enabled: boolean
  retention_count: number
  schedule: string
  timeout_sec: number
  has_password: boolean
  last_backup_at: number
  last_result: string
  last_error: string
}

export interface SettingItem {
  key: string
  group: string
  group_label: string
  label: string
  type: 'bool' | 'int' | 'string' | 'secret' | string
  value: string
  default: string
  options?: string[]
  hint?: string
  secret: boolean
}

export interface SettingGroup {
  key: string
  label: string
  items: SettingItem[]
}

export interface TrafficPoint {
  day: string
  uplink_bytes: number
  downlink_bytes: number
  total_bytes: number
}

export interface DashboardSummary {
  users: number
  active_plans: number
  expiring_7d: number
  templates: number
  inbounds: number
  clients: number
  servers_total: number
  servers_online: number
  servers_offline: number
  pending_sync: number
  failed_sync: number
  push_failures_24h: number
  today_traffic: TrafficPoint
}

export interface PushResult {
  request_id: string
  server_id: number
  config_hash: string
  skipped: boolean
  ok: boolean
  message: string
  error?: string
}

export interface QueueItem {
  server_id: number
  server_name: string
  sync_state: string
  attempts: number
  next_retry_at: number
  last_error: string
}

export interface ServerPushStatus {
  sync_state: string
  last_error: string
  latest_push_log: PushLog | null
}

export interface TemplateDetail {
  template: Template
  variables: string[]
}

export interface InboundDetail {
  inbound: Inbound
  template: Template | null
  endpoints: Endpoint[]
  clients: Client[]
  push_logs: PushLog[]
}

export interface RenderResult {
  config: string
  hash: string
  warnings: string[] | null
  inbound_ids?: number[]
}

export interface UserDetail {
  user: User
  plan: UserPlan | null
  plan_history: UserPlan[]
  categories: number[]
  clients: Client[]
  has_subscription: boolean
}

export interface UserCategories {
  category_ids: number[]
  categories: NodeCategory[]
}

export interface AdminSubscription {
  has_subscription?: boolean
  url?: string
  token_tail?: string
}

export interface MeNode {
  client_id: number
  name: string
  protocol: string
  tag: string
  server_id: number
  server_name: string
  server_region: string
  port: number
  tls_mode: string
  endpoints: Endpoint[]
  share_links: string[] | null
  primary_link: string
}

export interface MePlanView {
  plan: UserPlan | null
  history?: UserPlan[]
  remaining_bytes?: number
  used_percent?: number
  remaining_days?: number
  expired?: boolean
  over_quota?: boolean
  over_quota_policy?: string
}

export interface MeProfile {
  user: User
  categories: number[]
  has_subscription: boolean
}

export interface MeSubscription {
  url: string
  token_tail: string
  enabled: boolean
  plan_status?: string
  expires_at?: number
}
