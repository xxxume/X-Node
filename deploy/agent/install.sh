#!/usr/bin/env bash
# X-Node 节点 Agent 一键安装脚本（systemd）。
#
# 用法示例：
#   sudo ./deploy/agent/install.sh                       # 交互式填写面板地址/密钥
#   sudo ./deploy/agent/install.sh \
#        --panel-url https://panel.example.com --server-id 1 --token 'xxx' \
#        --public-ip 203.0.113.10 --panel-ip 198.51.100.10
#   sudo ./deploy/agent/install.sh --add-stats           # 安装后为 sing-box 配置补统计段
#   sudo ./deploy/agent/install.sh --upgrade             # 重新编译并重启，保留配置
#   sudo ./deploy/agent/install.sh --uninstall           # 卸载，保留配置
set -euo pipefail

APP_NAME="xnode-agent"
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "${SCRIPT_DIR}/../.." && pwd)"

PANEL_URL=""
SERVER_ID=""
TOKEN=""
PUBLIC_IP=""
LISTEN=":10086"
CONFIG_PATH="/etc/sing-box/config.json"
CHECK_CMD="sing-box check -c {file}"
RELOAD_CMD="systemctl reload-or-restart sing-box"
VERSION_CMD="sing-box version"
PANEL_IP=""
REPORT_INTERVAL="60"
HEARTBEAT_INTERVAL="30"
STATE_PATH="/etc/xnode-agent/agent-state.json"
ADD_STATS=0
ASSUME_YES=0
ACTION="install"
PURGE=0
BINARY_SRC=""

log()  { printf '\033[32m[+]\033[0m %s\n' "$*"; }
warn() { printf '\033[33m[!]\033[0m %s\n' "$*"; }
die()  { printf '\033[31m[x]\033[0m %s\n' "$*" >&2; exit 1; }

usage() {
  sed -n '2,12p' "${BASH_SOURCE[0]}" | sed 's/^# \{0,1\}//'
  cat <<'EOF'

可选参数：
  --panel-url URL       面板地址，例如 https://panel.example.com
  --server-id ID        面板中该机器的服务器 ID
  --token SECRET        面板创建服务器时一次性显示的 Agent 密钥
  --public-ip IP        本机对外 IP（写入分享链接的兜底地址）
  --listen ADDR         Agent 监听地址，默认 :10086
  --config-path PATH    sing-box 配置路径，默认 /etc/sing-box/config.json
  --check-command CMD   配置校验命令，默认 "sing-box check -c {file}"
  --reload-command CMD  配置重载命令，默认 "systemctl reload-or-restart sing-box"
  --panel-ip IP         面板出口 IP，写入 Agent IP 白名单（可逗号分隔多个）
  --report-interval SEC 流量上报间隔，默认 60
  --heartbeat-interval SEC 心跳间隔，默认 30
  --state-path PATH     Agent 状态文件，默认 /etc/xnode-agent/agent-state.json
  --binary PATH         使用已有 Agent 二进制，而不是本地编译
  --add-stats           为 sing-box 配置补 v2ray_api/clash_api 统计段
  --upgrade             重新编译并重启，保留现有配置
  --uninstall           停止并移除服务，默认保留配置
  --purge               与 --uninstall 一起使用，删除 /etc/xnode-agent
  -y, --yes             非交互，使用默认值
  -h, --help            显示帮助
EOF
}

while [[ $# -gt 0 ]]; do
  case "$1" in
    --panel-url) PANEL_URL="${2:?}"; shift 2 ;;
    --server-id) SERVER_ID="${2:?}"; shift 2 ;;
    --token) TOKEN="${2:?}"; shift 2 ;;
    --public-ip) PUBLIC_IP="${2:?}"; shift 2 ;;
    --listen) LISTEN="${2:?}"; shift 2 ;;
    --config-path) CONFIG_PATH="${2:?}"; shift 2 ;;
    --check-command) CHECK_CMD="${2:?}"; shift 2 ;;
    --reload-command) RELOAD_CMD="${2:?}"; shift 2 ;;
    --panel-ip) PANEL_IP="${2:?}"; shift 2 ;;
    --report-interval) REPORT_INTERVAL="${2:?}"; shift 2 ;;
    --heartbeat-interval) HEARTBEAT_INTERVAL="${2:?}"; shift 2 ;;
    --state-path) STATE_PATH="${2:?}"; shift 2 ;;
    --binary) BINARY_SRC="${2:?}"; shift 2 ;;
    --add-stats) ADD_STATS=1; shift ;;
    --upgrade) ACTION="upgrade"; shift ;;
    --uninstall) ACTION="uninstall"; shift ;;
    --purge) PURGE=1; shift ;;
    -y|--yes) ASSUME_YES=1; shift ;;
    -h|--help) usage; exit 0 ;;
    *) die "未知参数: $1（--help 查看帮助）" ;;
  esac
