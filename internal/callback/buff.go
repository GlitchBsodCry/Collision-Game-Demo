package callback

import (
	"fmt"

	"github.com/GlitchBsodCry/Game/config"
	"github.com/GlitchBsodCry/Game/model"
	"github.com/heroiclabs/nakama-common/runtime"
)

// EffectType 一次 buff 产出效果的类别；通道统一用 Effect，类型由数据区分
type EffectType string

const (
	EffectHeal       EffectType = "heal"
	EffectDamage     EffectType = "damage"
	EffectStatMod    EffectType = "stat_mod"
	EffectAttachBuff EffectType = "attach_buff"
	EffectRevive     EffectType = "revive"
)

// Effect 一次由 buff 产生的效果，随碰撞广播下发并进入幂等缓存
type Effect struct {
	Type        EffectType `json:"type"`
	Source      int        `json:"source"`
	Target      int        `json:"target"`
	Value       int        `json:"value"`
	HealthAfter int        `json:"health_after,omitempty"` // 仅血量类效果有意义
	BuffID      string     `json:"buff_id,omitempty"`
}

// BuffInstance 挂在某个单位身上的 buff 运行时实例；Stacks 为真实层数，同来源重复授予时累加
type BuffInstance struct {
	BuffID   string
	Source   int
	Holder   int
	Stacks   int
	Triggers []model.BuffTrigger
	Def      *model.Buff
}

// Param 读取配置参数并按层数放大，层数至少按 1 计
func (b *BuffInstance) Param(key string) int {
	if b == nil || b.Def == nil {
		return 0
	}
	stacks := b.Stacks
	if stacks < 1 {
		stacks = 1
	}
	return int(b.Def.Params[key]) * stacks
}

// pendingAttach 一次待应用的挂载请求；遍历结束后统一合并，避免边遍历边改切片
type pendingAttach struct {
	BuffID string
	Source int
	Holder int
	Stacks int
}

// BuffContext 一次 buff 触发时可用的全部上下文
type BuffContext struct {
	State    *GameState
	Kind     CollisionKind
	UnitA    int
	UnitB    int
	Attacker int
	Victim   int
	Holder   int
	Dead     int
	Instance *BuffInstance
	Effects  []Effect
	Pending  []pendingAttach
	Delta    int
	Logger   runtime.Logger
}

// ModifyDamage 向本次伤害结算贡献一个加减值；可为负，最终伤害由调用方保证不为负
func (c *BuffContext) ModifyDamage(delta int) {
	if delta == 0 {
		return
	}
	c.Delta += delta
	c.Effects = append(c.Effects, Effect{
		Type:   EffectStatMod,
		Source: c.Instance.Source,
		Target: c.Attacker,
		Value:  delta,
		BuffID: c.Instance.BuffID,
	})
}

// AttachBuff 给目标授予 buff：同来源同 buff 合并层数，不同来源各自独立成实例
func (c *BuffContext) AttachBuff(targetID int, buffID string, stacks int) {
	if stacks <= 0 || c.State.Buffs[buffID] == nil {
		return
	}
	c.Pending = append(c.Pending, pendingAttach{BuffID: buffID, Source: c.Instance.Source, Holder: targetID, Stacks: stacks})
	c.Effects = append(c.Effects, Effect{
		Type:   EffectAttachBuff,
		Source: c.Instance.Source,
		Target: targetID,
		Value:  stacks,
		BuffID: buffID,
	})
}

func (c *BuffContext) Unit(id int) *model.GameUnit {
	if id < 1 || id > len(c.State.Units) {
		return nil
	}
	return c.State.Units[id-1]
}

// Heal 把治疗量写进目标单位：封顶 MaxHealth，记录实际生效量；不触碰 Alive，死亡仍由回合结算判定
func (c *BuffContext) Heal(targetID, amount int) {
	if amount <= 0 {
		return
	}
	u := c.Unit(targetID)
	if u == nil || !u.Alive {
		return
	}
	before := u.Health
	u.Health += amount
	if u.Health > u.MaxHealth {
		u.Health = u.MaxHealth
	}
	applied := u.Health - before
	if applied <= 0 {
		return
	}
	c.Effects = append(c.Effects, Effect{
		Type:        EffectHeal,
		Source:      c.Instance.Source,
		Target:      targetID,
		Value:       applied,
		HealthAfter: u.Health,
		BuffID:      c.Instance.BuffID,
	})
}

