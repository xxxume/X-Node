-- X-Node 面板初始表结构（版本 1）
-- 所有时间均为 Unix 秒（UTC），字节数单位 byte。

CREATE TABLE users (
    id              INTEGER PRIMARY KEY AUTOINCREMENT,
    username        TEXT    NOT NULL UNIQUE COLLATE NOCASE,
    password_hash   TEXT    NOT NULL,
    role            TEXT    NOT NULL DEFAULT 'user' CHECK (role IN ('admin', 'user')),
    status          TEXT    NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'disabled')),
    email           TEXT,
    token_version   INTEGER NOT NULL DEFAULT 0,
    sub_token_hash  TEXT    UNIQUE,
    sub_token_enc   TEXT,
    remark          TEXT,
    last_login_at   INTEGER,
    last_login_ip   TEXT,
    created_at      INTEGER NOT NULL,
    updated_at      INTEGER NOT NULL
);
CREATE INDEX idx_users_role_status ON users(role, status);

-- 节点分类；id=1 为内置「共享」分类，不可删除
CREATE TABLE node_categories (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    name        TEXT    NOT NULL UNIQUE,
    sort_order  INTEGER NOT NULL DEFAULT 0,
    remark      TEXT,
    enabled     INTEGER NOT NULL DEFAULT 1,
    is_default  INTEGER NOT NULL DEFAULT 0,
    created_at  INTEGER NOT NULL,
    updated_at  INTEGER NOT NULL
);
CREATE UNIQUE INDEX uk_node_categories_default ON node_categories(is_default) WHERE is_default = 1;

CREATE TABLE user_categories (
    user_id     INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    category_id INTEGER NOT NULL REFERENCES node_categories(id) ON DELETE CASCADE,
    PRIMARY KEY (user_id, category_id)
);

CREATE TABLE servers (
    id                INTEGER PRIMARY KEY AUTOINCREMENT,
    name              TEXT    NOT NULL UNIQUE,
    address           TEXT    NOT NULL,
    public_ip         TEXT    NOT NULL,
    region            TEXT,
    agent_secret_enc  TEXT    NOT NULL,
    key_version       INTEGER NOT NULL DEFAULT 1,
    status            TEXT    NOT NULL DEFAULT 'unknown' CHECK (status IN ('online', 'offline', 'unknown')),
    sync_state        TEXT    NOT NULL DEFAULT 'pending' CHECK (sync_state IN ('in_sync', 'pending', 'failed')),
    last_seen_at      INTEGER,
    last_push_at      INTEGER,
    desired_hash      TEXT,
    applied_hash      TEXT,
    last_error        TEXT,
    agent_version     TEXT,
    singbox_version   TEXT,
    remark            TEXT,
    created_at        INTEGER NOT NULL,
    updated_at        INTEGER NOT NULL
);
CREATE INDEX idx_servers_status ON servers(status);
CREATE INDEX idx_servers_sync ON servers(sync_state);

CREATE TABLE templates (
    id             INTEGER PRIMARY KEY AUTOINCREMENT,
    name           TEXT    NOT NULL UNIQUE,
    protocol       TEXT    NOT NULL CHECK (protocol IN ('vless', 'vmess', 'trojan', 'hysteria2', 'tuic', 'anytls', 'shadowsocks', 'mixed')),
    content        TEXT    NOT NULL,
    share_link     TEXT    NOT NULL DEFAULT '',
    client_content TEXT,
    description    TEXT,
    version        INTEGER NOT NULL DEFAULT 1,
    enabled        INTEGER NOT NULL DEFAULT 1,
    is_builtin     INTEGER NOT NULL DEFAULT 0,
    created_at     INTEGER NOT NULL,
    updated_at     INTEGER NOT NULL
);
CREATE INDEX idx_templates_protocol ON templates(protocol, enabled);

