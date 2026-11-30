package model

// GameUnit 是对局内的单位运行时状态：由单位模板与匹配结果合成，之后不再读取存储
type GameUnit struct {
	ID        int     `json:"id"`       // 局内序号 1-6，决定行动次序
	UnitID    string  `json:"unit_id"`  // 单位模板 ID
	OwnerID   string  `json:"owner_id"` // 操控者
	Side      int     `json:"side"`     // 阵营 0/1
	Name      string  `json:"name"`
	MaxHealth int     `json:"max_health"`
	Health    int     `json:"health"`	//模板里面受限于127，对局内不受限
	Attack    int     `json:"attack"`
	Speed     float64 `json:"speed"` // 面板速度
	Size      uint8   `json:"size"`
	Alive     bool    `json:"alive"`
}

