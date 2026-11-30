package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/GlitchBsodCry/Game/model"
	"github.com/heroiclabs/nakama-common/runtime"
)



var ErrMapGameNotFound = errors.New("map game config not found")

func ReadMapGame(ctx context.Context, nk runtime.NakamaModule, mapID string) (*model.MapGame, error) {
	objects, err := nk.StorageRead(ctx, []*runtime.StorageRead{{
		Collection: collectionMapGame,
		Key:        mapID,
	}})
	if err != nil {
		return nil, fmt.Errorf("read map game %s: %w", mapID, err)
	}
	if len(objects) == 0 {
		return nil, ErrMapGameNotFound
	}
	var g model.MapGame
	if err := json.Unmarshal([]byte(objects[0].Value), &g); err != nil {
		return nil, fmt.Errorf("unmarshal map game %s: %w", mapID, err)
	}
	return &g, nil
}

func ReadUnitTemplates(ctx context.Context, nk runtime.NakamaModule, ids []string) (map[string]*model.UnitTemplate, error) {
	seen := make(map[string]struct{}, len(ids))
	reads := make([]*runtime.StorageRead, 0, len(ids))
	for _, id := range ids {
		if _, ok := seen[id]; ok {
			continue // 允许重复选角，这里必须去重
		}
		seen[id] = struct{}{}
		reads = append(reads, &runtime.StorageRead{
			Collection: collectionUnits,
			Key:        id,
		})
	}
	objects, err := nk.StorageRead(ctx, reads)
	if err != nil {
		return nil, fmt.Errorf("read unit templates: %w", err)
	}
	result := make(map[string]*model.UnitTemplate, len(objects))
	for _, obj := range objects {
		var t model.UnitTemplate
		if err := json.Unmarshal([]byte(obj.Value), &t); err != nil {
			return nil, fmt.Errorf("unmarshal unit %s: %w", obj.Key, err)
		}
		result[obj.Key] = &t
	}
	return result, nil
}