CREATE TABLE inbounds (
    id                INTEGER PRIMARY KEY AUTOINCREMENT,
    server_id         INTEGER NOT NULL REFERENCES servers(id) ON DELETE CASCADE,
    template_id       INTEGER NOT NULL REFERENCES templates(id) ON DELETE RESTRICT,
    node_category_id  INTEGER NOT NULL DEFAULT 1 REFERENCES node_categories(id) ON DELETE RESTRICT,
    name              TEXT    NOT NULL,
    tag               TEXT    NOT NULL,
    protocol          TEXT    NOT NULL,
    listen            TEXT    NOT NULL DEFAULT '::',
    listen_port       INTEGER NOT NULL CHECK (listen_port BETWEEN 1 AND 65535),
    tls_mode          TEXT    NOT NULL DEFAULT 'none' CHECK (tls_mode IN ('none', 'tls', 'reality')),
    params            TEXT    NOT NULL DEFAULT '{}',
    enabled           INTEGER NOT NULL DEFAULT 1,
    remark            TEXT,
    last_render_hash  TEXT,
    last_render_at    INTEGER,
    last_push_hash    TEXT,
    last_push_at      INTEGER,
    last_push_status  TEXT    NOT NULL DEFAULT 'never' CHECK (last_push_status IN ('never', 'success', 'failed')),
    last_push_error   TEXT,
    created_at        INTEGER NOT NULL,
    updated_at        INTEGER NOT NULL
);
CREATE UNIQUE INDEX uk_inbounds_server_tag ON inbounds(server_id, tag);
CREATE UNIQUE INDEX uk_inbounds_server_listen ON inbounds(server_id, listen, listen_port);
CREATE INDEX idx_inbounds_server ON inbounds(server_id, enabled);
CREATE INDEX idx_inbounds_template ON inbounds(template_id);
CREATE INDEX idx_inbounds_category ON inbounds(node_category_id);

-- 节点入口：面板不转发，仅记录对外地址，用于分享链接渲染
CREATE TABLE inbound_endpoints (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    inbound_id  INTEGER NOT NULL REFERENCES inbounds(id) ON DELETE CASCADE,
    host        TEXT    NOT NULL,
    port        INTEGER NOT NULL CHECK (port BETWEEN 1 AND 65535),
    remark      TEXT,
    enabled     INTEGER NOT NULL DEFAULT 1,
    is_primary  INTEGER NOT NULL DEFAULT 0,
    created_at  INTEGER NOT NULL,
    updated_at  INTEGER NOT NULL
);
CREATE UNIQUE INDEX uk_endpoints_host_port ON inbound_endpoints(host, port) WHERE enabled = 1;
CREATE UNIQUE INDEX uk_endpoints_primary ON inbound_endpoints(inbound_id) WHERE is_primary = 1;
CREATE INDEX idx_endpoints_inbound ON inbound_endpoints(inbound_id, enabled);

CREATE TABLE plans (
    id                  INTEGER PRIMARY KEY AUTOINCREMENT,
    name                TEXT    NOT NULL UNIQUE,
    description         TEXT,
    traffic_limit_bytes INTEGER NOT NULL DEFAULT 0 CHECK (traffic_limit_bytes >= 0),
    duration_days       INTEGER NOT NULL CHECK (duration_days > 0),
    device_limit        INTEGER NOT NULL DEFAULT 0 CHECK (device_limit >= 0),
    rate_limit_mbps     INTEGER,
    price_cents         INTEGER NOT NULL DEFAULT 0,
    enabled             INTEGER NOT NULL DEFAULT 1,
    sort_order          INTEGER NOT NULL DEFAULT 0,
    created_at          INTEGER NOT NULL,
    updated_at          INTEGER NOT NULL
);
CREATE INDEX idx_plans_enabled ON plans(enabled, sort_order);

