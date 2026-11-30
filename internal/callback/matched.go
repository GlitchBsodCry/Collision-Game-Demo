package callback

import (
	"context"
	"database/sql"
	"math/rand"

	"github.com/GlitchBsodCry/Game/internal/store"
	"github.com/heroiclabs/nakama-common/rtapi"
	"github.com/heroiclabs/nakama-common/runtime"
	"google.golang.org/protobuf/types/known/wrapperspb"
)

var (
	errInternal      = runtime.NewError("internal server error", 13)
	errInvalidParams = runtime.NewError("invalid matchmaker parameters", 3)
)

// SpawnUnit 是对局中一个单位的最终形态：ID 决定行动次序，奇偶决定敌我
type SpawnUnit struct {
	ID      int    `json:"id"`
	UnitID  string `json:"unit_id"`
	OwnerID string `json:"owner_id"`
	Side    int    `json:"side"`
}

// RegisterMatchmakerCallbacks 注册匹配相关的 Before 钩子和 MatchmakerMatched 回调
func RegisterMatchmakerCallbacks(initializer runtime.Initializer) error {
	// 1. 注册单人匹配 Before 钩子：强制 1v1
	if err := initializer.RegisterBeforeRt("MatchmakerAdd", beforeMatchmakerAdd); err != nil {
		return err
	}
	// 2. 注册组队匹配 Before 钩子：强制 3v3
	if err := initializer.RegisterBeforeRt("PartyMatchmakerAdd", beforePartyMatchmakerAdd); err != nil {
		return err
	}
	// 3. 注册匹配成功回调：二次校验并创建对局
	if err := initializer.RegisterMatchmakerMatched(onMatchmakerMatched); err != nil {
		return err
	}
	return nil
}

// beforeMatchmakerAdd 在客户端调用 addMatchmaker 时强制执行参数校验和覆写
func beforeMatchmakerAdd(ctx context.Context, logger runtime.Logger, db *sql.DB, nk runtime.NakamaModule, in *rtapi.Envelope) (*rtapi.Envelope, error) {
	message, ok := in.Message.(*rtapi.Envelope_MatchmakerAdd)
	if !ok {
		return nil, errInternal
	}

	// 获取当前玩家的 userID
	userID, ok := ctx.Value(runtime.RUNTIME_CTX_USER_ID).(string)
	if !ok || userID == "" {
		return nil, errInternal
	}

	// 获取客户端提交的地图 ID
	clientMapID := message.MatchmakerAdd.StringProperties["map_id"]
	if clientMapID == "" {
		return nil, errInvalidParams
	}

	// 从存储引擎验证地图 ID 是否有效
	validMap, err := store.MapExists(ctx, nk, clientMapID)
	if err != nil {
		logger.Error("Failed to verify map: %v", err)
		return nil, errInternal
	}
	if !validMap {
		return nil, errInvalidParams
	}

	// 单人 MatchmakerAdd 只处理 1v1；队伍匹配由队长通过 PartyMatchmakerAdd 发起
	message.MatchmakerAdd.MinCount = 2
	message.MatchmakerAdd.MaxCount = 2
	message.MatchmakerAdd.CountMultiple = &wrapperspb.Int32Value{Value: 2}
	message.MatchmakerAdd.StringProperties["queue"] = "1v1"

	// 强制覆写 map_id（确保客户端不能篡改）
	message.MatchmakerAdd.StringProperties["map_id"] = clientMapID

	return in, nil
}

// beforePartyMatchmakerAdd 在队长调用 partyMatchmakerAdd 时强制执行 3v3 参数校验和覆写
func beforePartyMatchmakerAdd(ctx context.Context, logger runtime.Logger, db *sql.DB, nk runtime.NakamaModule, in *rtapi.Envelope) (*rtapi.Envelope, error) {
	message, ok := in.Message.(*rtapi.Envelope_PartyMatchmakerAdd)
	if !ok {
		return nil, errInternal
	}

	// 获取当前玩家（队长）的 userID
	userID, ok := ctx.Value(runtime.RUNTIME_CTX_USER_ID).(string)
	if !ok || userID == "" {
		return nil, errInternal
	}

	// 获取队长提交的地图 ID
	clientMapID := message.PartyMatchmakerAdd.StringProperties["map_id"]
	if clientMapID == "" {
		return nil, errInvalidParams
	}

	// 从存储引擎验证地图 ID 是否有效
	validMap, err := store.MapExists(ctx, nk, clientMapID)
	if err != nil {
		logger.Error("Failed to verify map: %v", err)
		return nil, errInternal
	}
	if !validMap {
		return nil, errInvalidParams
	}

	// 组队匹配固定 3v3：6 人，且人数需为 3 的倍数
	message.PartyMatchmakerAdd.MinCount = 6
	message.PartyMatchmakerAdd.MaxCount = 6
	message.PartyMatchmakerAdd.CountMultiple = &wrapperspb.Int32Value{Value: 3}
	message.PartyMatchmakerAdd.StringProperties["queue"] = "3v3"

	// 强制覆写 map_id（确保客户端不能篡改）
	message.PartyMatchmakerAdd.StringProperties["map_id"] = clientMapID

	return in, nil
}

