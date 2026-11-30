package rpc

import (
	"context"
	"database/sql"

	"github.com/heroiclabs/nakama-common/runtime"
)

// HealthCheck 返回服务状态
func HealthCheck(ctx context.Context, logger runtime.Logger, db *sql.DB, nk runtime.NakamaModule, payload string) (string, error) {
	logger.Info("HealthCheck called")
	return `{"status":"ok","version":"0.0.1","game":"collision-battle"}`, nil
}