CREATE TABLE user_plans (
    id                  INTEGER PRIMARY KEY AUTOINCREMENT,
    user_id             INTEGER NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
    plan_id             INTEGER NOT NULL REFERENCES plans(id) ON DELETE RESTRICT,
    status              TEXT    NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'expired', 'depleted', 'canceled')),
    traffic_limit_bytes INTEGER NOT NULL,
    traffic_used_bytes  INTEGER NOT NULL DEFAULT 0 CHECK (traffic_used_bytes >= 0),
    period_start        INTEGER NOT NULL,
    period_end          INTEGER NOT NULL,
    expires_at          INTEGER NOT NULL,
    started_at          INTEGER NOT NULL,
    ended_at            INTEGER,
    remark              TEXT,
    created_at          INTEGER NOT NULL,
    updated_at          INTEGER NOT NULL
);
CREATE UNIQUE INDEX uk_user_plans_active ON user_plans(user_id) WHERE status = 'active';
CREATE INDEX idx_user_plans_expire ON user_plans(status, expires_at);
CREATE INDEX idx_user_plans_period_end ON user_plans(status, period_end);
CREATE INDEX idx_user_plans_user ON user_plans(user_id, created_at DESC);

CREATE TABLE clients (
    id              INTEGER PRIMARY KEY AUTOINCREMENT,
    inbound_id      INTEGER NOT NULL REFERENCES inbounds(id) ON DELETE CASCADE,
    user_id         INTEGER NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
    user_plan_id    INTEGER REFERENCES user_plans(id) ON DELETE SET NULL,
    email_tag       TEXT    NOT NULL UNIQUE,
    uuid            TEXT,
    password        TEXT,
    flow            TEXT,
    enabled         INTEGER NOT NULL DEFAULT 1,
    last_traffic_at INTEGER,
    created_at      INTEGER NOT NULL,
    updated_at      INTEGER NOT NULL
);
CREATE UNIQUE INDEX uk_clients_inbound_user ON clients(inbound_id, user_id);
CREATE INDEX idx_clients_user ON clients(user_id);
CREATE INDEX idx_clients_plan ON clients(user_plan_id);

CREATE TABLE traffic_records (
    id              INTEGER PRIMARY KEY AUTOINCREMENT,
    client_id       INTEGER NOT NULL REFERENCES clients(id) ON DELETE CASCADE,
    user_id         INTEGER NOT NULL,
    user_plan_id    INTEGER REFERENCES user_plans(id) ON DELETE SET NULL,
    server_id       INTEGER NOT NULL,
    period_start    INTEGER NOT NULL,
    uplink_bytes    INTEGER NOT NULL DEFAULT 0,
    downlink_bytes  INTEGER NOT NULL DEFAULT 0,
    total_bytes     INTEGER NOT NULL DEFAULT 0,
    raw_uplink      INTEGER NOT NULL DEFAULT 0,
    raw_downlink    INTEGER NOT NULL DEFAULT 0,
    last_report_at  INTEGER,
    created_at      INTEGER NOT NULL,
    updated_at      INTEGER NOT NULL
);
CREATE UNIQUE INDEX uk_traffic_client_period ON traffic_records(client_id, period_start);
CREATE INDEX idx_traffic_plan ON traffic_records(user_plan_id);
CREATE INDEX idx_traffic_period ON traffic_records(period_start);
CREATE INDEX idx_traffic_user ON traffic_records(user_id, period_start DESC);

-- 按天汇总的增量流量，用于仪表盘与用户端趋势图（累计值，不做扣费依据）
CREATE TABLE traffic_daily (
    id              INTEGER PRIMARY KEY AUTOINCREMENT,
    user_id         INTEGER NOT NULL,
    day             TEXT    NOT NULL,
    uplink_bytes    INTEGER NOT NULL DEFAULT 0,
    downlink_bytes  INTEGER NOT NULL DEFAULT 0,
    total_bytes     INTEGER NOT NULL DEFAULT 0,
    updated_at      INTEGER NOT NULL
);
CREATE UNIQUE INDEX uk_traffic_daily_user_day ON traffic_daily(user_id, day);
CREATE INDEX idx_traffic_daily_day ON traffic_daily(day);

