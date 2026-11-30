package callback

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"

	"github.com/GlitchBsodCry/Game/config"
	"github.com/GlitchBsodCry/Game/internal/store"
	"github.com/GlitchBsodCry/Game/model"
	"github.com/heroiclabs/nakama-common/runtime"
)

const gameTickRate = 10

// 操作码
const (
	OpMatchStart   int64 = 1   // 下行：对局开始，携带完整开局快照
	OpTurnStart    int64 = 2   // 下行：轮到某单位行动
	OpActionSubmittrans  int64 = 3   // 服务端中转消息101
	OpActiontrans  int64 = 4	//广播行动结果
	OpActionResult int64 = 5	//单独返回行动结果
	OpTurnEnd      int64 = 6	// 下行：回合结算（血量终值、死亡、击杀计数、胜负）


	OpActionSubmit int64 = 101 // 上行：操控者提交本回合的拉力与方向
	OpAction int64 = 102 	   // 上行: 发起者客户端提交的碰撞
	OpEnd int64 = 103		   // 回合结束

)

// Phase 对局阶段：所有消息处理前都应先判断当前阶段
type Phase int

const (
	PhaseWaiting  Phase = iota // 等人入场，未开局
	PhaseRunning               // 对局进行中
	PhaseFinished              // 对局已结束
)

// Outcome 对局结果，客户端据此决定结算界面
type Outcome int

const (
	OutcomeNone  Outcome = iota // 未结束
	OutcomeSide0                // 阵营 0 获胜
	OutcomeSide1                // 阵营 1 获胜
	OutcomeDraw                 // 平局
)

// VictoryReason 结束原因
type VictoryReason int

const (
	ReasonNone        VictoryReason = iota
	ReasonReached                   // 达成胜利条件（击杀数达到目标）
	ReasonBothReached               // 双方同时达成，判平局
	ReasonRoundLimit                // 达到回合上限，判平局
)

type GameState struct {
	Map       *model.MapGame      // 局内地图快照：摩擦、场地 buff、胜利目标
	Units     []*model.GameUnit   // 按局内序号 1-6 升序，下标 = ID-1
	Templates map[string]*model.UnitTemplate // 单位模板快照，复活时按 UnitID 回查初始被动
	Buffs     map[string]*model.Buff // 本局可能用到的 buff 定义快照：buffID -> 定义
	UnitBuffs map[int][]*BuffInstance // 本局 buff 实例：单位序号 -> 该单位身上的 buff
	MapBuff   *BuffInstance // 场地 buff 实例，Holder=0，不挂在任何单位上
	Owners    map[string]struct{} // 允许进入对局的操控者白名单
	Joined    map[string]struct{} // 已入场的操控者，用于去重与判断是否全员到齐
	Phase     Phase               // 当前对局阶段
	Deaths    [2]int              // 每个阵营的死亡计数，达到 Map.WinTarget 即判负
	Round     int                 // 当前轮次，从 1 开始
	TurnIndex int                 // 当前行动者在 Units 中的下标
	Handled   map[int]*CollisionBroadcastPayload // 本回合已处理的碰撞：Seq -> 结算结果，回合结束清空
	IsSub     bool 
	FinishTick int64 // 进入 PhaseFinished 的 tick；-1 表示尚未结束，用于宽限若干 tick 后再销毁对局
}

// MatchStartPayload 开局快照：客户端据此建立本地对局状态
type MatchStartPayload struct {
	Round         int               `json:"round"`
	MapID         string            `json:"map_id"`
	MapName       string            `json:"map_name"`
	CurrentUnitID int               `json:"current_unit_id"`
	Units         []*model.GameUnit `json:"units"`
}

// TurnStartPayload 回合开始：只有该单位的操控者需要操作
type TurnStartPayload struct {
	Round   int            `json:"round"`
	UnitID  int            `json:"unit_id"`
	OwnerID string         `json:"owner_id"`
	Units   []UnitSnapshot `json:"units,omitempty"`   // 回合开始时的单位状态，用于同步复活/回血
	Effects []Effect       `json:"effects,omitempty"` // 回合开始触发的效果，如场地复活
}

type ActionSubmitPayload struct {
	UnitID    int     `json:"unit_id"`
	Pull      float64 `json:"pull"`
	Direction float64 `json:"direction"`
}

