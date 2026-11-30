package store

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/heroiclabs/nakama-common/runtime"
	"github.com/GlitchBsodCry/Game/model"
)

const (
	collectionConfigVersion = "config_version"
	keyVersion             = "version"
	collectionMaps         = "maps"
	collectionUnits        = "units"
	collectionMapGame      = "map_game"
	collectionBuffs        = "buffs"
	collectionLoadout      = "loadout"
	keyLoadout             = "current"
)

// GetConfigVersion 读取存储中的版本号，不存在返回 0
func GetConfigVersion(ctx context.Context, nk runtime.NakamaModule) (int, error) {
	objects, _, err := nk.StorageList(ctx, "", "", collectionConfigVersion, 100, "")
	if err != nil {
		return 0, fmt.Errorf("failed to read config version: %w", err)
	}
	for _, obj := range objects {
		if obj.Key == keyVersion {
			var payload struct {
				Version int `json:"version"`
			}
			if err := json.Unmarshal([]byte(obj.Value), &payload); err != nil {
				return 0, fmt.Errorf("failed to unmarshal version: %w", err)
			}
			return payload.Version, nil
		}
	}
	return 0, nil // 没找到则返回 0
}

// SetConfigVersion 写入新的版本号
func SetConfigVersion(ctx context.Context, nk runtime.NakamaModule, version int) error {
	value, err := json.Marshal(struct {
		Version int `json:"version"`
	}{Version: version})
	if err != nil {
		return fmt.Errorf("failed to marshal version: %w", err)
	}
	_, err = nk.StorageWrite(ctx, []*runtime.StorageWrite{
		{
			Collection: collectionConfigVersion,
			Key:        keyVersion,
			Value:      string(value),
			PermissionRead:  2, // 公开读
			PermissionWrite: 1, // 仅系统和管理员写
			// 不指定 OwnerID，写入为系统对象
		},
	})
	return err
}

// MapExists 判断指定地图 ID 是否已存在于存储中
func MapExists(ctx context.Context, nk runtime.NakamaModule, mapID string) (bool, error) {
	objects, _, err := nk.StorageList(ctx, "", "", collectionMaps, 100, "")
	if err != nil {
		return false, fmt.Errorf("failed to list maps: %w", err)
	}
	for _, obj := range objects {
		if obj.Key == mapID {
			return true, nil
		}
	}
	return false, nil
}

// WriteMapMeta 写入单个地图配置（覆盖）
func WriteMapMeta(ctx context.Context, nk runtime.NakamaModule, meta *model.MapMeta) error {
	value, err := json.Marshal(meta)
	if err != nil {
		return fmt.Errorf("failed to marshal map meta: %w", err)
	}
	_, err = nk.StorageWrite(ctx, []*runtime.StorageWrite{
		{
			Collection: collectionMaps,
			Key:        meta.GetID(),
			Value:      string(value),
			PermissionRead:  2,
			PermissionWrite: 1,
		},
	})
	return err
}

// WriteUnitTemplate 写入单个单位模板（覆盖）
func WriteUnitTemplate(ctx context.Context, nk runtime.NakamaModule, tmpl *model.UnitTemplate) error {
	value, err := json.Marshal(tmpl)
	if err != nil {
		return fmt.Errorf("failed to marshal unit template: %w", err)
	}
	_, err = nk.StorageWrite(ctx, []*runtime.StorageWrite{
		{
			Collection: collectionUnits,
			Key:        tmpl.GetID(),
			Value:      string(value),
			PermissionRead:  2,
			PermissionWrite: 1,
		},
	})
	return err
}

// WriteBuff 写入单个 buff 定义（覆盖）
func WriteBuff(ctx context.Context, nk runtime.NakamaModule, b *model.Buff) error {
	value, err := json.Marshal(b)
	if err != nil {
		return fmt.Errorf("failed to marshal buff: %w", err)
	}
	_, err = nk.StorageWrite(ctx, []*runtime.StorageWrite{
		{
			Collection:      collectionBuffs,
			Key:             b.GetID(),
			Value:           string(value),
			PermissionRead:  2,
			PermissionWrite: 1,
		},
	})
	return err
}

// PruneBuffs 删除已从预置配置中移除的 buff
func PruneBuffs(ctx context.Context, nk runtime.NakamaModule, keepKeys []string) error {
	return pruneCollection(ctx, nk, collectionBuffs, keepKeys)
}

