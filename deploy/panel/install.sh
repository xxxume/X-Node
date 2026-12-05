#!/usr/bin/env bash
# X-Node 面板一键安装脚本（Docker 或裸机二进制）。
#
# 用法示例：
#   sudo ./deploy/panel/install.sh                       # 交互式，自动选择 Docker/二进制
#   sudo ./deploy/panel/install.sh --mode docker --port 8080
#   sudo ./deploy/panel/install.sh --mode binary --data-dir /var/lib/xnode
#   sudo ./deploy/panel/install.sh --upgrade             # 保留数据升级
#   sudo ./deploy/panel/install.sh --uninstall           # 卸载，保留数据
#   sudo ./deploy/panel/install.sh --uninstall --purge   # 卸载并删除数据（不可恢复）
set -euo pipefail

APP_NAME="xnode-panel"
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "${SCRIPT_DIR}/../.." && pwd)"

MODE="auto"
PORT="8080"
LISTEN_ADDR=":8080"
ADMIN_USER="admin"
ADMIN_PASS=""
PUBLIC_URL=""
INSTALL_DIR="/opt/xnode"
DATA_DIR=""
ASSUME_YES=0
ACTION="install" # install / upgrade / uninstall
PURGE=0

log()  { printf '\033[32m[+]\033[0m %s\n' "$*"; }
warn() { printf '\033[33m[!]\033[0m %s\n' "$*"; }
die()  { printf '\033[31m[x]\033[0m %s\n' "$*" >&2; exit 1; }

usage() {
  sed -n '2,12p' "${BASH_SOURCE[0]}" | sed 's/^# \{0,1\}//'
  cat <<'EOF'

可选参数：
  --mode docker|binary   部署方式，默认自动检测
  --port PORT            面板监听端口，默认 8080
  --admin-user NAME      初始管理员用户名，默认 admin
  --admin-password PASS  初始管理员密码，留空自动生成
  --public-url URL       面板对外地址，用于订阅链接展示
  --install-dir DIR      Docker 模式安装目录，默认 /opt/xnode
  --data-dir DIR         裸机模式数据目录，默认 /var/lib/xnode
  --upgrade              升级二进制/镜像并重启，保留数据
  --uninstall            卸载服务/容器，默认保留数据
  --purge                与 --uninstall 一起使用，删除数据目录
  -y, --yes              非交互，使用默认值
  -h, --help             显示帮助
EOF
}

while [[ $# -gt 0 ]]; do
  case "$1" in
    --mode) MODE="${2:?}"; shift 2 ;;
    --port) PORT="${2:?}"; shift 2 ;;
    --admin-user) ADMIN_USER="${2:?}"; shift 2 ;;
    --admin-password) ADMIN_PASS="${2:?}"; shift 2 ;;
    --public-url) PUBLIC_URL="${2:?}"; shift 2 ;;
    --install-dir) INSTALL_DIR="${2:?}"; shift 2 ;;
    --data-dir) DATA_DIR="${2:?}"; shift 2 ;;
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

random_hex() {
  if have openssl; then openssl rand -hex "$1"
  else head -c "$(( $1 * 2 ))" /dev/urandom | od -An -tx1 | tr -d ' \n' | cut -c1-"$(( $1 * 2 ))"; fi
}

random_pass() {
  if have openssl; then openssl rand -base64 18 | tr -d '/+=' | cut -c1-16
  else head -c 16 /dev/urandom | base64 | tr -d '/+=' | cut -c1-16; fi
}

