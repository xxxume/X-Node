# X-Node 设计文档

> 轻量多机 sing-box 管理面板 · 设计稿（只做设计，不含业务实现）

## 0. 文档说明

### 0.1 文档信息

| 项目 | 内容 |
| --- | --- |
| 项目代号 | X-Node |
| 文档版本 | v0.1（设计评审稿） |
| 更新日期 | 2026-12-05 |
| 适用范围 | 个人自用、单面板实例、多节点机器 |
| 代码状态 | 仅设计，不含业务代码；文中代码片段只用于说明配置结构与签名算法 |
| 关联文档 | 暂无（后续补充《Agent 运维手册》《模板编写指南》） |

### 0.2 一句话概括

一台面板（Go + SQLite + 内嵌前端，Docker 部署）集中管理 N 台节点机器；每台节点机器运行 sing-box 与独立 Go Agent；面板把「模板 + 该节点全部有效 client」渲染成完整 `config.json` 推给 Agent，Agent 校验通过后原子替换并重载；Agent 定期从 sing-box 统计接口采集用户级流量上报，面板据此扣减套餐、处理过期与禁用。用户侧通过 `GET /sub/{token}` 拿到 base64 编码的分享链接列表（按"节点 × 入口"渲染），入口机只登记地址、不装 Agent。

### 0.3 设计目标与非目标

**设计目标**

- 部署极简：面板一个镜像（二进制内嵌前端静态资源），节点侧一个 Agent 二进制 + 一个 systemd 单元。
- 配置收敛：节点配置以面板为唯一真相源，节点上不留手工改动空间，避免"配置漂移"。
- 轻量：单机 SQLite、无消息队列、无 WebSocket，前端轮询即可；无支付、无计费对账。
- 可运维：每一次推送、备份都有日志；失败可重试；节点失联在 UI 上可见。
- 可演进：订阅首期即实现（base64 分享链接列表），但不做 Clash/mihomo 格式与订阅页流量图；模板、分享链接、分类可见性都按可扩展方式设计，后续增强不需要迁移数据。

**非目标（明确不做）**

- 不做在线支付、订单、发票、优惠券。
- 不做多租户 SaaS（一个部署 = 一个"站"，没有"站点"概念）。
- 不做 WebSocket / SSE 实时推送（统一轮询）。
- 不做面板多实例集群 / 主从选举（SQLite 单写者，面板只允许单副本）。
- 不做 Clash / mihomo / 远程 profile 等订阅格式；订阅只输出 base64 编码的分享链接列表（一行一条）。
- 不做流量中转、转发或代理：面板只记录入口地址与端口，永不承载用户流量。

### 0.4 名词表

| 名词 | 含义 |
| --- | --- |
| 面板（Panel） | 集中部署的管理服务，含 HTTP API、定时任务、SQLite、内嵌前端 |
| Agent | 部署在每台节点机器上的独立 Go 程序，接收推送、校验并重载 sing-box、上报流量与心跳 |
| server | 一台机器：访问地址、公网 IP、Agent 密钥、在线状态、同步状态 |
| inbound | 某台机器上的一个节点：协议、监听地址/端口、绑定的模板、所属分类、sing-box inbound tag |
| 入口（inbound_endpoint） | 某个节点对外的访问地址与端口；一个节点可有多个入口，"复制节点"就是给同一节点加一个入口，凭据不变 |
| 分类（node_category） | 节点的可见性分组（如「共享」「香港」「大流量」），决定哪些用户能看到哪些节点 |
| client | 某用户在某条 inbound 下的凭据（uuid / password / email 标记），是渲染进配置的最小单位 |
| 模板（template） | 该节点整份 sing-box 服务端配置 + 分享链接模板，含变量占位，渲染时注入 server / inbound / endpoints / clients |
| 套餐（plan） | 只定义流量额度与时长的"商品"；节点可见范围由分类决定，不由套餐决定 |
| 分配（user_plan） | 用户与套餐的一次绑定实例，承载额度快照、已用流量、周期、到期时间，是"生效中的套餐" |
| email_tag | 写入 sing-box `users[].name` 的稳定标识，同时作为统计接口的 user key（全局唯一，见 §2.3.7） |
| 渲染（render） | 用模板 + 上下文生成完整 config.json 的过程，产物带 sha256 |
| 推送（push） | 面板把渲染结果发给 Agent，由 Agent 校验、落盘、重载的过程 |
| 待同步（pending） | 面板期望的配置与节点实际配置不一致，或最近一次推送失败 |

### 0.5 关键约束与影响

| 约束 | 来源 | 对设计的影响 |
| --- | --- | --- |
| 后端 Go + SQLite | 需求 | 单写者模型；写事务串行；备份必须用 SQLite 快照而非直接拷贝文件 |
| Docker 单镜像、前端内嵌 | 需求 | 前端构建产物通过 `go:embed` 打进二进制；`/admin` 与 `/portal` 两个入口共用同一进程 |
| 无 WebSocket | 需求 | 状态类页面轮询；推送进度用"提交后轮询 push_log"实现 |
| 模板 = 整份配置，整体覆盖 | 需求 | 不做字段级 merge；模板质量直接决定节点可用性，必须有校验与回滚 |
| 一个用户同时只有一条生效分配 | 需求 | `user_plan` 上用部分唯一索引保证；续费只有"延长"或"重置"两种语义 |
| 不做支付 | 需求 | 套餐只由管理员手工分配；无订单表、无回调、无对账 |
| 订阅首期就做，且只输出 base64 分享链接 | 需求 | `GET /sub/{token}` 返回 base64(链接列表)，一行一条；不做 Clash 格式与订阅页流量图 |
| 一个用户一个订阅 token | 需求 | token 哈希存 `user.sub_token_hash`；重置即换 token，旧链接立刻 404 |
| 中转只记录、不转发 | 需求 | 新增 `inbound_endpoint` 记录入口；面板不渲染链路 outbound、不部署入口 Agent、不推送入口机 |
| 节点可见性按分类 | 需求 | `node_category` + `user_category`；套餐只保留额度与时长，不再决定节点范围 |
| 个人自用规模 | 假设 | 目标容量 ≤ 50 台 server、≤ 5,000 用户、≤ 20,000 client、≤ 1,000 入口，SQLite 完全够用 |

---

## 1. 整体架构

### 1.1 组件职责边界

| 组件 | 部署位置 | 负责 | 明确不负责 |
| --- | --- | --- | --- |
| 面板 | 一台公网/内网服务器，Docker 单容器 | 用户与权限、分类可见性、服务器/模板/节点/入口/套餐/分配管理、配置渲染、分享链接渲染与订阅、推送编排与重试、流量归集与扣减、定时任务、WebDAV 备份、日志与统计、静态前端托管 | 不直接接触节点上的 sing-box 进程；不代理、不转发用户流量；不保存节点上的配置文件副本作为"线上真相" |
| Agent | 仅装在运行 sing-box 的节点机器，systemd 常驻 | 校验签名与来源 IP、限流、临时文件校验配置、原子替换、执行重载命令、失败回滚、采集并上报流量与心跳 | 不理解业务（不知道套餐/用户），只认"配置 + 校验 + 重载"；不主动拉取业务数据（首期由面板推送）；**不装在纯入口机** |
| 入口机（可选） | 独立机器或节点本机 | 由部署者自行配置端口转发 / 反代 / 四层转发，把入口的 host:port 指到节点 | 面板只记录 host/port，不下发配置、不装 Agent、不参与运行；不持有凭据 |
| sing-box | 每台节点机器 | 实际代理服务；暴露 clash_api / v2ray_api 供本机 Agent 读取统计 | 不感知面板存在 |
| 浏览器（管理员） | 任意 | 管理后台全部操作 | — |
| 浏览器（普通用户） | 任意 | 查看套餐、流量、节点配置 | 不可见任何管理入口与节点管理数据 |
| WebDAV | 外部（如坚果云/Nextcloud） | 存放加密备份包（`.xnb`） | 不参与运行时 |

### 1.2 架构图

```mermaid
flowchart LR
    subgraph U["用户侧"]
        A1["管理员浏览器"]
        A2["普通用户浏览器"]
        A3["用户代理客户端<br/>sing-box / Clash"]
    end

    subgraph P["面板主机（Docker 单容器）"]
        P1["Go 面板服务<br/>REST API + 渲染 + 推送编排"]
        P2[("SQLite<br/>WAL 模式")]
        P3["内嵌前端<br/>/admin + /portal"]
        P4["定时任务调度器<br/>过期 / 重试 / 重置 / 备份"]
    end

    subgraph N1["节点机器 A"]
        G1["Go Agent<br/>:2093"]
        S1["sing-box"]
        C1["clash_api / v2ray_api<br/>127.0.0.1"]
    end

    subgraph N2["节点机器 B"]
        G2["Go Agent<br/>:2093"]
        S2["sing-box"]
        C2["clash_api / v2ray_api<br/>127.0.0.1"]
    end

    subgraph X["外部服务"]
        W[("WebDAV")]
        E1["入口机（可选）<br/>端口转发 / 反代<br/>无 Agent、不推送"]
    end

    A1 -->|"HTTPS /api/v1/admin/*<br/>JWT"| P1
    A2 -->|"HTTPS /api/v1/me/*<br/>JWT"| P1
    P3 --- P1
    P1 --- P2
    P4 --- P2
    P4 -->|"加密备份包 .xnb"| W

    P1 -->|"HTTPS POST /push-config<br/>HMAC + 时间戳 + nonce"| G1
    P1 -->|"HTTPS POST /push-config"| G2
    G1 -->|"HTTPS 心跳 / 流量上报<br/>HMAC 反向签名"| P1
    G2 -->|"HTTPS 心跳 / 流量上报"| P1

    G1 -->|"校验 + 原子替换 + 重载"| S1
    G2 -->|"校验 + 原子替换 + 重载"| S2
    G1 -->|"gRPC 读取用户计数"| C1
    G2 -->|"gRPC 读取用户计数"| C2

    A3 -->|"代理流量"| S1
    A3 -.->|"经入口机（可选）"| E1
    E1 -.->|"转发到节点"| S1
    A3 -.->|"订阅 GET /sub/{token}<br/>base64 分享链接列表"| P1
```

### 1.3 通信方向与信任模型

#### 1.3.1 方向矩阵

| 链路 | 发起方 | 认证方式 | 传输 | 频率 |
| --- | --- | --- | --- | --- |
| 浏览器 → 面板 | 浏览器 | JWT（HS256，角色在 claims 中，服务端二次校验用户状态） | HTTPS（由反代或内置 TLS 终结） | 交互式 |
| 面板 → Agent | 面板 | 共享密钥 HMAC-SHA256 + 时间戳 + nonce + 服务端 IP 白名单 | HTTPS（推荐 mTLS 或证书固定） | 配置变更时 / 重试时 |
| Agent → 面板 | Agent | 同一共享密钥的反向 HMAC 签名 | HTTPS | 心跳 30s、流量 60s（可配） |
| Agent → sing-box 统计接口 | Agent | 本机回环，无鉴权或本地 secret | 127.0.0.1 gRPC / HTTP | 60s |
| 用户客户端 → 面板（订阅） | 客户端 | 订阅 token（URL path，服务端只存 sha256） | HTTPS | 客户端刷新时 |
| 面板 → 入口机 | 面板 | **无通信**：只记录 host/port，不部署 Agent、不推送配置 | — | — |
| 面板 → WebDAV | 面板 | Basic Auth（凭据 AES-GCM 加密存储） | http/https（内网需显式开启，默认仅 https） | 定时 / 手动 |
| 用户客户端 → sing-box | 用户客户端 | 协议自身（TLS / REALITY / 密码） | 公网 | 持续 |

#### 1.3.2 信任边界

1. **用户信任域**：只拿到自己的 JWT、自己的订阅链接与自己的 client 配置；所有 `/me/*` 接口的查询条件强制带 `user_id = 当前用户`；用户可见节点 = 所属分类 ∩ 节点启用 ∩ 入口启用。
2. **管理员信任域**：JWT 中 `role=admin`，但每次请求仍回查 `user.status` 与 `user.token_version`，保证禁用/改密立即生效；管理员不受分类限制。
3. **机器信任域**：面板与 Agent 之间的共享密钥是**唯一**的机器身份凭据；密钥只存于面板数据库（AES-GCM 加密）与节点本地配置文件（0600 权限）。纯入口机不在信任域内，面板只保存其地址。
4. **节点本地信任域**：sing-box 统计接口只监听 `127.0.0.1`，绝不暴露公网；Agent 的监听端口只允许面板出口 IP。
5. **入口机信任域**：入口机只做四层/七层转发，不持有凭据、不接收配置；其可靠性由部署者自行保证，面板不对其做健康检查（仅校验地址与端口合法性）。
6. **不可信输入**：模板内容、分享链接模板、Agent 上报的计数、订阅 token、所有请求体。模板必须经 `sing-box check` 校验；分享链接模板必须渲染出合法 URI；上报计数必须做 delta 合法性与重置检测（§5.4）。

### 1.4 机器间签名与防重放

面板与 Agent 使用同一套签名规范，双向请求都签。

**签名头**

| 头 | 说明 |
| --- | --- |
| `X-XN-Key-Id` | 密钥版本号（`server.key_version`），用于轮换期间灰度 |
| `X-XN-Timestamp` | Unix 秒 |
| `X-XN-Nonce` | 16 字节随机数的 hex（32 字符） |
| `X-XN-Signature` | `hex(HMAC-SHA256(secret, canonical))` |
| `Content-Type` | `application/json` |

**规范化字符串**（必须逐字节一致，不接受 JSON 重新序列化后的结果）

```text
canonical = METHOD + "\n"
          + PATH + "\n"                       // 不含 query，query 参与 body 或忽略
          + TIMESTAMP + "\n"
          + NONCE + "\n"
          + hex(SHA256(rawBody))              // 原始请求体字节，空体为 SHA256("")
signature = hex(HMAC_SHA256(secret, canonical))
```

**校验流程（接收方）**

```text
1. 校验 Key-Id 对应的密钥存在且未吊销
2. 校验来源 IP ∈ 允许列表（Agent 侧）；或请求来自已知 server.address（面板侧）
3. |now - Timestamp| <= 300s，否则 401
4. Nonce 未在 TTL 窗口（10 分钟）内出现过，否则 401（内存 LRU + TTL，容量 10k）
5. 重新计算 signature，hmac.Equal 常量时间比较，失败 401
6. 记录 nonce，进入业务处理
```

**为什么这样设计**

- 只签名 body 不够：同一份 body 可被重放到另一条路径。因此把 method + path 纳入规范化字符串。
- 时间戳 + nonce 解决重放；窗口 300s 兼顾节点时钟漂移；Agent 启动时若检测到与面板时差 > 60s，在心跳中携带本地时间供面板提示。
- 密钥轮换：面板生成新密钥写入 `key_version + 1`，Agent 配置同时接受新旧两个密钥（`token` 与 `token_previous`），灰度期结束后删除旧密钥。
- 传输层：签名不替代 TLS。个人自用可用自签证书 + 面板侧证书指纹固定（Agent 配置 `panel_ca_pem` 或 `insecure_skip_verify=false` + 指纹）；有域名则用真实证书。

> 签名只保证"请求来自持有密钥的一方"且未被篡改，不保证机密性。配置里含用户 uuid，务必走 TLS。

### 1.5 部署拓扑

**面板（docker-compose 摘要）**

```yaml
services:
  x-node-panel:
    image: xnode/panel:latest
    restart: unless-stopped
    ports:
      - "8080:8080"
    environment:
      XN_LISTEN: ":8080"
      XN_DATA_DIR: "/data"
      XN_PUBLIC_URL: "https://panel.example.com"
      XN_JWT_SECRET: "<32+ 字节随机>"
      XN_MASTER_KEY: "<32 字节 base64，用于加密 Agent 密钥、WebDAV 密码与备份密码>"
      XN_TZ: "Asia/Shanghai"
    volumes:
      - ./data:/data          # sqlite、临时备份、日志
```

- 容器内只跑一个进程；`/data/xnode.db` 为唯一数据库文件，`/data/tmp` 放备份临时文件。
- 建议前置 Caddy/Nginx 做 TLS；面板本身不处理证书申请。
- 单副本约束：不要对该容器做横向扩容（SQLite 单写者）。
- 订阅链接域名优先取 `setting.subscription_domain`，为空回落到 `setting.site_public_url`，再为空才用 `XN_PUBLIC_URL`。

**节点（安装摘要）**

```text
/usr/local/bin/xnode-agent          # 二进制
/etc/xnode-agent/config.json        # 0600，含密钥
/etc/systemd/system/xnode-agent.service
sing-box 由系统包管理器安装，配置路径 /etc/sing-box/config.json
```

上述文件由 `deploy/agent/install.sh` 生成（见 §1.7），不要求手工编辑。**纯入口机不安装 Agent**：只在面板 `inbound_endpoint` 里登记 host 与 port。

**端口表**

| 端口 | 位置 | 用途 | 暴露范围 |
| --- | --- | --- | --- |
| 8080 | 面板容器 | HTTP API + 前端 + `/sub/{token}` | 反代或内网 |
| 2093 | 节点 | Agent HTTP | 仅面板出口 IP |
| 10085 | 节点 | sing-box v2ray_api（gRPC） | 仅 127.0.0.1 |
| 9090 | 节点 | sing-box clash_api | 仅 127.0.0.1 |
| inbound.listen_port | 节点 | 代理协议监听端口 | 公网或入口机 |
| endpoint.port | 入口机 / 节点 | 用户实际连接的端口 | 公网 |

### 1.6 配置与数据的真相源

| 数据 | 真相源 | 副本 / 缓存 | 说明 |
| --- | --- | --- | --- |
| server 列表与密钥 | 面板 SQLite | 节点本地配置文件（仅本机密钥） | 节点不保存其他机器信息 |
| 模板 | 面板 SQLite | 备份包内的导出副本 | 节点不保存模板 |
| 节点期望配置 | 面板（渲染结果 + sha256，落在 `server.desired_hash`） | Agent 侧 `last_applied_hash` | 心跳上报实际 hash，面板据此判定漂移 |
| 节点实际配置 | 节点文件系统 | Agent 保留最近 N 份 `.bak` | 面板不落盘保存整份线上配置（可下载预览） |
| 流量计数 | sing-box 进程内（累计值） | Agent 上报的累计值 → 面板 `traffic_record.raw_*` | 面板用差值计算周期用量 |
| 套餐用量 | 面板 `user_plan.traffic_used_bytes` | 无 | 由上报差值累加，可人工重置 |
| 节点入口（host/port） | 面板 `inbound_endpoint` | 无 | 入口机不接收任何配置，面板只记录 |
| 订阅 token | 面板 `user.sub_token_hash`（sha256） | 无 | 明文只在生成/重置时返回一次 |
| 分享链接 | 面板即时渲染（模板 `share_link` + 入口） | 无 | 与节点配置同源渲染，不单独落库 |

### 1.7 安装脚本 install.sh

`install.sh` 分两个子命令：`panel` 与 `node`；同一脚本按参数分流，所有交互项都支持命令行参数，便于无人值守。

**面板端 `install.sh panel`**

| 步骤 | 行为 |
| --- | --- |
| 环境检测 | 识别 CPU 架构（amd64/arm64）与发行版；检测 Docker 是否可用 |
| 部署方式 | `--mode docker`（默认，生成 compose 与 `.env`）或 `--mode binary`（裸机，写 systemd 单元） |
| 交互项 | 监听端口、管理员用户名/密码（仅首次初始化）、数据目录（默认 `/data` 或 `/opt/xnode/data`） |
| 密钥生成 | 生成 `XN_JWT_SECRET`（≥ 32 字节）与 `XN_MASTER_KEY`（32 字节 base64，同时作为备份主密钥，用于加密 WebDAV 密码/备份密码）；已存在则复用，不覆盖 |
| 初始化 | 启动面板 → 调用 `/api/v1/setup/init` 创建超管（仅当未初始化）；写入默认 `setting` |
| 升级 | `--upgrade`：拉取新镜像/替换二进制，执行迁移，**保留数据目录与密钥** |
| 卸载 | `--uninstall`：停止并删除容器/单元，**默认保留数据目录**；`--purge-data` 才删除 |
| 输出 | 访问地址、管理员账号、数据目录、备份主密钥存放位置提示 |

**节点端 `install.sh node`**

| 参数 | 说明 |
| --- | --- |
| `--panel-url` | 面板地址（HTTPS） |
| `--public-ip` | 节点对外 IP/域名（写入 `agent.config.json`，供面板核对） |
| `--listen` | Agent 监听地址，默认 `0.0.0.0:2093` |
| `--token` | 与面板一致的共享密钥（由面板创建 server 时一次性下发） |
| `--config-path` | sing-box 配置路径，默认 `/etc/sing-box/config.json` |
| `--check-command` | 默认 `sing-box check -c {file}` |
| `--reload-command` | 默认 `systemctl reload sing-box` |
| `--stats` | 可选：自动补 `clash_api`（`127.0.0.1:9090`）与 `v2ray_api`（`127.0.0.1:10085`）段 |
| `--upgrade` / `--uninstall` | 升级替换二进制；卸载移除 systemd 单元，默认保留 `state.json` |

执行内容：下载/复制 `xnode-agent` 到 `/usr/local/bin`，生成 0600 权限的 `agent.config.json`，写 `xnode-agent.service` 并 `enable --now`，最后调用 `/healthz` 自检。默认**不修改** sing-box 主配置；指定 `--stats` 时，脚本先备份 `--config-path`，再补齐 `experimental.clash_api` 与 `experimental.v2ray_api.stats` 段（后续面板推送会整体覆盖该文件，因此仍建议模板自带统计段）。

---

## 2. 数据模型

### 2.1 ER 图