// onMatchmakerMatched 匹配成功后的回调，二次校验并创建对局
func onMatchmakerMatched(ctx context.Context, logger runtime.Logger, db *sql.DB, nk runtime.NakamaModule, entries []runtime.MatchmakerEntry) (string, error) {
	if len(entries) == 0 {
		return "", errInternal
	}

	// 校验所有 entry 的 map_id 和 queue 一致
	var firstMapID, firstQueue string
	for i, entry := range entries {
		props := entry.GetProperties()
		mapID, _ := props["map_id"].(string)
		queue, _ := props["queue"].(string)
		if i == 0 {
			firstMapID = mapID
			firstQueue = queue
			continue
		}
		if mapID != firstMapID || queue != firstQueue {
			logger.Warn("Inconsistent matchmaker properties, discarding match")
			return "", nil // 返回空字符串，放弃本次匹配
		}
	}

	// 按队列二次校验队伍结构，防止队伍被拆分或人数不符
	if !validTeamStructure(entries, firstQueue) {
		logger.Warn("Invalid team structure for queue %s, discarding match", firstQueue)
		return "", nil
	}

	// 按阵营分组：1v1 每人一组，3v3 按队伍分组
	sides := groupSides(entries, firstQueue)

	// 从存储引擎读取每个玩家的阵容
	userIDs := make([]string, 0, len(entries))
	for _, entry := range entries {
		userIDs = append(userIDs, entry.GetPresence().GetUserId())
	}

	loadouts, err := store.ReadLoadouts(ctx, nk, userIDs)
	if err != nil {
		logger.Error("Failed to read loadouts: %v", err)
		return "", errInternal
	}

	validUnits, err := store.UnitIDSet(ctx, nk)
	if err != nil {
		logger.Error("Failed to list units: %v", err)
		return "", errInternal
	}

	// 1v1 每人 3 个，3v3 每人 1 个
	unitsPerPlayer := 1
	if firstQueue == "1v1" {
		unitsPerPlayer = 3
	}

	// 每个阵营必须恰好拥有相对序号 1、3、5
	for _, side := range sides {
		seen := make(map[int]bool, 3)
		for _, uid := range side {
			lo, ok := loadouts[uid]
			if !ok {
				logger.Warn("Player %s has no loadout, discarding match", uid)
				return "", nil
			}
			if len(lo.Units) != unitsPerPlayer {
				logger.Warn("Player %s loadout size %d != %d, discarding match", uid, len(lo.Units), unitsPerPlayer)
				return "", nil
			}
			for _, u := range lo.Units {
				if u.ID != 1 && u.ID != 3 && u.ID != 5 {
					logger.Warn("Player %s has invalid slot id %d, discarding match", uid, u.ID)
					return "", nil
				}
				if seen[u.ID] {
					logger.Warn("Duplicate slot id %d, discarding match", u.ID)
					return "", nil
				}
				if _, ok := validUnits[u.UnitID]; !ok {
					logger.Warn("Player %s selected invalid unit %s, discarding match", uid, u.UnitID)
					return "", nil
				}
				seen[u.ID] = true
			}
		}
		if len(seen) != 3 {
			logger.Warn("Side does not have exactly 3 units, discarding match")
			return "", nil
		}
	}

	// 随机决定先手阵营：0 先手，1 后手
	firstSide := rand.Intn(2)

	// 先手方保持 1/3/5，后手方序号自增为 2/4/6
	spawns := make([]SpawnUnit, 0, 6)
	for sideIdx, side := range sides {
		offset := 0
		if sideIdx != firstSide {
			offset = 1
		}
		for _, uid := range side {
			for _, u := range loadouts[uid].Units {
				spawns = append(spawns, SpawnUnit{
					ID:      u.ID + offset,
					UnitID:  u.UnitID,
					OwnerID: uid,
					Side:    sideIdx,
				})
			}
		}
	}

	// 创建对局，params 中包含地图、模式、先手方与 6 个单位的最终序号
	params := map[string]interface{}{
		"map_id":     firstMapID,
		"queue":      firstQueue,
		"first_side": firstSide,
		"units":      spawns,
	}
	matchID, err := nk.MatchCreate(ctx, "collision_match", params)
	if err != nil {
		logger.Error("Failed to create match: %v", err)
		return "", errInternal
	}
	return matchID, nil
}

// groupSides 返回两个阵营的玩家分组：1v1 每人一组，3v3 按队伍分组
func groupSides(entries []runtime.MatchmakerEntry, queue string) [][]string {
	if queue == "3v3" {
		groups := make(map[string][]string)
		order := make([]string, 0, 2)
		for _, entry := range entries {
			partyID := entry.GetPartyId()
			if _, ok := groups[partyID]; !ok {
				order = append(order, partyID)
			}
			groups[partyID] = append(groups[partyID], entry.GetPresence().GetUserId())
		}
		sides := make([][]string, 0, len(order))
		for _, partyID := range order {
			sides = append(sides, groups[partyID])
		}
		return sides
	}
	sides := make([][]string, 0, len(entries))
	for _, entry := range entries {
		sides = append(sides, []string{entry.GetPresence().GetUserId()})
	}
	return sides
}

// validTeamStructure 校验匹配结果的队伍结构是否符合队列规则
func validTeamStructure(entries []runtime.MatchmakerEntry, queue string) bool {
	switch queue {
	case "1v1":
		if len(entries) != 2 {
			return false
		}
		for _, entry := range entries {
			if entry.GetPartyId() != "" {
				return false
			}
		}
		return true
	case "3v3":
		if len(entries) != 6 {
			return false
		}
		groups := make(map[string]int)
		for _, entry := range entries {
			partyID := entry.GetPartyId()
			if partyID == "" {
				return false
			}
			groups[partyID]++
		}
		if len(groups) != 2 {
			return false
		}
		for _, size := range groups {
			if size != 3 {
				return false
			}
		}
		return true
	default:
		return false
	}
}