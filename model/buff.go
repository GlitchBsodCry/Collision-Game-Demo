package model

import "fmt"

// BuffTrigger 是 buff 关心的触发类型，用字符串存储，避免与 callback 包形成循环依赖
type BuffTrigger string

const (
	TriggerCollisionTurnSide  BuffTrigger = "collision_turn_side"
	TriggerCollisionOtherSide BuffTrigger = "collision_other_side"
	TriggerCollisionHostile   BuffTrigger = "collision_hostile"
	TriggerDamageCalc         BuffTrigger = "damage_calc"
	TriggerTurnSettle         BuffTrigger = "turn_settle"
	TriggerDeathCount         BuffTrigger = "death_count"
	TriggerTurnStart          BuffTrigger = "turn_start"
)

var validTriggers = map[BuffTrigger]struct{}{
	TriggerCollisionTurnSide:  {},
	TriggerCollisionOtherSide: {},
	TriggerCollisionHostile:   {},
	TriggerDamageCalc:         {},
	TriggerTurnSettle:         {},
	TriggerDeathCount:         {},
	TriggerTurnStart:          {},
}

// Buff 是写入存储的 buff 定义：只有数据，行为在代码里按 ID 注册
type Buff struct {
	ID       string             `json:"id"`
	Name     string             `json:"name"`
	Desc     string             `json:"desc"`
	Triggers []BuffTrigger      `json:"triggers"`
	Params   map[string]float64 `json:"params"`
}

func (b *Buff) GetID() string { return b.ID }

// Validate 校验 buff 定义的结构合法性，供加载时 fail-fast 使用
func (b *Buff) Validate() error {
	if b.ID == "" {
		return fmt.Errorf("buff id is empty")
	}
	if len(b.Triggers) == 0 {
		return fmt.Errorf("buff %s has no triggers", b.ID)
	}
	for _, t := range b.Triggers {
		if _, ok := validTriggers[t]; !ok {
			return fmt.Errorf("buff %s has unknown trigger %q", b.ID, t)
		}
	}
	return nil
}