```mermaid
erDiagram
    USER ||--o{ CLIENT : "拥有凭据"
    USER ||--o{ USER_PLAN : "套餐分配"
    PLAN ||--o{ USER_PLAN : "被分配"
    USER_PLAN ||--o{ CLIENT : "授权"
    SERVER ||--o{ INBOUND : "承载节点"
    NODE_CATEGORY ||--o{ INBOUND : "分类"
    TEMPLATE ||--o{ INBOUND : "渲染模板"
    INBOUND ||--o{ CLIENT : "包含凭据"
    INBOUND ||--o{ INBOUND_ENDPOINT : "多个入口"
    USER ||--o{ USER_CATEGORY : "可见分类"
    NODE_CATEGORY ||--o{ USER_CATEGORY : "授权用户"
    SERVER ||--o{ PUSH_LOG : "推送记录"
    INBOUND ||--o{ PUSH_LOG : "关联节点"
    CLIENT ||--o{ TRAFFIC_RECORD : "周期流量"
    USER_PLAN ||--o{ TRAFFIC_RECORD : "归属"
    USER ||--o{ SUBSCRIPTION_LOG : "订阅访问"
    WEBDAV_CONFIG ||--o{ BACKUP_RECORD : "触发备份"

    USER {
        int id PK
        string username UK
        string role
        string status
        string sub_token_hash UK
    }
    SERVER {
        int id PK
        string name UK
        string address
        string sync_state
    }
    NODE_CATEGORY {
        int id PK
        string name UK
        int sort_order
        int enabled
    }
    TEMPLATE {
        int id PK
        string name UK
        string protocol
        string share_link
    }
    INBOUND {
        int id PK
        int server_id FK
        int template_id FK
        int category_id FK
        string tag
        int listen_port
        string params_json
    }
    INBOUND_ENDPOINT {
        int id PK
        int inbound_id FK
        string host
        int port
        int is_primary
        int enabled
    }
    CLIENT {
        int id PK
        int inbound_id FK
        int user_id FK
        int user_plan_id FK
        string email_tag UK
    }
    USER_CATEGORY {
        int user_id PK
        int category_id PK
    }
    PLAN {
        int id PK
        string name UK
        int traffic_limit_bytes
        int duration_days
    }
    USER_PLAN {
        int id PK
        int user_id FK
        int plan_id FK
        string status
        int traffic_used_bytes
        int expires_at
    }
    TRAFFIC_RECORD {
        int id PK
        int client_id FK
        int period_start
        int total_bytes
    }
    PUSH_LOG {
        int id PK
        int server_id FK
        string result
    }
    SUBSCRIPTION_LOG {
        int id PK
        int user_id FK
        string token_hash
        string result
    }
    WEBDAV_CONFIG {
        int id PK
        string url
        int retention_count
        string backup_password_enc
    }
    BACKUP_RECORD {
        int id PK
        string filename UK
        string status
        string verify_status
    }
    SETTING {
        string key PK
        string value
    }
```

### 2.2 通用约定

| 约定 | 规则 |
| --- | --- |
| 主键 | `id INTEGER PRIMARY KEY AUTOINCREMENT`，业务表不暴露自增 id 之外的复合主键 |
| 时间 | 全部存 **Unix 秒（UTC）** 的 `INTEGER`；前端按 `XN_TZ` 展示；不存本地时间字符串 |
| 字节数 | `INTEGER`，单位 byte；展示层换算 GB/TB（1 GB = 1024³） |
| 枚举 | `TEXT` + `CHECK (...)`，与 Go 常量一一对应；不使用魔法数字 |
| 布尔 | `INTEGER` 0/1 |
| 软删除 | 仅 `user` 使用 `status='disabled'`；server/inbound/plan/endpoint 物理删除并靠日志留痕；分类删除时其下节点回落到「共享」；`push_log` 不随 server 删除（`SET NULL` + 名称快照） |
| 外键 | `PRAGMA foreign_keys=ON`；删除策略见各表；SQLite 需在连接初始化时开启 |
| 命名 | 表名/字段名 `snake_case`，索引 `idx_*`，唯一索引 `uk_*` |
| JSON | 仅 `push_log.request_snapshot`、`inbound.params_json` 等字段使用 `TEXT` 存 JSON，不参与查询 |
| 展示地址 | 分享链接与用户端展示统一用 `inbound_endpoint.host + port`；`server.public_ip` 只用于面板侧展示与探测，不再作为用户连接地址 |
| 迁移 | `schema_migrations(version INTEGER PRIMARY KEY, applied_at INTEGER)`，启动时按序执行，只前进不回滚 |

### 2.3 表定义

#### 2.3.1 user（用户）

| 字段 | 类型 | 约束 | 说明 |
| --- | --- | --- | --- |
| id | INTEGER | PK AUTOINCREMENT | |
| username | TEXT | NOT NULL, UNIQUE, COLLATE NOCASE | 登录名，3–32 字符 |
| password_hash | TEXT | NOT NULL | Argon2id 编码串（含 salt/参数） |
| role | TEXT | NOT NULL DEFAULT 'user', CHECK IN ('admin','user') | 仅两种角色 |
| status | TEXT | NOT NULL DEFAULT 'active', CHECK IN ('active','disabled') | 禁用后 JWT 立即失效（配合 token_version） |
| email | TEXT | NULL | 选填，仅展示/找回提示，不做邮件验证 |
| token_version | INTEGER | NOT NULL DEFAULT 0 | 改密/禁用时 +1，JWT 校验时比对 |
| sub_token_hash | TEXT | NULL, UNIQUE | 订阅 token 的 sha256（hex）；明文只在生成/重置时返回一次，旧 token 立即 404 |
| last_login_at | INTEGER | NULL | |
| last_login_ip | TEXT | NULL | |
| remark | TEXT | NULL | 管理员备注 |
| created_at | INTEGER | NOT NULL | |
| updated_at | INTEGER | NOT NULL | |

**索引**：`uk_user_username(username)`；`idx_user_role_status(role, status)`；`uk_user_sub_token(sub_token_hash)`。

**枚举**：`role = admin | user`；`status = active | disabled`。

**说明**

- 一个用户一个订阅 token，与套餐无关：换套餐、续费、重置流量都不改变订阅链接；只有管理员"重置订阅"或用户自助重置才换 token。
- `role=admin` 不受 `user_category` 限制，可见全部启用节点；普通用户可见节点由 `user_category` 决定（见 §5.11）。

#### 2.3.2 server（节点机器）

| 字段 | 类型 | 约束 | 说明 |
| --- | --- | --- | --- |
| id | INTEGER | PK | |
| name | TEXT | NOT NULL, UNIQUE | 展示名，如 `hk-01` |
| address | TEXT | NOT NULL | 面板访问 Agent 的基址，如 `https://10.0.0.2:2093`；含 scheme 与端口 |
| public_ip | TEXT | NOT NULL | 机器对外地址（IP 或域名）；仅用于面板展示与新节点默认入口，用户连接地址以 `inbound_endpoint` 为准 |
| region | TEXT | NULL | 展示分组，如 `HK` |
| agent_secret_enc | TEXT | NOT NULL | AES-GCM(XN_MASTER_KEY) 加密后的密钥（base64） |
| key_version | INTEGER | NOT NULL DEFAULT 1 | 密钥版本，签名头携带 |
| status | TEXT | NOT NULL DEFAULT 'unknown', CHECK IN ('online','offline','unknown') | 由心跳/健康检查维护 |
| sync_state | TEXT | NOT NULL DEFAULT 'pending', CHECK IN ('in_sync','pending','failed') | 配置同步状态 |
| last_seen_at | INTEGER | NULL | 最近心跳时间 |
| last_push_at | INTEGER | NULL | 最近一次推送时间 |
| desired_hash | TEXT | NULL | 最近一次渲染出的**整机**配置 sha256（期望值） |
| applied_hash | TEXT | NULL | Agent 最近一次确认生效的整机配置 sha256 |
| last_error | TEXT | NULL | 最近失败原因摘要（截断 512 字符） |
| agent_version | TEXT | NULL | 心跳上报 |
| singbox_version | TEXT | NULL | 心跳上报 |
| remark | TEXT | NULL | |
| created_at | INTEGER | NOT NULL | |
| updated_at | INTEGER | NOT NULL | |

**索引**：`uk_server_name(name)`；`idx_server_status(status)`；`idx_server_sync(sync_state)`。

**枚举**：`status = online | offline | unknown`；`sync_state = in_sync | pending | failed`。

#### 2.3.3 node_category（节点分类）

| 字段 | 类型 | 约束 | 说明 |
| --- | --- | --- | --- |
| id | INTEGER | PK | |
| name | TEXT | NOT NULL, UNIQUE, COLLATE NOCASE | 如「共享」「香港」「大流量」 |
| sort_order | INTEGER | NOT NULL DEFAULT 0 | 管理端与用户端展示顺序 |
| remark | TEXT | NULL | |
| enabled | INTEGER | NOT NULL DEFAULT 1 | 停用后不可再给节点选择，已归属节点不受影响 |
| is_builtin | INTEGER | NOT NULL DEFAULT 0 | 内置「共享」分类，不可删除、不可停用 |
| created_at | INTEGER | NOT NULL | |
| updated_at | INTEGER | NOT NULL | |

**索引**：`uk_node_category_name(name)`；`idx_node_category_sort(enabled, sort_order)`。

**约定**

- 种子数据固定写入 `id=1, name='共享', is_builtin=1`；新建节点的 `category_id` 默认取该值。
- 删除分类时，同一事务先把该分类下所有 `inbound.category_id` 改为「共享」，再删除分类，保证不留空引用（§2.6）。
- 分类只决定"谁能看到节点"，不影响节点配置渲染与流量统计。

#### 2.3.4 template（配置模板）

| 字段 | 类型 | 约束 | 说明 |
| --- | --- | --- | --- |
| id | INTEGER | PK | |
| name | TEXT | NOT NULL, UNIQUE | 如 `vless-reality-vision` |
| protocol | TEXT | NOT NULL, CHECK IN ('vless','vmess','trojan','hysteria2','tuic','anytls','shadowsocks','mixed') | 仅用于分类、筛选与默认模板生成，渲染以 content 为准 |
| content | TEXT | NOT NULL | Go `text/template` 全文，输出必须是合法 sing-box JSON |
| client_content | TEXT | NULL | 用户侧出站配置模板（可选）。用于生成"单个节点配置"；为 NULL 时按协议字段自动生成基础出站 |
| share_link | TEXT | NULL | 分享链接模板（Go `text/template`），输出单条分享 URI；与服务端配置同源渲染，变量见附录 A。为 NULL 时按协议自动生成标准链接 |
| description | TEXT | NULL | |
| version | INTEGER | NOT NULL DEFAULT 1 | 每次保存 +1，用于追踪"节点用的第几版模板" |
| enabled | INTEGER | NOT NULL DEFAULT 1 | 停用后不允许新建 inbound，已有 inbound 仍可推送 |
| is_builtin | INTEGER | NOT NULL DEFAULT 0 | 内置示例模板，可复制不可删 |
| created_at | INTEGER | NOT NULL | |
| updated_at | INTEGER | NOT NULL | |

**索引**：`uk_template_name(name)`；`idx_template_protocol(protocol, enabled)`。

#### 2.3.5 inbound（节点）

| 字段 | 类型 | 约束 | 说明 |
| --- | --- | --- | --- |
| id | INTEGER | PK | |
| server_id | INTEGER | NOT NULL, FK → server(id) ON DELETE CASCADE | 删除机器即删除其节点 |
| template_id | INTEGER | NOT NULL, FK → template(id) ON DELETE RESTRICT | 有节点引用时模板不可删 |
| category_id | INTEGER | NOT NULL DEFAULT 1, FK → node_category(id) ON DELETE RESTRICT | 单分类，默认「共享」；删除分类时先回落再删 |
| name | TEXT | NOT NULL | 展示名，如 `HK-443-VLESS` |
| tag | TEXT | NOT NULL | 渲染进 sing-box 的 inbound tag，同一台机器内唯一，`[a-z0-9-]{1,32}` |
| protocol | TEXT | NOT NULL | 创建时由模板快照，模板协议后续变更不自动改节点 |
| listen | TEXT | NOT NULL DEFAULT '::' | 监听地址 |
| listen_port | INTEGER | NOT NULL, CHECK 1–65535 | 同一机器同协议同端口冲突由保存时校验 |
| tls_mode | TEXT | NOT NULL DEFAULT 'none', CHECK IN ('none','tls','reality') | 供默认模板与 UI 展示，具体参数在模板内 |
| params_json | TEXT | NULL | 协议参数 JSON：`sni`/`public_key`/`short_id`/`path`/`service_name`/`method`/`private_key` 等；content 与 share_link 共用同一份值，保证链接与配置一致；接口返回时对 `private_key` 脱敏 |
| enabled | INTEGER | NOT NULL DEFAULT 1 | 停用 = 不渲染该 inbound 到该机器配置，且用户端不可见 |
| remark | TEXT | NULL | |
| last_render_hash | TEXT | NULL | 最近一次渲染产物的 sha256（整机配置，同机多节点值相同） |
| last_render_at | INTEGER | NULL | |
| last_push_hash | TEXT | NULL | 最近一次**成功**推送的整机配置 sha256（用于展示该节点当时的配置版本） |
| last_push_at | INTEGER | NULL | |
| last_push_status | TEXT | NOT NULL DEFAULT 'never', CHECK IN ('never','success','failed') | |
| last_push_error | TEXT | NULL | |
| created_at | INTEGER | NOT NULL | |
| updated_at | INTEGER | NOT NULL | |

**索引**：`uk_inbound_server_tag(server_id, tag)`；`idx_inbound_server(server_id, enabled)`；`idx_inbound_template(template_id)`；`idx_inbound_category(category_id, enabled)`。

**说明**

- 一台机器可能有多个 inbound（多协议、多端口），渲染时合并进同一份 `inbounds[]`。
- 同一台机器只推送**一份** config.json，因此"按 inbound 推送"实质是"重渲染整机配置后推送"，见 §5.2。
- 用户能否看到该节点 = `inbound.enabled=1` ∩ `inbound.category_id ∈ 用户分类` ∩ 至少一个 `enabled=1` 的入口（管理员不受分类限制），见 §5.11。
- `listen` / `listen_port` 是 sing-box 在节点机器上的监听；用户实际连接的是 `inbound_endpoint.host/port`，两者可以不同。

#### 2.3.6 inbound_endpoint（节点入口）

| 字段 | 类型 | 约束 | 说明 |
| --- | --- | --- | --- |
| id | INTEGER | PK | |
| inbound_id | INTEGER | NOT NULL, FK → inbound(id) ON DELETE CASCADE | |
| host | TEXT | NOT NULL | 用户连接地址（IP 或域名），如 `hk.example.com` |
| port | INTEGER | NOT NULL, CHECK 1–65535 | 用户连接端口 |
| remark | TEXT | NULL | 如「移动优化」「备用入口」 |
| enabled | INTEGER | NOT NULL DEFAULT 1 | 停用后不渲染分享链接、用户端不可见 |
| is_primary | INTEGER | NOT NULL DEFAULT 0 | 主入口，用于列表展示与"复制链接"默认值；同一 inbound 至多一个 |
| created_at | INTEGER | NOT NULL | |
| updated_at | INTEGER | NOT NULL | |

**索引**：`idx_endpoint_inbound(inbound_id, enabled)`；`uk_endpoint_host_port(inbound_id, host, port)`。

**约束与说明**

- 一个节点至少一个入口；创建节点时自动写入 `is_primary=1` 的主入口（默认取 `server.public_ip` + `inbound.listen_port`）。
- 同一 `host` 下 `port` 不允许重复指向**同一节点**（唯一索引）；不同节点复用同一 host:port 由保存时提示冲突（通常意味着入口机转发配置错误），返回 409。
- 端口合法性只校验 1–65535；面板无法探测入口机端口占用，**不做远端探测**。
- 入口机不装 Agent、不推送配置；面板仅保存地址，实际转发由部署者在入口机上自行配置（iptables/nftables/nginx 等）。
- "复制节点"在本设计中等于"给同一 inbound 新增一个入口"：凭据、模板、流量统计全部复用，只多一条分享链接。

#### 2.3.7 client（用户凭据）

| 字段 | 类型 | 约束 | 说明 |
| --- | --- | --- | --- |
| id | INTEGER | PK | |
| inbound_id | INTEGER | NOT NULL, FK → inbound(id) ON DELETE CASCADE | |
| user_id | INTEGER | NOT NULL, FK → user(id) ON DELETE RESTRICT | 有凭据的用户不可直接删，先清理凭据 |
| user_plan_id | INTEGER | NULL, FK → user_plan(id) ON DELETE SET NULL | 归属的分配；分配结束后保留凭据行以便审计，置空 |
| email_tag | TEXT | NOT NULL, UNIQUE | 写入 `users[].name`，也是统计 key；格式 `u{user_id}_i{inbound_id}` |
| uuid | TEXT | NULL | vless/vmess 使用 |
| password | TEXT | NULL | trojan/shadowsocks/hysteria2 等使用 |
| flow | TEXT | NULL | 如 `xtls-rprx-vision`，与模板变量配合 |
| enabled | INTEGER | NOT NULL DEFAULT 1 | 0 = 不渲染该 client（立即停用该用户在此节点） |
| last_traffic_at | INTEGER | NULL | 最近一次被上报引用的时间 |
| created_at | INTEGER | NOT NULL | |
| updated_at | INTEGER | NOT NULL | |

**索引**：`uk_client_email_tag(email_tag)`（**全局唯一**，保证统计口径不串号）；`uk_client_inbound_user(inbound_id, user_id)`（一个用户在同一条 inbound 下只有一条凭据）；`idx_client_user(user_id)`；`idx_client_plan(user_plan_id)`。

**为什么 email_tag 要全局唯一**

sing-box 的 v2ray 统计 key 是 `user>>>{name}>>>traffic>>>...`，`name` 在同一进程内全局生效。若两台 inbound 复用同一个 name，流量会合并，无法按 client 归因。因此用 `u{user_id}_i{inbound_id}` 保证同一台机器内唯一；不同机器各自独立进程，允许重复。

#### 2.3.8 user_category（用户可见分类，多对多）

| 字段 | 类型 | 约束 | 说明 |
| --- | --- | --- | --- |
| user_id | INTEGER | NOT NULL, FK → user(id) ON DELETE CASCADE，与 category_id 组成联合主键 | |
| category_id | INTEGER | NOT NULL, FK → node_category(id) ON DELETE CASCADE | 分类删除时自动解除授权 |
| created_at | INTEGER | NOT NULL | 授权时间 |

**索引**：`PRIMARY KEY(user_id, category_id)`；`idx_user_category_category(category_id)`。

**约定**

- 普通用户新注册时**不写任何行**（无分类 = 看不到任何节点，但能登录看到套餐）。
- 管理员角色不查此表，直接可见全部启用节点。
- 授权是"分类级"的，不对单节点授权；需要精细控制时新建更细的分类。
- 用户可见节点集合在每次请求时实时计算（分类少、节点少，无需缓存）。

#### 2.3.9 plan（套餐定义）

| 字段 | 类型 | 约束 | 说明 |
| --- | --- | --- | --- |
| id | INTEGER | PK | |
| name | TEXT | NOT NULL, UNIQUE | 如 `标准版 100G` |
| description | TEXT | NULL | 展示给用户 |
| traffic_limit_bytes | INTEGER | NOT NULL DEFAULT 0, CHECK >= 0 | 0 表示不限流量 |
| duration_days | INTEGER | NOT NULL, CHECK > 0 | 同时决定到期时间与流量周期长度 |
| reset_policy | TEXT | NOT NULL DEFAULT 'rolling', CHECK IN ('rolling','calendar') | `rolling` = 从分配时刻起每 N 天；`calendar` = 自然月（预留） |
| price_cents | INTEGER | NOT NULL DEFAULT 0 | 仅展示，不做支付 |
| enabled | INTEGER | NOT NULL DEFAULT 1 | 停用后不可新分配，已分配不受影响 |
| sort_order | INTEGER | NOT NULL DEFAULT 0 | 列表排序 |
| created_at | INTEGER | NOT NULL | |
| updated_at | INTEGER | NOT NULL | |

**索引**：`uk_plan_name(name)`；`idx_plan_enabled(enabled, sort_order)`。

**说明**：套餐**只承载额度与时长**，不含设备数、限速、节点范围。哪些节点对某用户可见完全由 `user_category` 决定；分配套餐时不再选择节点，而是按用户已有分类自动为该用户在所有可见节点上生成凭据（§5.3）。

#### 2.3.10 user_plan（套餐分配，核心业务表）

| 字段 | 类型 | 约束 | 说明 |
| --- | --- | --- | --- |
| id | INTEGER | PK | |
| user_id | INTEGER | NOT NULL, FK → user(id) ON DELETE RESTRICT | |
| plan_id | INTEGER | NOT NULL, FK → plan(id) ON DELETE RESTRICT | 有分配记录的套餐不可删（或改为停用） |
| status | TEXT | NOT NULL DEFAULT 'active', CHECK IN ('active','expired','depleted','canceled') | 见 §2.4 状态机 |
| traffic_limit_bytes | INTEGER | NOT NULL | **快照**，套餐后续改额度不影响已分配用户 |
| traffic_used_bytes | INTEGER | NOT NULL DEFAULT 0, CHECK >= 0 | 当前周期已用 |
| period_start | INTEGER | NOT NULL | 当前流量周期起点 |
| period_end | INTEGER | NOT NULL | 当前流量周期终点（到期检查与之独立） |
| expires_at | INTEGER | NOT NULL | 套餐到期时间 |
| started_at | INTEGER | NOT NULL | 首次生效时间 |
| ended_at | INTEGER | NULL | 失效时间（过期/取消/超额） |
| remark | TEXT | NULL | |
| created_at | INTEGER | NOT NULL | |
| updated_at | INTEGER | NOT NULL | |

**索引**

```sql
-- 一个用户同时只有一条 active 分配（数据库层兜底）
CREATE UNIQUE INDEX uk_user_plan_active ON user_plan(user_id) WHERE status = 'active';
CREATE INDEX idx_user_plan_expire ON user_plan(status, expires_at);
CREATE INDEX idx_user_plan_period_end ON user_plan(status, period_end);
CREATE INDEX idx_user_plan_user ON user_plan(user_id, created_at DESC);
```

> 订阅 token 已上移到 `user.sub_token_hash`（一个用户一个 token，跨套餐不变），`user_plan` 不再保存 token。

**为什么额度要快照**

套餐是"商品"，会被编辑。若直接读 `plan.traffic_limit_bytes`，改一次商品就把所有老用户额度改了。快照后，改商品只影响新分配；管理员要调整某个用户额度走"改套餐/续费"显式操作。

#### 2.3.11 traffic_record（周期流量明细）

| 字段 | 类型 | 约束 | 说明 |
| --- | --- | --- | --- |
| id | INTEGER | PK | |
| client_id | INTEGER | NOT NULL, FK → client(id) ON DELETE CASCADE | |
| user_id | INTEGER | NOT NULL | 冗余，便于按用户聚合 |
| user_plan_id | INTEGER | NULL, FK → user_plan(id) ON DELETE SET NULL | |
| server_id | INTEGER | NOT NULL | 冗余，便于按机器聚合 |
| period_start | INTEGER | NOT NULL | 归属周期（与 user_plan.period_start 对齐） |
| uplink_bytes | INTEGER | NOT NULL DEFAULT 0 | 本周期累计上行 |
| downlink_bytes | INTEGER | NOT NULL DEFAULT 0 | 本周期累计下行 |
| total_bytes | INTEGER | NOT NULL DEFAULT 0 | 本周期累计合计 |
| raw_uplink | INTEGER | NOT NULL DEFAULT 0 | 最近一次上报的**绝对**累计上行（基线） |
| raw_downlink | INTEGER | NOT NULL DEFAULT 0 | 最近一次上报的绝对累计下行 |
| last_report_at | INTEGER | NULL | |
| created_at | INTEGER | NOT NULL | |
| updated_at | INTEGER | NOT NULL | |