// ActionTransPayload 中转给其他客户端的行动参数，只含运动所需字段
type ActionTransPayload struct {
	Round     int     `json:"round"`
	UnitID    int     `json:"unit_id"`
	Pull      float64 `json:"pull"`
	Direction float64 `json:"direction"`
}

// CollisionKind 碰撞分类
// 三种情况互斥：双方同阵营且为回合方 / 双方同阵营且为非回合方 / 双方不同阵营
type CollisionKind int

const (
	CollisionTurnSide  CollisionKind = iota + 1 // 回合方单位之间的碰撞
	CollisionOtherSide                          // 非回合方单位之间的碰撞
	CollisionHostile                            // 敌对碰撞，必有攻守双方
)

// CollisionResult 一次碰撞的分类结果，供后续伤害计算使用
type CollisionResult struct {
	Kind     CollisionKind
	Round    int
	TurnSide int
	UnitA    int
	UnitB    int
	Attacker int // 仅敌对碰撞有效：回合方单位，造成伤害
	Victim   int // 仅敌对碰撞有效：非回合方单位，承受伤害
}

// ActionPayload 客户端上报的碰撞
type ActionPayload struct {
	Round  int             `json:"round"`
	Seq    int             `json:"seq"` // 回合内碰撞序号，从 1 递增，用于幂等
	UnitA  int             `json:"unit_a"`
	UnitB  int             `json:"unit_b"`
	Motion json.RawMessage `json:"motion,omitempty"` // 客户端自定义运动信息，服务端不解析
}

// CollisionBroadcastPayload 单次碰撞的广播结果：服务端结算 + 发起者的运动信息原样透传
type CollisionBroadcastPayload struct {
	Round        int             `json:"round"`
	TurnUnit     int             `json:"turn_unit"` // 本回合发起者（当前行动单位）
	Kind         CollisionKind   `json:"kind"`
	UnitA        int             `json:"unit_a"`
	UnitB        int             `json:"unit_b"`
	Attacker     int             `json:"attacker,omitempty"`
	Victim       int             `json:"victim,omitempty"`
	Damage       int             `json:"damage"`
	VictimHealth int             `json:"victim_health"` // 仅敌对碰撞有意义
	Effects      []Effect        `json:"effects,omitempty"` // 本次碰撞由 buff 产生的效果
	Motion       json.RawMessage `json:"motion,omitempty"`
}

// UnitSnapshot 结算时下发的单位状态
type UnitSnapshot struct {
	ID     int  `json:"id"`
	Health int  `json:"health"`
	Alive  bool `json:"alive"`
}

// TurnEndPayload 回合结算广播：最终血量、本回合死亡、双方死亡计数与胜负
type TurnEndPayload struct {
	Round    int            `json:"round"`
	Units    []UnitSnapshot `json:"units"`
	Deaths   [2]int         `json:"deaths"` // 下标为阵营，值为该阵营累计死亡数
	Dead     []int          `json:"dead"`   // 本回合新阵亡的单位序号
	Outcome  Outcome       `json:"outcome"` // 对局结果
	Reason   VictoryReason `json:"reason"`  // 结束原因
	Effects  []Effect      `json:"effects,omitempty"`
}

type GameService struct{}

func (m *GameService) MatchInit(ctx context.Context, logger runtime.Logger, db *sql.DB, nk runtime.NakamaModule, params map[string]interface{}) (interface{}, int, string) {
	state, err := buildGameState(ctx, nk, params)
	if err != nil {
		logger.Error("MatchInit failed: %v", err)
		return nil, 0, "" // 返回 nil 状态，Nakama 会拒绝创建本局
	}
	logger.Info("collision_match init: map=%s units=%d owners=%d first_side=%v",
		state.Map.ID, len(state.Units), len(state.Owners), params["first_side"])
	return state, gameTickRate, ""
}