// ReadBuffs 批量读取 buff 定义，返回 buffID -> 定义；空 ID 与重复 ID 自动跳过
func ReadBuffs(ctx context.Context, nk runtime.NakamaModule, ids []string) (map[string]*model.Buff, error) {
	seen := make(map[string]struct{}, len(ids))
	reads := make([]*runtime.StorageRead, 0, len(ids))
	for _, id := range ids {
		if id == "" {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		reads = append(reads, &runtime.StorageRead{
			Collection: collectionBuffs,
			Key:        id,
		})
	}
	if len(reads) == 0 {
		return map[string]*model.Buff{}, nil
	}
	objects, err := nk.StorageRead(ctx, reads)
	if err != nil {
		return nil, fmt.Errorf("read buffs: %w", err)
	}
	result := make(map[string]*model.Buff, len(objects))
	for _, obj := range objects {
		var b model.Buff
		if err := json.Unmarshal([]byte(obj.Value), &b); err != nil {
			return nil, fmt.Errorf("unmarshal buff %s: %w", obj.Key, err)
		}
		result[obj.Key] = &b
	}
	return result, nil
}

// WriteMapGame 写入单个局内地图数据（覆盖）
func WriteMapGame(ctx context.Context, nk runtime.NakamaModule, mg *model.MapGame) error {
	value, err := json.Marshal(mg)
	if err != nil {
		return fmt.Errorf("failed to marshal map game: %w", err)
	}
	_, err = nk.StorageWrite(ctx, []*runtime.StorageWrite{
		{
			Collection:      collectionMapGame,
			Key:             mg.ID,
			Value:           string(value),
			PermissionRead:  2,
			PermissionWrite: 1,
		},
	})
	return err
}

// PruneMapGames 删除已从预置配置中移除的局内地图
func PruneMapGames(ctx context.Context, nk runtime.NakamaModule, keepKeys []string) error {
	return pruneCollection(ctx, nk, collectionMapGame, keepKeys)
}

type LineupUnit struct {
	UnitID string `json:"unit_id"`
	ID     int    `json:"id"`
}

type PlayerLoadout struct {
	Units []LineupUnit `json:"units"`
}

// ReadLoadouts 批量读取玩家选角信息，返回 userID -> 选角
func ReadLoadouts(ctx context.Context, nk runtime.NakamaModule, userIDs []string) (map[string]*PlayerLoadout, error) {
	if len(userIDs) == 0 {
		return map[string]*PlayerLoadout{}, nil
	}
	reads := make([]*runtime.StorageRead, 0, len(userIDs))
	for _, uid := range userIDs {
		reads = append(reads, &runtime.StorageRead{
			Collection: collectionLoadout,
			Key:        keyLoadout,
			UserID:     uid,
		})
	}
	objects, err := nk.StorageRead(ctx, reads)
	if err != nil {
		return nil, fmt.Errorf("failed to read loadouts: %w", err)
	}
	loadouts := make(map[string]*PlayerLoadout, len(objects))
	for _, obj := range objects {
		var lo PlayerLoadout
		if err := json.Unmarshal([]byte(obj.Value), &lo); err != nil {
			return nil, fmt.Errorf("failed to unmarshal loadout of %s: %w", obj.UserId, err)
		}
		loadouts[obj.UserId] = &lo
	}
	return loadouts, nil
}

// pruneCollection 删除集合中不在 keepKeys 白名单内的系统对象
func pruneCollection(ctx context.Context, nk runtime.NakamaModule, collection string, keepKeys []string) error {
	keep := make(map[string]struct{}, len(keepKeys))
	for _, k := range keepKeys {
		keep[k] = struct{}{}
	}

	cursor := ""
	for {
		objects, next, err := nk.StorageList(ctx, "", "", collection, 100, cursor)
		if err != nil {
			return fmt.Errorf("failed to list %s: %w", collection, err)
		}
		deletes := make([]*runtime.StorageDelete, 0, len(objects))
		for _, obj := range objects {
			if _, ok := keep[obj.Key]; ok {
				continue
			}
			// 不指定 UserID，删除的是系统对象
			deletes = append(deletes, &runtime.StorageDelete{
				Collection: collection,
				Key:        obj.Key,
			})
		}
		if len(deletes) > 0 {
			if err := nk.StorageDelete(ctx, deletes); err != nil {
				return fmt.Errorf("failed to delete stale %s: %w", collection, err)
			}
		}
		if next == "" {
			return nil
		}
		cursor = next
	}
}

// PruneMaps 删除已从预置配置中移除的地图
func PruneMaps(ctx context.Context, nk runtime.NakamaModule, keepKeys []string) error {
	return pruneCollection(ctx, nk, collectionMaps, keepKeys)
}

// PruneUnits 删除已从预置配置中移除的单位
func PruneUnits(ctx context.Context, nk runtime.NakamaModule, keepKeys []string) error {
	return pruneCollection(ctx, nk, collectionUnits, keepKeys)
}

// UnitIDSet 读取所有合法单位 ID
func UnitIDSet(ctx context.Context, nk runtime.NakamaModule) (map[string]struct{}, error) {
	objects, _, err := nk.StorageList(ctx, "", "", collectionUnits, 100, "")
	if err != nil {
		return nil, fmt.Errorf("failed to list units: %w", err)
	}
	set := make(map[string]struct{}, len(objects))
	for _, obj := range objects {
		set[obj.Key] = struct{}{}
	}
	return set, nil
}