**索引**：`uk_traffic_client_period(client_id, period_start)`；`idx_traffic_plan(user_plan_id)`；`idx_traffic_period(period_start)`；`idx_traffic_user_time(user_id, period_start DESC)`。

**为什么需要这张表而不是只更新 user_plan**

- 差值计算需要"上次绝对计数"做基线，必须按 client + 周期持久化。
- 周期切换时要为新周期复制基线，否则会把上个周期的用量算进新周期。
- 面板重启后仍能继续算差值（基线在库里，不在内存）。
- 后续做流量趋势图/按节点统计直接查此表。

#### 2.3.12 push_log（推送日志）

| 字段 | 类型 | 约束 | 说明 |
| --- | --- | --- | --- |
| id | INTEGER | PK | |
| request_id | TEXT | NOT NULL, UNIQUE | UUID，透传 Agent，幂等与排查用 |
| server_id | INTEGER | NULL, FK → server(id) ON DELETE SET NULL | 机器删除后日志保留 |
| server_name | TEXT | NOT NULL | 名称快照 |
| inbound_id | INTEGER | NULL, FK → inbound(id) ON DELETE SET NULL | 触发源节点；整机同步时为空 |
| action | TEXT | NOT NULL, CHECK IN ('push','sync_server','validate','rollback','probe') | |
| config_hash | TEXT | NULL | 推送内容的 sha256 |
| result | TEXT | NOT NULL, CHECK IN ('success','failed','skipped','timeout') | |
| http_status | INTEGER | NULL | Agent 返回码 |
| duration_ms | INTEGER | NULL | |
| message | TEXT | NULL | Agent 返回摘要（如 `reloaded in 1.2s`） |
| error_detail | TEXT | NULL | 失败原因（截断 2KB） |
| operator | TEXT | NOT NULL | `admin:{user_id}` / `cron` / `system` |
| created_at | INTEGER | NOT NULL | |

**索引**：`idx_push_server_time(server_id, created_at DESC)`；`idx_push_result(result, created_at DESC)`；`idx_push_created(created_at DESC)`。

**保留策略**：默认保留 90 天，定时清理（可配）。

#### 2.3.13 subscription_log（订阅访问日志）

| 字段 | 类型 | 约束 | 说明 |
| --- | --- | --- | --- |
| id | INTEGER | PK | |
| user_id | INTEGER | NULL, FK → user(id) ON DELETE SET NULL | 由 token 反查；无效 token 时为空 |
| token_hash | TEXT | NOT NULL | 订阅 token 的 sha256（64 字符 hex），不存明文 |
| ip | TEXT | NOT NULL | 取 `X-Forwarded-For` 首段或 RemoteAddr |
| user_agent | TEXT | NULL | 截断 256 |
| format | TEXT | NULL, CHECK IN ('base64','raw','info') | 默认 `base64`；`raw` 仅供排障 |
| result | TEXT | NOT NULL, CHECK IN ('ok','expired','depleted','disabled','invalid_token','ua_blocked','switch_off','rate_limited') | |
| link_count | INTEGER | NULL | 本次返回的分享链接条数（节点 × 启用入口） |
| bytes_sent | INTEGER | NULL | 响应体大小 |
| created_at | INTEGER | NOT NULL | |

**索引**：`idx_sub_created(created_at DESC)`；`idx_sub_user(user_id, created_at DESC)`；`idx_sub_token(token_hash, created_at DESC)`。

**说明**：每次 `/sub/{token}` 访问都写一条（含失败原因），既是排查依据，也用于"用户最近是否在用订阅"。保留天数由 `subscription_log_retention_days` 控制。

#### 2.3.14 webdav_config（WebDAV 配置，单例）

| 字段 | 类型 | 约束 | 说明 |
| --- | --- | --- | --- |
| id | INTEGER | PK, CHECK (id = 1) | 单例 |
| url | TEXT | NOT NULL | 仅允许 `http://` / `https://`，如 `https://dav.example.com/remote.php/dav/files/me/xnode` |
| username | TEXT | NOT NULL | |
| password_enc | TEXT | NOT NULL | WebDAV 密码，AES-GCM（`XN_MASTER_KEY`）加密；界面永不回显 |
| backup_password_enc | TEXT | NOT NULL | 备份密码，AES-GCM 加密；用于派生备份包 AES-256 密钥与签名，永不回显 |
| remote_dir | TEXT | NOT NULL DEFAULT '' | 相对 url 的子目录，空 = 根 |
| allow_private_network | INTEGER | NOT NULL DEFAULT 0 | 允许访问内网/回环地址（10/8、172.16/12、192.168/16、127/8 等）；默认关闭，专供内网自建 WebDAV |
| enabled | INTEGER | NOT NULL DEFAULT 0 | 关闭后不执行定时备份 |
| retention_count | INTEGER | NOT NULL DEFAULT 7, CHECK 1–90 | 远端保留份数 |
| schedule | TEXT | NOT NULL DEFAULT '0 3 * * *' | 5 段 cron，面板解析 |
| timeout_sec | INTEGER | NOT NULL DEFAULT 60 | 上传超时 |
| last_test_at | INTEGER | NULL | 最近一次连接测试时间 |
| last_test_ok | INTEGER | NULL | 测试结果 0/1 |
| last_backup_at | INTEGER | NULL | |
| last_result | TEXT | NULL, CHECK IN ('success','failed','never') | |
| last_error | TEXT | NULL | |
| created_at | INTEGER | NOT NULL | |
| updated_at | INTEGER | NOT NULL | |

**约定**

- 保存前必须先通过 `POST /admin/webdav/test`：面板用待保存参数做一次 `PROPFIND` + 探针文件 `PUT/DELETE`；测试未通过的配置不允许落库（接口返回 400）。
- 私网地址需显式打开 `allow_private_network`，否则保存与测试均返回 400，避免 SSRF。
- 两个密码字段只写不读：`GET` 返回 `password_set` / `backup_password_set` 布尔值，不返回任何密文或掩码明文。
- 修改备份密码只影响**之后新建**的备份包；旧包仍需用旧密码恢复，界面会提示"已有 N 份备份使用旧密码"。

#### 2.3.15 backup_record（备份记录）

| 字段 | 类型 | 约束 | 说明 |
| --- | --- | --- | --- |
| id | INTEGER | PK | |
| filename | TEXT | NOT NULL, UNIQUE | `xnode-20261205-030000.xnb` |
| size_bytes | INTEGER | NULL | |
| sha256 | TEXT | NULL | 加密包整体 sha256（上传前计算） |
| trigger | TEXT | NOT NULL, CHECK IN ('manual','cron') | |
| status | TEXT | NOT NULL, CHECK IN ('running','success','failed') | |
| encrypted | INTEGER | NOT NULL DEFAULT 1 | 1 = AES-256-GCM 加密包 |
| verify_status | TEXT | NOT NULL DEFAULT 'unknown', CHECK IN ('valid','tampered','unknown','missing') | 列表展示「完整 / 篡改 / 来源未知 / 文件缺失」 |
| verified_at | INTEGER | NULL | 最近一次校验时间 |
| remote_path | TEXT | NULL | WebDAV 上的完整路径 |
| local_path | TEXT | NULL | 临时文件路径，成功后清理 |
| started_at | INTEGER | NOT NULL | |
| finished_at | INTEGER | NULL | |
| duration_ms | INTEGER | NULL | |
| error | TEXT | NULL | |
| created_at | INTEGER | NOT NULL | |

**索引**：`idx_backup_created(created_at DESC)`；`idx_backup_status(status)`；`uk_backup_filename(filename)`。

**verify_status 判定**：能解密 → 校验 manifest 中的包哈希与签名（密钥由备份密码派生）→ `valid`；解密或签名不符 → `tampered`；远端存在但本地无记录（手工放入）→ `unknown`；记录存在但远端文件已被删 → `missing`。列表每次刷新时惰性校验，结果回写本表。

#### 2.3.16 setting（系统设置，KV）

| 字段 | 类型 | 约束 | 说明 |
| --- | --- | --- | --- |
| key | TEXT | PK | 见下表 |
| value | TEXT | NOT NULL | 统一存字符串，布尔 `true/false`，数字十进制 |
| updated_at | INTEGER | NOT NULL | |

**首期键位（与管理端设置页七个分组一一对应）**

**① 站点**

| key | 默认值 | 含义 |
| --- | --- | --- |
| `site_name` | `X-Node` | 站点名，登录页、页脚、订阅页标题 |
| `site_public_url` | 空 | 对外访问地址；订阅链接域名为空时的回落值 |
| `site_announcement` | 空 | 用户端顶部公告（空则不显示） |
| `site_register_notice` | 空 | 注册页提示文案 |

**② 认证与安全**

| key | 默认值 | 含义 |
| --- | --- | --- |
| `allow_register` | `true` | 是否允许自助注册 |
| `jwt_ttl_hours` | `12` | 访问令牌有效期 |
| `jwt_refresh_max_days` | `7` | 过期后允许刷新窗口 |
| `password_min_length` | `10` | 密码最小长度 |
| `login_rate_per_min` | `5` | 每 IP 每分钟登录尝试上限 |
| `register_rate_per_min` | `3` | 每 IP 每分钟注册上限 |

**③ 用户与套餐**

| key | 默认值 | 含义 |
| --- | --- | --- |
| `plan_expire_notice_days` | `7` | 仪表盘"即将到期"窗口天数 |
| `traffic_grace_bytes` | `0` | 超额判定宽限字节（避免临界抖动） |
| `over_quota_policy` | `disable` | 超额策略：`disable` = 停用凭据并拒绝订阅；`throttle` 预留，当前不实现 |
| `default_new_user_categories` | 空 | 新用户默认分类 id 列表；默认空 = 无分类 |
| `allow_user_reset_subscription` | `true` | 用户端是否允许自助重置订阅 token |

**④ 节点与推送**

| key | 默认值 | 含义 |
| --- | --- | --- |
| `offline_threshold_sec` | `180` | 超过该时间无心跳视为离线 |
| `push_max_retry` | `5` | 单次推送最大重试次数 |
| `push_retry_backoff` | `30,120,600,1800,3600` | 重试间隔（秒，逗号分隔） |
| `push_timeout_sec` | `15` | 面板调用 Agent 超时 |
| `push_merge_window_sec` | `5` | 同一机器的推送合并窗口 |
| `render_max_clients` | `5000` | 单机渲染 client 上限，超出拒绝推送并告警 |
| `endpoint_conflict_check` | `true` | 同 host:port 被多个节点使用时的冲突校验 |

**⑤ 备份**

| key | 默认值 | 含义 |
| --- | --- | --- |
| `backup_schedule` | `0 3 * * *` | 定时备份 cron |
| `backup_retention` | `7` | 本地记录/临时文件保留份数（远端以 `webdav_config.retention_count` 为准） |
| `backup_verify_after_upload` | `true` | 上传后立即回读校验哈希与签名 |
| `backup_restore_pre_snapshot` | `true` | 恢复前强制生成本地快照（不可关闭于 UI，仅保留开关位） |
| `backup_upload_timeout_sec` | `60` | 单次上传超时 |

**⑥ 订阅**

| key | 默认值 | 含义 |
| --- | --- | --- |
| `subscription_enabled` | `true` | 订阅功能总开关；关闭时 `/sub/*` 统一 403 |
| `subscription_domain` | 空 | 订阅链接域名（如 `https://sub.example.com`）；空则用 `site_public_url` |
| `subscription_ua_allow` | 空 | UA 允许列表（关键词/正则，逗号分隔）；空 = 不限制，不匹配返回 403 |
| `subscription_rate_per_min` | `60` | 单 token 每分钟访问上限 |
| `subscription_log_retention_days` | `90` | 订阅访问日志保留天数 |

**⑦ 日志清理**

| key | 默认值 | 含义 |
| --- | --- | --- |
| `push_log_retention_days` | `90` | 推送日志保留天数 |
| `traffic_record_retention_days` | `400` | 流量明细保留天数（跨周期趋势用） |
| `backup_record_retention_days` | `180` | 备份记录保留天数 |
| `log_cleanup_cron` | `10 4 * * *` | 清理任务 cron |
| `log_cleanup_batch_size` | `1000` | 每批删除行数，避免长事务 |

> 用户要求"开关和阈值后台可配置"，因此凡是有魔法数字的地方（重试次数、离线阈值、保留天数、宽限字节、限速）都进 `setting`，不写死在代码里。

#### 2.3.17 内部表（非业务）

| 表 | 用途 |
| --- | --- |
| `schema_migrations(version INTEGER PRIMARY KEY, applied_at INTEGER NOT NULL)` | 迁移版本记录，启动时顺序执行未应用的迁移 |

### 2.4 关键状态机

**user_plan.status**

```mermaid
stateDiagram-v2
    [*] --> active: 管理员分配
    active --> expired: 到期（定时/惰性检查）
    active --> depleted: 流量超额（上报触发）
    active --> canceled: 管理员取消
    active --> active: 续费（延长或重置）
    expired --> active: 续费（同一套餐，重置周期）
    depleted --> active: 续费/加量（重置用量）
    canceled --> [*]
    expired --> [*]: 归档保留
    depleted --> [*]: 归档保留
```

- `expired / depleted / canceled` 均为终态，不再参与部分唯一索引；用户可再被分配新套餐。
- 进入 `expired / depleted / canceled` 时：其下所有 `client.enabled = 0`，并触发受影响机器重渲染推送（§5.5）。

**server.status / sync_state**

| 字段 | 取值 | 迁移条件 |
| --- | --- | --- |
| status | `unknown → online` | 首次心跳或健康检查成功 |
| status | `online → offline` | 超过 `offline_threshold_sec` 无心跳，或连续 3 次健康检查失败 |
| status | `offline → online` | 心跳恢复 |
| sync_state | `pending → in_sync` | 推送成功且 `server.applied_hash == server.desired_hash` |
| sync_state | `any → failed` | 推送失败且重试耗尽 |
| sync_state | `any → pending` | 任何影响配置的写操作（启停 client/inbound、改模板、换套餐） |

**backup_record.status**：`running → success | failed`（单条记录只迁移一次）。

**backup_record.verify_status**：新建记录为 `unknown`；上传后回读或列表刷新时校验 → `valid` / `tampered` / `missing`。`valid` 在后续校验失败时可转 `tampered`，用于发现远端被替换。

**入口（inbound_endpoint）**：只有 `enabled` 0/1，没有同步状态——入口机不装 Agent、不接收推送，面板只保存地址。

### 2.5 在给定 8 张表之外补充的表及理由

| 补充表 | 为什么必须要 |
| --- | --- |
| `inbound` | 原 8 表只有 server 与 template，"机器上的一个节点"无处存放：端口、tag、分类、启停、最近推送 hash 都是节点级状态；一个 server 多节点、模板被多节点复用，必须独立成表 |
| `node_category` | 用户可见范围需要一个稳定的分组维度。若直接给用户挂节点，节点增删要逐用户维护；分类把"授权"和"节点"解耦，新增节点只要归入已有分类即可被对应群体看到 |
| `inbound_endpoint` | 一个节点可能有多个对外入口（直连、中转入口、备用域名），且入口机不跑 Agent。把入口独立成表，既支撑"复制节点 = 加一个入口"，又避免把入口地址塞进 server（一台入口机可服务多个节点） |
| `client` | 原 8 表没有"用户凭据"载体。凭据要按 inbound 生成、按用户归属、按套餐启停，且是渲染与流量归因的最小单位；没有它无法回答"这个 uuid 属于谁、该不该下发" |
| `user_category` | 用户与分类是多对多：一个用户可看多个分类，一个分类可授权多个用户。用关联表实现，管理员天然全量可见，无需额外记录 |
| `user_plan` | 原 `plan` 是商品定义，不能直接挂用户。额度快照、已用流量、周期、到期、状态都需要一个"分配实例"；"一个用户同时只有一条生效分配"也依赖它做部分唯一索引 |
| `traffic_record` | 流量上报是累计计数，扣减需要"按 client + 周期"的基线；只更新用户总量会在周期切换、重启、重复上报时算错，也无法出趋势与对账 |
| `setting` | 重试次数、离线阈值、保留天数、注册开关、订阅阈值等需要后台可配；建 KV 表避免为每个开关加列、改表 |
| `schema_migrations` | 内部迁移版本，保证升级幂等 |

> `subscription_log` 保留原有定位，但不再"预留"：首期每次 `/sub/{token}` 访问都写一条，用于排查订阅失败原因与访问频率。订阅 token 存在 `user.sub_token_hash`，不再放在 `user_plan`。

### 2.6 事务边界与一致性规则

| 场景 | 事务内容 | 说明 |
| --- | --- | --- |
| 分配套餐 | 校验无 active 分配 → 插入 `user_plan` → 按用户分类解析可见节点 → 批量插入/更新 `client` → 更新受影响 `server.sync_state='pending'` | 单事务；不再由前端传节点；推送在提交后异步执行，失败不回滚业务 |
| 调整用户分类 | 全量替换 `user_category` → 若存在 active 分配：计算新增/移除的节点 → 新增节点补凭据、移除节点停用凭据 → 标记受影响 server pending；无分配则只记授权 | 单事务；推送合并去重 |
| 删除分类 | `UPDATE inbound SET category_id=1 WHERE category_id=?` → `DELETE node_category` → 清理 `user_category` | 单事务；保证不留空引用，节点回落到「共享」 |
| 入口变更 | 插入/更新/删除 `inbound_endpoint` → 校验同 host 下端口不重复 | **不写 `server.sync_state`**：入口不参与配置渲染，不影响 Agent |
| 订阅 token 重置 | `UPDATE user SET sub_token_hash=?` → 写一条操作日志 | 单事务；旧 token 立即失效（唯一索引查不到即 404） |
| 流量上报 | 逐 client：`UPDATE traffic_record` → `UPDATE user_plan.traffic_used_bytes`（条件 `used + delta <= limit` 可判断） → 必要时 `UPDATE user_plan.status='depleted'` + `UPDATE client.enabled=0` | 单事务内完成，避免"扣了流量但没停用"；随后统一入推送队列 |
| 过期处理 | `UPDATE user_plan SET status='expired'` → `UPDATE client SET enabled=0` → 标记 server pending | 按分配逐条事务，批量推送合并 |
| 渲染 + 推送 | 渲染不写库；推送结果单独写 `push_log` 并更新 inbound/server | 渲染失败不产生 push_log，写错误日志并提示管理员 |
| 备份 | 读事务（VACUUM INTO 快照）→ 关闭 → 打包加密 → 上传 → 写 `backup_record` | 不在长事务中做网络 IO |
| 恢复 | 本地快照 → 停服 → 解密校验 → 替换数据库 → 重启 → 迁移与自检 | 破坏性操作，需二次确认；不支持部分恢复 |

**硬性规则**

1. 任何改变"某台机器最终配置"的写操作，提交后必须调用 `markServerDirty(serverID)`，由推送队列合并去重，避免同一秒多次全量渲染。
2. `user_plan.traffic_used_bytes` 只允许两类写入：上报差值（+）与管理员重置（=0）；不允许直接编辑。
3. 删除 server 前必须二次确认，级联删除 inbound/endpoint/client，但 `push_log` 保留（`SET NULL` + 名称快照）。
4. 删除 plan 前检查是否存在任何 `user_plan` 引用；有则只能停用。
5. 入口（`inbound_endpoint`）的任何变更都**不触发推送**，只影响分享链接与用户端展示；不要因为加一个入口就去重载节点。
6. 订阅 token 只能通过"生成/重置"写入，且只存 sha256；任何日志、接口响应都不得出现明文 token（生成时返回一次除外）。

### 2.7 容量与增长估算

| 数据 | 估算 | 说明 |
| --- | --- | --- |
| server | ≤ 50 行 | 个人自用 |
| node_category | ≤ 50 行 | 手工维护 |
| inbound | ≤ 500 行 | 每机 ≤ 10 节点 |
| inbound_endpoint | ≤ 1,000 行 | 平均每节点 2 个入口 |
| client | ≤ 20,000 行 | 5,000 用户 × 平均 4 节点 |
| user_category | ≤ 20,000 行 | 用户 × 平均 2 个分类 |
| traffic_record | 20,000 行/周期 | 每 client 每周期一行；按月计算约 24 万行/年 |
| push_log | ≤ 5,000 行/月 | 每次变更 1–3 条（含重试） |
| subscription_log | ≤ 50,000 行/月 | 订阅轮询频繁，按 90 天保留 |
| 单库大小 | < 200 MB/年 | 主要来自日志，靠保留策略控制 |

结论：SQLite + WAL 足以支撑；不需要分库分表。

---

## 3. 项目目录结构

### 3.1 总览