// buildGameState 一次性读取地图与角色模板，合成不可变的局内快照
func buildGameState(ctx context.Context, nk runtime.NakamaModule, params map[string]interface{}) (*GameState, error) {
	mapID, _ := params["map_id"].(string)
	if mapID == "" {
		return nil, errors.New("missing map_id in match params")
	}

	spawns, err := parseSpawnUnits(params["units"])
	if err != nil {
		return nil, err
	}
	if err := validateSpawns(spawns); err != nil {
		return nil, err
	}

	mapGame, err := store.ReadMapGame(ctx, nk, mapID)
	if err != nil {
		return nil, fmt.Errorf("read map game %s: %w", mapID, err)
	}

	unitIDs := make([]string, 0, len(spawns))
	for _, sp := range spawns {
		unitIDs = append(unitIDs, sp.UnitID)
	}
	templates, err := store.ReadUnitTemplates(ctx, nk, unitIDs)
	if err != nil {
		return nil, err
	}

	units := make([]*model.GameUnit, 0, len(spawns))
	owners := make(map[string]struct{}, len(spawns))
	for _, sp := range spawns {
		t, ok := templates[sp.UnitID]
		if !ok {
			return nil, fmt.Errorf("unit template %s not found", sp.UnitID)
		}
		units = append(units, &model.GameUnit{
			ID:        sp.ID,
			UnitID:    sp.UnitID,
			OwnerID:   sp.OwnerID,
			Side:      sp.Side,
			Name:      t.Name,
			MaxHealth: int(t.Health),
			Health:    int(t.Health),
			Attack:    int(t.Attack),
			Speed:     t.Speed,
			Size:      t.Size,
			Alive:     true,
		})
		owners[sp.OwnerID] = struct{}{}
	}

	// 行动次序由序号决定，统一升序排列，保证 Units[ID-1] 可直接索引
	sort.Slice(units, func(i, j int) bool { return units[i].ID < units[j].ID })

	// 收集本局可能用到的 buff：所有单位被动的 buffID + 地图 buff，去重后一次性加载
	buffIDs := make([]string, 0, len(templates)+1)
	for _, t := range templates {
		if t.PassiveSkill != "" {
			buffIDs = append(buffIDs, t.PassiveSkill)
		}
	}
	if mapGame.Mapbuffid != "" {
		buffIDs = append(buffIDs, mapGame.Mapbuffid)
	}
	// 运行时授予型 buff 不挂在任何模板上，静态预加载，不做存储扫描
	buffIDs = append(buffIDs, config.AlwaysLoadedBuffIDs...)
	buffs, err := store.ReadBuffs(ctx, nk, buffIDs)
	if err != nil {
		return nil, fmt.Errorf("read buffs: %w", err)
	}
	for _, id := range buffIDs {
		if id == "" {
			continue
		}
		b, ok := buffs[id]
		if !ok {
			return nil, fmt.Errorf("buff %s referenced but not found", id)
		}
		if err := b.Validate(); err != nil {
			return nil, err
		}
	}

	// 场地 buff：Holder=0，不挂在任何单位上，由 onTurnStart 等触发点单独调度
	var mapBuff *BuffInstance
	if mapGame.Mapbuffid != "" {
		def := buffs[mapGame.Mapbuffid]
		if def == nil {
			return nil, fmt.Errorf("map buff %s referenced but not found", mapGame.Mapbuffid)
		}
		if !hasBuffHandler(def.ID) {
			return nil, fmt.Errorf("map buff %s has no registered handler", def.ID)
		}
		mapBuff = &BuffInstance{
			BuffID:   def.ID,
			Source:   0,
			Holder:   0,
			Stacks:   1,
			Triggers: def.Triggers,
			Def:      def,
		}
	}

	// 装配 buff 实例：把每个单位自身的被动挂到它自己身上
	unitBuffs, err := buildUnitBuffs(units, templates, buffs)
	if err != nil {
		return nil, err
	}

	return &GameState{
		Map:       mapGame,
		Units:     units,
		Templates: templates,
		Buffs:     buffs,
		UnitBuffs: unitBuffs,
		MapBuff:   mapBuff,
		Owners:    owners,
		Joined:    make(map[string]struct{}, len(owners)),
		Phase:     PhaseWaiting,
		Round:     1,
		TurnIndex: 0,
		Handled:    make(map[int]*CollisionBroadcastPayload),
		FinishTick: -1,
	}, nil
}

