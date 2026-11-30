package config

import "github.com/GlitchBsodCry/Game/model"

const CurrentConfigVersion = 11

// BuffCanRelife 场地复活 buff：地图 Mapbuffid 指向它即启用阵亡复活
const BuffCanRelife = "canrelife"

// AlwaysLoadedBuffIDs 不挂在单位模板上、只在运行时被授予的 buff，开局一律预加载
var AlwaysLoadedBuffIDs = []string{"atk_up", "atk_up_self"}

func PredefinedMaps() []*model.MapMeta {
	return []*model.MapMeta{
		{
			ID:          "map_arena_elimination",
			Name:        "竞技场·歼灭",
			Mode:        "elimination",
			WinTarget:   3, // 歼灭模式，全部消灭即为胜利，此处设为3（敌方单位数）
			MaxRound:    20, // 回合上限，防止僵持
			Description: "消灭所有敌方单位即可获胜",
			Thumbnail:   "",
		},
		{
			ID:          "map_arena_killcount",
			Name:        "竞技场·计数",
			Mode:        "kill_count",
			WinTarget:   10, // 击杀10个敌方单位获胜，buff是能复活
			MaxRound:    30, // 回合上限，防止僵持
			Description: "率先击杀10个敌方单位即可获胜",
			Thumbnail:   "",
		},
	}
}

func PredefinedUnits() []*model.UnitTemplate {
	return []*model.UnitTemplate{
		{
			ID:           "unit_warrior",
			Name:         "战士",
			Speed:        100.0,
			Health:       35,
			Attack:       12,
			PassiveSkill: "last_stand",
			PassiveDesc:  "己方死亡计数每+1就恢复固定生命值，攻击力增加",
			Size:		  10,
			Icon:         "",
		},
		{
			ID:           "unit_doctor",
			Name:         "医师",
			Speed:        80.0,
			Health:       30,
			Attack:       8,
			PassiveSkill: "reHP_to_teammate",
			PassiveDesc:  "我方回合碰撞队友后为其增加生命值",
			Size:		  10,
			Icon:         "",
		},
		{
			ID:           "unit_shield",
			Name:         "保护者",
			Speed:        60.0,
			Health:       50,
			Attack:       5,
			PassiveSkill: "re_damage",
			PassiveDesc:  "敌方回合被敌方碰撞对敌方造成固定伤害",
			Size:		  15,
			Icon:         "",
		},
		{
			ID:           "unit_sage",
			Name:         "贤者",
			Speed:        100.0,
			Health:       25,
			Attack:       10,
			PassiveSkill: "atk_up_to_teammate",
			PassiveDesc:  "己方回合碰撞队友时为其附加攻击修正，可叠加",
			Size:		  15,
			Icon:         "",
		},
	}
}

func PredefinedBuffs() []*model.Buff {
	return []*model.Buff{
		{
			ID:       "reHP_to_teammate",
			Name:     "医者仁心",
			Desc:     "己方回合与队友碰撞时为其恢复生命值",
			Triggers: []model.BuffTrigger{model.TriggerCollisionTurnSide},
			Params:   map[string]float64{"heal": 8},
		},
		{
			ID:       "re_damage",
			Name:     "荆棘之甲",
			Desc:     "被敌方撞击后对敌方造成固定伤害",
			Triggers: []model.BuffTrigger{model.TriggerCollisionHostile},
			Params:   map[string]float64{"damage": 5},
		},
		{
			ID:       "atk_up_to_teammate",
			Name:     "传功",
			Desc:     "己方回合碰撞队友时，为其附加一层攻击修正",
			Triggers: []model.BuffTrigger{model.TriggerCollisionTurnSide},
			Params:   map[string]float64{"stacks": 1},
		},
		{
			ID:       "atk_up",
			Name:     "攻击修正",
			Desc:     "攻击结算时修正伤害，按层叠加，可为负",
			Triggers: []model.BuffTrigger{model.TriggerDamageCalc},
			Params:   map[string]float64{"delta": 2},
		},
		{
			ID:       "last_stand",
			Name:     "背水一战",
			Desc:     "己方死亡计数每+1，回复固定生命值并叠加一层攻击修正",
			Triggers: []model.BuffTrigger{model.TriggerDeathCount},
			Params:   map[string]float64{"heal": 8, "stacks": 1},
		},
		{
			ID:       "atk_up_self",
			Name:     "孤军攻击修正",
			Desc:     "攻击结算时修正伤害，按层叠加，与贤者的攻击修正各自独立",
			Triggers: []model.BuffTrigger{model.TriggerDamageCalc},
			Params:   map[string]float64{"delta": 2},
		},
		{
			ID:       BuffCanRelife,
			Name:     "战场复生",
			Desc:     "阵亡单位在下一回合开始时满血复活，buff 回到初始状态",
			Triggers: []model.BuffTrigger{model.TriggerTurnStart},
			Params:   map[string]float64{},
		},
	}
}

func PredefMapsInGame() []*model.MapGame {
	return []*model.MapGame{
		{
			ID:          "map_arena_elimination",
			Name:        "竞技场·歼灭",
			Mode:        "elimination",
			WinTarget:   3, // 歼灭模式，全部消灭即为胜利，此处设为3（敌方单位数）
			MaxRound:    20, // 回合上限，防止僵持
			Cof: 		 10,	//需要客户端实验确定数值，目前只占位
			Mapbuffid: 	 "",	//无
		},
		{
			ID:          "map_arena_killcount",
			Name:        "竞技场·计数",
			Mode:        "kill_count",
			WinTarget:   10, // 击杀10个敌方单位获胜
			MaxRound:    30, // 回合上限，防止僵持
			Cof: 		 10,	//需要客户端实验确定数值，目前只占位
			Mapbuffid: 	 BuffCanRelife,	//能复活
		},
	}
}
