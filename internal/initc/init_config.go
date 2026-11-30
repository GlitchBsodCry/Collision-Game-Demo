package initc

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/heroiclabs/nakama-common/runtime"
	"github.com/GlitchBsodCry/Game/config"
	"github.com/GlitchBsodCry/Game/internal/store"
)

// AutoInitConfig 在 InitModule 中自动调用，检查并更新配置
func AutoInitConfig(ctx context.Context, logger runtime.Logger, db *sql.DB, nk runtime.NakamaModule) error {
	// 1. 获取当前存储版本
	storedVersion, err := store.GetConfigVersion(ctx, nk)
	if err != nil {
		logger.Error("Failed to get config version: %v", err)
		return fmt.Errorf("get config version: %w", err)
	}

	// 2. 如果存储版本 >= 当前版本，跳过
	if storedVersion >= config.CurrentConfigVersion {
		logger.Info("Config already up-to-date (version=%d), skip initialization", storedVersion)
		return nil
	}

	logger.Info("Updating config from version %d to %d", storedVersion, config.CurrentConfigVersion)

	// 3. 写入所有地图，并清理已下线的地图
	maps := config.PredefinedMaps()
	mapKeys := make([]string, 0, len(maps))
	for _, m := range maps {
		if err := store.WriteMapMeta(ctx, nk, m); err != nil {
			logger.Error("Failed to write map %s: %v", m.ID, err)
			return fmt.Errorf("write map %s: %w", m.ID, err)
		}
		mapKeys = append(mapKeys, m.ID)
	}
	if err := store.PruneMaps(ctx, nk, mapKeys); err != nil {
		logger.Error("Failed to prune maps: %v", err)
		return fmt.Errorf("prune maps: %w", err)
	}

	// 3.1 写入所有局内地图数据（摩擦力、场地 buff 等），并清理已下线的局内地图
	mapGames := config.PredefMapsInGame()
	mapGameKeys := make([]string, 0, len(mapGames))
	for _, mg := range mapGames {
		if err := store.WriteMapGame(ctx, nk, mg); err != nil {
			logger.Error("Failed to write map game %s: %v", mg.ID, err)
			return fmt.Errorf("write map game %s: %w", mg.ID, err)
		}
		mapGameKeys = append(mapGameKeys, mg.ID)
	}
	if err := store.PruneMapGames(ctx, nk, mapGameKeys); err != nil {
		logger.Error("Failed to prune map games: %v", err)
		return fmt.Errorf("prune map games: %w", err)
	}

	// 4. 写入所有单位，并清理已下线的单位
	units := config.PredefinedUnits()
	unitKeys := make([]string, 0, len(units))
	for _, u := range units {
		if err := store.WriteUnitTemplate(ctx, nk, u); err != nil {
			logger.Error("Failed to write unit %s: %v", u.ID, err)
			return fmt.Errorf("write unit %s: %w", u.ID, err)
		}
		unitKeys = append(unitKeys, u.ID)
	}
	if err := store.PruneUnits(ctx, nk, unitKeys); err != nil {
		logger.Error("Failed to prune units: %v", err)
		return fmt.Errorf("prune units: %w", err)
	}

	// 4.1 写入所有 buff，并清理已下线的 buff
	buffs := config.PredefinedBuffs()
	buffKeys := make([]string, 0, len(buffs))
	for _, b := range buffs {
		if err := store.WriteBuff(ctx, nk, b); err != nil {
			logger.Error("Failed to write buff %s: %v", b.ID, err)
			return fmt.Errorf("write buff %s: %w", b.ID, err)
		}
		buffKeys = append(buffKeys, b.ID)
	}
	if err := store.PruneBuffs(ctx, nk, buffKeys); err != nil {
		logger.Error("Failed to prune buffs: %v", err)
		return fmt.Errorf("prune buffs: %w", err)
	}

	// 5. 更新版本号
	if err := store.SetConfigVersion(ctx, nk, config.CurrentConfigVersion); err != nil {
		logger.Error("Failed to set config version: %v", err)
		return fmt.Errorf("set config version: %w", err)
	}

	logger.Info("Config initialized successfully (version=%d)", config.CurrentConfigVersion)
	return nil
}