// parseSpawnUnits 兼容直接传参与 JSON 序列化两种来源
func parseSpawnUnits(raw interface{}) ([]SpawnUnit, error) {
	switch v := raw.(type) {
	case []SpawnUnit:
		return v, nil
	case []*SpawnUnit:
		out := make([]SpawnUnit, 0, len(v))
		for _, u := range v {
			if u != nil {
				out = append(out, *u)
			}
		}
		return out, nil
	case nil:
		return nil, errors.New("missing units in match params")
	}
	data, err := json.Marshal(raw)
	if err != nil {
		return nil, fmt.Errorf("marshal units: %w", err)
	}
	var out []SpawnUnit
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, fmt.Errorf("decode units: %w", err)
	}
	return out, nil
}

// validateSpawns 校验开局结构：6 个单位、序号 1-6 唯一、双方各 3 个
func validateSpawns(spawns []SpawnUnit) error {
	if len(spawns) != 6 {
		return fmt.Errorf("expect 6 units, got %d", len(spawns))
	}
	seen := make(map[int]struct{}, 6)
	var sideCount [2]int
	for _, sp := range spawns {
		if sp.ID < 1 || sp.ID > 6 {
			return fmt.Errorf("invalid unit id %d", sp.ID)
		}
		if _, dup := seen[sp.ID]; dup {
			return fmt.Errorf("duplicate unit id %d", sp.ID)
		}
		seen[sp.ID] = struct{}{}
		if sp.Side != 0 && sp.Side != 1 {
			return fmt.Errorf("invalid side %d for unit %d", sp.Side, sp.ID)
		}
		if sp.UnitID == "" || sp.OwnerID == "" {
			return fmt.Errorf("unit %d missing unit_id or owner_id", sp.ID)
		}
		sideCount[sp.Side]++
	}
	if sideCount[0] != 3 || sideCount[1] != 3 {
		return fmt.Errorf("unbalanced sides: %v", sideCount)
	}
	return nil
}

func (m *GameService) MatchJoinAttempt(ctx context.Context, logger runtime.Logger, db *sql.DB, nk runtime.NakamaModule, dispatcher runtime.MatchDispatcher, tick int64, state interface{}, presence runtime.Presence, metadata map[string]string) (interface{}, bool, string) {
	s := state.(*GameState)

	userID := presence.GetUserId()
	if userID == "" {
		return s, false, "invalid presence"
	}

	// 白名单：只有开局 params 中登记的操控者才能进入
	if _, ok := s.Owners[userID]; !ok {
		logger.Warn("reject join: user %s is not an owner of this match", userID)
		return s, false, "not a participant"
	}

	// 已结束的对局不再接受入场
	if s.Phase == PhaseFinished {
		return s, false, "match finished"
	}

	// 断线重连：同一用户再次入场时由新 presence 接管，不再硬拒绝
	if _, ok := s.Joined[userID]; ok {
		logger.Info("rejoin: user %s replaces previous presence", userID)
	}

	return s, true, ""
}

func (m *GameService) MatchJoin(ctx context.Context, logger runtime.Logger, db *sql.DB, nk runtime.NakamaModule, dispatcher runtime.MatchDispatcher, tick int64, state interface{}, presences []runtime.Presence) interface{} {
	s := state.(*GameState)
	for _, p := range presences {
		s.Joined[p.GetUserId()] = struct{}{}
		logger.Info("user %s joined (%d/%d)", p.GetUserId(), len(s.Joined), len(s.Owners))
	}
	// 全员到齐且尚未开局，才广播开局与第一个回合
	if s.Phase == PhaseWaiting && len(s.Joined) == len(s.Owners) {
		startMatch(s, dispatcher, logger)
	}
	return s
}

func startMatch(s *GameState, dispatcher runtime.MatchDispatcher, logger runtime.Logger) {
	s.Phase = PhaseRunning
	s.Round = 1
	s.TurnIndex = 0

	broadcastJSON(dispatcher, logger, OpMatchStart, MatchStartPayload{
		Round:         s.Round,
		MapID:         s.Map.ID,
		MapName:       s.Map.Name,
		CurrentUnitID: s.Units[s.TurnIndex].ID,
		Units:         s.Units,
	})
	broadcastTurnStart(s, dispatcher, logger, onTurnStart(s, logger))
}

