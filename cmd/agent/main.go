package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"xnode/internal/agent"
	"xnode/internal/version"
)

func main() {
	configPath := flag.String("config", "/etc/xnode-agent/config.json", "Agent 配置文件路径")
	showVersion := flag.Bool("version", false, "打印版本并退出")
	checkOnly := flag.Bool("check", false, "仅校验配置并退出")
	flag.Parse()

	if *showVersion {
		fmt.Println(version.Version)
		return
	}

	level := slog.LevelInfo
	switch strings.ToLower(os.Getenv("XN_LOG_LEVEL")) {
	case "debug":
		level = slog.LevelDebug
	case "warn":
		level = slog.LevelWarn
	case "error":
		level = slog.LevelError
	}
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: level}))
	slog.SetDefault(logger)

	cfg, err := agent.Load(*configPath)
	if err != nil {
		logger.Error("加载 Agent 配置失败", "error", err)
		os.Exit(1)
	}
	if *checkOnly {
		if err := cfg.Validate(); err != nil {
			logger.Error("Agent 配置不合法", "error", err)
			os.Exit(1)
		}
		logger.Info("Agent 配置校验通过")
		return
	}
	ag, err := agent.New(cfg, logger)
	if err != nil {
		logger.Error("初始化 Agent 失败", "error", err)
		os.Exit(1)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := ag.Run(ctx); err != nil {
		logger.Error("Agent 运行失败", "error", err)
		os.Exit(1)
	}
}
