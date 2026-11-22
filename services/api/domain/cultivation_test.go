package domain_test

import (
	"errors"
	"testing"

	"github.com/JohnnyMatteus/garden-iot/services/api/domain"
)

func validCultivation() domain.Cultivation {
	return domain.Cultivation{Crop: "tomato", Stage: "mid", AreaM2: 2, FlowLpm: 4, Lat: -23.5, Lon: -46.6, MoistureThresholdPct: 35}
}

func TestCultivationValidate(t *testing.T) {
	if err := validCultivation().Validate(); err != nil {
		t.Fatal(err)
	}
	for name, mut := range map[string]func(*domain.Cultivation){
		"cultura":   func(c *domain.Cultivation) { c.Crop = "banana" },
		"estágio":   func(c *domain.Cultivation) { c.Stage = "x" },
		"progresso": func(c *domain.Cultivation) { c.StageProgress = 1.5 },
		"área":      func(c *domain.Cultivation) { c.AreaM2 = 0 },
		"vazão":     func(c *domain.Cultivation) { c.FlowLpm = -1 },
		"latitude":  func(c *domain.Cultivation) { c.Lat = 91 },
		"umidade":   func(c *domain.Cultivation) { c.MoistureThresholdPct = 101 },
	} {
		c := validCultivation()
		mut(&c)
		if err := c.Validate(); !errors.Is(err, domain.ErrInvalidInput) {
			t.Errorf("%s: esperava entrada inválida, veio %v", name, err)
		}
	}
}