func broadcastTurnStart(s *GameState, dispatcher runtime.MatchDispatcher, logger runtime.Logger, effects []Effect) {
	u := s.Units[s.TurnIndex]
	broadcastJSON(dispatcher, logger, OpTurnStart, TurnStartPayload{
		Round:   s.Round,
		UnitID:  u.ID,
		OwnerID: u.OwnerID,
		Units:   snapshotUnits(s.Units),
		Effects: effects,
	})
}

// finishTurn 结束当前回合：先结算死亡与胜负，未结束才推进；后续超时跳过也复用此函数
func finishTurn(s *GameState, dispatcher runtime.MatchDispatcher, logger runtime.Logger) {
	s.IsSub = false
	s.Handled = make(map[int]*CollisionBroadcastPayload)
	if settleTurn(s, dispatcher, logger) {
		return
	}
	advanceTurn(s, dispatcher, logger)
}

// settleTurn 回合结算：负血单位判死、累计死亡、判定胜负并广播结算结果
// 返回 true 表示对局已结束
func settleTurn(s *GameState, dispatcher runtime.MatchDispatcher, logger runtime.Logger) bool {
	outcome, reason, dead := judgeMatch(s, logger)
	var effects []Effect
	effects = append(effects, onDeathCount(s, dead, logger)...)
	if outcome == OutcomeNone {
		effects = append(effects, onTurnSettle(s, logger)...)
	}
	if outcome != OutcomeNone {
		s.Phase = PhaseFinished
		logger.Info("match finished in round %d, outcome=%d reason=%d (deaths=%v)", s.Round, outcome, reason, s.Deaths)
	}
	broadcastJSON(dispatcher, logger, OpTurnEnd, TurnEndPayload{
		Round:   s.Round,
		Units:   snapshotUnits(s.Units),
		Deaths:  s.Deaths,
		Dead:    dead,
		Outcome: outcome,
		Reason:  reason,
		Effects: effects,
	})
	return outcome != OutcomeNone
}

// judgeMatch 统一的胜负判定：一次遍历完成死亡结算，再按击杀计数裁决
func judgeMatch(s *GameState, logger runtime.Logger) (Outcome, VictoryReason, []int) {
	dead := make([]int, 0, len(s.Units))
	for _, u := range s.Units {
		if u.Alive && u.Health <= 0 {
			u.Alive = false
			s.Deaths[u.Side]++
			dead = append(dead, u.ID)
			logger.Info("unit %d (side %d) eliminated in round %d", u.ID, u.Side, s.Round)
		}
	}

	// 胜负只由击杀计数决定：对方累计死亡数达到目标即获胜
	var won [2]bool
	for side := 0; side < 2; side++ {
		won[side] = s.Deaths[1-side] >= int(s.Map.WinTarget)
	}

	switch {
	case won[0] && won[1]:
		return OutcomeDraw, ReasonBothReached, dead
	case won[0]:
		return OutcomeSide0, ReasonReached, dead
	case won[1]:
		return OutcomeSide1, ReasonReached, dead
	case s.Map.MaxRound > 0 && s.Round >= int(s.Map.MaxRound):
		return OutcomeDraw, ReasonRoundLimit, dead
	default:
		return OutcomeNone, ReasonNone, dead
	}
}

// snapshotUnits 生成结算用的单位状态快照
func snapshotUnits(units []*model.GameUnit) []UnitSnapshot {
	out := make([]UnitSnapshot, 0, len(units))
	for _, u := range units {
		out = append(out, UnitSnapshot{ID: u.ID, Health: u.Health, Alive: u.Alive})
	}
	return out
}

// advanceTurn 先应用回合开始触发点（含场地复活），再后移指针，跳过阵亡单位，整轮走完则轮次 +1
func advanceTurn(s *GameState, dispatcher runtime.MatchDispatcher, logger runtime.Logger) {
	// 复活在此生效：保证刚阵亡的单位重新进入行动序列，不被指针跳过
	effects := onTurnStart(s, logger)
	total := len(s.Units)
	for i := 0; i < total; i++ {
		s.TurnIndex++
		if s.TurnIndex >= total {
			s.TurnIndex = 0
			s.Round++
		}
		if s.Units[s.TurnIndex].Alive {
			broadcastTurnStart(s, dispatcher, logger, effects)
			return
		}
	}
	// 防御性兜底：无复活 buff 且双方全灭时不应走到这里，仅保证对局能终止
	logger.Warn("no alive unit left in round %d, terminate match", s.Round)
	s.Phase = PhaseFinished
}