// Damage 把伤害写进目标单位：允许为负，不触碰 Alive，死亡仍由回合结算判定
func (c *BuffContext) Damage(targetID, amount int) {
	if amount <= 0 {
		return
	}
	u := c.Unit(targetID)
	if u == nil || !u.Alive {
		return
	}
	u.Health -= amount
	c.Effects = append(c.Effects, Effect{
		Type:        EffectDamage,
		Source:      c.Instance.Source,
		Target:      targetID,
		Value:       amount,
		HealthAfter: u.Health,
		BuffID:      c.Instance.BuffID,
	})
}

// BuffHandler buff 的行为实现：自行校验是否触发，再通过 ctx 写入结果
type BuffHandler func(ctx *BuffContext)

var buffHandlers = map[string]BuffHandler{}

// buffRequiredParams 每个 buff 必须存在的配置参数名；装配时缺失即 fail-fast
var buffRequiredParams = map[string][]string{}

func init() {
	registerBuff("reHP_to_teammate", doctorHealOnFriendlyCollision, "heal")
	registerBuff("re_damage", shieldReflectOnHostileCollision, "damage")
	registerBuff("atk_up_to_teammate", sageGrantAtkOnFriendlyCollision, "stacks")
	registerBuff("atk_up", flatDamageDelta, "delta")
	registerBuff("atk_up_self", flatDamageDelta, "delta")
	registerBuff("last_stand", warriorOnDeathCount, "heal", "stacks")
	registerBuff(config.BuffCanRelife, mapReviveOnTurnStart)
}

func registerBuff(id string, h BuffHandler, requiredParams ...string) {
	if id == "" || h == nil {
		return
	}
	buffHandlers[id] = h
	buffRequiredParams[id] = requiredParams
}

func hasBuffHandler(id string) bool {
	_, ok := buffHandlers[id]
	return ok
}

// runBuffHandler 隔离单个 handler 的 panic：坏 buff 只让本次不生效，不拖垮整局
func runBuffHandler(h BuffHandler, ctx *BuffContext) {
	defer func() {
		if r := recover(); r != nil {
			if ctx.Logger != nil {
				ctx.Logger.Error("buff %s panicked: %v", ctx.Instance.BuffID, r)
			}
		}
	}()
	h(ctx)
}

// buildInitialUnitBuff 按单位模板重建它的初始被动实例；开局装配与复活重建共用同一份规则
func buildInitialUnitBuff(u *model.GameUnit, templates map[string]*model.UnitTemplate, buffs map[string]*model.Buff) ([]*BuffInstance, error) {
	t := templates[u.UnitID]
	if t == nil || t.PassiveSkill == "" {
		return nil, nil
	}
	def := buffs[t.PassiveSkill]
	if def == nil {
		return nil, fmt.Errorf("buff %s referenced but not found", t.PassiveSkill)
	}
	if !hasBuffHandler(def.ID) {
		return nil, fmt.Errorf("buff %s has no registered handler", def.ID)
	}
	for _, p := range buffRequiredParams[def.ID] {
		if _, ok := def.Params[p]; !ok {
			return nil, fmt.Errorf("buff %s missing required param %q", def.ID, p)
		}
	}
	return []*BuffInstance{{
		BuffID:   def.ID,
		Source:   u.ID,
		Holder:   u.ID,
		Stacks:   1,
		Triggers: def.Triggers,
		Def:      def,
	}}, nil
}

// buildUnitBuffs 把每个单位自身的被动 buff 挂到它自己身上；装配永远 self
func buildUnitBuffs(units []*model.GameUnit, templates map[string]*model.UnitTemplate, buffs map[string]*model.Buff) (map[int][]*BuffInstance, error) {
	unitBuffs := make(map[int][]*BuffInstance, len(units))
	for _, u := range units {
		list, err := buildInitialUnitBuff(u, templates, buffs)
		if err != nil {
			return nil, err
		}
		if len(list) > 0 {
			unitBuffs[u.ID] = list
		}
	}
	return unitBuffs, nil
}

// 以下三个碰撞触发点各自唯一：函数名即触发位置，调用点一眼可辨

// buffResult 一次触发点的汇总：下发的 Effect 与伤害修正累计值
type buffResult struct {
	Effects []Effect
	Delta   int
}

func onTurnSideCollision(s *GameState, res *CollisionResult, logger runtime.Logger) []Effect {
	return runBuffs(s, res, model.TriggerCollisionTurnSide, []int{res.UnitA, res.UnitB}, 0, logger).Effects
}

