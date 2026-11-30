package model

type UnitTemplate struct {
	ID           string  `json:"id"`
	Name         string  `json:"name"`
	Speed        float64 `json:"speed"`
	Health       int8 `json:"health"`
	Attack       int8 `json:"attack"`
	PassiveSkill string  `json:"passive_skill"`
	PassiveDesc  string  `json:"passive_desc"`
	Size		 uint8	`json:"size"`
	Icon         string  `json:"icon,omitempty"`
}

func (u *UnitTemplate) GetID() string { return u.ID }