// broadcastJSON 统一序列化与广播；失败只记日志，不影响对局继续
func broadcastJSON(dispatcher runtime.MatchDispatcher, logger runtime.Logger, opCode int64, payload interface{}) {
	data, err := json.Marshal(payload)
	if err != nil {
		logger.Error("marshal op %d: %v", opCode, err)
		return
	}
	if err := dispatcher.BroadcastMessage(opCode, data, nil, nil, true); err != nil {
		logger.Error("broadcast op %d: %v", opCode, err)
	}	//广播消息
}

// sendJSON 序列化后仅发给指定 presence，用于点对点回执（重复碰撞只回给上报者）
func sendJSON(dispatcher runtime.MatchDispatcher, logger runtime.Logger, opCode int64, payload interface{}, presences []runtime.Presence) {
	data, err := json.Marshal(payload)
	if err != nil {
		logger.Error("marshal op %d: %v", opCode, err)
		return
	}
	if err := dispatcher.BroadcastMessage(opCode, data, presences, nil, true); err != nil {
		logger.Error("send op %d: %v", opCode, err)
	}
}

func (m *GameService) MatchLeave(ctx context.Context, logger runtime.Logger, db *sql.DB, nk runtime.NakamaModule, dispatcher runtime.MatchDispatcher, tick int64, state interface{}, presences []runtime.Presence) interface{} {
	s := state.(*GameState)
	for _, p := range presences {
		uid := p.GetUserId()
		delete(s.Joined, uid)
		logger.Info("user %s left match (%d/%d remaining)", uid, len(s.Joined), len(s.Owners))
		if s.Phase == PhaseRunning && s.Units[s.TurnIndex].OwnerID == uid {
			logger.Warn("current turn owner %s left; turn stalls until reconnect or timeout", uid)
		}
	}
	return s
}

func (m *GameService) MatchLoop(ctx context.Context, logger runtime.Logger, db *sql.DB, nk runtime.NakamaModule, dispatcher runtime.MatchDispatcher, tick int64, state interface{}, messages []runtime.MatchData) interface{} {
	s := state.(*GameState)
	for _, msg := range messages{
		switch msg.GetOpCode(){
			case OpActionSubmit:
				handleActionSubmit(s,logger,msg,dispatcher)
			case OpAction:
				handleAction(s, logger, msg, dispatcher)
			case OpEnd:
				handleEnd(s, logger, msg, dispatcher)
			default:
				logger.Warn("unknown op code %d from %s", msg.GetOpCode(), msg.GetUserId())
		}
	}
	// 对局结束后宽限约 1 秒再销毁，确保 OpTurnEnd 已送达；返回 nil 才会真正结束 match
	if s.Phase == PhaseFinished {
		if s.FinishTick < 0 {
			s.FinishTick = tick
		} else if tick-s.FinishTick >= gameTickRate {
			logger.Info("match finished, terminate at tick %d (round=%d deaths=%v)", tick, s.Round, s.Deaths)
			return nil
		}
	}
	return s
}

//todo
//校验基本合法性（回合数）
//客户端开发者自定义运动校验
//校验通过
//case此运动没上报过，计算伤害并调用buff，记录然后返回给指定客户端
//case上报过，直接把伤害和buff结果返回给指定的客户端
//注，如何实现buff：所有buff的触发依赖于碰撞或回合开始的一些固定节点，例如攻击力+2的buff，那么碰撞时临时调用buff，在公式内部等效增加面板攻击力，伤害公式留好buff的位置
//当然暂时不实现buff，不要考虑这些

// calcDamage 伤害 = 攻击者面板攻击力 + 双方 buff 修正，下限 0；面板 Attack 永不被改写
func calcDamage(s *GameState, res *CollisionResult, logger runtime.Logger) (int, []Effect) {
	if res.Attacker < 1 || res.Attacker > len(s.Units) {
		return 0, nil
	}
	attacker := s.Units[res.Attacker-1]
	r := runBuffs(s, res, model.TriggerDamageCalc, []int{res.Attacker, res.Victim}, 0, logger)
	dmg := attacker.Attack + r.Delta
	if dmg < 0 {
		dmg = 0
	}
	return dmg, r.Effects
}

