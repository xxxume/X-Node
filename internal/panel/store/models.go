package store

// 本文件定义与数据库表一一对应的模型。时间字段统一为 Unix 秒。

type User struct {
	ID           int64  `json:"id"`
	Username     string `json:"username"`
	PasswordHash string `json:"-"`
	Role         string `json:"role"`
	Status       string `json:"status"`
	Email        string `json:"email"`
	TokenVersion int64  `json:"-"`
	SubTokenHash string `json:"-"`
	SubTokenEnc  string `json:"-"`
	Remark       string `json:"remark"`
	LastLoginAt  int64  `json:"last_login_at"`
	LastLoginIP  string `json:"last_login_ip"`
	CreatedAt    int64  `json:"created_at"`
	UpdatedAt    int64  `json:"updated_at"`
}

type NodeCategory struct {
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	SortOrder int    `json:"sort_order"`
	Remark    string `json:"remark"`
	Enabled   bool   `json:"enabled"`
	IsDefault bool   `json:"is_default"`
	CreatedAt int64  `json:"created_at"`
	UpdatedAt int64  `json:"updated_at"`
}

type Server struct {
	ID             int64  `json:"id"`
	Name           string `json:"name"`
	Address        string `json:"address"`
	PublicIP       string `json:"public_ip"`
	Region         string `json:"region"`
	AgentSecretEnc string `json:"-"`
	KeyVersion     int    `json:"key_version"`
	Status         string `json:"status"`
	SyncState      string `json:"sync_state"`
	LastSeenAt     int64  `json:"last_seen_at"`
	LastPushAt     int64  `json:"last_push_at"`
	DesiredHash    string `json:"desired_hash"`
	AppliedHash    string `json:"applied_hash"`
	LastError      string `json:"last_error"`
	AgentVersion   string `json:"agent_version"`
	SingboxVersion string `json:"singbox_version"`
	Remark         string `json:"remark"`
	CreatedAt      int64  `json:"created_at"`
	UpdatedAt      int64  `json:"updated_at"`
}

type Template struct {
	ID            int64  `json:"id"`
	Name          string `json:"name"`
	Protocol      string `json:"protocol"`
	Content       string `json:"content"`
	ShareLink     string `json:"share_link"`
	ClientContent string `json:"client_content"`
	Description   string `json:"description"`
	Version       int    `json:"version"`
	Enabled       bool   `json:"enabled"`
	IsBuiltin     bool   `json:"is_builtin"`
	CreatedAt     int64  `json:"created_at"`
	UpdatedAt     int64  `json:"updated_at"`
}

type Inbound struct {
	ID             int64  `json:"id"`
	ServerID       int64  `json:"server_id"`
	TemplateID     int64  `json:"template_id"`
	NodeCategoryID int64  `json:"node_category_id"`
	Name           string `json:"name"`
	Tag            string `json:"tag"`
	Protocol       string `json:"protocol"`
	Listen         string `json:"listen"`
	ListenPort     int    `json:"listen_port"`
	TLSMode        string `json:"tls_mode"`
	Params         string `json:"params"`
	Enabled        bool   `json:"enabled"`
	Remark         string `json:"remark"`
	LastRenderHash string `json:"last_render_hash"`
	LastRenderAt   int64  `json:"last_render_at"`
	LastPushHash   string `json:"last_push_hash"`
	LastPushAt     int64  `json:"last_push_at"`
	LastPushStatus string `json:"last_push_status"`
	LastPushError  string `json:"last_push_error"`
	CreatedAt      int64  `json:"created_at"`
	UpdatedAt      int64  `json:"updated_at"`
	// 以下为列表查询附加的展示字段
	TemplateName  string `json:"template_name,omitempty"`
	ServerName    string `json:"server_name,omitempty"`
	CategoryName  string `json:"category_name,omitempty"`
	ClientCount   int    `json:"client_count"`
	EndpointCount int    `json:"endpoint_count"`
}

type Endpoint struct {
	ID        int64  `json:"id"`
	InboundID int64  `json:"inbound_id"`
	Host      string `json:"host"`
	Port      int    `json:"port"`
	Remark    string `json:"remark"`
	Enabled   bool   `json:"enabled"`
	IsPrimary bool   `json:"is_primary"`
	CreatedAt int64  `json:"created_at"`
	UpdatedAt int64  `json:"updated_at"`
}

type Plan struct {
	ID                int64  `json:"id"`
	Name              string `json:"name"`
	Description       string `json:"description"`
	TrafficLimitBytes int64  `json:"traffic_limit_bytes"`
	DurationDays      int    `json:"duration_days"`
	DeviceLimit       int    `json:"device_limit"`
	RateLimitMbps     int    `json:"rate_limit_mbps"`
	PriceCents        int64  `json:"price_cents"`
	Enabled           bool   `json:"enabled"`
	SortOrder         int    `json:"sort_order"`
	CreatedAt         int64  `json:"created_at"`
	UpdatedAt         int64  `json:"updated_at"`
}

