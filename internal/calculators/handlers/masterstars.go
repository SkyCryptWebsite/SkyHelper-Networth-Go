package handlers

import (
	"fmt"
	"strconv"

	"github.com/SkyCryptWebsite/SkyHelper-Networth-Go/internal/constants"
	"github.com/SkyCryptWebsite/SkyHelper-Networth-Go/internal/models"
)

type MasterStarsHandler struct{}

func (h MasterStarsHandler) IsCosmetic() bool {
	return false
}

// parseLevel reads a level Hypixel stores as a number or as a string that may end in a letter. 0 when there is none.
func parseLevel(value any) int {
	if value == nil {
		return 0
	}

	text := fmt.Sprintf("%v", value)
	if parsed, err := strconv.Atoi(text); err == nil {
		return parsed
	}
	if text == "" {
		return 0
	}

	parsed, err := strconv.Atoi(text[:len(text)-1])
	if err != nil {
		return 0
	}
	return parsed
}

func getUpgradeLevel(item *models.NetworthItem) int {
	return max(parseLevel(item.ExtraAttributes.DungeonItemLevel), parseLevel(item.ExtraAttributes.UpgradeLevel))
}

func (h MasterStarsHandler) Applies(item *models.NetworthItem) bool {
	return item.SkyblockItem != nil && len(item.SkyblockItem.UpgradeCosts) > 0 && getUpgradeLevel(item) > 5
}

func (h MasterStarsHandler) Calculate(item *models.NetworthItem, prices map[string]float64) {
	upgradeLevel := getUpgradeLevel(item) - 5
	starsUsed := min(upgradeLevel, 5)

	if len(item.SkyblockItem.UpgradeCosts) <= 5 {
		for i := range starsUsed {
			starId := constants.MASTER_STARS[i]
			calculationData := models.CalculationData{
				Id:    starId,
				Type:  "MASTER_STAR",
				Price: prices[starId] * constants.APPLICATION_WORTH["masterStar"],
				Count: 1,
			}

			item.Price += calculationData.Price
			item.Calculation = append(item.Calculation, calculationData)
		}
	}

}