// handleAction 碰撞处理：分类 → 结算伤害 → 广播；只有回合发起者的上报会走到这里
func handleAction(s *GameState, logger runtime.Logger, msg runtime.MatchData, dispatcher runtime.MatchDispatcher) {
	if s.Phase != PhaseRunning {
		logger.Warn("collision rejected: match not running")
		return
	}
	var p ActionPayload
	if err := json.Unmarshal(msg.GetData(), &p); err != nil {
		logger.Warn("collision rejected: bad payload: %v", err)
		return
	}
	// 幂等：Seq 是本回合碰撞序号，重复到达只回执、不重复扣血
	if p.Seq <= 0 {
		logger.Warn("collision rejected: invalid seq %d", p.Seq)
		return
	}
	// 过期碰撞：回合号不匹配说明来自旧回合，直接丢弃
	if p.Round != s.Round {
		logger.Warn("collision rejected: stale round %d (current %d)", p.Round, s.Round)
		return
	}
	// 顺序：必须先提交拉力（IsSub），才允许上报碰撞
	if !s.IsSub {
		logger.Warn("collision rejected: no action submitted this turn")
		return
	}
	if cached, ok := s.Handled[p.Seq]; ok {
		logger.Info("collision replay: seq=%d round=%d", p.Seq, p.Round)
		sendJSON(dispatcher, logger, OpActionResult, cached, []runtime.Presence{msg})
		return
	}
	if p.UnitA < 1 || p.UnitA > len(s.Units) || p.UnitB < 1 || p.UnitB > len(s.Units) {
		logger.Warn("collision rejected: invalid unit ids %d/%d", p.UnitA, p.UnitB)
		return
	}
	if p.UnitA == p.UnitB {
		logger.Warn("collision rejected: same unit %d", p.UnitA)
		return
	}
	// 只有回合发起者（当前行动单位的操控者）可以上传碰撞
	if msg.GetUserId() != s.Units[s.TurnIndex].OwnerID {
		logger.Warn("collision rejected: user %s is not the turn initiator", msg.GetUserId())
		return
	}
	// 阵亡单位已退场，不再参与任何碰撞
	if !s.Units[p.UnitA-1].Alive || !s.Units[p.UnitB-1].Alive {
		logger.Warn("collision rejected: dead unit involved %d/%d", p.UnitA, p.UnitB)
		return
	}

	res := classifyCollision(s, p.UnitA, p.UnitB)
	res.Round = s.Round

	out := &CollisionBroadcastPayload{
		Round:    s.Round,
		TurnUnit: s.Units[s.TurnIndex].ID,
		Kind:     res.Kind,
		UnitA:    res.UnitA,
		UnitB:    res.UnitB,
		Motion:   p.Motion,
	}
	// 碰撞结算：每个碰撞类型是一个独立触发点，函数名即触发位置
	switch res.Kind {
	case CollisionHostile:
		// 只有敌对碰撞产生伤害；血量实时扣减、允许为负，死亡统一留到回合结算判定
		attacker := s.Units[res.Attacker-1]
		victim := s.Units[res.Victim-1]
		out.Attacker = attacker.ID
		out.Victim = victim.ID
		out.Damage, out.Effects = calcDamage(s, res, logger)
		victim.Health -= out.Damage
		out.VictimHealth = victim.Health
		out.Effects = append(out.Effects, onHostileCollision(s, res, logger)...)
	case CollisionTurnSide:
		out.Effects = onTurnSideCollision(s, res, logger)
	case CollisionOtherSide:
		out.Effects = onOtherSideCollision(s, res, logger)
	}

	s.Handled[p.Seq] = out

	logger.Info("collision from %s: round=%d seq=%d kind=%d unit_a=%d unit_b=%d attacker=%d victim=%d damage=%d victim_health=%d effects=%d",
		msg.GetUserId(), out.Round, p.Seq, out.Kind, out.UnitA, out.UnitB, out.Attacker, out.Victim, out.Damage, out.VictimHealth, len(out.Effects))

	broadcastJSON(dispatcher, logger, OpActiontrans, out)
}

