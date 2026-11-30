package main

import (
	"context"
	"database/sql"

	"github.com/GlitchBsodCry/Game/internal/callback"
	"github.com/GlitchBsodCry/Game/internal/initc"
	"github.com/GlitchBsodCry/Game/internal/rpc"

	"github.com/heroiclabs/nakama-common/runtime"
)

func InitModule(ctx context.Context, logger runtime.Logger, db *sql.DB, nk runtime.NakamaModule, initializer runtime.Initializer) error {
	// 注册健康检查RPC
	if err := initializer.RegisterRpc("health", rpc.HealthCheck); err != nil {
		return err
	}
	// 启动时自动初始化配置
	if err := initc.AutoInitConfig(ctx, logger, db, nk); err != nil {
		logger.Error("AutoInitConfig failed: %v", err)
		return err // 初始化失败会导致模块加载失败，服务启动终止
	}
	if err := callback.RegisterMatchmakerCallbacks(initializer); err != nil {
		logger.Error("Failed to register matchmaker callbacks: %v", err)
		return err
	}
	if err := initializer.RegisterMatch("collision_match", func(ctx context.Context, logger runtime.Logger, db *sql.DB, nk runtime.NakamaModule) (runtime.Match, error) {
		return &callback.GameService{}, nil
	}); err != nil {
		return err
	}

	logger.Info("✅ plugin loaded successfully")
	return nil
}