done

[[ ${EUID} -eq 0 ]] || die "请使用 root 或 sudo 运行"
have() { command -v "$1" >/dev/null 2>&1; }

ask() {
  local __var="$1" __prompt="$2" __default="${3:-}" __answer=""
  if [[ ${ASSUME_YES} -eq 1 || ! -t 0 ]]; then
    printf -v "$__var" '%s' "$__default"
    return
  fi
  if [[ -n "$__default" ]]; then
    read -r -p "${__prompt} [${__default}]: " __answer || true
    __answer="${__answer:-$__default}"
  else
    read -r -p "${__prompt}: " __answer || true
  fi
  printf -v "$__var" '%s' "$__answer"
}

json_escape() { printf '%s' "$1" | sed 's/\\/\\\\/g; s/"/\\"/g'; }

uninstall_agent() {
  if [[ -f /etc/systemd/system/xnode-agent.service ]]; then
    log "停止并移除 systemd 服务..."
    systemctl disable --now xnode-agent 2>/dev/null || true
    rm -f /etc/systemd/system/xnode-agent.service
    systemctl daemon-reload || true
  fi
  if [[ ${PURGE} -eq 1 ]]; then
    warn "删除 Agent 配置目录（不可恢复）..."
    rm -rf /etc/xnode-agent
  else
    log "已卸载，配置保留在 /etc/xnode-agent"
  fi
  exit 0
}

# 为 sing-box 配置补统计段：v2ray_api 与 clash_api。
add_stats_section() {
  [[ -f "$CONFIG_PATH" ]] || { warn "未找到 ${CONFIG_PATH}，跳过统计段补全"; return; }
  if ! have python3; then
    warn "未检测到 python3，无法自动补统计段。请手动在 sing-box 配置的 experimental 中加入："
    warn '  "v2ray_api": {"listen":"127.0.0.1:10085","stats":{"enabled":true,"users":[]}}'
    warn '  "clash_api": {"external_controller":"127.0.0.1:9090"}'
    return
  fi
  cp -a "$CONFIG_PATH" "${CONFIG_PATH}.bak.$(date +%Y%m%d%H%M%S)"
  python3 - "$CONFIG_PATH" <<'PY'
import json
import sys

path = sys.argv[1]
with open(path, "r", encoding="utf-8") as f:
    cfg = json.load(f)

exp = cfg.setdefault("experimental", {})
v2 = exp.setdefault("v2ray_api", {})
v2.setdefault("listen", "127.0.0.1:10085")
stats = v2.setdefault("stats", {})
stats["enabled"] = True
stats.setdefault("users", [])
clash = exp.setdefault("clash_api", {})
clash.setdefault("external_controller", "127.0.0.1:9090")

with open(path, "w", encoding="utf-8") as f:
    json.dump(cfg, f, indent=2, ensure_ascii=False)
    f.write("\n")
PY
  log "已补全统计段（原配置已备份）"
}

build_agent() {
  if [[ -n "$BINARY_SRC" ]]; then
    [[ -f "$BINARY_SRC" ]] || die "二进制不存在: ${BINARY_SRC}"
    install -m 0755 "$BINARY_SRC" /usr/local/bin/xnode-agent
    return
  fi
  have go || die "未检测到 go 工具链；请用 --binary 指定预编译的 Agent 二进制"
  log "编译 Agent 二进制..."
  ( cd "$REPO_ROOT" && CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /usr/local/bin/xnode-agent ./cmd/agent )
  chmod 755 /usr/local/bin/xnode-agent
}