// classifyCollision 三分支判定碰撞归属，回合方由当前行动者决定
func classifyCollision(s *GameState, unitA, unitB int) *CollisionResult {
	a := s.Units[unitA-1]
	b := s.Units[unitB-1]
	turnSide := s.Units[s.TurnIndex].Side

	res := &CollisionResult{TurnSide: turnSide, UnitA: unitA, UnitB: unitB}
	switch {
	case a.Side == b.Side && a.Side == turnSide:
		res.Kind = CollisionTurnSide
	case a.Side == b.Side:
		res.Kind = CollisionOtherSide
	default:
		res.Kind = CollisionHostile
		if a.Side == turnSide {
			res.Attacker, res.Victim = a.ID, b.ID
		} else {
			res.Attacker, res.Victim = b.ID, a.ID
		}
	}
	return res
}

func handleEnd(s *GameState, logger runtime.Logger, msg runtime.MatchData, dispatcher runtime.MatchDispatcher) {
	if s.Phase != PhaseRunning {
		logger.Warn("end rejected: match not running")
		return
	}
	// 重复的 OpEnd 会因 IsSub 已为 false 被挡掉
	if !s.IsSub {
		logger.Warn("end rejected: no action submitted this turn")
		return
	}
	// 只有当前行动者的操控者才掌握全场是否静止，这个逻辑后面会根据实际情况改正，暂定
	if msg.GetUserId() != s.Units[s.TurnIndex].OwnerID {
		logger.Warn("end rejected: user %s is not owner of unit %d", msg.GetUserId(), s.Units[s.TurnIndex].ID)
		return
	}
	finishTurn(s, dispatcher, logger)
}

func handleActionSubmit(s *GameState, logger runtime.Logger, msg runtime.MatchData,dispatcher runtime.MatchDispatcher) {
	if s.Phase != PhaseRunning {
		logger.Warn("action rejected: match not running")
		return
	}
	// 本回合已提交过，拒绝重复提交，避免重复中转
	if s.IsSub {
		logger.Warn("action rejected: already submitted this turn")
		return
	}
	var p ActionSubmitPayload
	if err := json.Unmarshal(msg.GetData(), &p); err != nil {
		logger.Warn("action rejected: bad payload: %v", err)
		return
	}
	if p.UnitID < 1 || p.UnitID > len(s.Units) {
		logger.Warn("action rejected: invalid unit %d", p.UnitID)
		return
	}
	u := s.Units[p.UnitID-1]
	if u.OwnerID != msg.GetUserId() {
		logger.Warn("action rejected: unit %d not owned by %s", p.UnitID, msg.GetUserId())
		return
	}
	if u.ID != s.Units[s.TurnIndex].ID {
		logger.Warn("action rejected: not unit %d's turn", p.UnitID)
		return
	}
	// 先置位再中转：广播失败不回滚，避免客户端重试造成二次中转
	s.IsSub = true
	logger.Info("action accepted: unit=%d pull=%.2f dir=%.2f", p.UnitID, p.Pull, p.Direction)

	broadcastJSON(dispatcher, logger, OpActionSubmittrans, ActionTransPayload{
		Round:     s.Round,
		UnitID:    p.UnitID,
		Pull:      p.Pull,
		Direction: p.Direction,
	})
}

func (m *GameService) MatchTerminate(ctx context.Context, logger runtime.Logger, db *sql.DB, nk runtime.NakamaModule, dispatcher runtime.MatchDispatcher, tick int64, state interface{}, graceSeconds int) interface{} {
	if s, ok := state.(*GameState); ok {
		logger.Info("match terminate: phase=%d round=%d deaths=%v grace=%ds", s.Phase, s.Round, s.Deaths, graceSeconds)
	} else {
		logger.Info("match terminate: state missing, grace=%ds", graceSeconds)
	}
	return nil
}

func (m *GameService) MatchSignal(ctx context.Context, logger runtime.Logger, db *sql.DB, nk runtime.NakamaModule, dispatcher runtime.MatchDispatcher, tick int64, state interface{}, data string) (interface{}, string) {
	return state, ""
}

