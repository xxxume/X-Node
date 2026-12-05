# X-Node 面板镜像：多阶段构建，运行阶段非 root。
# 构建：docker build -t xnode-panel .
ARG GO_VERSION=1.24

FROM golang:${GO_VERSION}-alpine AS builder
WORKDIR /build
ENV CGO_ENABLED=0 \
    GOOS=linux \
    GOPROXY=https://goproxy.cn,direct
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN go build -trimpath -ldflags="-s -w" -o /out/xnode-panel ./cmd/panel \
 && go build -trimpath -ldflags="-s -w" -o /out/xnode-agent ./cmd/agent

FROM alpine:3.20
RUN apk add --no-cache ca-certificates tzdata \
 && addgroup -S xnode \
 && adduser -S -G xnode -h /app xnode \
 && mkdir -p /data \
 && chown -R xnode:xnode /data
WORKDIR /app
COPY --from=builder /out/xnode-panel /usr/local/bin/xnode-panel
COPY --from=builder /out/xnode-agent /usr/local/bin/xnode-agent
USER xnode
ENV XN_LISTEN=:8080 \
    XN_DATA_DIR=/data \
    XN_TZ=Asia/Shanghai
EXPOSE 8080
VOLUME ["/data"]
HEALTHCHECK --interval=30s --timeout=5s --start-period=15s \
  CMD wget -qO- http://127.0.0.1:8080/healthz >/dev/null 2>&1 || exit 1
ENTRYPOINT ["/usr/local/bin/xnode-panel"]