CREATE TABLE push_logs (
    id                INTEGER PRIMARY KEY AUTOINCREMENT,
    request_id        TEXT    NOT NULL UNIQUE,
    server_id         INTEGER REFERENCES servers(id) ON DELETE SET NULL,
    server_name       TEXT    NOT NULL,
    inbound_id        INTEGER REFERENCES inbounds(id) ON DELETE SET NULL,
    action            TEXT    NOT NULL CHECK (action IN ('push', 'sync_server', 'validate', 'rollback', 'probe')),
    config_hash       TEXT,
    result            TEXT    NOT NULL CHECK (result IN ('success', 'failed', 'skipped', 'timeout')),
    http_status       INTEGER,
    duration_ms       INTEGER,
    message           TEXT,
    error_detail      TEXT,
    operator          TEXT    NOT NULL,
    created_at        INTEGER NOT NULL
);
CREATE INDEX idx_push_logs_server_time ON push_logs(server_id, created_at DESC);
CREATE INDEX idx_push_logs_result ON push_logs(result, created_at DESC);
CREATE INDEX idx_push_logs_created ON push_logs(created_at DESC);

CREATE TABLE subscription_logs (
    id              INTEGER PRIMARY KEY AUTOINCREMENT,
    user_id         INTEGER,
    user_plan_id    INTEGER,
    token_hash      TEXT    NOT NULL,
    ip              TEXT    NOT NULL,
    user_agent      TEXT,
    format          TEXT,
    result          TEXT    NOT NULL CHECK (result IN ('ok', 'expired', 'depleted', 'disabled', 'invalid_token', 'rate_limited', 'ua_blocked', 'reset')),
    bytes_sent      INTEGER,
    created_at      INTEGER NOT NULL
);
CREATE INDEX idx_subscription_logs_created ON subscription_logs(created_at DESC);
CREATE INDEX idx_subscription_logs_user ON subscription_logs(user_id, created_at DESC);
CREATE INDEX idx_subscription_logs_token ON subscription_logs(token_hash, created_at DESC);

CREATE TABLE webdav_config (
    id              INTEGER PRIMARY KEY CHECK (id = 1),
    url             TEXT    NOT NULL DEFAULT '',
    username        TEXT    NOT NULL DEFAULT '',
    password_enc    TEXT    NOT NULL DEFAULT '',
    remote_dir      TEXT    NOT NULL DEFAULT '',
    enabled         INTEGER NOT NULL DEFAULT 0,
    retention_count INTEGER NOT NULL DEFAULT 7 CHECK (retention_count BETWEEN 1 AND 90),
    schedule        TEXT    NOT NULL DEFAULT '0 3 * * *',
    timeout_sec     INTEGER NOT NULL DEFAULT 60,
    last_backup_at  INTEGER,
    last_result     TEXT CHECK (last_result IN ('success', 'failed', 'never')),
    last_error      TEXT,
    created_at      INTEGER NOT NULL,
    updated_at      INTEGER NOT NULL
);

CREATE TABLE backup_records (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    filename    TEXT    NOT NULL UNIQUE,
    size_bytes  INTEGER,
    sha256      TEXT,
    trigger     TEXT    NOT NULL CHECK (trigger IN ('manual', 'cron')),
    status      TEXT    NOT NULL CHECK (status IN ('running', 'success', 'failed')),
    encrypted   INTEGER NOT NULL DEFAULT 1,
    note        TEXT,
    remote_path TEXT,
    local_path  TEXT,
    started_at  INTEGER NOT NULL,
    finished_at INTEGER,
    duration_ms INTEGER,
    error       TEXT,
    created_at  INTEGER NOT NULL
);
CREATE INDEX idx_backup_records_created ON backup_records(created_at DESC);
CREATE INDEX idx_backup_records_status ON backup_records(status);

CREATE TABLE invite_codes (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    code        TEXT    NOT NULL UNIQUE,
    max_uses    INTEGER NOT NULL DEFAULT 1 CHECK (max_uses >= 0),
    used_count  INTEGER NOT NULL DEFAULT 0,
    enabled     INTEGER NOT NULL DEFAULT 1,
    expires_at  INTEGER,
    remark      TEXT,
    created_at  INTEGER NOT NULL,
    updated_at  INTEGER NOT NULL
);

CREATE TABLE settings (
    key         TEXT PRIMARY KEY,
    value       TEXT NOT NULL,
    updated_at  INTEGER NOT NULL
);
