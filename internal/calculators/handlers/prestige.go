package handlers

import (
	"github.com/SkyCryptWebsite/SkyHelper-Networth-Go/internal/constants"
	"github.com/SkyCryptWebsite/SkyHelper-Networth-Go/internal/lib"
	"github.com/SkyCryptWebsite/SkyHelper-Networth-Go/internal/models"
)

type PrestigeHandler struct{}

func (h PrestigeHandler) IsCosmetic() bool {
	return false
}

func (h PrestigeHandler) Applies(item *models.NetworthItem) bool {
	_, ok := constants.PRESTIGES[item.ItemId]
	return ok
}

func (h PrestigeHandler) Calculate(item *models.NetworthItem, prices map[string]float64) {
	if prices[item.ItemId] > 0 {
		return
	}

	for _, prestigeItem := range constants.PRESTIGES[item.ItemId] {
		foundItem := lib.GetItem(prestigeItem)
		if foundItem == nil {
			foundItem = &models.HypixelItem{}
		}

		if len(foundItem.UpgradeCosts) > 0 {
			item.Price += getStarCosts(item, foundItem.UpgradeCosts, prestigeItem)
		}

		if len(foundItem.Prestige.Costs) > 0 {
			upgradeCostsv2 := [][]models.UpgradeCost{foundItem.Prestige.Costs} // Wrapped to match types (less work for fn and types)
			item.Price += getStarCosts(item, upgradeCostsv2, prestigeItem)

		}

		if prices[prestigeItem] > 0 {
			calculationData := models.CalculationData{
				Id:    prestigeItem,
				Type:  "BASE_PRESTIGE_ITEM",
				Price: prices[prestigeItem],
				Count: 1,
			}
			item.Price += calculationData.Price
			item.Calculation = append(item.Calculation, calculationData)
			break
		}
	}
}