```text
X-Node/
├── go.mod                           # 单 module：cmd/panel 与 cmd/agent 共用 internal/*
├── Makefile                         # build / build-agent / build-web / lint / test
├── docs/
│   └── design.md                    # 本文档
├── cmd/
│   ├── panel/main.go                # 面板入口：加载配置 → 迁移 → 起 HTTP + 调度器
│   └── agent/main.go                # Agent 入口：读本地配置 → 起 HTTP + 上报循环
├── internal/
│   ├── panel/                       # 面板内部实现（不对外暴露）
│   │   ├── app/                     # 装配：路由、中间件、静态资源、优雅退出
│   │   ├── api/                     # HTTP handler，只做参数校验与响应封装
│   │   │   ├── auth.go              # 登录/注册/刷新/改密
│   │   │   ├── admin_server.go
│   │   │   ├── admin_category.go    # 节点分类 CRUD
│   │   │   ├── admin_template.go
│   │   │   ├── admin_inbound.go
│   │   │   ├── admin_endpoint.go    # 节点入口（复制节点 = 新增入口）
│   │   │   ├── admin_client.go
│   │   │   ├── admin_plan.go
│   │   │   ├── admin_user.go
│   │   │   ├── admin_push.go
│   │   │   ├── admin_backup.go
│   │   │   ├── admin_setting.go
│   │   │   ├── portal.go            # 用户端 /me/*
│   │   │   ├── subscription.go      # /sub/{token}：base64 分享链接列表
│   │   │   └── agent_ingest.go      # /agent/v1/heartbeat、report/traffic
│   │   ├── service/                 # 业务编排（事务边界在这一层）
│   │   │   ├── auth_service.go
│   │   │   ├── server_service.go
│   │   │   ├── category_service.go  # 分类 CRUD、删除回落「共享」
│   │   │   ├── template_service.go
│   │   │   ├── inbound_service.go
│   │   │   ├── endpoint_service.go  # 入口校验（host/port/冲突）
│   │   │   ├── client_service.go
│   │   │   ├── plan_service.go
│   │   │   ├── assignment_service.go   # 分配/续费/改套餐/取消、按分类铺凭据
│   │   │   ├── traffic_service.go      # 差值扣减、超额判定
│   │   │   ├── push_service.go         # 渲染→推送→日志→状态
│   │   │   ├── subscription_service.go # token 校验、可见节点、base64 渲染
│   │   │   ├── backup_service.go
│   │   │   └── dashboard_service.go
│   │   ├── store/                   # SQLite 访问层
│   │   │   ├── db.go                # 打开、PRAGMA、单写连接池
│   │   │   ├── migrate.go
│   │   │   ├── migrations/          # 0001_init.sql、0002_seed_settings.sql（go:embed）
│   │   │   ├── user_store.go
│   │   │   ├── server_store.go
│   │   │   ├── node_category_store.go
│   │   │   ├── template_store.go
│   │   │   ├── inbound_store.go
│   │   │   ├── inbound_endpoint_store.go
│   │   │   ├── client_store.go
│   │   │   ├── user_category_store.go
│   │   │   ├── plan_store.go
│   │   │   ├── user_plan_store.go
│   │   │   ├── traffic_store.go
│   │   │   ├── push_log_store.go
│   │   │   ├── subscription_log_store.go
│   │   │   ├── webdav_store.go
│   │   │   ├── backup_store.go
│   │   │   └── setting_store.go
│   │   ├── render/                  # 模板渲染
│   │   │   ├── context.go           # 渲染上下文（Server/Inbound/Endpoints/Clients/GeneratedAt）
│   │   │   ├── render.go            # text/template + JSON 合法性校验 + sha256
│   │   │   ├── sharelink.go         # 分享链接渲染（与配置同源上下文）+ URI 校验
│   │   │   └── builtin/             # 内置模板（go:embed，share_link 与 content 成对）
│   │   ├── pusher/                  # 面向 Agent 的客户端与队列
│   │   │   ├── agent_client.go      # HMAC 签名、超时、错误映射
│   │   │   ├── queue.go             # 按 server 去重、串行、退避重试
│   │   │   └── reconcile.go         # 心跳 hash 对比、漂移判定
│   │   ├── traffic/                 # 上报解析
│   │   │   ├── delta.go             # 差值、负数重置、跨周期
│   │   │   └── quota.go             # 超额判定与停用
│   │   ├── backup/                  # 备份与 WebDAV
│   │   │   ├── snapshot.go          # VACUUM INTO
│   │   │   ├── archive.go           # AES-256-GCM 加密包 + manifest + 签名
│   │   │   ├── verify.go            # 解密、manifest 校验、来源判定
│   │   │   ├── webdav.go            # PUT / PROPFIND / DELETE（含私网开关）
│   │   │   └── retention.go
│   │   ├── scheduler/               # 定时任务
│   │   │   ├── scheduler.go         # tick + 任务注册 + 互斥
│   │   │   └── jobs/                # expire / reset_period / retry_push / backup / cleanup
│   │   ├── security/                # 安全基础设施
│   │   │   ├── jwt.go
│   │   │   ├── password.go          # Argon2id
│   │   │   ├── aescrypt.go          # AES-GCM（Agent 密钥、WebDAV 密码）
│   │   │   ├── hmac.go              # 与 Agent 共用的签名实现
│   │   │   └── ratelimit.go
│   │   ├── config/                  # 环境变量与默认值
│   │   └── webdist/                 # 前端构建产物（构建时生成，go:embed 打进入口包）
│   │       ├── admin/
│   │       └── portal/
│   └── agent/                       # 节点侧 Agent
│       ├── server/                  # HTTP 服务与中间件
│       │   ├── router.go
│       │   ├── middleware_ip.go     # CIDR 白名单
│       │   ├── middleware_hmac.go   # 时间戳 + nonce + 签名
│       │   ├── middleware_limit.go  # 令牌桶限流
│       │   └── handlers.go          # push-config / validate / healthz / status
│       ├── singbox/                 # 与 sing-box 交互
│       │   ├── apply.go             # 临时文件 → check → 备份 → rename → reload
│       │   ├── backup.go            # .bak 轮转
│       │   └── probe.go             # 版本探测
│       ├── stats/                   # 统计采集
│       │   ├── v2ray.go             # gRPC QueryStats（主）
│       │   └── clash.go             # /connections（兜底，口径有损）
│       ├── reporter/                # 上报循环
│       │   ├── heartbeat.go
│       │   └── traffic.go
│       ├── config/                  # 本地 config.json 解析与校验
│       └── state/                   # last_applied_hash 等本地状态（JSON 文件）
├── internal/shared/                 # 面板与 Agent 共用
│   ├── protocol/                    # 请求/响应 DTO、路由常量
│   ├── signature/                   # canonical string + 签名校验
│   └── apperr/                      # 统一错误码
├── web/                             # 前端（pnpm workspace）
│   ├── package.json
│   ├── pnpm-workspace.yaml
│   ├── shared/                      # 共享层
│   │   ├── api/                     # fetch 封装、错误处理、轮询 composable
│   │   ├── theme/                   # NaiveUI 主题覆写、设计 token
│   │   ├── components/              # 表格、状态点、代码块、确认弹窗、空态
│   │   └── utils/                   # 字节/时间格式化、剪贴板
│   ├── admin/                       # 管理员 SPA（base: /admin/）
│   │   ├── index.html
│   │   ├── vite.config.ts
│   │   └── src/{views,components,router,stores}
│   └── portal/                      # 用户 SPA（base: /portal/）
│       ├── index.html
│       ├── vite.config.ts
│       └── src/{views,components,router,stores}
├── deploy/
│   ├── Dockerfile                   # 多阶段：pnpm build → go build → distroless
│   ├── docker-compose.yml
│   ├── panel.env.example
│   ├── install.sh                   # install.sh panel：架构检测、Docker/裸机、升级/卸载
│   ├── agent/
│   │   ├── xnode-agent.service
│   │   ├── agent.config.example.json
│   │   └── install.sh              # install.sh node：写配置与 systemd 单元
│   └── nginx.example.conf           # 可选反代与 TLS 示例
└── scripts/
    ├── build-web.sh                 # 构建两个 SPA 并复制到 internal/panel/webdist
    └── smoke.sh                     # 本地起面板 + 假 Agent 的冒烟脚本（后续）
```

### 3.2 面板分层规则

| 层 | 允许依赖 | 禁止 |
| --- | --- | --- |
| `api` | `service`、`shared/apperr` | 直接写 SQL、直接调用 `pusher` |
| `service` | `store`、`render`、`pusher`、`traffic`、`backup`、`security` | 读 HTTP 请求、拼 HTML |
| `store` | `database/sql` | 业务判断、网络调用 |
| `render` | `text/template`、`shared/protocol` | 访问数据库（上下文由 service 组装后传入） |
| `pusher` | `security/hmac`、`shared/protocol` | 读写业务表（日志由 service 落库）；**不得向纯入口机推送**（入口机没有 Agent） |

**关键约定**

- 事务只在 `service` 层开启，`store` 方法接受 `*sql.Tx` 或 `DBTX` 接口，便于组合。
- 所有改变节点配置的操作，service 提交后调用 `pusher.Enqueue(serverID)`；`pusher` 内部按 server 去重，5 秒合并窗口，避免批量操作打爆 Agent。
- 渲染纯函数化：`Render(templateContent, ctx) ([]byte, hash, error)`，无副作用，便于单测与预览复用。
- 分享链接与配置共用同一份上下文：`RenderShareLink(shareLinkTemplate, ctx) (string, error)` 只做 URI 校验，不读库；保证"配置里是什么地址，链接里就是什么地址"。
- 可见性判定（分类 ∩ 节点启用 ∩ 入口启用）在 service 层完成，`render` 只接收已过滤的 `Endpoints` 与 `Clients`。

### 3.3 Agent 结构说明

```text
main.go
  ├── 读取 /etc/xnode-agent/config.json（缺失则报错退出）
  ├── 初始化 state（last_applied_hash、nonce 缓存）
  ├── 启动 HTTP server（IP 白名单 → 限流 → HMAC → 路由）
  ├── 启动 heartbeat 循环（默认 30s）
  └── 启动 traffic 循环（默认 60s，读取 v2ray_api）
```

Agent 的"配置"与"状态"严格分离：

| 类别 | 文件 | 内容 |
| --- | --- | --- |
| 配置 | `agent.config.json` | 监听、面板地址、密钥、sing-box 路径、校验/重载命令、备份份数、统计接口地址 |
| 状态 | `state.json` | `last_applied_hash`、`last_reload_at`、`last_report_at`、`pending_report` |

> `pending_report`：网络中断时把最近一次累计计数落盘，恢复后立即补报，避免丢一段流量。

**入口机不在此结构中**：纯入口机没有 Agent、没有 `agent.config.json`、不参与心跳与推送；它只是面板里的一条 `inbound_endpoint` 记录。

### 3.4 前端结构说明

- 两个独立 Vite 项目，独立 `base`（`/admin/`、`/portal/`），共享 `web/shared` 的 API 客户端与主题。
- 路由模式：`createWebHistory(base)`；服务端对 `/admin/*`、`/portal/*` 未命中静态文件时回落到对应 `index.html`。
- 状态管理：Pinia，仅存登录态、当前用户、全局设置；列表数据留在页面内，避免陈旧缓存。
- API 客户端统一处理：`401 → 跳登录`、`code != 0 → toast`、请求携带 `X-Request-Id`。
- 轮询封装 `usePolling(fn, interval, {immediate, pauseOnHidden})`，页面隐藏时暂停，回到前台立即刷新一次。

### 3.5 构建与产物

```text
pnpm -C web/admin build   → web/admin/dist
pnpm -C web/portal build  → web/portal/dist
scripts/build-web.sh      → 复制到 internal/panel/webdist/{admin,portal}
go build ./cmd/panel      → 单二进制（含前端）
go build ./cmd/agent      → 单二进制
```

- `deploy/install.sh` 与 `deploy/agent/install.sh` 随 release 产物一起发布，不参与编译，只依赖 shell + curl/systemctl/docker。

- `go:embed` 只能嵌入包内文件，因此构建脚本先把 dist 复制进 `internal/panel/webdist`，再编译。
- Dockerfile 三阶段：`node:22` 构建前端 → `golang:1.2x` 编译 → `gcr.io/distroless/static` 运行；镜像内只含二进制与 CA 证书。
- 版本注入：`-ldflags "-X main.version=... -X main.commit=..."`，`/api/v1/meta` 与页脚展示。

---

## 4. 接口清单

### 4.1 通用约定

| 项目 | 约定 |
| --- | --- |
| Base URL | `https://panel.example.com` |
| API 前缀 | `/api/v1`（面板业务）、`/agent/v1`（Agent 回调面板）、`/sub/{token}`（订阅：base64 分享链接列表） |
| 响应包络 | `{"code":0,"message":"ok","data":{...},"request_id":"..."}` |
| 分页 | 请求 `page`（从 1 开始）、`page_size`（默认 20，最大 200）；响应 `data = {items:[], total, page, page_size}` |
| 鉴权 | 浏览器：`Authorization: Bearer <JWT>`；机器：`X-XN-*` 签名头（§1.4） |
| 时间 | 请求/响应统一 Unix 秒；前端格式化 |
| 幂等 | 关键写操作支持 `Idempotency-Key` 头（分配套餐、手动备份），重复 key 返回首次结果 |
| 错误 | HTTP 语义 + 业务 `code`；校验失败返回字段级 `data.errors[{field,message}]` |
| 限流 | 登录 `login_rate_per_min`/IP；注册 `register_rate_per_min`/IP；`/sub/*` `subscription_rate_per_min`/token；Agent 上报 120 次/分/server；推送 10 次/分/server |
| 审计 | 所有 `/admin/*` 写操作记录操作者（`operator` 字段或结构化日志），不单独建审计表 |

**错误码**

| code | HTTP | 含义 |
| --- | --- | --- |
| 0 | 200 | 成功 |
| 1001 | 400 | 参数校验失败 |
| 1002 | 401 | 未登录 / token 无效 |
| 1003 | 403 | 无权限 / 账号禁用 / token 已吊销 |
| 1004 | 404 | 资源不存在 |
| 1005 | 409 | 冲突（重名、已有生效套餐、模板被引用） |
| 1006 | 429 | 触发限流 |
| 2001 | 502 | Agent 不可达 / 离线 |
| 2002 | 401 | Agent 签名校验失败 |
| 2003 | 504 | Agent 超时 |
| 2004 | 422 | 配置校验失败（`sing-box check` 未通过） |
| 2005 | 409 | 节点配置冲突（端口/tag 重复） |
| 2006 | 409 | 入口冲突（同一 host:port 被多个节点使用） |
| 3001 | 409 | 用户已有生效中的套餐分配 |
| 3002 | 403 | 套餐流量已用尽 |
| 3003 | 403 | 套餐已过期 |
| 3004 | 403 | 订阅功能未开启 |
| 3005 | 403 | 订阅 UA 不被允许 / 请求头不合法 |
| 4001 | 502 | 备份上传失败 |
| 4002 | 502 | WebDAV 不可达或测试失败 |
| 4003 | 422 | 备份包校验失败（解密失败 / 签名不符 / manifest 异常） |
| 4004 | 409 | WebDAV 地址不被允许（非 http/https 或内网未开启） |
| 5000 | 500 | 服务器内部错误 |

### 4.2 初始化与认证

| 方法 | 路径 | 鉴权 | 请求要点 | 响应要点 |
| --- | --- | --- | --- | --- |
| GET | `/api/v1/meta` | 公开 | — | `{version, initialized, allow_register, subscription_enabled}` |
| POST | `/api/v1/setup/init` | 公开（仅未初始化时） | `{username, password}` | 创建超级管理员；已初始化返回 409 |
| POST | `/api/v1/auth/register` | 公开（受 `allow_register`） | `{username, password, email?}` | 创建普通用户并直接返回 token；开关关闭返回 403 |
| POST | `/api/v1/auth/login` | 公开 | `{username, password}` | `{access_token, expires_in, user{id,username,role}}`；失败 401，限流 1006 |
| POST | `/api/v1/auth/refresh` | 用户 JWT（允许过期 ≤ 7 天） | — | 新 token；`token_version` 不匹配返回 401 |
| POST | `/api/v1/auth/logout` | 用户 | — | 204；服务端无状态，前端丢弃 token；"登出所有设备"走改密 |
| GET | `/api/v1/auth/me` | 用户 | — | 当前用户资料与角色 |
| PUT | `/api/v1/auth/password` | 用户 | `{old_password, new_password}` | 改密成功，`token_version+1`，返回新 token |

### 4.3 管理员 · 仪表盘

| 方法 | 路径 | 鉴权 | 请求要点 | 响应要点 |
| --- | --- | --- | --- | --- |
| GET | `/api/v1/admin/dashboard/summary` | 管理员 | — | 服务器在线/离线/待同步数、用户数、7 天内到期数、今日流量、近 24h 推送失败数 |
| GET | `/api/v1/admin/dashboard/traffic?range=7d` | 管理员 | `7d` / `30d` | `[{date, uplink_bytes, downlink_bytes}]` |
| GET | `/api/v1/admin/dashboard/expiring?days=7` | 管理员 | — | 即将到期分配列表（用户、套餐、到期时间、剩余流量） |
| GET | `/api/v1/admin/dashboard/sync` | 管理员 | — | 待同步/失败机器列表及原因 |

### 4.4 管理员 · 服务器

| 方法 | 路径 | 鉴权 | 请求要点 | 响应要点 |
| --- | --- | --- | --- | --- |
| GET | `/api/v1/admin/servers` | 管理员 | `q, status, sync_state, page, page_size` | 列表含节点数、最近心跳、同步状态 |
| POST | `/api/v1/admin/servers` | 管理员 | `{name, address, public_ip, region?, remark?}` | 创建成功返回 **一次性明文密钥**（`agent_secret`），之后不可再读 |
| GET | `/api/v1/admin/servers/{id}` | 管理员 | — | 详情、节点列表、最近 10 条推送日志 |
| PUT | `/api/v1/admin/servers/{id}` | 管理员 | `{name?, address?, public_ip?, region?, remark?}` | 更新；`address` 变更后标记 pending 并探测 |
| DELETE | `/api/v1/admin/servers/{id}` | 管理员 | `?confirm={name}` | 级联删除节点与凭据，返回影响数量；日志保留 |
| POST | `/api/v1/admin/servers/{id}/test` | 管理员 | — | 调 Agent `/healthz`，返回连通性、版本、时差，更新 `status` |
| POST | `/api/v1/admin/servers/{id}/sync` | 管理员 | `{inbound_ids?: []}` | 全量重渲染并推送，返回 `request_id` 与各节点结果摘要 |
| POST | `/api/v1/admin/servers/{id}/rotate-key` | 管理员 | — | 生成新密钥（`key_version+1`），返回一次性明文；旧密钥保留 24h 供灰度 |
| GET | `/api/v1/admin/servers/{id}/push-status` | 管理员 | — | 轮询用：`sync_state` + 最新 push_log |

### 4.5 管理员 · 模板

| 方法 | 路径 | 鉴权 | 请求要点 | 响应要点 |
| --- | --- | --- | --- | --- |
| GET | `/api/v1/admin/templates` | 管理员 | `protocol, enabled` | 列表含版本、被引用节点数 |
| POST | `/api/v1/admin/templates` | 管理员 | `{name, protocol, content, share_link?, description?}` | 保存前做模板语法解析；返回 `{id, version}` |
| GET | `/api/v1/admin/templates/{id}` | 管理员 | — | 完整 content / share_link 与变量清单 |
| PUT | `/api/v1/admin/templates/{id}` | 管理员 | `{name?, content?, share_link?, description?, enabled?}` | `version+1`；返回受影响的 inbound 数量（不自动推送） |
| DELETE | `/api/v1/admin/templates/{id}` | 管理员 | — | 被引用返回 409；内置模板不可删 |
| POST | `/api/v1/admin/templates/{id}/clone` | 管理员 | `{name}` | 复制为新模板（含 share_link） |
| POST | `/api/v1/admin/templates/{id}/preview` | 管理员 | `{server_id, inbound_id?, endpoint_id?, port?, sample_client_count?}` | `{config, hash, share_link, link_warnings[], warnings[], missing_vars[]}`；不落盘 |
| POST | `/api/v1/admin/templates/{id}/validate` | 管理员 | `{server_id, content?, share_link?}` | 用指定机器执行 `sing-box check`，并校验 share_link 渲染结果是否为合法 URI |

### 4.6 管理员 · 分类与节点

**节点分类**

| 方法 | 路径 | 鉴权 | 请求要点 | 响应要点 |
| --- | --- | --- | --- | --- |
| GET | `/api/v1/admin/categories` | 管理员 | `enabled, q` | 列表含节点数、用户数、排序 |
| POST | `/api/v1/admin/categories` | 管理员 | `{name, sort_order?, remark?, enabled?}` | 重名返回 1005 |
| PUT | `/api/v1/admin/categories/{id}` | 管理员 | `{name?, sort_order?, remark?, enabled?}` | 「共享」不可改名/停用 |
| DELETE | `/api/v1/admin/categories/{id}` | 管理员 | `?confirm=1` | 其下节点回落到「共享」，返回 `{moved_inbounds, revoked_users}`；内置分类返回 409 |

**节点（inbound）**

| 方法 | 路径 | 鉴权 | 请求要点 | 响应要点 |
| --- | --- | --- | --- | --- |
| GET | `/api/v1/admin/inbounds` | 管理员 | `server_id, category_id, enabled, q` | 列表含分类、client 数、入口数、最近推送状态、端口 |
| POST | `/api/v1/admin/inbounds` | 管理员 | `{server_id, template_id, category_id?, name, tag, listen, listen_port, tls_mode, params?, enabled?, endpoints?}` | 校验 tag 唯一与端口冲突；`params` 写入 `params_json`；`endpoints` 为空时自动生成主入口（`server.public_ip:listen_port`）；创建后标记机器 pending |
| GET | `/api/v1/admin/inbounds/{id}` | 管理员 | — | 详情 + 模板摘要 + 入口列表 + 最近推送日志 |
| PUT | `/api/v1/admin/inbounds/{id}` | 管理员 | 同上可改字段（不含 `endpoints`） | 更新后 pending；变更端口/tag 会重渲染整机；改分类只影响可见性，不触发推送 |
| DELETE | `/api/v1/admin/inbounds/{id}` | 管理员 | — | 级联删凭据与入口；机器 pending |
| POST | `/api/v1/admin/inbounds/{id}/toggle` | 管理员 | `{enabled}` | 启停节点；pending |
| GET | `/api/v1/admin/inbounds/{id}/render` | 管理员 | `?pretty=1&endpoint_id=` | 返回渲染后的完整 config（含 hash、被排除的 client 列表、各入口分享链接） |
| POST | `/api/v1/admin/inbounds/{id}/push` | 管理员 | `{dry_run?}` | 启动整机重渲染 + 推送；返回 `request_id`，前端轮询 `push-status` |
| GET | `/api/v1/admin/inbounds/{id}/config` | 管理员 | — | 下载当前渲染 config.json |

**节点入口（inbound_endpoint）**

| 方法 | 路径 | 鉴权 | 请求要点 | 响应要点 |
| --- | --- | --- | --- | --- |
| GET | `/api/v1/admin/inbounds/{id}/endpoints` | 管理员 | — | 入口列表（host、port、主入口标记、启用、最近分享链接） |
| POST | `/api/v1/admin/inbounds/{id}/endpoints` | 管理员 | `{host, port, remark?, enabled?, is_primary?}` | 即"复制节点"：只加入口，凭据与模板不变；**不触发推送**；host/port 冲突返回 2006 |
| PUT | `/api/v1/admin/endpoints/{id}` | 管理员 | `{host?, port?, remark?, enabled?, is_primary?}` | 校验合法性与冲突；设为 `is_primary` 时自动取消同节点其他主入口 |
| DELETE | `/api/v1/admin/endpoints/{id}` | 管理员 | — | 至少保留一个入口，否则 409 |

### 4.7 管理员 · 凭据（client）