func onOtherSideCollision(s *GameState, res *CollisionResult, logger runtime.Logger) []Effect {
	return runBuffs(s, res, model.TriggerCollisionOtherSide, []int{res.UnitA, res.UnitB}, 0, logger).Effects
}

func onHostileCollision(s *GameState, res *CollisionResult, logger runtime.Logger) []Effect {
	return runBuffs(s, res, model.TriggerCollisionHostile, []int{res.UnitA, res.UnitB}, 0, logger).Effects
}

// onTurnSettle 回合死亡结算触发点：死亡判定完成后调用，遍历全部单位，与碰撞无关
func onTurnSettle(s *GameState, logger runtime.Logger) []Effect {
	participants := make([]int, 0, len(s.Units))
	for _, u := range s.Units {
		participants = append(participants, u.ID)
	}
	return runBuffs(s, nil, model.TriggerTurnSettle, participants, 0, logger).Effects
}

// onDeathCount 死亡计数触发点：本回合每新死一个单位调用一次，遍历全部单位
func onDeathCount(s *GameState, dead []int, logger runtime.Logger) []Effect {
	if len(dead) == 0 {
		return nil
	}
	participants := make([]int, 0, len(s.Units))
	for _, u := range s.Units {
		participants = append(participants, u.ID)
	}
	var out []Effect
	for _, id := range dead {
		out = append(out, runBuffs(s, nil, model.TriggerDeathCount, participants, id, logger).Effects...)
	}
	return out
}

// onTurnStart 回合开始触发点：先跑各单位身上的 turn_start buff，再跑场地 buff（Holder=0）
func onTurnStart(s *GameState, logger runtime.Logger) []Effect {
	participants := make([]int, 0, len(s.Units))
	for _, u := range s.Units {
		participants = append(participants, u.ID)
	}
	out := runBuffs(s, nil, model.TriggerTurnStart, participants, 0, logger).Effects
	if s.MapBuff != nil && hasTrigger(s.MapBuff, model.TriggerTurnStart) {
		if h, ok := buffHandlers[s.MapBuff.BuffID]; ok {
			ctx := &BuffContext{State: s, Holder: 0, Instance: s.MapBuff, Logger: logger}
			runBuffHandler(h, ctx)
			out = append(out, ctx.Effects...)
			applyPending(s, ctx.Pending)
		}
	}
	return out
}

// runBuffs 唯一的触发点遍历：对每个参与者身上匹配该触发点的实例调用一次 handler，汇总效果并统一应用挂载
func runBuffs(s *GameState, res *CollisionResult, trigger model.BuffTrigger, participants []int, dead int, logger runtime.Logger) buffResult {
	var out buffResult
	var pending []pendingAttach
	for _, uid := range participants {
		for _, inst := range s.UnitBuffs[uid] {
			if inst == nil || !hasTrigger(inst, trigger) {
				continue
			}
			h, ok := buffHandlers[inst.BuffID]
			if !ok {
				continue
			}
			ctx := &BuffContext{
				State:    s,
				Holder:   uid,
				Dead:     dead,
				Instance: inst,
				Logger:   logger,
			}
			if res != nil {
				ctx.Kind = res.Kind
				ctx.UnitA = res.UnitA
				ctx.UnitB = res.UnitB
				ctx.Attacker = res.Attacker
				ctx.Victim = res.Victim
			}
			runBuffHandler(h, ctx)
			out.Effects = append(out.Effects, ctx.Effects...)
			out.Delta += ctx.Delta
			pending = append(pending, ctx.Pending...)
		}
	}
	applyPending(s, pending)
	return out
}

// applyPending 遍历结束后统一挂载：同来源同 buff 累加层数，不同来源各自独立成实例
func applyPending(s *GameState, pending []pendingAttach) {
	for _, p := range pending {
		def := s.Buffs[p.BuffID]
		if def == nil || p.Stacks <= 0 {
			continue
		}
		list := s.UnitBuffs[p.Holder]
		merged := false
		for _, inst := range list {
			if inst != nil && inst.BuffID == p.BuffID && inst.Source == p.Source {
				inst.Stacks += p.Stacks
				merged = true
				break
			}
		}
		if !merged {
			list = append(list, &BuffInstance{
				BuffID:   p.BuffID,
				Source:   p.Source,
				Holder:   p.Holder,
				Stacks:   p.Stacks,
				Triggers: def.Triggers,
				Def:      def,
			})
		}
		s.UnitBuffs[p.Holder] = list
	}
}

