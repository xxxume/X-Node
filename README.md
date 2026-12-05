# X-Node

轻量多机 sing-box 管理面板：一台面板集中管理 N 台节点机器，每台节点机器运行独立的 Go Agent。个人自用，不包含支付与 WebSocket。管理端与用户端前端位于 `frontend/`（Vue3 + NaiveUI），构建产物内嵌进面板二进制。

- 面板：Go + SQLite（纯 Go 驱动），单二进制 / Docker 部署
- Agent：独立 Go 程序，通过 HMAC 签名接口接收配置推送并上报流量
- 测试：模板渲染、HMAC 防重放、流量差值扣减、备份加密签名、订阅边界均有单元测试

---

## 目录

- [1. 安装部署](#1-安装部署)
- [2. 功能概览](#2-功能概览)
- [3. 架构与数据模型](#3-架构与数据模型)
- [4. 目录结构](#4-目录结构)
- [5. 环境变量](#5-环境变量)
- [6. 使用流程](#6-使用流程)
- [7. 模板编写](#7-模板编写)
- [8. 节点 Agent](#8-节点-agent)
- [9. 流量计费与定时任务](#9-流量计费与定时任务)
- [10. 备份与恢复](#10-备份与恢复)
- [11. 设置项](#11-设置项)
- [12. API 摘要](#12-api-摘要)
- [13. 构建与测试](#13-构建与测试)
- [14. 安全建议](#14-安全建议)
- [15. 常见问题](#15-常见问题)

## 1. 安装部署

面板与节点 Agent 分开部署：面板只需部署一台；每台运行 sing-box 的节点机器各装一个 Agent。入口机不需要 Agent。

> Agent 需要写入 sing-box 配置并执行 `systemctl` 重载，直接运行在宿主机上，不使用 Docker；面板支持 Docker 与 install.sh 两种方式。

### 1.1 面板：Docker Compose（推荐）

```bash
git clone <仓库地址> xnode && cd xnode
cp .env.example .env

# 首次启动必改：至少设置管理员密码；生产环境同时固定两个密钥与对外地址
vi .env

docker compose up -d --build
docker logs -f xnode-panel   # 未设置 XN_ADMIN_PASSWORD 时，随机密码会打印在日志中
```

访问 `http://<服务器IP>:8080`。

首次启动必须确认的项：

| 项 | 说明 |
| --- | --- |
| `XN_ADMIN_PASSWORD` | 空库时创建的种子管理员密码；留空会随机生成并打印在日志 |
| `XN_JWT_SECRET` | JWT 签名密钥，至少 32 字符；留空自动生成到数据目录 |
| `XN_MASTER_KEY` | 敏感字段加密主密钥；留空自动生成到数据目录 |
| `XN_PUBLIC_URL` | 面板对外地址，影响订阅链接展示 |
| `XN_DATA_VOLUME` | 宿主机数据目录，必须持久化 |

> 备份恢复后进程会主动退出等待文件替换，请保留 `restart: unless-stopped`。

### 1.2 面板：install.sh（裸机 / systemd）

```bash
sudo chmod +x deploy/panel/install.sh
sudo ./deploy/panel/install.sh --mode binary --port 8080
```

脚本会编译二进制、创建 `xnode` 系统用户、写入 `/etc/xnode-panel.env` 与 systemd unit 并启动。数据默认在 `/var/lib/xnode`。

非交互快速安装（务必替换密码与地址）：

```bash
sudo ./deploy/panel/install.sh --mode binary --port 8080 --yes \
  --admin-user admin --admin-password '替换为强密码' \
  --public-url 'https://panel.example.com'
```

常用参数：`--upgrade` 保留数据升级、`--uninstall` 卸载保留数据、`--uninstall --purge` 卸载并删除数据。完整参数见 `--help`。

也可以完全手动启动：

```bash
CGO_ENABLED=0 go build -o /usr/local/bin/xnode-panel ./cmd/panel
export XN_LISTEN=:8080 XN_DATA_DIR=/var/lib/xnode \
       XN_ADMIN_USERNAME=admin XN_ADMIN_PASSWORD='替换为强密码'
/usr/local/bin/xnode-panel
```

首次登录：空库时用 `XN_ADMIN_USERNAME` / `XN_ADMIN_PASSWORD` 创建种子管理员；未提供密码时随机生成并打印日志。种子账号只在空库创建，登录后请立即改密。

### 1.3 节点 Agent：install.sh（systemd）

先在面板「服务器」中新建机器，保存一次性返回的 `server_id` 与 `agent_secret`，然后在节点机器执行：

```bash
sudo chmod +x deploy/agent/install.sh
sudo ./deploy/agent/install.sh \
  --panel-url 'https://panel.example.com' \
  --server-id '1' \
  --token '面板一次性显示的 Agent 密钥' \
  --public-ip '203.0.113.10' \
  --panel-ip '198.51.100.10' \
  --config-path '/etc/sing-box/config.json' \
  --check-command 'sing-box check -c {file}' \
  --reload-command 'systemctl reload-or-restart sing-box' \
  --add-stats
```

首次安装必须确认的项：

| 参数 | 说明 |
| --- | --- |
| `--panel-url` | 面板地址，Agent 心跳与流量上报使用 |
| `--server-id` | 面板中该机器的服务器 ID |
| `--token` | 创建服务器时一次性显示的 Agent 密钥 |
| `--public-ip` | 本机对外 IP |
| `--panel-ip` | 面板出口 IP，写入 Agent IP 白名单（建议必填） |
| `--config-path` | sing-box 配置路径 |
| `--check-command` / `--reload-command` | 按实际安装方式调整；`{file}` 会替换为临时文件 |
| `--add-stats` | 为 sing-box 配置补 `v2ray_api` / `clash_api` 统计段（会先备份原配置） |

脚本会编译 Agent、写入 `/etc/xnode-agent/config.json`（0600）并启动 `xnode-agent.service`。

### 1.4 节点 Agent：预编译二进制

```bash
CGO_ENABLED=0 go build -o xnode-agent ./cmd/agent
sudo install -m 0755 xnode-agent /usr/local/bin/xnode-agent
sudo /usr/local/bin/xnode-agent -config /etc/xnode-agent/config.json
```

systemd 单元示例见 `deploy/systemd/xnode-agent.service`；完整配置字段与部署细节见「8. 节点 Agent」。

## 2. 功能概览

- 多机管理：服务器（机器）、节点（inbound）、入口（inbound_endpoint）三层模型
- 多入口分享：一个节点可挂多个入口，面板只记录地址、不参与转发；复制节点 = 为同一节点新增入口，凭据不变
- 节点分类：单分类（默认「共享」），用户与分类多对多；用户可见 = 分类授权 ∩ 节点启用 ∩ 入口启用
- 模板：整份 sing-box 服务端配置 + 单条 `share_link`，Go `text/template` 渲染；预置 9 个模板
- 订阅：`GET /sub/{token}` 返回 base64 分享链接；支持开关、域名、UA 限制、日志保留、token 重置
- 认证：注册（可关、可邀请码）、登录、JWT、RBAC、登录失败限流与锁定
- 流量：Agent 上报累计值，面板存基线取差值扣减；支持周期重置、超额停用/告警
- 推送：变更后异步推送整机配置，带重试、desired/applied hash、推送日志
- 备份：本地 + WebDAV，AES-256-GCM 加密 + HMAC 签名，支持远端列表、删除、恢复
- 设置：七组阈值全部落在 `setting` 表，后台可改，不硬编码

## 3. 架构与数据模型

```
        ┌───────────────┐   HTTPS + JWT    ┌────────────────┐
浏览器 →│   Panel (Go)  │←────────────────→│  管理端 API     │
        │   SQLite      │                  └────────────────┘
        │               │   HMAC 签名推送   ┌────────────────┐
        │               │─────────────────→│ Agent (节点机)  │
        │               │←─────────────────│ 心跳 / 流量上报 │
        └───────────────┘                  └───────┬────────┘
                                                   │ 写配置 + reload
                                             ┌─────▼─────┐
                                             │  sing-box │
                                             └───────────┘
```

层级关系：

| 概念 | 说明 |
| --- | --- |
| server | 一台机器：IP、Agent 地址、密钥、在线状态、心跳、整机 desired/applied hash |
| inbound | 某台机器上的一个节点：协议、端口、模板、分类 |
| inbound_endpoint | 节点的入口：host、port、备注、启用、是否主入口；入口机不装 Agent、不推送 |
| client | 用户在某节点下的凭据，`email_tag` 全局唯一，形如 `u{uid}_i{iid}` |
| node_category | 节点分类，单分类，默认「共享」 |
| user_category | 用户与分类多对多授权 |
| plan / user_plan | 套餐只管额度与时长；一个用户同时只有一条生效分配 |

关键规则：

- 面板不转发流量。中转由用户自行在其他地方配置，面板只按入口渲染分享链接。
- 入口只需校验地址/端口合法性与 `host:port` 冲突（仅启用入口参与唯一性判断）。
- 新用户默认无分类；删除分类时其节点回落到「共享」。
- 续费 = 延长或重置当前分配，不支持多条叠加。
- 停用/过期/取消：先改库，再异步推送；失败写 `push_log` 并标记 `pending/failed`，可重试。

## 4. 目录结构

```
cmd/panel/                 面板入口
cmd/agent/                 Agent 入口
internal/panel/            面板全部实现
  api_*.go                 HTTP 接口
  store/                   SQLite 存储层与迁移
  render/                  模板渲染、分享链接、内置模板
  push/                    配置渲染与推送
  scheduler/               定时任务
  backup/                  WebDAV 与加密备份
  sub/                     订阅边界
  settings/                七组设置
  auth/                    JWT、Argon2id、限流锁定
internal/agent/            Agent 实现（验签、落盘重载、统计上报）
internal/sign/             HMAC 规范化签名与 nonce 防重放
frontend/                  管理端 + 用户端前端（Vue3 + Vite + NaiveUI）
internal/panel/web/        前端构建产物（由 Go embed 打包）
deploy/panel/install.sh    面板安装脚本
deploy/agent/install.sh    节点 Agent 安装脚本
deploy/systemd/            systemd unit 示例
examples/                  Agent 配置与自定义模板示例
docs/design.md             前期设计稿（背景参考）
```

## 5. 环境变量

| 变量 | 默认值 | 说明 |
| --- | --- | --- |
| `XN_LISTEN` | `:8080` | 面板监听地址 |
| `XN_DATA_DIR` | `./data` | 数据目录（数据库、备份、临时文件、自动生成的密钥） |
| `XN_PUBLIC_URL` | 空 | 面板对外地址，用于展示订阅链接 |
| `XN_TZ` | `Asia/Shanghai` | 时区 |
| `XN_ADMIN_USERNAME` | `admin` | 空库时创建的种子管理员用户名 |
| `XN_ADMIN_PASSWORD` | 空 | 空则随机生成并打印日志 |
| `XN_JWT_SECRET` | 自动生成 | JWT 密钥，至少 32 字符；留空写入 `数据目录/jwt.secret` |
| `XN_MASTER_KEY` | 自动生成 | 主密钥，用于 AES-GCM 加密敏感字段；留空写入 `数据目录/master.key` |
| `XN_LOG_LEVEL` | `info` | `debug` / `info` / `warn` / `error` |

> 迁移服务器时，必须同时迁移数据目录中的 `jwt.secret` 与 `master.key`，否则已加密的 Agent 密钥、WebDAV 密码与备份密码将无法解密。

## 6. 使用流程

### 6.1 添加服务器并部署 Agent

1. 管理端「服务器」新建：填写名称、Agent 地址（如 `http://203.0.113.10:10086`）、对外 IP。
2. 创建成功会一次性返回 `server_id` 与 `agent_secret`，请立即保存。
3. 在节点机器上运行 `deploy/agent/install.sh`，填写面板地址、`server_id`、密钥、本机公网 IP、面板出口 IP。
4. 面板中点击「测试」确认 Agent 可达；节点配置变更后点击「同步」或等待自动推送。

### 6.2 模板

- 内置 9 个模板会在首次启动时写入：VLESS+Reality、VLESS+WS+TLS、VLESS+gRPC+TLS、VMess+WS+TLS、Trojan+TLS、Hysteria2、TUIC v5、Shadowsocks 2022、AnyTLS。
- 模板 = 该节点整份 sing-box 服务端配置；`share_link` 是单条分享链接模板，与配置同源渲染。
- 新建模板时可直接复制 `internal/panel/render/builtin/*.tmpl`，或参考 `examples/templates/`。
- 修改内置模板不会覆盖已存在记录；可通过「克隆」创建自定义模板。

### 6.3 节点分类

- 首次启动自动创建「共享」分类并标记为默认。
- 节点必须属于一个分类；删除分类时节点回落到「共享」。
- 用户需要被授权分类后才能看到该分类下的节点。管理员不受分类限制。

### 6.4 节点与入口

1. 新建节点：选择机器、模板、分类，填写名称、tag、监听地址/端口、TLS 模式与参数 JSON。
2. 新建入口：host、port、备注；首个启用入口自动成为主入口。
3. 「复制节点」= 在同一节点下新增入口，凭据与配置不变；分享链接按入口地址分别渲染。
4. 入口机不需要安装 Agent，面板也不会向入口地址推送配置。

### 6.5 套餐与用户

1. 新建套餐：流量额度、时长（天）、设备数、限速、价格（仅记录，不支付）。
2. 新建用户或注册；分配套餐时选择该用户需要开通的节点，系统会按 `u{uid}_i{iid}` 生成凭据。
3. 续费支持延长或重置；同一用户同时只有一条生效分配。
4. 用户分类授权决定其可见节点范围。
5. 订阅 token 在分配套餐时生成；后台可查看完整订阅地址、重置 token（旧地址立即失效并写订阅日志）。

### 6.6 订阅

- 地址：`GET /sub/{token}`，返回 base64（一行一条分享链接）。
- 返回 403 的情况：订阅开关关闭时按无效处理、用户停用、套餐过期、超量且策略为 `block`。
- 策略为 `warn` 时照常返回，仅在仪表盘/日志中体现。
- 后台可配置订阅域名、UA 关键词白名单、限流、访问日志保留天数。

## 7. 模板编写

模板上下文（服务端配置与分享链接共用）：

| 变量 | 说明 |
| --- | --- |
| `.Server.ID/.Name/.PublicIP/.Region` | 机器信息 |
| `.Inbound.ID/.Name/.Tag/.Protocol/.Listen/.ListenPort/.TLSMode` | 节点信息 |
| `.Endpoint.Host/.Port/.Remark` | 入口信息（分享链接） |
| `.Client.UUID/.Password/.Email/.Flow` | 单条分享链接对应凭据 |
| `.Clients` | 服务端配置渲染时的凭据列表 |
| `.Stats.Listen` | v2ray 统计监听地址（设置项 `node.stats_listen`） |
| `.Params.xxx` | 节点参数 JSON 的字段（数字/布尔会转字符串） |
| `.Address/.Port/.Name/.UUID/.Password/.PublicKey/.ShortID/.SNI` | 分享链接便捷变量 |

可用函数：`json`、`default`、`join`、`upper`、`lower`、`b64`、`b64url`、`dict`，以及 Go 模板内置的 `printf`、`urlquery` 等。

多节点合并规则：每个节点先独立渲染出完整配置，再合并 `inbounds` 与 `experimental.v2ray_api.stats.users`；`log/dns/route/outbounds` 等取第一个模板。多个模板的 `clash_api` 地址不一致时会产生告警并保留第一个。

`share_link` 示例（VLESS + WS + TLS）：

```gotemplate
vless://{{ .UUID }}@{{ .Address }}:{{ .Port }}?encryption=none&security=tls&sni={{ urlquery .SNI }}&type=ws&path={{ urlquery (default "/ws" .Params.path) }}&host={{ urlquery (default .SNI .Params.host) }}#{{ urlquery .Name }}
```

分享链接渲染规则：

- 节点有几个启用入口，就为每个入口渲染一条链接，名称形如 `节点名-入口备注`。
- 模板未配置 `share_link` 时，按协议生成默认链接（支持 vless/vmess/trojan/hysteria2/tuic/shadowsocks/anytls）。

## 8. 节点 Agent

### 8.1 安装

```bash
sudo chmod +x deploy/agent/install.sh
sudo ./deploy/agent/install.sh \
  --panel-url https://panel.example.com \
  --server-id 1 \
  --token '面板一次性密钥' \
  --public-ip 203.0.113.10 \
  --panel-ip 198.51.100.10 \
  --add-stats
```

脚本会：

- 编译（或使用 `--binary` 指定的）Agent，安装到 `/usr/local/bin/xnode-agent`
- 写入 `/etc/xnode-agent/config.json`（0600）
- 生成并启动 `xnode-agent.service`
- `--add-stats` 可选地为 sing-box 配置补 `experimental.v2ray_api` 与 `clash_api`（自动备份原配置）

### 8.2 配置项

示例见 `examples/agent.config.example.json`，完整字段：

| 字段 | 默认值 | 说明 |
| --- | --- | --- |
| `listen` | `:10086` | Agent 监听地址 |
| `panel_url` | 必填 | 面板地址 |
| `server_id` | 必填 | 面板中的服务器 ID |
| `public_ip` | 必填 | 本机对外 IP |
| `token` / `token_previous` | 必填 | 当前/旧密钥，支持轮换灰度 |
| `config_path` | `/etc/sing-box/config.json` | sing-box 配置路径 |
| `check_command` | `sing-box check -c {file}` | 校验命令，`{file}` 会被替换为临时文件 |
| `reload_command` | `systemctl reload-or-restart sing-box` | 重载命令 |
| `version_command` | `sing-box version` | 版本探测 |
| `report_interval_sec` | `60` | 流量上报间隔 |
| `heartbeat_interval_sec` | `30` | 心跳间隔 |
| `stats_mode` | `auto` | `auto` / `v2ray` / `clash` |
| `v2ray_api` | `127.0.0.1:10085` | v2ray 统计地址 |
| `clash_api` | `127.0.0.1:9090` | clash 统计地址 |
| `ip_whitelist` | 空（允许全部） | 允许访问 Agent 的 IP/CIDR，建议只填面板出口 IP |
| `signature_window_sec` | `300` | 签名时间窗 |
| `max_body_bytes` | `8388608` | 请求体上限 |
| `rate_limit_per_min` | `120` | 每 IP 每分钟请求上限 |
| `state_path` | 配置目录下 `agent-state.json` | 状态文件 |

### 8.3 推送与回滚

`POST /push-config` 流程：

1. 校验 IP 白名单、限流。
2. 校验 HMAC-SHA256 签名、时间戳窗口、nonce 防重放（验签通过后才记录 nonce）。
3. 写临时文件 → 执行校验命令 → 备份旧配置 → 原子覆盖 → 执行重载命令。
4. 任一步失败则回滚旧配置，并返回失败阶段与原因。
5. 成功后持久化 applied hash，心跳时与面板 desired hash 对比。

规范化签名串：

```
METHOD\nPATH\nTIMESTAMP\nNONCE\nhex(SHA256(body))
```

## 9. 流量计费与定时任务

- 面板保存每个凭据在当前周期的累计基线，Agent 每次上报累计值，面板取差值扣减。
- 首次上报只建基线，不扣费。
- 累计值变小视为 sing-box 重启，本次累计值全部计入（不回退、不重复计费）。
- 重复上报同一累计值差值 0，天然幂等。
- 跨周期迟到上报不会重复扣。
- 达到 `额度 + 宽限` 时：策略 `block` 会将分配置为 `depleted` 并停用凭据；`warn` 仅记录。
- 流量按 UTC 日期汇总到 `traffic_daily` 供趋势图使用，不作为扣费依据。

定时任务：

- 过期检查：按 `plan.expire_check_interval_sec` 扫描，先改库再异步推送
- 流量周期：`monthly` / `assign_day` / `fixed_days`，滚动时写入新周期基线
- 离线检测：超过 `node.offline_threshold_sec` 未心跳标记离线
- 日志清理：按 `log.cleanup_schedule` 清理推送日志与订阅日志
- 自动备份：按 `backup.schedule` 执行

## 10. 备份与恢复

### 10.1 WebDAV

- 后台填写 WebDAV 地址、账号、密码、远端目录、保留份数、计划。
- 密码使用主密钥 AES-GCM 加密入库，接口不回显。
- 仅允许 `http/https`；默认禁止访问内网地址，内网 WebDAV 需显式开启 `backup.webdav_allow_private`。
- 支持测试连接、手动备份、查看远端列表（完整/篡改/来源未知）、删除远端备份。

### 10.2 备份格式

- 文件容器：`magic(XNBK1) | version | salt | nonce | AES-256-GCM 密文 | HMAC-SHA256`
- 密钥由备份密码经 PBKDF2（210000 次）派生；密码错误或文件被篡改都会校验失败。
- zip 内容：`snapshot.db`、`templates/*.json`、`manifest.json`（版本、表结构版本、时间、校验和、表行数）。

### 10.3 恢复

1. 在备份记录中点击恢复，需二次确认并选择文件名。
2. 面板先对当前数据库做本地预快照，再关闭数据库、替换文件，然后进程退出。
3. 由 Docker `restart: unless-stopped` 或 systemd `Restart=always` 自动拉起。
4. 只支持整库恢复，不支持部分恢复。

## 11. 设置项

全部设置落在 `setting` 表，后台「设置」中按七组展示与校验：

| 分组 | 代表项 |
| --- | --- |
| 站点 `site` | 站点名称、站点地址、时区 |
| 认证与安全 `auth` | 注册开关、邀请码开关、JWT 有效期、密码最小长度、登录失败阈值/锁定时长、登录与注册限流 |
| 用户与套餐 `user_plan` | 超额宽限、超额策略、周期重置方式/天数、过期检查间隔 |
| 节点与推送 `node_push` | 离线阈值、推送超时/重试/退避/合并窗口、跳过 Agent 证书校验、签名时间窗、统计监听地址 |
| 备份 `backup` | 自动备份 cron、本地保留份数、加密开关、备份密码、WebDAV 内网开关/超时 |
| 订阅 `subscription` | 订阅开关、订阅域名、UA 白名单、限流、日志保留天数 |
| 日志清理 `logs` | 推送日志保留天数、清理 cron |

## 12. API 摘要

统一响应包络：

```json
{ "code": 0, "message": "ok", "data": {}, "request_id": "..." }
```

管理端接口使用 `Authorization: Bearer <JWT>`；管理员接口在 `/api/v1/admin/*` 下。

| 模块 | 接口 |
| --- | --- |
| 运维 | `GET /healthz`、`GET /readyz` |
| 元信息 | `GET /api/v1/meta`、`POST /api/v1/setup/init` |
| 认证 | `POST /api/v1/auth/login`、`POST /api/v1/auth/register`、`GET /api/v1/auth/me`、`POST /api/v1/auth/refresh`、`POST /api/v1/auth/logout`、`PUT /api/v1/auth/password` |
| 订阅 | `GET/HEAD /sub/{token}` |
| Agent 回调 | `POST /agent/v1/heartbeat`、`POST /agent/v1/report/traffic`、`POST /agent/v1/report/event`（HMAC 签名） |
| 用户端 | `/api/v1/me/profile`、`/me/plan`、`/me/traffic`、`/me/nodes`、`/me/nodes/{id}/config`、`/me/subscription`、`/me/subscription-logs` |
| 服务器 | `/api/v1/admin/servers` CRUD、`/{id}/test`、`/{id}/sync`、`/{id}/rotate-key`、`/{id}/push-status` |
| 模板 | `/api/v1/admin/templates` CRUD、`/{id}/clone`、`/{id}/preview` |
| 节点 | `/api/v1/admin/inbounds` CRUD、`/{id}/toggle`、`/{id}/render`、`/{id}/push`、`/{id}/config` |
| 入口 | `/api/v1/admin/inbounds/{id}/endpoints`、`/api/v1/admin/endpoints/{id}` |
| 凭据 | `/api/v1/admin/inbounds/{id}/clients`、`/clients/batch`、`/api/v1/admin/clients/{id}`、`/{id}/reset-credential` |
| 分类 | `/api/v1/admin/node-categories` CRUD |
| 套餐 | `/api/v1/admin/plans` CRUD |
| 用户 | `/api/v1/admin/users` CRUD、`/{id}/plan`（分配/修改/取消/续费/重置流量）、`/{id}/provision`、`/{id}/categories`、`/{id}/clients`、`/{id}/traffic`、`/{id}/subscription` |
| 日志 | `/api/v1/admin/push-logs`、`/{id}/retry`、`/api/v1/admin/sync-queue`、`/api/v1/admin/subscription-logs` |
| 备份 | `/api/v1/admin/webdav`、`/webdav/test`、`/api/v1/admin/backups`、`/backups/remote`、`/backups/{id}/restore` |
| 设置 | `GET/PUT /api/v1/admin/settings` |
| 邀请码 | `/api/v1/admin/invite-codes` |

## 13. 构建与测试

### 13.1 前端（Vue3 + NaiveUI）

管理端与用户端是两个独立入口，源码位于 `frontend/`，构建产物写入 `internal/panel/web/`，由 Go `embed` 打包进二进制。要求 Node.js 18+（推荐 20/22）。

```bash
cd frontend
npm install
npm run dev     # 打开 http://localhost:5173/admin/ 或 /portal/，API 代理到 127.0.0.1:8080
npm run build   # 产物：internal/panel/web/{admin.html,portal.html,assets/}
```

- 开发前先启动面板（默认 `:8080`），代理目标可在 `frontend/vite.config.ts` 中修改。
- 部署或构建镜像前必须执行 `npm run build`；Docker 构建不会自动运行 npm。
- 管理端路由为 `/admin/*`，用户端为 `/portal/*`，后端对未知路径回退到对应入口 HTML。
- 技术栈：Vue3 + Vite + NaiveUI + Vue Router + Pinia + TypeScript；JWT 存于 localStorage，401 统一跳转登录。

### 13.2 Go

要求 Go 1.24+。

```bash
# 面板
CGO_ENABLED=0 go build -o xnode-panel ./cmd/panel

# Agent
CGO_ENABLED=0 go build -o xnode-agent ./cmd/agent

# 全部包
go build ./...
go vet ./...

# 单元测试
go test ./...
```

测试覆盖：

- `internal/panel/render`：内置模板合法 JSON、share_link、vmess 载荷、合并规则、hash 稳定性
- `internal/sign`：签名/验签、时间窗、nonce 重放、body/path 篡改、密钥轮换
- `internal/panel/store`：流量基线、差值、幂等、重启、超额 block/warn、未知凭据、周期滚动
- `internal/panel/backup`：打包、加密、签名、错误密码、篡改、截断、manifest 校验
- `internal/panel/sub`：正常订阅、无效 token、订阅关闭、用户停用、过期、超额、UA 限制

## 14. 安全建议

- 生产环境使用 HTTPS 反向代理，并设置 `XN_PUBLIC_URL`。
- 手动固定 `XN_JWT_SECRET` 与 `XN_MASTER_KEY`，并备份数据目录中的密钥文件。
- Agent 的 `ip_whitelist` 只放面板出口 IP；面板侧 `node.push_tls_skip_verify` 默认关闭。
- 定期轮换 Agent 密钥（面板支持保留旧密钥灰度）。
- 不要在公网暴露 Agent 端口；用防火墙限制来源。
- 备份密码请单独保存，丢失后备份无法解密。

## 15. 常见问题

**Q：面板重启后订阅链接还能用吗？**
A：能，但必须保留原数据目录（含 `jwt.secret`、`master.key` 与数据库）。

**Q：恢复备份后服务没有自动起来？**
A：恢复流程会主动退出进程，请确认 Docker `restart: unless-stopped` 或 systemd `Restart=always` 生效。

**Q：节点推送成功但客户端无流量？**
A：检查 sing-box 是否启用 `experimental.v2ray_api.stats`、Agent 的 `v2ray_api` 地址、模板是否渲染了 `.Stats.Listen` 与用户列表。

**Q：入口机和节点机需要都装 Agent 吗？**
A：不需要。只有真正运行 sing-box、需要接收配置的节点机需要 Agent；入口机只记录地址。

**Q：为什么用户看不到节点？**
A：依次检查：用户是否被授权分类、节点是否启用、入口是否启用、凭据是否启用、套餐是否生效。
