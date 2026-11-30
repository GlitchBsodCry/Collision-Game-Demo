package model

type MapMeta struct {   //给玩家匹配来看的地图数据
    ID          string `json:"id"`
    Name        string `json:"name"`
    Mode        string `json:"mode"`          // "elimination" 或 "kill_count"
    WinTarget   uint8    `json:"win_target"`    // 击杀数量模式下目标数，歼灭模式填3
    MaxRound    uint16   `json:"max_round"`     // 回合上限，0 表示不限，达到即判平局
    Description string `json:"description"`
    Thumbnail   string `json:"thumbnail"`     // 预览图URL（可选）
}

func (m *MapMeta) GetID() string { return m.ID }

type MapGame struct{    //局内地图数据
    ID          string `json:"id"`
    Name        string `json:"name"`
    Mode        string `json:"mode"`          // "elimination" 或 "kill_count"
    WinTarget   uint8  `json:"win_target"`    // 击杀数量模式下目标数，歼灭模式填3
    MaxRound    uint16 `json:"max_round"`     // 回合上限，0 表示不限，达到即判平局
    Cof         float64  `json:"cof"`           // 摩擦力
    Mapbuffid   string `json:"mapbuffid"`     // 场地buff的id
}