| 方法 | 路径 | 鉴权 | 请求要点 | 响应要点 |
| --- | --- | --- | --- | --- |
| GET | `/api/v1/admin/inbounds/{id}/clients` | 管理员 | `q, enabled` | 凭据列表（uuid/password 脱敏，仅显示后 4 位） |
| POST | `/api/v1/admin/inbounds/{id}/clients` | 管理员 | `{user_id, uuid?, password?, flow?}` | 自动生成凭据；校验同一用户同节点唯一；返回一次性明文 |
| POST | `/api/v1/admin/inbounds/{id}/clients/batch` | 管理员 | `{user_ids: []}` | 批量创建，返回 `{created, skipped:[{user_id,reason}]}` |
| PUT | `/api/v1/admin/clients/{id}` | 管理员 | `{enabled?, flow?, remark?}` | 启停/改 flow；pending |
| DELETE | `/api/v1/admin/clients/{id}` | 管理员 | — | 删除并重新渲染（该用户立即失去此节点） |
| POST | `/api/v1/admin/clients/{id}/reset-credential` | 管理员 | — | 重新生成 uuid/password，返回一次性明文；推送后旧凭据失效 |

### 4.8 管理员 · 套餐

| 方法 | 路径 | 鉴权 | 请求要点 | 响应要点 |
| --- | --- | --- | --- | --- |
| GET | `/api/v1/admin/plans` | 管理员 | `enabled` | 列表含分配人数 |
| POST | `/api/v1/admin/plans` | 管理员 | `{name, description?, traffic_limit_bytes, duration_days, reset_policy?, price_cents?, sort_order?}` | 创建 |
| GET | `/api/v1/admin/plans/{id}` | 管理员 | — | 详情 |
| PUT | `/api/v1/admin/plans/{id}` | 管理员 | 同上 | 仅影响后续新分配（额度快照原则） |
| DELETE | `/api/v1/admin/plans/{id}` | 管理员 | — | 存在分配记录返回 409，建议停用 |

### 4.9 管理员 · 用户与套餐分配

| 方法 | 路径 | 鉴权 | 请求要点 | 响应要点 |
| --- | --- | --- | --- | --- |
| GET | `/api/v1/admin/users` | 管理员 | `q, role, status, has_plan, category_id, page` | 列表含当前套餐摘要、已用/总量、分类 |
| POST | `/api/v1/admin/users` | 管理员 | `{username, password, role, email?, remark?, category_ids?}` | 创建用户（可建管理员）；普通用户不传分类则为空（看不到节点） |
| GET | `/api/v1/admin/users/{id}` | 管理员 | — | 资料 + 分类 + 当前分配 + 全部凭据 + 订阅链接状态 + 最近订阅记录 |
| PUT | `/api/v1/admin/users/{id}` | 管理员 | `{role?, status?, email?, remark?}` | 禁用时 `token_version+1`、停用凭据、标记受影响机器 pending；订阅立即 403 |
| DELETE | `/api/v1/admin/users/{id}` | 管理员 | — | 存在凭据或分配返回 409，提示先取消分配 |
| POST | `/api/v1/admin/users/{id}/password/reset` | 管理员 | `{new_password}` | 重置密码并吊销旧 token |
| GET | `/api/v1/admin/users/{id}/categories` | 管理员 | — | 已授权分类 + 可选分类列表 |
| PUT | `/api/v1/admin/users/{id}/categories` | 管理员 | `{category_ids: []}` | 全量替换；有 active 分配时补/停凭据并标记受影响机器 pending，无分配只记授权 |
| GET | `/api/v1/admin/users/{id}/plan` | 管理员 | `?include_history=1` | 当前分配 + 历史分配 |
| POST | `/api/v1/admin/users/{id}/plan` | 管理员 | `{plan_id, mode?: reset / fresh}` | 分配套餐：按用户分类自动在所有可见节点创建凭据；已有生效分配返回 3001 |
| PUT | `/api/v1/admin/users/{id}/plan` | 管理员 | `{plan_id?, traffic_limit_bytes?, expires_at?}` | 改套餐/改额度（默认重置已用），不影响节点范围 |
| POST | `/api/v1/admin/users/{id}/plan/renew` | 管理员 | `{plan_id?, days?, mode: extend / reset}` | 续费：延长到期或重置周期与用量；清空超额状态 |
| POST | `/api/v1/admin/users/{id}/plan/reset-traffic` | 管理员 | — | 仅清零当前周期用量，不动到期时间 |
| DELETE | `/api/v1/admin/users/{id}/plan` | 管理员 | `{reason?}` | 取消分配：状态置 `canceled`，全部凭据停用并推送 |
| GET | `/api/v1/admin/users/{id}/clients` | 管理员 | — | 该用户在所有节点的凭据与启停状态 |
| GET | `/api/v1/admin/users/{id}/traffic` | 管理员 | `range=7d / 30d / period` | 按天/按 client 的流量明细 |
| POST | `/api/v1/admin/users/{id}/provision` | 管理员 | `{category_ids?}` | 为已有套餐补齐缺失凭据；不传则按当前分类全量补齐 |
| GET | `/api/v1/admin/users/{id}/sub-token` | 管理员 | — | 订阅链接与状态（**只返回掩码**：域名 + 前 6 位 + `…`，不回显完整 token） |
| POST | `/api/v1/admin/users/{id}/sub-token/reset` | 管理员 | — | 生成新 token，返回**一次性完整链接**；旧链接立即 404 |

### 4.10 管理员 · 推送与同步

| 方法 | 路径 | 鉴权 | 请求要点 | 响应要点 |
| --- | --- | --- | --- | --- |
| GET | `/api/v1/admin/push-logs` | 管理员 | `server_id, inbound_id, result, from, to, page` | 分页日志（不含配置正文） |
| GET | `/api/v1/admin/push-logs/{id}` | 管理员 | — | 详情：请求摘要、Agent 返回、错误、耗时 |
| POST | `/api/v1/admin/push-logs/{id}/retry` | 管理员 | — | 以新 `request_id` 重推对应节点或整机 |
| GET | `/api/v1/admin/sync-queue` | 管理员 | — | 待同步机器、重试次数、下次重试时间、最近错误 |

### 4.11 管理员 · 备份与 WebDAV

| 方法 | 路径 | 鉴权 | 请求要点 | 响应要点 |
| --- | --- | --- | --- | --- |
| GET | `/api/v1/admin/webdav` | 管理员 | — | 配置；密码字段只返回 `password_set` / `backup_password_set` 布尔值，**永不回显** |
| PUT | `/api/v1/admin/webdav` | 管理员 | `{url, username, password?, backup_password?, remote_dir?, allow_private_network, enabled, retention_count, schedule}` | 密码留空表示不改，`backup_password` 首次必填；保存前必须通过连接测试，否则 400/4004；非 http/https 返回 4004 |
| POST | `/api/v1/admin/webdav/test` | 管理员 | `{url?, username?, password?, remote_dir?, allow_private_network?}` | 用传入参数（缺省取已存配置）做 `PROPFIND` + 探针 `PUT/DELETE`，返回往返耗时与结果；内网未开启返回 4004 |
| GET | `/api/v1/admin/webdav/objects` | 管理员 | `page` | 列出远端备份目录：文件名、大小、修改时间、是否已被本地记录 |
| DELETE | `/api/v1/admin/webdav/objects` | 管理员 | `?path=` | 手动删除远端文件；被本地记录引用时同步置 `missing` |
| GET | `/api/v1/admin/backups` | 管理员 | `status, verify_status, page` | 备份记录列表（大小、耗时、远端路径、**完整/篡改/来源未知/缺失**） |
| POST | `/api/v1/admin/backups` | 管理员 | `{note?}` + `Idempotency-Key` | 异步启动，返回 `{id, status:"running"}` |
| GET | `/api/v1/admin/backups/{id}` | 管理员 | — | 进度/结果/错误/verify_status |
| POST | `/api/v1/admin/backups/{id}/verify` | 管理员 | `{backup_password?}` | 已保存密钥可省略密码；回读远端、解密、校验 manifest 与签名，返回 `{valid, reason}` |
| POST | `/api/v1/admin/backups/{id}/restore` | 管理员 | `{confirm_text, backup_password?}` | 二次确认（输入 `RESTORE`）；先做本地快照 → 解密校验 → 替换数据库 → 重启；返回 202，不支持部分恢复 |
| POST | `/api/v1/admin/backups/import` | 管理员 | `{remote_path, backup_password}` | 把远端"来源未知"的包登记为记录并校验；签名不符返回 4003 |
| DELETE | `/api/v1/admin/backups/{id}` | 管理员 | `?remote=1` | 删除记录，可选删除远端文件 |

### 4.12 管理员 · 订阅日志与设置

| 方法 | 路径 | 鉴权 | 请求要点 | 响应要点 |
| --- | --- | --- | --- | --- |
| GET | `/api/v1/admin/subscription-logs` | 管理员 | `user_id, result, from, to, page` | 访问记录（token 仅显示 hash 前 8 位） |
| GET | `/api/v1/admin/settings` | 管理员 | — | 合并默认值后的全量设置，按七组返回：站点 / 认证与安全 / 用户与套餐 / 节点与推送 / 备份 / 订阅 / 日志清理 |
| PUT | `/api/v1/admin/settings` | 管理员 | `{key: value, ...}` | 部分更新，逐项校验类型与范围；订阅域名变更即时生效 |

### 4.13 用户端（普通用户）

| 方法 | 路径 | 鉴权 | 请求要点 | 响应要点 |
| --- | --- | --- | --- | --- |
| GET | `/api/v1/me/profile` | 用户 | — | `{id, username, email, created_at}` |
| GET | `/api/v1/me/plan` | 用户 | — | 套餐名、状态、总量/已用/剩余、周期起止、到期时间、剩余天数、百分比 |
| GET | `/api/v1/me/traffic` | 用户 | `range=7d / 30d` | 按天流量（仅自己） |
| GET | `/api/v1/me/nodes` | 用户 | `category_id?` | 可见节点：按分类分组，每节点含入口列表（host、port、主入口标记）、协议、TLS、启用状态 |
| GET | `/api/v1/me/nodes/{client_id}/config` | 用户 | `format=singbox / uri`，`endpoint_id?` | sing-box 出站 JSON；`uri` 按指定入口渲染分享链接；`client_id` 必须属于当前用户 |
| GET | `/api/v1/me/nodes/{client_id}/qr` | 用户 | `endpoint_id?` | 返回分享链接二维码 PNG/SVG |
| GET | `/api/v1/me/subscription` | 用户 | — | `{enabled, url, domain, link_count, last_access_at}`；`url` 为本人完整订阅链接 |
| POST | `/api/v1/me/subscription/reset` | 用户 | — | 受 `allow_user_reset_subscription` 控制；返回新链接，旧链接立即 404 |
| GET | `/api/v1/me/subscription-logs` | 用户 | `page` | 自己的订阅访问记录（IP 脱敏） |

### 4.14 订阅接口（token 鉴权，首期实现）

| 方法 | 路径 | 鉴权 | 请求要点 | 响应要点 |
| --- | --- | --- | --- | --- |
| GET | `/sub/{token}` | 订阅 token | `?format=base64 / raw`（默认 base64） | `Content-Type: text/plain; charset=utf-8`；分享链接一行一条；`base64` 为整个列表的 base64 |
| HEAD | `/sub/{token}` | 订阅 token | — | 仅返回状态码与 `Subscription-Userinfo: upload=..; download=..; total=..; expire=..`，客户端定时刷新用量 |

**处理顺序**

```text
1. token 长度/字符集校验 → sha256 → user（唯一索引）；查不到 → 404 invalid_token
2. subscription_enabled=false → 403 switch_off
3. UA 命中 subscription_ua_allow（为空则跳过）→ 否则 403 ua_blocked
4. user.status != active → 403 disabled
5. 无 active 分配 / 已过期 → 403 expired
6. 额度用尽且超额策略为停用 → 403 depleted
7. 计算可见节点：用户分类 ∩ inbound.enabled ∩ endpoint.enabled（管理员不受分类限制）
8. 每个 (节点 × 启用入口) 渲染一条分享链接：优先 template.share_link，为空按协议生成
9. 按 endpoint 排序拼接 → base64 整体输出
10. 写 subscription_log（result、ip、ua、link_count、bytes_sent）
```

**约束**

- 订阅返回的是**分享链接列表**，不是完整客户端配置；支持 URI 导入的客户端（sing-box、Shadowrocket、NekoBox 等）自行解析。
- 支持协议：`vless`、`vmess`、`trojan`、`hysteria2`、`tuic`、`ss`（Shadowsocks 2022）；其它协议跳过并在日志中记录 `skipped_protocols`。
- 链接中的地址/端口一律取 `inbound_endpoint`，与节点配置同源渲染（§5.9）。
- 订阅域名取 `subscription_domain`，为空回落到 `site_public_url`；只影响展示给用户的订阅 URL，不影响链接内容。
- token 只存 `user.sub_token_hash`；管理员重置或用户自助重置后旧链接立即 404。
- 失败一律不返回分享链接，HTTP 状态与 `subscription_log.result` 一一对应。

### 4.15 Agent → 面板（机器鉴权）

| 方法 | 路径 | 鉴权 | 请求要点 | 响应要点 |
| --- | --- | --- | --- | --- |
| POST | `/agent/v1/heartbeat` | HMAC | `{server_id, agent_version, singbox_version, uptime_sec, config_hash, applied_at, inbound_tags:[], local_time}` | `{server_time, desired_hash, actions:[{type:"resync"}]}`；面板据此更新在线状态、`applied_hash` 与漂移 |
| POST | `/agent/v1/report/traffic` | HMAC | `{server_id, reported_at, window_seconds, counters:[{tag, email, uplink, downlink}]}` | `{accepted, unknown: [...], quota_hits: [{email}]}`；不回传额度明细 |
| POST | `/agent/v1/register` | **预留**（默认关闭） | `{server_id, enroll_token}` | 首次注册换取密钥；首期改为管理员手工下发 |
| POST | `/agent/v1/report/event` | HMAC | `{server_id, level, code, message}` | 重载失败、校验失败等事件，进面板日志 |

### 4.16 Agent 本地接口（面板 → Agent）

| 方法 | 路径 | 鉴权 | 请求要点 | 响应要点 |
| --- | --- | --- | --- | --- |
| POST | `/push-config` | IP 白名单 + HMAC | `{request_id, server_id, config, config_hash, reload: true, backup_keep, reason}` | `{ok, applied_hash, check_output, reload_output, duration_ms, backup_file}`；失败返回 `{ok:false, stage: check / apply / reload, error}` |
| POST | `/validate` | IP 白名单 + HMAC | `{config}` | `{ok, output}`；只校验不落盘 |
| GET | `/healthz` | IP 白名单 + HMAC | — | `{ok, version, uptime_sec, singbox_version, last_applied_hash, last_reload_at, disk_free_bytes}` |
| GET | `/status` | IP 白名单 + HMAC | — | 详细状态：各配置 hash、备份文件列表、最近一次重载输出 |

### 4.17 运维接口

| 方法 | 路径 | 鉴权 | 说明 |
| --- | --- | --- | --- |
| GET | `/healthz` | 公开 | 进程存活 + 数据库可读 |
| GET | `/readyz` | 公开 | 迁移完成、数据库可写、数据目录可写 |
| GET | `/metrics` | 可选 Bearer | Prometheus 指标（推送成功率、上报延迟、定时任务耗时）；首期可仅记录日志 |

---

## 5. 核心流程

### 5.1 首次初始化

```text
1. 面板启动：读环境变量 → 打开 SQLite → 执行迁移 → 若无任何 admin，标记 initialized=false
2. 前端访问 /admin → GET /api/v1/meta → initialized=false → 跳转初始化页
3. POST /setup/init 创建第一个管理员（role=admin），事务内插入并写 setting 默认值
4. 初始化后该接口永久返回 409（防止二次创建超管）
5. 管理员登录 → 建节点分类 → 配置 WebDAV 与订阅域名（可选）→ 新建服务器 → 新建模板（content + share_link）→ 新建节点与入口 → 给用户授权分类 → 分配套餐
```

### 5.2 创建节点到下发配置

```mermaid
sequenceDiagram
    autonumber
    participant A as 管理员浏览器
    participant P as 面板
    participant DB as SQLite
    participant G as 节点 Agent
    participant S as sing-box

    A->>P: POST /admin/inbounds {server_id, template_id, category_id, port, tag, endpoints}
    P->>DB: 校验 tag/端口/入口冲突 → 插入 inbound + inbound_endpoint → server.sync_state=pending
    P-->>A: 201 {id, endpoints}

    A->>P: POST /admin/inbounds/{id}/push
    P->>DB: 读取 server、template、该机全部 enabled inbound 与有效 client
    P->>P: 渲染整机 config.json → sha256
    P->>DB: 更新 server.desired_hash 与 inbound.last_render_hash
    alt hash == server.applied_hash 且 sync_state=in_sync
        P-->>A: skipped（内容未变，不打扰 Agent）
    else 内容有变化
        P->>P: 获取 per-server 锁（同一机器串行推送）
        P->>G: POST /push-config（body 含 request_id、config、hash）
        G->>G: 校验来源 IP → 时间戳 → nonce → HMAC → 限流
        G->>G: 校验 sha256(config)==config_hash，写同目录临时文件
        G->>S: sing-box check -c /tmp/config.json.tmp
        alt check 失败
            G->>G: 删除临时文件，现有配置不动
            G-->>P: 200 {ok:false, stage:"check", output}
            P->>DB: push_log=failed；server.sync_state=failed；保留待重试
        else check 通过
            G->>G: 备份现有配置为 config.json.bak-<ts>（保留 N 份）
            G->>G: rename(tmp → config.json) + fsync
            G->>S: 执行 reload_command
            alt reload 失败
                G->>G: 用 .bak 回滚并再次 reload
                G-->>P: {ok:false, stage:"reload", output}
                P->>DB: push_log=failed；sync_state=failed
            else reload 成功
                G-->>P: {ok:true, applied_hash, duration_ms}
                P->>DB: push_log=success；server.applied_hash=返回值；inbound.last_push_at；sync_state=in_sync
            end
        end
        P->>P: 释放 per-server 锁
    end

    A->>P: 轮询 GET /admin/servers/{id}/push-status
    P-->>A: sync_state + 最新 push_log（成功/失败原因）
```

**要点**

- 推送单位是"整台机器"，不是单个 inbound：一台机器上的多个 inbound 合并渲染成一份 `inbounds[]`，避免互相覆盖。
- 入口（endpoint）不参与配置渲染：新建/修改入口不会触发推送，只影响分享链接与用户端展示（§5.12）。
- 渲染上下文只包含 `enabled=1` 的 inbound 与 `enabled=1` 且所属分配为 `active` 的 client；分类只影响"谁能看到"，不影响该机器配置内容。
- 渲染是纯函数，同一输入必得同一 hash；hash 相同直接跳过，天然幂等。
- 自动触发：创建/修改/删除 inbound、client、分配/续费/取消、过期，都会 `markServerDirty`；5 秒合并窗口后由队列推送。手动 push 只是"立即执行"。
- 模板内容修改**不自动推送**（避免一次误改影响全部节点）；模板变更在下一次任意推送时生效，编辑页会明确提示。

### 5.3 用户分配套餐到生效

```mermaid
sequenceDiagram
    autonumber
    participant A as 管理员
    participant P as 面板
    participant DB as SQLite
    participant G as 受影响 Agent

    A->>P: POST /admin/users/{id}/plan {plan_id}
    P->>DB: BEGIN IMMEDIATE
    P->>DB: 校验用户无 active 分配（部分唯一索引兜底）
    P->>DB: 插入 user_plan（额度快照、period_start/end、expires_at）
    P->>DB: 解析可见节点 = user_category ∩ inbound.enabled
    loop 每个可见 inbound
        P->>DB: 生成 uuid/password + email_tag，插入或启用 client
    end
    P->>DB: COMMIT
    P-->>A: 200 分配成功（若可见节点为 0，提示"用户未授权任何分类"）
    P->>P: markServerDirty(受影响的 server)
    P->>G: 重渲染 + 推送（异步）
    G-->>P: 推送结果 → push_log
    Note over A,G: 推送失败不影响分配结果，UI 显示"配置下发中/待同步"
```

**生效语义**

| 阶段 | 用户能看到 | 节点实际生效 |
| --- | --- | --- |
| 分配事务提交后 | 套餐、额度、到期时间 | 尚未（旧 config 仍在跑） |
| 推送成功后 | 同上 + 可见节点与分享链接 | 新凭据可连接 |
| 推送失败 | 同上 + "配置下发中"提示 | 未生效，面板持续重试并在管理端标红 |

> 这是有意的取舍：业务状态以面板为准，节点配置是"最终一致"。不能让 Agent 离线阻塞管理员开通用户。

**与分类的关系**：套餐不携带节点范围。分配只负责"额度 + 时长 + 在可见节点上铺凭据"；之后管理员调整用户分类时，系统增量补/停凭据（§5.11），已用流量与到期时间不变。

### 5.4 流量上报与扣减

```mermaid
sequenceDiagram
    autonumber
    participant S as sing-box
    participant G as Agent
    participant P as 面板
    participant DB as SQLite

    loop 每 60s
        G->>S: v2ray_api QueryStats("user>>>")
        S-->>G: 每个 user 的累计 uplink/downlink
        G->>P: POST /agent/v1/report/traffic（HMAC）
        P->>P: 验签 → 校验 server_id → 解析 counters
        P->>DB: BEGIN IMMEDIATE
        loop 每个 counter
            P->>DB: 按 (server_id, email_tag) 找 client
            P->>DB: 读取/创建 (client_id, period_start) 的 traffic_record
            P->>P: delta = 本次累计 − 上次基线（负数视为计数器重置）
            P->>DB: 更新 traffic_record 基线/累计
            P->>DB: active 分配则 used += delta
            alt used ≥ 额度（含宽限）
                P->>DB: user_plan.status=depleted；clients.enabled=0
            end
        end
        P->>DB: COMMIT
        P-->>G: {accepted, unknown[], quota_hits[]}
        P->>P: 如有超额 → markServerDirty → 异步推送停用
    end
```

**差值算法（核心）**

```text
resolve: client = SELECT c.* FROM client c JOIN inbound i ON c.inbound_id = i.id
         WHERE i.server_id = ? AND c.email_tag = ?
baseline: rec = traffic_record WHERE client_id = ? AND period_start = plan.period_start
          （不存在则以当前上报值为基线，delta=0，避免把历史累计算进本期）

d_up   = counter.uplink   - rec.raw_uplink
d_down = counter.downlink - rec.raw_downlink
if d_up   < 0 { d_up   = counter.uplink   }   // sing-box 重启，计数归零
if d_down < 0 { d_down = counter.downlink }
delta = d_up + d_down                         // 恒 ≥ 0

rec.raw_* = counter.*
rec.uplink += d_up; rec.downlink += d_down; rec.total += delta
if plan.status == 'active' {
    plan.used += delta                       // 不限流量也累计，便于展示
    if limit > 0 && plan.used >= limit + grace { 标记 depleted + 停用 client }  // over_quota_policy 当前仅 disable
}
```