ask() { # ask VAR "提示" 默认值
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

validate_port() {
  [[ "$1" =~ ^[0-9]+$ ]] && (( $1 >= 1 && $1 <= 65535 )) || die "端口不合法: $1"
}

# ---------- 卸载 ----------
uninstall() {
  local docker_env="${INSTALL_DIR}/panel.env"
  if have docker && docker compose version >/dev/null 2>&1 && [[ -f "${REPO_ROOT}/docker-compose.yml" ]]; then
    if [[ -f "$docker_env" ]]; then
      log "停止并移除 Docker 容器..."
      docker compose --env-file "$docker_env" -f "${REPO_ROOT}/docker-compose.yml" down || true
    fi
  fi
  if [[ -f /etc/systemd/system/xnode-panel.service ]]; then
    log "停止并移除 systemd 服务..."
    systemctl disable --now xnode-panel 2>/dev/null || true
    rm -f /etc/systemd/system/xnode-panel.service
    systemctl daemon-reload || true
  fi
  if [[ ${PURGE} -eq 1 ]]; then
    warn "正在删除数据目录（不可恢复）..."
    rm -rf "${DATA_DIR:-/var/lib/xnode}" "${INSTALL_DIR}" /etc/xnode-panel.env
    log "数据已删除"
  else
    log "已卸载，数据目录保持不变：${DATA_DIR:-/var/lib/xnode} 与 ${INSTALL_DIR}"
  fi
  exit 0
}

# ---------- Docker 模式 ----------
install_docker() {
  have docker || die "未检测到 docker，请先安装 Docker，或使用 --mode binary"
  docker compose version >/dev/null 2>&1 || die "需要 Docker Compose v2（docker compose）"
  mkdir -p "$INSTALL_DIR"
  local env_file="${INSTALL_DIR}/panel.env"

  local jwt master
  jwt="$(grep -E '^XN_JWT_SECRET=' "$env_file" 2>/dev/null | cut -d= -f2- || true)"
  master="$(grep -E '^XN_MASTER_KEY=' "$env_file" 2>/dev/null | cut -d= -f2- || true)"
  [[ -n "$jwt" ]] || jwt="$(random_hex 48)"
  [[ -n "$master" ]] || master="$(random_hex 32)"

  [[ -n "$ADMIN_PASS" ]] || ADMIN_PASS="${ADMIN_PASS:-$(random_pass)}"

  cat > "$env_file" <<EOF
# 由 install.sh 生成，请妥善保管（含 JWT 与主密钥）。
XN_PORT=${PORT}
XN_BIND=0.0.0.0
XN_DATA_VOLUME=${INSTALL_DIR}/data
XN_TZ=Asia/Shanghai
XN_PUBLIC_URL=${PUBLIC_URL}
XN_ADMIN_USERNAME=${ADMIN_USER}
XN_ADMIN_PASSWORD=${ADMIN_PASS}
XN_JWT_SECRET=${jwt}
XN_MASTER_KEY=${master}
XN_LOG_LEVEL=info
EOF
  chmod 600 "$env_file"
  mkdir -p "${INSTALL_DIR}/data"

  if [[ -f "${INSTALL_DIR}/data/xnode.db" ]]; then
    warn "检测到已有数据库，管理员账号沿用原数据，本次生成的管理员密码不会生效。"
  fi

  log "构建并启动容器（首次构建需要下载依赖，请耐心等待）..."
  docker compose --env-file "$env_file" -f "${REPO_ROOT}/docker-compose.yml" up -d --build

  log "面板已启动：http://<服务器IP>:${PORT}"
  log "管理员：${ADMIN_USER}  密码：${ADMIN_PASS}（请登录后立即修改）"
  log "数据目录：${INSTALL_DIR}/data"
}

# ---------- 裸机二进制模式 ----------
install_binary() {
  have go || die "未检测到 go 工具链；可改用 --mode docker，或先安装 Go 1.24+"
  [[ -n "${DATA_DIR}" ]] || DATA_DIR="/var/lib/xnode"

  log "编译面板二进制..."
  ( cd "$REPO_ROOT" && CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /usr/local/bin/xnode-panel ./cmd/panel )
  chmod 755 /usr/local/bin/xnode-panel

  id -u xnode >/dev/null 2>&1 || useradd --system --home-dir "$DATA_DIR" --shell /usr/sbin/nologin xnode
  mkdir -p "$DATA_DIR"
  chown -R xnode:xnode "$DATA_DIR"

  local env_file=/etc/xnode-panel.env
  local jwt master
  jwt="$(grep -E '^XN_JWT_SECRET=' "$env_file" 2>/dev/null | cut -d= -f2- || true)"
  master="$(grep -E '^XN_MASTER_KEY=' "$env_file" 2>/dev/null | cut -d= -f2- || true)"
  [[ -n "$jwt" ]] || jwt="$(random_hex 48)"
  [[ -n "$master" ]] || master="$(random_hex 32)"
  [[ -n "$ADMIN_PASS" ]] || ADMIN_PASS="${ADMIN_PASS:-$(random_pass)}"

  cat > "$env_file" <<EOF
# 由 install.sh 生成，请妥善保管（含 JWT 与主密钥）。
XN_LISTEN=${LISTEN_ADDR}
XN_DATA_DIR=${DATA_DIR}
XN_TZ=Asia/Shanghai
XN_PUBLIC_URL=${PUBLIC_URL}
XN_ADMIN_USERNAME=${ADMIN_USER}
XN_ADMIN_PASSWORD=${ADMIN_PASS}
XN_JWT_SECRET=${jwt}
XN_MASTER_KEY=${master}
XN_LOG_LEVEL=info
EOF
  chmod 600 "$env_file"
  chown root:root "$env_file"

  if [[ -f "${DATA_DIR}/xnode.db" ]]; then
    warn "检测到已有数据库，管理员账号沿用原数据，本次生成的管理员密码不会生效。"
  fi

  cat > /etc/systemd/system/xnode-panel.service <<EOF
[Unit]
Description=X-Node Panel
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
User=xnode
Group=xnode
EnvironmentFile=${env_file}
ExecStart=/usr/local/bin/xnode-panel
WorkingDirectory=${DATA_DIR}
Restart=always
RestartSec=3
LimitNOFILE=65535
NoNewPrivileges=true
PrivateTmp=true
ProtectSystem=strict
ProtectHome=true
ReadWritePaths=${DATA_DIR}

[Install]
WantedBy=multi-user.target
EOF

  systemctl daemon-reload
  systemctl enable --now xnode-panel
  log "面板已启动：http://<服务器IP>:${PORT}"
  log "管理员：${ADMIN_USER}  密码：${ADMIN_PASS}（请登录后立即修改）"
  log "数据目录：${DATA_DIR}"
  log "查看日志：journalctl -u xnode-panel -f"
}

# ---------- 主流程 ----------
validate_port "$PORT"
LISTEN_ADDR=":${PORT}"

if [[ "$ACTION" == "uninstall" ]]; then
  uninstall
fi

if [[ "$MODE" == "auto" ]]; then
  if have docker && docker compose version >/dev/null 2>&1; then MODE="docker"; else MODE="binary"; fi
fi
[[ "$MODE" == "docker" || "$MODE" == "binary" ]] || die "未知部署方式: $MODE"

if [[ "$ACTION" == "install" && ${ASSUME_YES} -eq 0 && -t 0 ]]; then
  ask PORT "面板监听端口" "$PORT"
  validate_port "$PORT"
  ask ADMIN_USER "管理员用户名" "$ADMIN_USER"
  ask ADMIN_PASS "管理员密码（留空自动生成）" ""
  ask PUBLIC_URL "面板对外地址（可留空）" ""
  if [[ "$MODE" == "binary" ]]; then
    ask DATA_DIR "数据目录" "/var/lib/xnode"
  fi
fi

# 旧环境变量文件里可能已有密钥，升级时沿用。
case "$MODE" in
  docker) install_docker ;;
  binary) install_binary ;;
esac