func hasTrigger(inst *BuffInstance, t model.BuffTrigger) bool {
	for _, x := range inst.Triggers {
		if x == t {
			return true
		}
	}
	return false
}

// otherUnit 返回碰撞双方中除 holder 之外的另一方，holder 不在其中则返回 0
func otherUnit(ctx *BuffContext) int {
	switch ctx.Holder {
	case ctx.UnitA:
		return ctx.UnitB
	case ctx.UnitB:
		return ctx.UnitA
	}
	return 0
}

// doctorHealOnFriendlyCollision 医师：己方回合与队友碰撞时为其回血，由 ctx.Heal 保证不超上限
func doctorHealOnFriendlyCollision(ctx *BuffContext) {
	if ctx.Kind != CollisionTurnSide {
		return
	}
	other := otherUnit(ctx)
	if other == 0 {
		return
	}
	holder := ctx.Unit(ctx.Holder)
	target := ctx.Unit(other)
	if holder == nil || target == nil || holder.Side != target.Side {
		return
	}
	ctx.Heal(other, ctx.Instance.Param("heal"))
}

// shieldReflectOnHostileCollision 护盾：被敌方撞击（自身为受击方）后对敌方造成固定伤害
func shieldReflectOnHostileCollision(ctx *BuffContext) {
	if ctx.Kind != CollisionHostile {
		return
	}
	if ctx.Holder != ctx.Victim {
		return
	}
	attacker := ctx.Unit(ctx.Attacker)
	if attacker == nil || !attacker.Alive {
		return
	}
	ctx.Damage(ctx.Attacker, ctx.Instance.Param("damage"))
}

// sageGrantAtkOnFriendlyCollision 贤者：己方回合碰撞队友时，给队友授予攻击修正层
func sageGrantAtkOnFriendlyCollision(ctx *BuffContext) {
	if ctx.Kind != CollisionTurnSide {
		return
	}
	target := otherUnit(ctx)
	if target == 0 {
		return
	}
	holder := ctx.Unit(ctx.Holder)
	t := ctx.Unit(target)
	if holder == nil || t == nil || holder.Side != t.Side {
		return
	}
	stacks := ctx.Instance.Param("stacks")
	if stacks < 1 {
		stacks = 1
	}
	ctx.AttachBuff(target, "atk_up", stacks)
}

// flatDamageDelta 攻击修正：仅当持有者是本次攻击的攻击者时，按层数贡献加减值
func flatDamageDelta(ctx *BuffContext) {
	if ctx.Kind != CollisionHostile || ctx.Holder != ctx.Attacker {
		return
	}
	ctx.ModifyDamage(ctx.Instance.Param("delta"))
}

// mapReviveOnTurnStart 场地复活：回合开始时让所有阵亡单位满血复活，buff 重置回初始被动
func mapReviveOnTurnStart(ctx *BuffContext) {
	for _, u := range ctx.State.Units {
		if u.Alive {
			continue
		}
		u.Health = u.MaxHealth
		u.Alive = true
		list, err := buildInitialUnitBuff(u, ctx.State.Templates, ctx.State.Buffs)
		if err != nil {
			if ctx.Logger != nil {
				ctx.Logger.Error("revive unit %d: %v", u.ID, err)
			}
			list = nil
		}
		if len(list) > 0 {
			ctx.State.UnitBuffs[u.ID] = list
		} else {
			delete(ctx.State.UnitBuffs, u.ID)
		}
		ctx.Effects = append(ctx.Effects, Effect{
			Type:        EffectRevive,
			Source:      0,
			Target:      u.ID,
			Value:       u.MaxHealth,
			HealthAfter: u.Health,
			BuffID:      ctx.Instance.BuffID,
		})
	}
}

// warriorOnDeathCount 战士：己方每死亡一个单位（含复活后再次死亡）触发一次，回复固定生命并叠一层独立攻击修正
func warriorOnDeathCount(ctx *BuffContext) {
	holder := ctx.Unit(ctx.Holder)
	if holder == nil || !holder.Alive {
		return
	}
	dead := ctx.Unit(ctx.Dead)
	if dead == nil || dead.Side != holder.Side {
		return
	}
	ctx.Heal(ctx.Holder, ctx.Instance.Param("heal"))
	ctx.AttachBuff(ctx.Holder, "atk_up_self", ctx.Instance.Param("stacks"))
}