**边界处理**

| 情况 | 处理 |
| --- | --- |
| 同一份计数重复上报 | delta = 0，无副作用（天然幂等） |
| sing-box 重启 | 本次累计 < 基线 → 视为重置，delta = 本次累计（只算重启后用量） |
| 跨周期后迟到的上报 | 仍写入"当前周期"的 record；周期切换时已把旧基线复制到新周期，不会重复计费 |
| 上报里出现未知 email | 忽略并计数，写入面板日志（通常是刚删凭据的残留连接） |
| client 已禁用但仍有连接 | 仍累计到该 client 的 record；不扣已非 active 的分配，仅留痕 |
| 一次上报包含大量 client | 单事务批量 upsert；限制 body ≤ 1 MB，超出返回 413 并让 Agent 分片 |

### 5.5 过期禁用

```text
触发源：定时任务（每 60s）+ 惰性检查（登录、/me/plan、/sub/{token}）
1. SELECT id FROM user_plan WHERE status='active' AND expires_at <= now
2. 逐条事务：
   UPDATE user_plan SET status='expired', ended_at=now
   UPDATE client SET enabled=0 WHERE user_plan_id=?
   收集受影响的 server_id
3. 合并去重 → 标记 pending → 异步推送（每台机器一次）
4. 推送失败：push_log=failed，server.sync_state=failed，进入退避重试
5. 管理端在服务器列表与用户详情展示"停用尚未下发"高风险标记
```

- 过期判定用 `expires_at`，与流量周期 `period_end` 无关；周期到了但未到期只重置流量，不禁用。
- 非法时间/时钟回拨：所有比较以面板时间为准，Agent 时间只用于签名与时差提示。

### 5.6 续费与改套餐

| 操作 | 原状态 | 结果 |
| --- | --- | --- |
| 续费 `mode=extend` | active | `expires_at += days`（或新套餐时长）；周期与已用流量不变 |
| 续费 `mode=reset` | active | `period_start=now`、`period_end=now+duration`、`used=0`、`expires_at=now+duration`；重建各 client 基线 |
| 续费任意模式 | expired / depleted / canceled | 状态回 `active`；周期重置、用量清零、到期重算、clients 重新启用 |
| 改套餐 | active | 更新 `plan_id` 与额度快照；默认重置用量与周期（可选保留） |
| 加量 | active | 直接调大 `traffic_limit_bytes`；若此前 depleted，恢复 active 并启用 client |
| 管理员取消 | active | 状态 `canceled`，clients 停用，不删除凭据（留审计） |

**基线重建**：重置周期时必须把每个 client 的"当前绝对计数"写进新周期的 `raw_*`，否则下一次上报会把重置前的累计全部算进新周期。取不到最新计数时，用旧周期 record 的 `raw_*` 兜底。

### 5.7 备份、校验与恢复

```text
手动 / cron 触发
1. 插入 backup_record(status=running)，生成文件名 xnode-YYYYmmdd-HHMMSS.xnb
2. VACUUM INTO '/data/tmp/snapshot-<id>.db'      // 一致性快照，不锁业务写入
3. 对快照执行 PRAGMA integrity_check（失败则整体失败）
4. 导出模板为 templates/*.json（content + share_link，便于人工查看与迁移）
5. 生成 manifest.json：版本、schema_version、各表行数、创建时间、snapshot sha256、加密算法与 KDF 参数
6. 用备份密码派生密钥：Argon2id(backup_password, salt) → 32 字节
   - body = AES-256-GCM(key, tar(snapshot.db + templates/ + manifest.json))
   - signature = HMAC-SHA256(key, manifest_bytes)
   - 文件头 = XNB1 | version | salt | nonce | signature
7. 上传 WebDAV：先 PUT 到 *.xnb.part，再 MOVE 为最终名（若服务端支持），否则直接 PUT
8. 回读校验：下载文件头 → 解密 → 校验 manifest sha256 与 signature → verify_status=valid
9. 成功：更新 record（size、sha256、remote_path、finished_at、verified_at）；删除本地临时文件
10. 失败：record=failed + error；删除临时文件；保留上一份成功备份
11. 清理：按 retention_count 列出远端备份，删除最旧的；同步删除本地记录或置 missing
```

**远端列表与来源判定**

```text
GET /admin/webdav/objects → PROPFIND 列出远端目录
  本地有对应记录且校验通过          → 完整（valid）
  本地有记录但解密/签名不符          → 篡改（tampered）
  远端有文件但本地无记录            → 来源未知（unknown）
  本地有记录但远端文件不存在          → 缺失（missing）
管理员可手动 DELETE 远端文件；"来源未知"的包可通过 backups/import 用备份密码登记后再校验。
```

**恢复（管理端 + CLI 双通道，行为一致）**

```text
POST /admin/backups/{id}/restore 或 panel restore --file <path> --yes
  1. 二次确认：输入 RESTORE + 备份密码（UI 侧）；CLI 侧要求 --yes
  2. 本地快照：VACUUM INTO xnode.db.pre-restore-<ts>（受 backup_restore_pre_snapshot 约束）
  3. 解密并校验目标包：文件头 → KDF → AES-GCM 解密 → manifest sha256 → signature
     - 密码错误或签名不符：直接失败（4003），不改动任何文件
  4. 停止服务（Docker 重启策略 / systemd stop），进入维护模式
  5. 替换 /data/xnode.db，删除残留 -wal/-shm
  6. 重启进程（容器 restart 或 systemd start）→ 自动迁移 → /readyz 自检 → 输出前后表行数对比
  7. 校验失败或启动失败：自动回滚到步骤 2 的本地快照，并告警
```

- **不支持部分恢复**：没有"只恢复某张表/某个用户"的入口，避免半新半旧状态。
- 恢复期间 API 返回 503 维护提示；备份列表在恢复后重新校验 `verify_status`。
- 备份密码不可找回：丢失即无法恢复旧备份，文档要求与 `XN_MASTER_KEY` 分开离线保存。

### 5.8 定时任务调度

| 任务 | 默认周期 | 幂等依据 | 失败处理 |
| --- | --- | --- | --- |
| `expire_check` | 60s | `status='active' AND expires_at<=now` | 记录错误，下轮重试 |
| `period_rollover` | 60s | `status='active' AND period_end<=now` | 同上；单条事务失败不影响其他 |
| `push_retry` | 30s tick | 队列内 `sync_state != in_sync` | 按 `push_retry_backoff` 退避，超上限置 failed |
| `offline_check` | 30s | `last_seen_at < now - threshold` | 仅改状态，无副作用 |
| `backup_cron` | `setting.backup_schedule` | 同一分钟只跑一次（内存标记 + running 记录） | 写 failed 记录并告警 |
| `backup_verify` | 每日 05:00 + 上传后 | 按 `backup_record` 逐条回读校验，更新 `verify_status` | 记录错误，下轮重试；篡改/缺失在仪表盘告警 |
| `log_cleanup` | `setting.log_cleanup_cron` | 按各 `*_retention_days` 分批删除 | 每批 `log_cleanup_batch_size` 行 |
| `backup_local_cleanup` | 备份成功后 | 保留 `backup_retention` 份 | 记录错误，下次再清 |

**周期滚动（period_rollover）**

```text
1. 查 status='active' AND period_end <= now 的分配（走 idx_user_plan_period_end）
2. 单条事务：
   - 用旧周期 traffic_record 的 raw_* 作为新周期基线，为每个 client 插入新周期 record
   - traffic_used_bytes = 0；period_start = now；period_end = now + duration_days
   - 若 expires_at <= now，同事务转 expired 并停用 client
3. 只改面板数据，不推送、不重载节点（流量周期与节点配置无关）
```

**调度器实现约束**

- 单进程内一个 ticker（1s）驱动，每个任务记录 `last_run_at` 与 `running` 标志；上一轮未结束则跳过本轮。
- 所有任务加 ±5% 抖动，避免整点集中写库。
- 任务不做分布式锁（单实例部署），启动时把遗留的 `backup_record(status='running')` 标记为 failed（进程已重启，任务不可能还在跑）。
- 所有周期与开关来自 `setting`，改完无需重启（下一轮读取）。

### 5.9 订阅渲染（首期）

```text
GET /sub/{token}
1. token → sha256 → user（唯一索引）；查不到 → 404 invalid_token
2. subscription_enabled=false → 403 switch_off
3. UA 校验（subscription_ua_allow 非空时）→ 不匹配 403 ua_blocked
4. user.status != active → 403 disabled
5. 无 active 分配 / expires_at <= now → 403 expired
6. 额度用尽且超额策略为停用 → 403 depleted
7. 可见节点 = user_category ∩ inbound.enabled；管理员取全部启用节点
8. 对每个节点 × 每个 enabled 入口：
   优先 template.share_link（Go 模板，与节点配置同源上下文）
   为空则按协议用标准字段生成
   渲染结果必须是合法 URI，否则跳过并记 warning
9. 所有链接按 category.sort_order、inbound.id、endpoint.is_primary DESC 排序
10. 以 "\n" 连接 → base64（标准编码，无换行）→ 写响应
11. 写 subscription_log（result=ok、link_count、bytes_sent、ip、ua）
```

**示例**

```text
# 解码前（响应体）
dmxlc3M6Ly9VVUlELWhlcmVAaGsuZXhhbXBsZS5jb206NDQzP3NlY3VyaXR5PXJlYWxpdHkm...
# 解码后（一行一条）
vless://<uuid>@hk.example.com:443?security=reality&sni=www.microsoft.com&pbk=<pubkey>&sid=<shortid>&flow=xtls-rprx-vision#HK-443-VLESS
trojan://<password>@hk.example.com:8443?sni=hk.example.com#HK-8443-TROJAN-%E5%A4%87%E7%94%A8
```

**各协议链接来源**

| 协议 | 链接形式 | 关键变量 |
| --- | --- | --- |
| vless | `vless://uuid@host:port?...#name` | UUID、Address、Port、SNI、PublicKey、ShortID、Flow、Name |
| vmess | `vmess://base64(json)` | UUID、Address、Port、SNI、Name |
| trojan | `trojan://password@host:port?...#name` | Password、Address、Port、SNI、Name |
| hysteria2 | `hysteria2://password@host:port?...#name` | Password、Address、Port、SNI、Name |
| tuic | `tuic://uuid:password@host:port?...#name` | UUID、Password、Address、Port、SNI、Name |
| ss | `ss://base64(method:password)@host:port#name` | Method、Password、Address、Port、Name |

**一致性保证**

- `share_link` 与 `content` 使用同一份渲染上下文（Server / Inbound / Endpoints / Client / 生成时间），因此链接里的地址、端口、UUID、密码、SNI 与节点配置完全一致。
- 管理端"模板预览"同时显示 config 与 share_link；`validate` 会校验链接可被解析。
- 入口停用、节点停用、用户失去分类，都会让对应链接从订阅里消失（无需改模板）。
- 失败原因只写日志，不向客户端区分"token 不存在"与"已过期"以外的细节；`invalid_token` 返回 404，其余拒绝返回 403。

**与单节点配置的关系**：`/me/nodes/{client_id}/config` 返回 sing-box 出站 JSON，`format=uri` 时复用同一套分享链接渲染；订阅只是把"该用户全部可见节点 × 入口"的链接拼成一个 base64 文本。

### 5.10 Agent 离线与恢复

```text
离线判定：now - last_seen_at > offline_threshold_sec（默认 180s）→ status=offline
离线期间：
  - 所有变更照常落库，server.sync_state=pending
  - 推送队列按退避重试（30s → 2m → 10m → 30m → 1h，最多 push_max_retry 次）
  - UI 在服务器卡片与用户详情标"配置未下发"
恢复：
  1. Agent 心跳上报整机 applied_hash 与 inbound_tags
  2. 面板对比 desired_hash（有 dirty 时重渲染，否则用缓存）→ 不一致则下发 actions:[{type:"resync"}]
  3. Agent 收到 resync 后调面板预留的拉取接口，或等待面板主动 push（首期走后者）
  4. Agent 补报 pending_report 中的累计计数 → 面板补扣流量
  5. 全部一致后 sync_state=in_sync，清空 last_error
```

**入口机不参与**：入口机没有 Agent，不在离线判定、重试队列与漂移对账范围内；它是否可用由用户实际连接结果反馈，面板不做探测。

### 5.11 分类与节点可见性

**模型**

```text
node_category  1 ── n  inbound
node_category  n ── n  user（经 user_category）
可见节点 = user_category 中 category_id 集合 ∩ inbound.enabled=1 ∩ 至少一个 endpoint.enabled=1
管理员：不查 user_category，可见全部启用节点
```

**典型流程**

```text
1. 管理员建分类（如「共享」「香港」「大流量」），排序决定用户端展示顺序
2. 新建节点时选择分类，默认「共享」
3. 用户详情 → 勾选分类 → 事务内全量替换 user_category：
   - 若用户有 active 分配：
     · 新增分类：为该用户在这些分类的启用节点上补建 client（enabled=1）
     · 移除分类：停用对应 client（enabled=0），不删除（保留流量与审计）
   - 若用户没有 active 分配：只记录授权，不生成 client（避免无套餐也能连接）
   - 收集受影响 server_id → 合并去重 → 异步推送
4. 删除分类：同事务把其下 inbound 的 category_id 改为 1（共享），再删除分类；
   user_category 由外键级联清理
5. 停用分类：只影响"以后不能再选"，已归属节点与已授权用户不受影响
```

**边界**

| 场景 | 行为 |
| --- | --- |
| 新用户注册 | 不写 `user_category`；能登录、能看到套餐，但节点列表为空，订阅返回空列表（200，`link_count=0`） |
| 用户无分类但有套餐 | 允许；分配不报错，用户端提示"请联系管理员开通节点权限" |
| 分类删除 | 节点回落「共享」，用户授权随之消失；若用户仅授权该分类，则节点列表变空 |
| 分类停用 | 已授权用户仍可见该分类下的启用节点；新建节点不能选该分类 |
| 管理员账号 | 不受分类限制，也不会被写入 `user_category` |
| 套餐变更 | 不影响分类与可见性，只改额度/时长 |

### 5.12 入口与"复制节点"

**语义**：`inbound` 是"节点 + 凭据 + 模板"；`inbound_endpoint` 是"用户从哪里连进来"。一个节点可以有多个入口，凭据完全相同，区别只有 host/port。

```text
节点 HK-443-VLESS（uuid=xxx）
  ├── endpoint  hk.example.com:443     is_primary=1
  ├── endpoint  hk2.example.com:443    remark="备用域名"
  └── endpoint  203.0.113.7:8443       remark="中转入口"
订阅输出：3 条链接，uuid 相同，仅地址/端口不同
```

**"复制节点"的操作定义**

```text
POST /admin/inbounds/{id}/endpoints {host, port, remark?}
1. 校验 host 非空、port ∈ 1–65535
2. 校验同一 inbound 下 host:port 未重复（uk_endpoint_host_port）
3. 校验同 host 下该 port 未被其他节点占用（endpoint_conflict_check）
4. 插入 inbound_endpoint；is_primary 仅在首个入口时为 1
5. 不生成新凭据、不重渲染、不推送
6. 返回新入口与即时渲染的分享链接
```

**为什么不复制成新节点**：复制节点若新建 inbound/client，会产生新的 uuid、新的 email_tag、新的流量归属，用户要重新导入且统计被拆成两份；用入口表达"同一节点的另一个入口"更符合实际（同一后端、不同前置）。

**校验边界**

| 校验 | 做 | 不做 |
| --- | --- | --- |
| host 格式 | 非空、长度 ≤ 255、禁止空白与控制字符 | 不要求是 IP，允许域名 |
| port | 整数 1–65535 | 不探测远端端口是否监听 |
| 冲突 | 同 host 下 port 被多个节点使用 → 409 | 不检测入口机 iptables/nginx 配置是否正确 |
| 主入口 | 每个节点至多一个 `is_primary=1` | 不强制必须有主入口（删除时可自动提升一个） |

**分享链接**：按"每个启用入口一条"渲染；入口的 `remark` 参与链接 `#name`（如 `HK-443-VLESS-备用域名`），便于用户区分。

---

## 6. 关键设计取舍与风险

### 6.1 签名与防重放

| 风险 | 设计对策 | 残余风险 |
| --- | --- | --- |
| 密钥泄露 | 每台 server 独立密钥；支持轮换（新旧并存 24h）；密钥加密存储 | 面板或节点被拿下即失守，只能靠轮换与最小暴露面 |
| 请求重放 | 时间戳窗口 300s + nonce TTL 缓存 + method/path/body 全签名 | nonce 缓存重启丢失（窗口内理论可重放，需攻击者同时截获请求） |
| 中间人 | 强制 HTTPS；可选 mTLS / 证书指纹固定 | 自签证书配置错误时容易被"关掉校验"，需在文档中禁止 |
| IP 白名单被绕过 | 白名单只作为第一道门，不作为唯一认证 | 面板出口 IP 变化（家宽/云弹性 IP）会误伤，需支持 CIDR 与"临时放行" |
| 时钟漂移 | 心跳携带本地时间，面板提示时差 | 漂移 > 300s 时直接失败，需要节点 NTP |
| 日志泄露 | 不记录签名、密钥、完整 config；只记 hash 与摘要 | `push_log` 若记录 body 摘要需脱敏 |

**取舍说明**

- 没有引入完整 OAuth/mTLS 体系：个人自用，HMAC + TLS 的复杂度与收益比最合适；mTLS 作为可选增强。
- nonce 用内存 LRU（10k 条 / 10 分钟）而非落库：重启窗口极短，落库会引入写放大；已在文档标注残余风险。
- 签名串包含 `PATH` 但不含 query：query 只用于只读筛选，写操作参数一律在 body；这是为了规范化简单、避免参数顺序歧义。

### 6.2 配置覆盖的安全回滚

| 环节 | 措施 |
| --- | --- |
| 写盘 | 临时文件与目标文件同目录（保证 rename 原子）；写后 `fsync` 文件，rename 后 `fsync` 目录 |
| 校验 | 落盘前 `sing-box check -c tmp`；校验失败绝不触碰线上文件 |
| 备份 | 覆盖前把当前 config 复制为 `config.json.bak-<ts>`，按 N 份轮转 |
| 重载 | `reload_command` 可配（systemctl reload/restart 或自定义脚本），检查退出码 |
| 回滚 | 重载失败 → 恢复 `.bak` → 再次重载 → 仍失败则返回明确错误并由面板告警 |
| 并发 | 面板 per-server 互斥 + Agent 侧单飞（同一时刻只处理一个 push，其余 429） |
| 幂等 | `request_id` 透传；Agent 记录最近 request_id，重复请求直接返回上次结果 |
| 漂移 | 心跳上报 applied_hash；不一致即 resync，避免"面板以为推成功了" |
| 爆炸半径 | 一台机器一份配置，错误只影响该机器；模板改动不自动推送，需管理员显式推送 |

**已知盲区：`sing-box check` 通过 ≠ 服务可用**（证书路径不存在、端口被占、上游 DNS 不可用都可能"语法正确但起不来"）。因此：

1. Agent 在 reload 后可选执行 `health_command`（如 `systemctl is-active sing-box` 或本地探测），失败即回滚。
2. 面板把"重载成功"与"心跳里 sing-box 版本/进程存活"结合判断，长时间无心跳仍标 offline。
3. 保留最近 N 份 `.bak`，管理员可通过 SSH 手工回退（文档给出命令）。

### 6.3 SQLite 并发与备份一致性

**连接与 PRAGMA**

```sql
PRAGMA journal_mode = WAL;        -- 读写不互相阻塞
PRAGMA synchronous = NORMAL;      -- WAL 下兼顾安全与性能
PRAGMA foreign_keys = ON;
PRAGMA busy_timeout = 5000;
PRAGMA temp_store = MEMORY;
```

**并发模型**

- 写连接池 `MaxOpenConns(1)`：所有写事务串行，彻底避免 `SQLITE_BUSY` 抖动；个人自用写入量极低（分钟级）。
- 读连接池单独开（可用 `mode=ro`），允许列表查询与写并发。
- 多步业务一律 `BEGIN IMMEDIATE`，避免"读后升级写"导致的死锁。
- 流量上报按 server 串行（同一台机器的上报天然有序，避免同一 client 并发扣减）。
- 禁止把数据库放在 NFS/SMB 等网络文件系统上（WAL 依赖共享内存与文件锁语义）。

**备份一致性**

| 做法 | 是否采用 | 原因 |
| --- | --- | --- |
| 直接 `cp xnode.db` | 否 | WAL 模式下会丢最近事务，甚至拿到损坏页 |
| `VACUUM INTO snapshot.db` | 是 | 单条语句生成一致快照，不阻塞写入，产物紧凑 |
| SQLite Backup API | 可选 | 需要流式/增量时再用；首期不需要 |
| 先 `wal_checkpoint(TRUNCATE)` 再拷 | 否 | 仍无法保证拷贝期间的一致性 |

- 快照生成后立刻 `integrity_check`，再加密打包；备份记录里存包文件 sha256，便于恢复前校验。
- 备份期间业务照常写入：快照是"某一时刻"的视图，允许略滞后，符合个人自用的 RPO 预期（分钟级）。
- 恢复后必须删除残留的 `-wal/-shm`，否则会与旧库混用。

### 6.4 流量周期重置口径

| 决策点 | 选择 | 理由 / 备选 |
| --- | --- | --- |
| 周期锚点 | 分配时刻起算的滚动周期（`period_start + duration_days`） | 用户随时购买都拿到"完整时长"，不需要等到月初；备选自然月（`reset_policy=calendar`）已预留字段 |
| 到期与周期关系 | 相互独立 | 周期到了只重置流量；到期才禁用。避免"月底买 30 天套餐，流量提前重置"的歧义 |
| 重置动作 | 复制基线 + 清零用量，不删历史 | 历史 `traffic_record` 保留用于趋势；新周期新行 |
| 迟到上报 | 记入当前周期 | 跨周期归属需要拆分时间轴，成本高收益低；宁可少量偏差也可解释 |
| 计数器归零 | 负数视为重置，delta 取本次绝对值 | sing-box 重启、Agent 重装都会归零；不能把负值当"退款" |
| 宽限 | `traffic_grace_bytes`（默认 0） | 避免 1KB 抖动导致刚开通就停用；需要时可配 10–100 MB |
| 不限流量 | `traffic_limit_bytes=0` | 只统计不判定，仍写 record 供展示 |
| 多节点汇总 | 同一分配下所有 client 共用额度 | 符合"一个套餐多节点"的直觉；按 client 明细仍可查 |
| 时区 | 展示与 cron 用 `XN_TZ`，存储一律 UTC | 自然月策略（预留）必须显式定义时区，默认 Asia/Shanghai |