write_config() {
  mkdir -p "$(dirname "$STATE_PATH")" "$(dirname "$CONFIG_PATH")"
  mkdir -p /etc/xnode-agent

  local wl_json=""
  if [[ -n "$PANEL_IP" ]]; then
    IFS=',' read -r -a __ips <<< "$PANEL_IP"
    local first=1 ip
    for ip in "${__ips[@]}"; do
      ip="$(printf '%s' "$ip" | tr -d ' ')"
      [[ -z "$ip" ]] && continue
      if [[ ${first} -eq 1 ]]; then first=0; else wl_json+=","; fi
      wl_json+="\"$(json_escape "$ip")\""
    done
  fi

  local config_file=/etc/xnode-agent/config.json
  cat > "$config_file" <<EOF
{
  "listen": "$(json_escape "$LISTEN")",
  "panel_url": "$(json_escape "$PANEL_URL")",
  "server_id": ${SERVER_ID},
  "public_ip": "$(json_escape "$PUBLIC_IP")",
  "token": "$(json_escape "$TOKEN")",
  "config_path": "$(json_escape "$CONFIG_PATH")",
  "check_command": "$(json_escape "$CHECK_CMD")",
  "reload_command": "$(json_escape "$RELOAD_CMD")",
  "version_command": "$(json_escape "$VERSION_CMD")",
  "command_timeout_sec": 60,
  "report_interval_sec": ${REPORT_INTERVAL},
  "heartbeat_interval_sec": ${HEARTBEAT_INTERVAL},
  "stats_mode": "auto",
  "v2ray_api": "127.0.0.1:10085",
  "clash_api": "127.0.0.1:9090",
  "clash_secret": "",
  "ip_whitelist": [${wl_json}],
  "signature_window_sec": 300,
  "max_body_bytes": 8388608,
  "rate_limit_per_min": 120,
  "state_path": "$(json_escape "$STATE_PATH")",
  "panel_insecure_skip_verify": false
}
EOF
  chmod 600 "$config_file"
  chown root:root "$config_file"
  log "已写入 Agent 配置：${config_file}"
}

write_unit() {
  local config_file=/etc/xnode-agent/config.json
  cat > /etc/systemd/system/xnode-agent.service <<EOF
[Unit]
Description=X-Node Agent
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
User=root
ExecStart=/usr/local/bin/xnode-agent -config ${config_file}
Restart=always
RestartSec=3
LimitNOFILE=65535
ReadWritePaths=/etc/xnode-agent $(dirname "$CONFIG_PATH")

[Install]
WantedBy=multi-user.target
EOF
  systemctl daemon-reload
  systemctl enable --now xnode-agent
  log "Agent 已启动，查看日志：journalctl -u xnode-agent -f"
}

# ---------- 主流程 ----------
if [[ "$ACTION" == "uninstall" ]]; then
  uninstall_agent
fi

if [[ "$ACTION" == "upgrade" ]]; then
  [[ -f /etc/xnode-agent/config.json ]] || die "未找到现有配置，请先执行安装"
  build_agent
  systemctl restart xnode-agent
  log "Agent 已升级并重启"
  exit 0
fi

if [[ ${ASSUME_YES} -eq 0 && -t 0 ]]; then
  ask PANEL_URL "面板地址（如 https://panel.example.com）" "$PANEL_URL"
  ask SERVER_ID "服务器 ID（面板创建机器后获得）" "$SERVER_ID"
  ask TOKEN "Agent 密钥（只显示一次）" "$TOKEN"
  ask PUBLIC_IP "本机对外 IP" "$PUBLIC_IP"
  ask LISTEN "Agent 监听地址" "$LISTEN"
  ask CONFIG_PATH "sing-box 配置路径" "$CONFIG_PATH"
  ask CHECK_CMD "配置校验命令" "$CHECK_CMD"
  ask RELOAD_CMD "配置重载命令" "$RELOAD_CMD"
  ask PANEL_IP "面板出口 IP（可留空，建议填写）" "$PANEL_IP"
  ask REPORT_INTERVAL "流量上报间隔（秒）" "$REPORT_INTERVAL"
  ask HEARTBEAT_INTERVAL "心跳间隔（秒）" "$HEARTBEAT_INTERVAL"
fi

[[ -n "$PANEL_URL" ]] || die "panel-url 不能为空"
[[ "$SERVER_ID" =~ ^[0-9]+$ ]] || die "server-id 必须是数字"
[[ -n "$TOKEN" ]] || die "token 不能为空"
[[ -n "$PUBLIC_IP" ]] || die "public-ip 不能为空"
[[ -n "$PANEL_IP" ]] || warn "未填写 panel-ip，Agent 将允许任意来源访问；建议在面板设置中限制或填写白名单"

build_agent
write_config

if [[ ${ADD_STATS} -eq 1 ]]; then
  add_stats_section
fi

write_unit

log "安装完成。请确认 sing-box 已启用统计段，且 Agent 监听端口 ${LISTEN} 仅对面板放行。"