type UserPlan struct {
	ID                int64  `json:"id"`
	UserID            int64  `json:"user_id"`
	PlanID            int64  `json:"plan_id"`
	Status            string `json:"status"`
	TrafficLimitBytes int64  `json:"traffic_limit_bytes"`
	TrafficUsedBytes  int64  `json:"traffic_used_bytes"`
	PeriodStart       int64  `json:"period_start"`
	PeriodEnd         int64  `json:"period_end"`
	ExpiresAt         int64  `json:"expires_at"`
	StartedAt         int64  `json:"started_at"`
	EndedAt           int64  `json:"ended_at"`
	Remark            string `json:"remark"`
	CreatedAt         int64  `json:"created_at"`
	UpdatedAt         int64  `json:"updated_at"`
	// 以下为查询时附加的展示字段
	PlanName     string `json:"plan_name,omitempty"`
	PlanEnabled  bool   `json:"plan_enabled,omitempty"`
	Username     string `json:"username,omitempty"`
	RemainingDay int    `json:"remaining_days,omitempty"`
}

type Client struct {
	ID            int64  `json:"id"`
	InboundID     int64  `json:"inbound_id"`
	UserID        int64  `json:"user_id"`
	UserPlanID    int64  `json:"user_plan_id"`
	EmailTag      string `json:"email_tag"`
	UUID          string `json:"uuid"`
	Password      string `json:"password"`
	Flow          string `json:"flow"`
	Enabled       bool   `json:"enabled"`
	LastTrafficAt int64  `json:"last_traffic_at"`
	CreatedAt     int64  `json:"created_at"`
	UpdatedAt     int64  `json:"updated_at"`
	// 展示字段
	Username    string `json:"username,omitempty"`
	InboundName string `json:"inbound_name,omitempty"`
	ServerName  string `json:"server_name,omitempty"`
}

type TrafficRecord struct {
	ID            int64
	ClientID      int64
	UserID        int64
	UserPlanID    int64
	ServerID      int64
	PeriodStart   int64
	UplinkBytes   int64
	DownlinkBytes int64
	TotalBytes    int64
	RawUplink     int64
	RawDownlink   int64
	LastReportAt  int64
	CreatedAt     int64
	UpdatedAt     int64
}

type PushLog struct {
	ID          int64  `json:"id"`
	RequestID   string `json:"request_id"`
	ServerID    int64  `json:"server_id"`
	ServerName  string `json:"server_name"`
	InboundID   int64  `json:"inbound_id"`
	Action      string `json:"action"`
	ConfigHash  string `json:"config_hash"`
	Result      string `json:"result"`
	HTTPStatus  int    `json:"http_status"`
	DurationMS  int64  `json:"duration_ms"`
	Message     string `json:"message"`
	ErrorDetail string `json:"error_detail"`
	Operator    string `json:"operator"`
	CreatedAt   int64  `json:"created_at"`
}

type SubscriptionLog struct {
	ID         int64  `json:"id"`
	UserID     int64  `json:"user_id"`
	UserPlanID int64  `json:"user_plan_id"`
	TokenHash  string `json:"token_hash"`
	IP         string `json:"ip"`
	UserAgent  string `json:"user_agent"`
	Format     string `json:"format"`
	Result     string `json:"result"`
	BytesSent  int64  `json:"bytes_sent"`
	CreatedAt  int64  `json:"created_at"`
}

type WebDAVConfig struct {
	ID             int64  `json:"id"`
	URL            string `json:"url"`
	Username       string `json:"username"`
	PasswordEnc    string `json:"-"`
	RemoteDir      string `json:"remote_dir"`
	Enabled        bool   `json:"enabled"`
	RetentionCount int    `json:"retention_count"`
	Schedule       string `json:"schedule"`
	TimeoutSec     int    `json:"timeout_sec"`
	LastBackupAt   int64  `json:"last_backup_at"`
	LastResult     string `json:"last_result"`
	LastError      string `json:"last_error"`
	CreatedAt      int64  `json:"created_at"`
	UpdatedAt      int64  `json:"updated_at"`
}

type BackupRecord struct {
	ID         int64  `json:"id"`
	Filename   string `json:"filename"`
	SizeBytes  int64  `json:"size_bytes"`
	SHA256     string `json:"sha256"`
	Trigger    string `json:"trigger"`
	Status     string `json:"status"`
	Encrypted  bool   `json:"encrypted"`
	Note       string `json:"note"`
	RemotePath string `json:"remote_path"`
	LocalPath  string `json:"local_path"`
	StartedAt  int64  `json:"started_at"`
	FinishedAt int64  `json:"finished_at"`
	DurationMS int64  `json:"duration_ms"`
	Error      string `json:"error"`
	CreatedAt  int64  `json:"created_at"`
}

type InviteCode struct {
	ID        int64  `json:"id"`
	Code      string `json:"code"`
	MaxUses   int    `json:"max_uses"`
	UsedCount int    `json:"used_count"`
	Enabled   bool   `json:"enabled"`
	ExpiresAt int64  `json:"expires_at"`
	Remark    string `json:"remark"`
	CreatedAt int64  `json:"created_at"`
	UpdatedAt int64  `json:"updated_at"`
}

// SettingItem 设置项的持久化形态。
type SettingItem struct {
	Key       string `json:"key"`
	Value     string `json:"value"`
	UpdatedAt int64  `json:"updated_at"`
}