**为什么不直接调 sing-box 的 `reset` 统计**：reset 是全局副作用，会影响其他消费者（如运维面板），且 Agent 重启后基线丢失；面板侧保存基线更可控。

### 6.5 Agent 离线处理

| 场景 | 行为 | 用户/管理员感知 |
| --- | --- | --- |
| 短暂抖动（< 3min） | 状态不变，重试队列继续 | 无感 |
| 超过阈值 | `status=offline`，UI 灰显 + 红点 | 管理员看到"离线"，用户仍可看到套餐（面板数据） |
| 离线期间分配/停用 | 落库成功，`sync_state=pending` | 用户端显示"配置下发中"；管理员看到待同步 |
| 重试耗尽 | `sync_state=failed` | 红色横幅 + "手动同步"按钮 |
| 长期离线后恢复 | 心跳 hash 对账 → resync → 补报流量 | 最多一个上报周期后数据补齐 |
| 密钥错误 | Agent 返回 401，面板标记 failed 并提示"密钥不匹配" | 明确可操作的错误，而不是笼统"推送失败" |

**安全优先级**：停用/删除类变更（吊销）比开通类变更更重要。若某机器长期离线且存在未下发的吊销，管理端必须在仪表盘顶部持续告警，直到恢复；这是"配置最终一致"模型下唯一需要人工介入的场景。

### 6.6 模板整体覆盖的取舍

| 取舍 | 说明 |
| --- | --- |
| 不做字段级 merge | merge 需要理解每种协议的字段语义，且容易产生"半新半旧"的畸形配置；整份模板 + 变量渲染更可预测 |
| 模板即代码 | 模板由管理员维护，等同于"节点配置源码"；提供内置模板、变量提示、预览与 `sing-box check` 降低门槛 |
| 模板变更不自动推送 | 避免一次误改同时影响所有节点；管理员先预览、再对单台验证、最后批量推送 |
| 版本记录 | `template.version` 递增，`push_log.config_hash` 可回溯"当时推的是什么内容"；不存全量历史（个人自用，避免库膨胀） |
| 节点级覆盖 | 同一模板可被多个 inbound 复用，但每个 inbound 的端口/tag/客户端不同，渲染上下文不同，互不影响 |
| 分享链接同源 | `share_link` 与 `content` 用同一份上下文渲染，避免"配置里是 A 地址、链接里是 B 地址"；两者都不自动推送，但订阅是即时渲染，凭据重置后旧链接会立即失效、新链接在推送成功前无法连接——属于可接受的最终一致窗口 |

### 6.7 其他风险与对策

| 风险 | 对策 |
| --- | --- |
| JWT 泄露 | 短 TTL（12h）+ `token_version` 吊销 + 改密即失效；不把敏感信息放 claims |
| 密码爆破 | Argon2id + 登录限流 + 失败日志；不做账户锁定（个人自用，避免自锁） |
| 主密钥丢失 | `XN_MASTER_KEY` 丢失则 Agent 密钥/WebDAV 密码/备份密码无法解密；文档要求离线备份该密钥 |
| 备份密码丢失 | 备份包用备份密码派生密钥加密，丢失即无法恢复；要求与主密钥分开离线保管，且管理端只存密文、不回显 |
| 备份含敏感数据 | 备份包为 AES-256-GCM 加密 + manifest 签名，上传到不可信 WebDAV 也不泄露内容；列表按签名区分完整/篡改/来源未知 |
| 订阅 token 泄露 | 一个用户一个 token，只存 hash；支持管理员重置与用户自助重置；限流 + UA 白名单 + 访问日志（IP 可脱敏） |
| 入口机风险 | 入口机可观测源 IP 与流量元数据，且面板无法校验其转发配置；要求使用自己可控的机器，入口地址变更只需改 endpoint，不用动节点 |
| 分类误配 | 多授权一个分类就会让用户看到该分类全部节点；用户详情提供"可见节点预览"，保存前展示受影响节点数 |
| 订阅链接与节点配置短暂不一致 | 凭据重置/模板修改后，订阅立即返回新链接，但节点要等推送成功才生效；UI 明示"配置下发中"，推送失败时持续告警 |
| 日志含个人信息 | 订阅日志 IP 可脱敏展示；推送日志不落完整 config |
| 单点故障 | 面板单实例；SQLite + 每日加密备份；恢复流程支持 UI 与 CLI 演练 |
| 前端轮询压力 | 列表页 15–30s、详情页 5–10s、页面隐藏暂停；接口支持 ETag/`If-None-Match`（可选优化） |
| 时间回拨 | 所有过期判断用 `now` 与库内时间比较，不依赖自增顺序；周期计算用固定公式而非"加一天" |

### 6.8 关键决策记录（ADR 摘要）

| 编号 | 决策 | 备选 | 结论与理由 |
| --- | --- | --- | --- |
| ADR-01 | 面板推送整份配置，Agent 校验后原子替换 | Agent 拉取 / 字段级 merge | 采用推送：逻辑简单、可即时生效、易做签名与回滚 |
| ADR-02 | 套餐额度快照到 `user_plan` | 直接引用 `plan` | 采用快照：改商品不影响老用户 |
| ADR-03 | 流量用累计计数 + 面板差值 | Agent 上报增量 | 采用累计：天然抗丢包/重复，Agent 无状态 |
| ADR-04 | 周期用滚动 N 天 | 自然月 | 采用滚动：随时开通都完整；自然月字段预留 |
| ADR-05 | 停用/过期立即改库并异步推送 | 等推送成功再改库 | 采用先改库：面板是真相源，节点最终一致 |
| ADR-06 | 订阅首期输出 base64 分享链接列表 | 首期不做 / 输出完整客户端配置 / Clash 格式 | 采用 base64 列表：实现最轻、兼容各类 URI 导入器，且与分享链接模板共用一套渲染 |
| ADR-07 | SQLite 单写连接 | 多写连接 + 重试 | 采用单写：写入量低，换取确定性 |
| ADR-08 | 机器认证用 HMAC + nonce | mTLS | 采用 HMAC：部署简单；mTLS 作为可选增强 |
| ADR-09 | 模板整份覆盖 + check 校验 | 结构化字段编辑 | 采用整份：兼容任意 sing-box 版本与新协议 |
| ADR-10 | 无 WebSocket，前端轮询 | SSE/WS | 采用轮询：个人自用规模，无需长连接 |
| ADR-11 | 节点可见性用分类，套餐只保留额度与时长 | 套餐绑定节点 / 逐用户逐节点授权 | 采用分类：授权与节点解耦，新增节点自动对已有分类生效，维护成本最低 |
| ADR-12 | 中转只在面板记录入口，不转发、不渲染链路 | 面板渲染 relay outbound / 部署链路 Agent | 采用只记录：面板不碰流量，故障域最小；入口机由部署者自行运维，避免复杂拓扑与循环检测 |
| ADR-13 | 备份 AES-256-GCM + 派生密钥签名，恢复走本地快照与二次确认 | 明文 zip / 仅依赖 WebDAV 权限 | 采用加密+签名：远端不可信也能保证机密性与完整性；恢复可校验、可回滚 |

---

## 7. UI 方案

### 7.1 设计原则

1. **状态优先**：任何"机器/节点/套餐"的异常（离线、待同步、超额、即将到期）必须在一级列表可见，不藏在详情页。
2. **危险操作可回退**：删除、取消、重置凭据、手动推送全部二次确认，并展示影响范围（受影响节点数、用户数）。
3. **数字要能读**：流量、端口、时间统一等宽字体 + 右对齐；单位固定在表头，不在每行重复。
4. **减少层级**：管理员高频路径不超过两层（列表 → 详情抽屉/页）；能用抽屉不用新页面。
5. **两个视图彻底分开**：`/admin` 与 `/portal` 独立构建、独立路由，用户端不加载任何管理组件与接口。

### 7.2 视觉方向 A：暗色「工程控制台」

**定位**：面向自己长期使用的运维后台，信息密度高、长时间看不累，接近 Grafana / Vercel 控制台的观感。

**配色**

| Token | 色值 | 用途 |
| --- | --- | --- |
| `--bg` | `#0B0F14` | 页面底色 |
| `--surface` | `#111821` | 卡片、表格容器 |
| `--surface-hover` | `#1A2330` | 行悬浮、下拉项 |
| `--border` | `#243142` | 1px 分隔线、输入框描边 |
| `--text-1` | `#E6EDF3` | 主文本 |
| `--text-2` | `#9AA7B4` | 次要文本、表头 |
| `--text-3` | `#6B7A8C` | 占位、辅助说明 |
| `--accent` | `#22D3EE` | 主按钮、选中态、链接 |
| `--accent-soft` | `rgba(34,211,238,0.12)` | 选中行、标签底 |
| `--success` | `#34D399` | 在线、推送成功 |
| `--warning` | `#FBBF24` | 待同步、即将到期 |
| `--danger` | `#F87171` | 离线、失败、超额 |
| `--info` | `#60A5FA` | 中性提示 |
| `--code-bg` | `#0D1117` | 配置预览、JSON 代码块 |

**字号层级**

| 层级 | 字号/行高 | 字重 | 用途 |
| --- | --- | --- | --- |
| Display | 28/36 | 600 | 仪表盘关键数字 |
| H1 | 20/28 | 600 | 页面标题 |
| H2 | 16/24 | 500 | 卡片标题、区块标题 |
| Body | 14/22 | 400 | 正文、表单 |
| Table | 13/20 | 400 | 表格单元格（密集） |
| Caption | 12/18 | 400 | 辅助说明、时间戳 |
| Mono | 13/20 | 400 | 数字、端口、hash、配置 |

**布局与质感**

- 左侧栏 236px（可折叠 64px），背景 `--surface`，当前项左侧 2px 青色指示条。
- 顶栏 56px：面包屑 + 全局搜索（服务器/用户）+ 环境标识 + 用户菜单。
- 内容区 padding 24px，最大宽度 1440px；卡片间距 16px。
- 圆角 8px（卡片）/ 6px（输入、按钮）；**不用大阴影**，靠 1px 描边区分层级。
- 状态统一用「圆点 + 文字」：`● 在线` / `● 待同步` / `● 离线`，不只靠颜色。
- 表格行高 40px，斑马纹关闭，悬浮高亮；操作列固定右侧，图标 + tooltip。
- 组件：按钮 32/34 高，文字按钮为主；标签 1px 描边 + 12px 字号；编辑用右侧抽屉（520px），少用居中弹窗。

### 7.3 视觉方向 B：浅色「轻 SaaS」

**定位**：更亲和、适合给普通用户看，也适合白天办公环境；管理员端同样可用，观感接近 Linear / Stripe Dashboard。

**配色**

| Token | 色值 | 用途 |
| --- | --- | --- |
| `--bg` | `#F5F7FA` | 页面底色 |
| `--surface` | `#FFFFFF` | 卡片、弹窗 |
| `--surface-2` | `#F9FAFB` | 表头、只读区域 |
| `--border` | `#E6EAF0` | 分隔线、卡片描边 |
| `--text-1` | `#0F172A` | 主文本 |
| `--text-2` | `#5B6B7C` | 次要文本 |
| `--text-3` | `#94A3B8` | 占位、辅助 |
| `--accent` | `#4F46E5` | 主按钮、链接、选中 |
| `--accent-soft` | `#EEF2FF` | 选中底、标签底 |
| `--success` | `#16A34A` | 正常 |
| `--warning` | `#D97706` | 提醒 |
| `--danger` | `#DC2626` | 错误、危险操作 |
| `--shadow-sm` | `0 1px 2px rgba(16,24,40,.06)` | 卡片 |
| `--shadow-md` | `0 8px 24px rgba(16,24,40,.08)` | 弹窗、抽屉 |

**字号层级**

| 层级 | 字号/行高 | 字重 | 用途 |
| --- | --- | --- | --- |
| Display | 30/38 | 700 | 用户端流量数字 |
| H1 | 22/30 | 600 | 页面标题 |
| H2 | 16/24 | 600 | 卡片标题 |
| Body | 14/23 | 400 | 正文 |
| Table | 14/22 | 400 | 表格（宽松） |
| Caption | 12/18 | 400 | 辅助 |
| Number | 14/22 | 500，`font-variant-numeric: tabular-nums` | 流量、金额、端口 |

**布局与质感**

- 左侧栏 240px 白底，选中项为淡靛底 + 圆角 8px 高亮块；顶栏 56px 白底 + 底部分割线。
- 内容区 padding 32px，卡片圆角 12px，轻阴影；分区用"标题 + 说明 + 卡片组"。
- 表格行高 48px，表头 `--surface-2`；操作按钮默认文字按钮，悬停出现底色。
- 组件：按钮 36 高、圆角 10，主按钮实心靛色；卡片分组 + 细分割线；弹窗居中 520px，危险操作用红色描边按钮。
- 空态插画 + 一句行动指引（如"还没有服务器，先添加一台"）。

### 7.4 两套方向对比与使用建议

| 维度 | A 暗色控制台 | B 浅色轻 SaaS |
| --- | --- | --- |
| 信息密度 | 高（适合大量节点/日志） | 中（适合套餐/节点卡片） |
| 长时间使用 | 友好 | 白天办公友好 |
| 品牌感 | 工程、极客 | 清爽、可信 |
| 实现成本 | 中（需处理暗色图表与代码块对比度） | 低（NaiveUI 默认亮色易改） |
| 建议落点 | **管理员端默认** | **用户端默认**，管理员端提供主题切换 |

NaiveUI 通过 `n-config-provider :theme` + `themeOverrides` 实现：两套 token 映射到 `common.primaryColor`、`common.borderRadius`、`DataTable`、`Card`、`Button`、`Input` 等；图表用 ECharts 自定义色板，避免默认高饱和色破坏整体。

### 7.5 布局与响应式

| 断点 | 布局 |
| --- | --- |
| ≥ 1440 | 侧栏展开 236/240，内容最大 1440 居中 |
| 1024–1439 | 侧栏展开，内容自适应，表格允许横向滚动 |
| 768–1023 | 侧栏折叠为图标，操作列收入"更多" |
| < 768 | 仅用户端完整适配：底部 Tab（概览/节点/流量/订阅/我的）；管理员端提示"建议桌面使用"，表格改为卡片列表 |

### 7.6 管理员端页面清单

| 页面 | 路径 | 核心内容 | 主要交互 |
| --- | --- | --- | --- |
| 登录 | `/admin/login` | 账号密码、错误提示 | 回车提交、限流提示 |
| 初始化 | `/admin/setup` | 创建首个超管 | 仅未初始化可访问 |
| 仪表盘 | `/admin` | 机器在线/离线/待同步、今日流量、7 天到期、近 24h 推送失败、快捷入口 | 卡片点击跳转、失败项一键重试 |
| 服务器列表 | `/admin/servers` | 卡片或表格：状态点、同步徽标、节点数、最近心跳、地区 | 新建、测试连通、同步全部、进入详情 |
| 服务器详情 | `/admin/servers/:id` | 概览、节点列表、推送历史、密钥轮换、编辑/删除 | 标签页切换、密钥一次性展示+复制、危险区二次确认 |
| 模板列表 | `/admin/templates` | 名称、协议、版本、引用节点数、启用状态 | 新建、复制、预览、删除（被引用禁用） |
| 模板编辑 | `/admin/templates/:id` | 左：代码编辑器（content + share_link 两个 Tab）；右：变量清单 + 样例上下文 + 配置/链接双预览 | 保存、校验、另存为、插入变量、对比空白上下文 |
| 节点分类 | `/admin/categories` | 名称、排序、节点数、授权用户数、启用状态 | 新建/编辑抽屉、拖动排序、删除时提示"节点将回落到共享" |
| 节点列表 | `/admin/inbounds` | 跨机器：机器、分类、协议、端口、tag、入口数、凭据数、最近推送 | 筛选、启停、推送、批量同步 |
| 创建节点 | `/admin/inbounds/new` | 五步向导：选机器 → 选模板 → 分类/端口/tag → 入口 → 预览确认 | 实时端口冲突校验、入口可增删、创建后可选立即推送 |
| 节点详情 | `/admin/inbounds/:id` | 基本信息、凭据表格、入口列表、渲染配置、推送历史 | 增删凭据、重置凭据、增删入口（复制节点）、下载配置、立即推送、启停 |
| 套餐 | `/admin/plans` | 名称、流量、时长、分配人数、启用 | 新建/编辑抽屉、停用、复制 |
| 用户列表 | `/admin/users` | 用户名、角色、状态、分类、当前套餐、已用/总量、到期 | 搜索、筛选"无套餐/无分类/将到期"、新建用户 |
| 用户详情 | `/admin/users/:id` | 资料、分类授权、当前分配、凭据、订阅链接、流量趋势、订阅记录 | 调整分类、分配/续费/改套餐/重置流量/取消、重置密码、重置订阅、禁用 |
| 推送日志 | `/admin/push-logs` | 时间、机器、节点、结果、耗时、错误摘要 | 筛选、详情抽屉、重试 |
| 备份与 WebDAV | `/admin/backups` | Tab1 备份记录（完整/篡改/来源未知/缺失）；Tab2 WebDAV 配置；Tab3 远端文件 | 测试连接后保存、立即备份、校验、恢复（二次确认）、删除、手动删远端 |
| 订阅访问 | `/admin/subscription-logs` | 用户、结果、IP、UA、链接数、时间 | 按失败原因筛选、跳转用户详情 |
| 系统设置 | `/admin/settings` | 七个分组：站点 / 认证与安全 / 用户与套餐 / 节点与推送 / 备份 / 订阅 / 日志清理 | 分组表单、逐项校验、保存后提示"下一轮生效"；订阅域名即时生效 |

### 7.7 用户端页面清单

| 页面 | 路径 | 核心内容 | 主要交互 |
| --- | --- | --- | --- |
| 登录/注册 | `/portal/login` | 登录、注册（受开关控制） | 切换登录/注册、错误提示 |
| 概览 | `/portal` | 套餐卡（名称、状态、到期倒计时）、流量环形图、订阅入口、最近节点 | 点击卡片进入节点、复制订阅链接、超额/到期提示条 |
| 我的节点 | `/portal/nodes` | 按分类分组的节点卡片：机器名/地区、协议、入口列表（地址:端口）、TLS 标识、状态 | 按入口复制链接/二维码、复制配置、下载 JSON、查看完整配置抽屉；无分类时显示"请联系管理员开通" |
| 使用记录 | `/portal/traffic` | 近 7/30 天流量柱状图、按节点明细 | 切换区间、导出 CSV（可选） |
| 订阅 | `/portal/subscription` | 订阅链接、二维码、链接条数、最近访问 | 复制链接、重置链接（确认后旧链接立即失效）、查看访问记录 |
| 账户设置 | `/portal/settings` | 用户名、邮箱、修改密码 | 改密后强制重新登录 |

### 7.8 关键交互细节

**创建节点向导**

```text
Step 1 选择机器：卡片列表，离线机器置灰并标注原因
Step 2 选择模板：按协议分组，展示"内置/自定义"、content 与 share_link 是否齐全
Step 3 填写：分类（默认共享）、tag（自动生成建议值）、监听地址、端口、TLS 模式；端口冲突实时提示
Step 4 入口：默认带一条主入口（server.public_ip + 监听端口），可增删；host/port 冲突实时提示
Step 5 预览：只读代码块展示渲染结果 + 各入口分享链接（示例 client 脱敏），勾选"创建后立即推送"
```

**模板编辑器**

- 编辑器（CodeMirror 6 / Monaco）支持 JSON 高亮；变量以 `{{ .Xxx }}` 形式高亮，右侧点击可插入。
- 右侧固定"变量说明 + 示例值 + 渲染结果"，渲染失败直接显示模板语法错误行号。
- 保存时只做模板语法解析；"校验配置"按钮才调用某台机器的 Agent 执行 `sing-box check`。
- 页面顶部提示"模板修改不会自动下发，需在节点页手动推送"。

**分配套餐弹窗**

- 选择套餐 → 展示额度/时长；只读展示该用户已授权分类与"将创建凭据的节点数"。
- 若用户无分类：弹窗内直接提供"去授权分类"入口，并提示"无分类时分配成功但不会生成任何凭据"。
- 底部实时计算：到期时间、周期起止、预计生成凭据数。
- 提交按钮带幂等键，防止重复点击产生两条分配（数据库部分唯一索引兜底）。

**用户分类授权**

- 用户详情 → 分类多选 → 底部展示"新增可见节点 N 个 / 移除 M 个"；用户无套餐时提示"保存后仅记录授权，分配套餐时才生成凭据"。
- 保存前二次确认：列出将被停用的节点（移除分类）与将被补建凭据的节点（新增分类）。
- 保存后提示"受影响机器将在 5 秒内合并推送"，并提供跳转到同步状态。

**入口管理（复制节点）**

- 节点详情 → 入口 Tab → "新增入口"即复制节点；表单只有 host、port、备注、是否主入口。
- 保存后立即显示该入口的分享链接；提示"入口不触发节点重载，请确保入口机已配置转发"。

**推送状态反馈**

```text
点击"推送" → 按钮进入 loading → 每 1s 轮询 push-status
成功：toast「已下发，耗时 1.2s」+ 行内状态变绿
失败：抽屉展示 stage（check/apply/reload）+ Agent 原始输出 + 重试按钮
```

**用户端节点卡**

- 协议 chip（VLESS / VMess / Hysteria2…）+ 分类标签 + TLS 小锁。
- 多入口折叠展示：默认显示主入口，展开后每个入口一行（地址:端口 + 备注 + 复制/二维码）。
- "复制配置"复制完整 sing-box 出站 JSON；"复制链接"复制当前入口的分享 URI。
- 套餐过期/超额时，卡片整体降饱和 + 顶部提示"套餐已过期，节点不可用"；无分类时提示"请联系管理员开通节点权限"。

**备份恢复确认**

```text
点击"恢复" → 抽屉展示：备份时间、大小、verify_status、将覆盖的表行数
输入 RESTORE + 备份密码 → 勾选"我已了解将重启面板" → 提交
进度：本地快照 → 解密校验 → 重启 → 自检；任一步失败自动回滚并展示原因
```

### 7.9 轮询与实时性策略

| 页面/组件 | 间隔 | 说明 |
| --- | --- | --- |
| 仪表盘 | 15s | 汇总指标 |
| 服务器列表 | 10s | 在线状态与待同步 |
| 服务器详情 | 5s | 推送进行中 1s |
| 节点详情 | 10s | 凭据与推送状态 |
| 推送日志（展开） | 3s | 仅当有 `running/pending` 记录时 |
| 备份进行中 | 3s | 完成后停止 |
| 用户端概览 | 30s | 流量变化不频繁 |
| 其他列表 | 不轮询 | 手动刷新/操作后刷新 |

- 页面 `visibilitychange` 隐藏时暂停轮询，恢复时立即拉一次。
- 所有请求带 `X-Request-Id`，失败 toast 提供"重试"。

### 7.10 组件与状态规范

| 场景 | 规范 |
| --- | --- |
| 加载 | 首屏骨架屏；表格用 3–5 行占位；按钮 loading 不改变宽度 |
| 空态 | 一句说明 + 一个主行动按钮；区分"没有数据"与"筛选无结果" |
| 错误 | 行内错误优先（表单）；全局错误用顶部条；不吞异常 |
| 危险确认 | 展示影响对象数量 + 输入名称确认（删除服务器/恢复备份） |
| 代码块 | 等宽字体、行号、复制按钮、超长折叠；只读，不允许在预览里编辑 |
| 备份校验 | 完整（绿）/ 篡改（红）/ 来源未知（灰）/ 缺失（黄）；点击可重新校验并 toast 结果 |
| 表格 | 服务端分页、列可配置（后续）、操作列固定 |
| 可访问性 | 对比度 ≥ 4.5:1，状态不只靠颜色，键盘可完成主要操作 |

---

## 8. 非功能性设计

### 8.1 安全基线

| 项 | 要求 |
| --- | --- |
| 密码 | Argon2id（memory 64MB、iterations 3、parallelism 2），禁止明文/弱哈希 |
| JWT | HS256，secret ≥ 32 字节且来自环境变量；claims 只放 `sub/role/jti/exp/token_version` |
| 会话吊销 | 改密、禁用、管理员重置密码 → `token_version+1`；校验时比对 |
| 传输 | 面板与 Agent 全部 HTTPS；禁止在生产关闭证书校验 |
| 密钥存储 | Agent 密钥、WebDAV 密码、备份密码用 AES-GCM（`XN_MASTER_KEY`）加密后入库；任何接口不回显密文或掩码明文；密钥不写日志 |
| 备份安全 | 备份包 AES-256-GCM 加密，密钥由备份密码 Argon2id 派生；manifest 用同一派生密钥 HMAC-SHA256 签名；列表区分完整/篡改/来源未知/缺失 |
| WebDAV 出站 | 仅允许 http/https；内网/回环地址需显式 `allow_private_network=1`；保存前必须连通性测试，降低 SSRF 风险 |
| 输入 | 请求体上限（默认 2MB，Agent 推送 8MB）；所有 SQL 参数化；模板与 share_link 只由管理员写入 |
| 限流 | 登录/注册/订阅/Agent 上报/推送分维度限流，见 §4.1 |
| 响应头 | `X-Content-Type-Options: nosniff`、`Referrer-Policy`、CSP（仅允许自身资源） |
| 前端 | 不使用 `v-html` 渲染用户输入；路由守卫按角色隔离 |

### 8.2 性能与容量目标

| 指标 | 目标 |
| --- | --- |
| 列表接口 P95 | < 150ms（本地 SQLite，1 万行以内） |
| 渲染 500 个 client 的单机配置 | < 50ms |
| 渲染 1,000 条分享链接 | < 30ms（纯模板 + 字符串拼接） |
| 单次推送端到端（局域网） | < 3s（含 check + reload） |
| 单次流量上报处理（1,000 条 counter） | < 200ms |
| 面板常驻内存 | < 150MB（不含 OS 缓存） |
| 前端首屏（gzip） | < 1.5s（内网） |
| 并发 | 10 个管理员同时操作无压力（单写队列） |

### 8.3 可用性与恢复

| 项 | 目标 |
| --- | --- |
| 面板故障 | 单实例；Docker `restart: unless-stopped`；重启后自动迁移与恢复调度 |
| RPO | ≤ 24h（每日自动加密备份）；手动备份可做到分钟级 |
| RTO | ≤ 30 分钟（UI 或 CLI 恢复 + 校验 + 重启） |
| 恢复 | 恢复前强制本地快照；解密/签名校验失败不改动文件；重启后自检失败自动回滚 |
| Agent 故障 | 不影响已运行的 sing-box；面板标记离线；恢复后自动对账 |
| 数据损坏 | 每日 `integrity_check`（备份时）；保留最近 N 份可回退 |
| 升级 | 迁移只前进；发布前备份；Agent 与面板协议带版本号，向后兼容一个版本 |

### 8.4 可观测性

- **结构化日志**：JSON 行，字段固定 `ts/level/request_id/user_id/server_id/action/duration_ms/error`；不记录密码、密钥、完整配置。
- **请求日志**：API 层统一中间件记录 method、path、status、耗时；慢请求（> 500ms）单独 warn。
- **业务日志**：推送、备份、过期、超额、密钥轮换必须有一条可检索日志。
- **指标（可选）**：`/metrics` 暴露推送成功/失败计数、推送耗时直方图、上报延迟、定时任务耗时、在线机器数。
- **告警**：首期不做外发通知；仪表盘顶部展示"离线机器 / 推送失败 / 备份失败或校验异常 / 即将到期"四类待办。

### 8.5 环境变量

| 变量 | 必填 | 默认 | 说明 |
| --- | --- | --- | --- |
| `XN_LISTEN` | 否 | `:8080` | 监听地址 |
| `XN_DATA_DIR` | 否 | `/data` | 数据库、临时文件目录 |
| `XN_PUBLIC_URL` | 是 | — | 对外访问地址兜底；设置页 `site_public_url` / `subscription_domain` 优先 |
| `XN_JWT_SECRET` | 是 | — | JWT 签名密钥（≥ 32 字节） |
| `XN_MASTER_KEY` | 是 | — | 32 字节 base64，用于 AES-GCM 加密 Agent 密钥、WebDAV 密码与备份密码 |
| `XN_TZ` | 否 | `Asia/Shanghai` | 展示与 cron 时区 |
| `XN_LOG_LEVEL` | 否 | `info` | `debug/info/warn/error` |
| `XN_TRUSTED_PROXIES` | 否 | 空 | 反代 CIDR，用于取真实 IP |
| `XN_MAX_BODY_MB` | 否 | `2` | 请求体上限 |

### 8.6 兼容性与依赖

| 项 | 要求 |
| --- | --- |
| Go | 1.22+；SQLite 驱动用纯 Go 实现（`modernc.org/sqlite`），便于 distroless 静态镜像 |
| SQLite | ≥ 3.27（`VACUUM INTO`）；WAL 模式 |
| sing-box | ≥ 1.11；使用新 schema；需启用 `experimental.v2ray_api.stats` 才能按用户统计 |
| 协议 | VLESS、VMess、Trojan、Hysteria2、TUIC v5、Shadowsocks 2022、AnyTLS；内置模板成对提供 content 与 share_link |
| 前端 | Vue 3.4+、NaiveUI 2.40+、Vite 5+、Pinia；TypeScript 严格模式 |
| 浏览器 | Chrome/Edge/Safari/Firefox 最近两个大版本；不支持 IE |
| 部署 | Docker 20.10+；节点 systemd（Linux）；不支持 Windows 节点 |

---

## 9. 阶段拆分与验收

> 仅列交付物与验收标准，不设时间估算。

| 阶段 | 交付物 | 验收标准 |
| --- | --- | --- |
| M0 设计评审 | 本文档 | 架构、表结构、接口、流程、UI 五部分评审通过；争议点记录 ADR |
| M1 骨架与认证 | 面板二进制、迁移、登录/初始化、前端壳、`/meta` | 可初始化超管、登录、角色隔离；`/readyz` 正常；单测覆盖认证 |
| M2 服务器与配置闭环 | 服务器/模板（content + share_link）/节点/入口/分类/凭据 CRUD、内置协议模板、渲染、Agent、推送与日志 | 真机验证：创建节点 → 推送 → sing-box 加载成功；改配置可回滚；新增入口不触发推送；失败有日志 |
| M3 套餐与用户端 | 套餐、分配、分类授权、续费、用户端概览/节点配置 | 分配后用户可拿到配置并连接；调整分类能增删凭据且不影响额度；无 active 分配时正确拒绝 |
| M4 流量与定时任务 | 上报、差值扣减、周期重置、过期禁用、重试队列 | 模拟上报可精确扣减；重启计数器归零不误扣；过期自动停用并推送 |
| M5 备份与运维 | WebDAV 加密备份、完整性校验、恢复、清理、日志页、七组设置页 | 备份可上传/校验/恢复演练；篡改能被识别；恢复前有本地快照；设置修改无需重启 |
| M6 订阅 | `/sub/{token}` base64 分享链接列表、token 生成与重置、UA 限制、订阅日志、用户端订阅页 | 链接与节点配置一致；过期/超额/停用/开关关闭正确返回 403；重置后旧链接立即 404；支持 vless/vmess/trojan/hysteria2/tuic/ss |

---

## 附录 A：模板变量与示例

### A.1 渲染上下文

| 变量 | 类型 | 说明 |
| --- | --- | --- |
| `.Server.ID` | int | 机器 ID |
| `.Server.Name` | string | 机器名 |
| `.Server.PublicIP` | string | 机器对外地址（IP/域名），仅用于面板展示与默认入口 |
| `.Server.Region` | string | 地区标识，可为空 |
| `.Inbound.ID` | int | 节点 ID |
| `.Inbound.Name` | string | 节点名 |
| `.Inbound.Tag` | string | sing-box inbound tag |
| `.Inbound.Protocol` | string | `vless/vmess/trojan/hysteria2/tuic/anytls/shadowsocks/...` |
| `.Inbound.Listen` | string | sing-box 监听地址 |
| `.Inbound.ListenPort` | int | sing-box 监听端口 |
| `.Inbound.TLSMode` | string | `none/tls/reality` |
| `.Inbound.Category` | string | 分类名 |
| `.Inbound.Params` | map | `params_json` 原样：`public_key`、`short_id`、`path`、`service_name`、`method`、`private_key` 等 |
| `.Inbound.SNI` | string | 快捷方式，等价 `Params.sni` |
| `.Inbound.PublicKey` | string | 等价 `Params.public_key`（REALITY 公钥，可外发） |
| `.Inbound.ShortID` | string | 等价 `Params.short_id` |
| `.Inbound.Path` | string | 等价 `Params.path`（WS/gRPC/HTTP 路径或 service_name） |
| `.Endpoints` | array | 该节点全部启用入口：`.ID/.Host/.Port/.Remark/.IsPrimary/.LinkName` |
| `.Endpoint` | object | 单入口渲染时的当前入口（与服务端模板无关，仅分享链接/用户配置使用） |
| `.Clients` | array | 有效凭据：`.ID/.UserID/.Email/.UUID/.Password/.Flow` |
| `.Client` | object | 单条凭据（`client_content` / `share_link` 使用） |
| `.Stats.Listen` | string | 统计接口监听地址（默认 `127.0.0.1:10085`） |
| `.GeneratedAt` | string | RFC3339 UTC |
| `.PanelVersion` | string | 面板版本 |

可用函数：`default`、`json`（安全转义为 JSON 字符串）、`join`、`upper`、`lower`、`urlquery`、`b64`（标准 base64）。模板输出约束：

- `content`：**单个合法 JSON 对象**（服务端整份配置）。
- `client_content`：单个出站 JSON 对象；为空时按协议生成最小出站。
- `share_link`：**单条 URI**，不含换行；必须能被 URI 解析器识别。
- `params_json` 中若含 REALITY 私钥等敏感字段，`GET /admin/inbounds/{id}` 默认脱敏为 `******`；`share_link` 模板禁止引用 `private_key`（保存时静态扫描提示）。

渲染 `client_content` / `share_link` 时使用单条上下文：额外提供 `.Client`，`.Clients` 为只含该条的单元素数组；按入口渲染时额外提供 `.Endpoint`，`.Endpoints` 仍为全部启用入口。

### A.2 服务端模板示例（节选，VLESS + REALITY）

```gotemplate
{
  "log": { "level": "info", "timestamp": true },
  "inbounds": [
    {
      "type": "vless",
      "tag": "{{ .Inbound.Tag }}",
      "listen": "{{ .Inbound.Listen }}",
      "listen_port": {{ .Inbound.ListenPort }},
      "users": [
        {{- range $i, $c := .Clients }}
        {{- if $i }},{{ end }}
        { "name": "{{ $c.Email }}", "uuid": "{{ $c.UUID }}", "flow": "{{ $c.Flow }}" }
        {{- end }}
      ],
      "tls": {
        "enabled": true,
        "server_name": "{{ .Inbound.SNI }}",
        "reality": {
          "enabled": true,
          "handshake": { "server": "{{ .Inbound.SNI }}", "server_port": 443 },
          "private_key": "{{ .Inbound.Params.private_key }}",
          "short_id": ["{{ .Inbound.ShortID }}"]
        }
      }
    }
  ],
  "outbounds": [{ "type": "direct", "tag": "direct" }],
  "experimental": {
    "v2ray_api": {
      "listen": "{{ .Stats.Listen }}",
      "stats": {
        "enabled": true,
        "users": [{{ range $i, $c := .Clients }}{{ if $i }},{{ end }}"{{ $c.Email }}"{{ end }}]
      }
    }
  }
}
```

> 注意：真实模板里 `users` 为空时应渲染为 `[]`；不同协议字段不同（trojan/hysteria2 用 `password`，tuic 用 `uuid` + `password`，ss2022 用 `method` + `password`）。内置模板分别提供，避免管理员从零写。

### A.3 用户侧模板示例（`client_content`，节选）

```gotemplate
{
  "type": "vless",
  "tag": "{{ .Inbound.Tag }}",
  "server": "{{ .Endpoint.Host }}",
  "server_port": {{ .Endpoint.Port }},
  "uuid": "{{ .Client.UUID }}",
  "flow": "{{ .Client.Flow }}",
  "tls": {
    "enabled": true,
    "server_name": "{{ .Inbound.SNI }}",
    "reality": {
      "enabled": true,
      "public_key": "{{ .Inbound.PublicKey }}",
      "short_id": "{{ .Inbound.ShortID }}"
    }
  }
}
```

`client_content` 为空时，面板按协议用最小字段集生成基础出站（仅保证连通，不含高级参数）。

### A.4 分享链接模板示例（`share_link`）

```gotemplate
vless://{{ .Client.UUID }}@{{ .Endpoint.Host }}:{{ .Endpoint.Port }}?encryption=none&security=reality&sni={{ urlquery .Inbound.SNI }}&pbk={{ .Inbound.PublicKey }}&sid={{ .Inbound.ShortID }}&flow={{ .Client.Flow }}&type=tcp#{{ urlquery .Endpoint.LinkName }}
```

```gotemplate
hysteria2://{{ .Client.Password }}@{{ .Endpoint.Host }}:{{ .Endpoint.Port }}/?sni={{ urlquery .Inbound.SNI }}#{{ urlquery .Endpoint.LinkName }}
```

- `Endpoint.LinkName` = 节点名 + 入口备注（若有），用于客户端展示区分。
- vmess 需要 base64 JSON，可用内置函数 `b64` 包裹；tuic/ss 同理，内置模板已处理编码。
- 链接模板与服务端模板必须引用同一个 `params_json` 值（公钥、SNI、short_id、path 等），这是"链接与配置一致"的实现基础。
- 保存模板时会静态检查：`share_link` 引用了 `private_key` 直接拒绝；渲染结果不是合法 URI 时给出 warning（不阻断保存，但订阅会跳过该条）。

### A.5 内置协议模板

sing-box 版本基线 **1.11+**，全部使用新 schema（`inbounds[].users`、`tls.reality`、`experimental.v2ray_api`）。

| 模板名 | 协议 | 服务端要点 | 分享链接 |
| --- | --- | --- | --- |
| `vless-reality-vision` | VLESS + REALITY | `flow=xtls-rprx-vision`、`tls.reality`、握手回落 | `vless://` + `pbk/sid/flow` |
| `vless-ws-tls` | VLESS + WS + TLS | `transport.type=ws`、`path`、`tls` | `vless://` + `type=ws&path=` |
| `vless-grpc-tls` | VLESS + gRPC + TLS | `transport.type=grpc`、`service_name`、`tls` | `vless://` + `type=grpc&serviceName=` |
| `vmess-ws-tls` | VMess + WS + TLS | `alter_id`、`transport.type=ws`、`tls` | `vmess://base64(json)` |
| `trojan-tls` | Trojan + TLS | `users[].password`、`tls` | `trojan://password@host:port` |
| `hysteria2` | Hysteria2 | `users[].password`、`tls`、可选 `obfs` | `hysteria2://password@host:port` |
| `tuic-v5` | TUIC v5 | `users[].uuid/password`、`congestion_control`、`tls` | `tuic://uuid:password@host:port` |
| `shadowsocks-2022` | Shadowsocks 2022 | `method`（如 `2022-blake3-aes-128-gcm`）、`users[].password` | `ss://base64(method:password)@host:port` |
| `anytls` | AnyTLS | `users[].password`、`tls` | `anytls://password@host:port` |

- 每个内置模板都带配对的 `share_link`，可直接用于订阅；管理员复制后可改。
- 新协议/新字段优先通过"新增内置模板"支持，不改渲染器。

## 附录 B：签名算法伪代码

```text
// 发送方
func Sign(secret []byte, method, path string, ts int64, nonce string, body []byte) string {
    bodyHash := hex(sha256(body))
    canonical := method + "\n" + path + "\n" + itoa(ts) + "\n" + nonce + "\n" + bodyHash
    return hex(hmacSHA256(secret, canonical))
}

// 接收方
func Verify(secret []byte, r *Request) error {
    if abs(now - r.Timestamp) > 300 { return ErrExpired }
    if nonceCache.Seen(r.Nonce) { return ErrReplay }
    expect := Sign(secret, r.Method, r.URL.Path, r.Timestamp, r.Nonce, r.RawBody)
    if !hmac.Equal(expect, r.Signature) { return ErrBadSignature }
    nonceCache.Put(r.Nonce, now+600)
    return nil
}
```

实现注意：

- `RawBody` 必须是读取后的原始字节，签名校验前不要反序列化再序列化。
- 比较用常量时间；`nonce` 用 16 字节随机数，不用自增或时间戳。
- 面板侧校验 Agent 回调时，`secret` 来自 `server.agent_secret_enc` 解密；Agent 侧校验推送时，`secret` 来自本地配置。
- 失败一律返回 401 且不透露具体原因（只记本地日志），避免被探测。

## 附录 C：Agent 配置与 sing-box 统计

### C.1 `agent.config.json`

```json
{
  "listen": "0.0.0.0:2093",
  "panel_url": "https://panel.example.com",
  "panel_allow_cidrs": ["203.0.113.10/32"],
  "token": "<与面板一致的共享密钥>",
  "token_previous": "",
  "config_path": "/etc/sing-box/config.json",
  "check_command": "sing-box check -c {file}",
  "reload_command": "systemctl reload sing-box",
  "health_command": "systemctl is-active --quiet sing-box",
  "backup_keep": 3,
  "state_path": "/var/lib/xnode-agent/state.json",
  "stats": {
    "v2ray_api": "127.0.0.1:10085",
    "clash_api": "http://127.0.0.1:9090",
    "prefer": "v2ray"
  },
  "report_interval_sec": 60,
  "heartbeat_interval_sec": 30,
  "request_timeout_sec": 20,
  "max_body_mb": 8,
  "rate_limit": { "rps": 5, "burst": 10 }
}
```

### C.2 systemd 单元（摘要）

```ini
[Unit]
Description=X-Node Agent
After=network-online.target sing-box.service
Wants=network-online.target

[Service]
Type=simple
ExecStart=/usr/local/bin/xnode-agent -config /etc/xnode-agent/config.json
Restart=always
RestartSec=3
User=root
LimitNOFILE=65535
NoNewPrivileges=true
ProtectSystem=strict
ReadWritePaths=/etc/sing-box /var/lib/xnode-agent

[Install]
WantedBy=multi-user.target
```

### C.3 sing-box 统计段（服务端模板必须包含）

```json
{
  "experimental": {
    "v2ray_api": {
      "listen": "127.0.0.1:10085",
      "stats": { "enabled": true, "users": ["u1001_i3"] }
    },
    "clash_api": { "external_controller": "127.0.0.1:9090" }
  }
}
```

- Agent 用 gRPC 调 `v2ray.core.app.stats.command.StatsService/QueryStats`，按 `user>>>` 前缀取累计值。
- 内置模板默认包含该统计段；自定义模板缺少时，Agent 仍会推送/重载，但流量上报为空，面板在模板校验结果中给出警告（不阻断）。
- 兜底方案 `clash_api /connections` 只能统计"当前活动连接"，连接关闭即丢失，**仅用于排障**，不能作为扣费依据。

## 附录 D：状态与枚举速查

| 表.字段 | 取值 |
| --- | --- |
| `user.role` | `admin` / `user` |
| `user.status` | `active` / `disabled` |
| `server.status` | `online` / `offline` / `unknown` |
| `server.sync_state` | `in_sync` / `pending` / `failed` |
| `node_category.is_builtin` | `0` / `1`（「共享」固定为 1） |
| `template.protocol` | `vless` / `vmess` / `trojan` / `hysteria2` / `tuic` / `anytls` / `shadowsocks` / `mixed` |
| `inbound.protocol` | `vless` / `vmess` / `trojan` / `hysteria2` / `tuic` / `anytls` / `shadowsocks` / `mixed` |
| `inbound.tls_mode` | `none` / `tls` / `reality` |
| `inbound.last_push_status` | `never` / `success` / `failed` |
| `inbound_endpoint.enabled` | `0` / `1` |
| `inbound_endpoint.is_primary` | `0` / `1`（每节点至多一个 1） |
| `plan.reset_policy` | `rolling` / `calendar` |
| `user_plan.status` | `active` / `expired` / `depleted` / `canceled` |
| `push_log.action` | `push` / `sync_server` / `validate` / `rollback` / `probe` |
| `push_log.result` | `success` / `failed` / `skipped` / `timeout` |
| `backup_record.trigger` | `manual` / `cron` |
| `backup_record.status` | `running` / `success` / `failed` |
| `backup_record.verify_status` | `valid` / `tampered` / `unknown` / `missing` |
| `subscription_log.format` | `base64` / `raw` / `info` |
| `subscription_log.result` | `ok` / `expired` / `depleted` / `disabled` / `invalid_token` / `ua_blocked` / `switch_off` / `rate_limited` |
| `webdav_config.last_result` | `success` / `failed` / `never` |

---

**文档结束**。后续实现若与本设计出现偏差，应在 PR 中说明原因并回写 ADR，避免设计与代码长期分叉。
