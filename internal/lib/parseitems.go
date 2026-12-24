package lib

import (
	"fmt"
	"strings"

	skycrypttypes "github.com/SkyCryptWebsite/SkyCrypt-Types"
	"github.com/SkyCryptWebsite/SkyHelper-Networth-Go/internal/models"
)

func ParseItems(profileData *skycrypttypes.Member, museumData *skycrypttypes.Museum) (*models.ParsedItems, error) {
	sharedInventory := profileData.SharedInventory
	inventory := profileData.Inventory
	if inventory == nil {
		inventory = &skycrypttypes.Inventory{}
	}

	itemsToDecode := map[string]string{
		"armor":                   inventory.Armor.Data,
		"equipment":               inventory.Equipment.Data,
		"inventory":               inventory.Inventory.Data,
		"enderchest":              inventory.Enderchest.Data,
		"accessories":             inventory.BagContents.TalismanBag.Data,
		"personal_vault":          inventory.PersonalVault.Data,
		"fishing_bag":             inventory.BagContents.FishingBag.Data,
		"potion_bag":              inventory.BagContents.PotionBag.Data,
		"sacks_bag":               inventory.BagContents.SacksBag.Data,
		"candy_inventory":         sharedInventory.CandyInventory.Data,
		"carnival_mask_inventory": sharedInventory.CarnivalMaskInventory.Data,
		"quiver":                  inventory.BagContents.Quiver.Data,
	}

	for i, layout := range profileData.Loadout.Armor.Sets {
		itemsToDecode[fmt.Sprintf("wardrobe_%d_helmet", i)] = layout.Helmet.Data
		itemsToDecode[fmt.Sprintf("wardrobe_%d_chestplate", i)] = layout.Chestplate.Data
		itemsToDecode[fmt.Sprintf("wardrobe_%d_leggings", i)] = layout.Leggings.Data
		itemsToDecode[fmt.Sprintf("wardrobe_%d_boots", i)] = layout.Boots.Data
	}

	for i, layout := range profileData.Loadout.Equipment.Sets {
		itemsToDecode[fmt.Sprintf("equipment_%d_1", i)] = layout.EquipmentSlot1.Data
		itemsToDecode[fmt.Sprintf("equipment_%d_2", i)] = layout.EquipmentSlot2.Data
		itemsToDecode[fmt.Sprintf("equipment_%d_3", i)] = layout.EquipmentSlot3.Data
		itemsToDecode[fmt.Sprintf("equipment_%d_4", i)] = layout.EquipmentSlot4.Data
	}

	for backpack, contents := range inventory.Backpack {
		itemsToDecode["storage_"+backpack] = contents.Data
	}

	for backpack, icon := range inventory.BackpackIcons {
		itemsToDecode["storage_icon_"+backpack] = icon.Data
	}

	var items models.ParsedItems
	var decodeErr error
	decodedAny := false
	for key, data := range itemsToDecode {
		if data == "" {
			continue
		}

		// One unreadable inventory is left out rather than failing the whole profile.
		decodedItems, err := DecodeInventory(data)
		if err != nil {
			decodeErr = fmt.Errorf("failed to decode inventory for %s: %w", key, err)
			continue
		}
		decodedAny = true

		categoryItems := make([]*skycrypttypes.Item, 0)
		for idx := range decodedItems.Items {
			item := &decodedItems.Items[idx]
			if item.Tag == nil || item.Tag.ExtraAttributes == nil {
				continue
			}

			categoryItems = append(categoryItems, item)
		}
		if strings.HasPrefix(key, "storage") {
			items.Storage = append(items.Storage, categoryItems...)
		} else if strings.HasPrefix(key, "wardrobe_") {
			items.Wardrobe = append(items.Wardrobe, categoryItems...)
		} else if strings.HasPrefix(key, "equipment_") {
			items.Equipment = append(items.Equipment, categoryItems...)
		} else {
			switch key {
			case "armor":
				items.Armor = categoryItems
			case "equipment":
				// Append: equipment_N_M loadout keys may already have added to this slice.
				items.Equipment = append(items.Equipment, categoryItems...)
			case "inventory":
				items.Inventory = categoryItems
			case "enderchest":
				items.Enderchest = categoryItems
			case "accessories":
				items.Accessories = categoryItems
			case "personal_vault":
				items.PersonalVault = categoryItems
			case "fishing_bag":
				items.FishingBag = categoryItems
			case "potion_bag":
				items.PotionBag = categoryItems
			case "sacks_bag":
				items.SacksBag = categoryItems
			case "candy_inventory":
				items.CandyInventory = categoryItems
			case "carnival_mask_inventory":
				items.CarnivalMaskInventory = categoryItems
			case "quiver":
				items.Quiver = categoryItems
			}
		}
	}

	if decodeErr != nil && !decodedAny {
		return nil, decodeErr
	}

	// museumData can be shared between concurrent requests, so it is only read here.
	if museumData != nil && museumData.Items != nil {
		for _, item := range *museumData.Items {
			if item.Borrowing {
				continue
			}

			decodedItems, err := DecodeInventory(item.Items.Data)
			if err != nil {
				continue
			}
			for _, item := range decodedItems.Items {
				items.Museum = append(items.Museum, &item)
			}
		}
	}

	if museumData != nil && museumData.Special != nil {
		for _, item := range *museumData.Special {
			decodedItems, err := DecodeInventory(item.Items.Data)
			if err != nil {
				continue
			}
			for _, item := range decodedItems.Items {
				items.Museum = append(items.Museum, &item)
			}
		}
	}

	items.FarmingToolkit = ParseToolkit(profileData.Garden.FarmingToolkit)
	items.HuntingToolkit = ParseToolkit(profileData.Foraging.HuntingToolkit)

	postParseItems(*profileData, &items)
	return &items, nil
}

func postParseItems(profileData skycrypttypes.Member, items *models.ParsedItems) error {
	categories := [][]*skycrypttypes.Item{
		items.Armor,
		items.Equipment,
		items.Wardrobe,
		items.Inventory,
		items.Enderchest,
		items.Accessories,
		items.PersonalVault,
		items.FishingBag,
		items.PotionBag,
		items.SacksBag,
		items.CandyInventory,
		items.CarnivalMaskInventory,
		items.Quiver,
		items.Storage,
	}

	for _, categoryItems := range categories {
		for _, item := range categoryItems {
			if item == nil || item.Tag == nil || item.Tag.ExtraAttributes == nil || item.Tag.ExtraAttributes.NewYearCakeBagData == nil {
				continue
			}

			if item.Tag.ExtraAttributes.NewYearCakeBagData != nil {
				cakeBagData, err := DecodeFromBytes(item.Tag.ExtraAttributes.NewYearCakeBagData)
				if err != nil {
					return fmt.Errorf("failed to decode New Year Cake Bag data: %w", err)
				}

				cakeBagYears := make([]int, 0)
				for _, cake := range cakeBagData.Items {
					if cake.Tag == nil || cake.Tag.ExtraAttributes == nil {
						continue
					}

					cakeBagYears = append(cakeBagYears, cake.Tag.ExtraAttributes.NewYearsCake)
				}

				item.Tag.ExtraAttributes.NewYearCakeBagYears = cakeBagYears
			}
		}
	}

	for essence, data := range profileData.Currencies.Essence {
		items.Essence = append(items.Essence, &models.BasicItem{
			Id:     "ESSENCE_" + strings.ToUpper(essence),
			Amount: data.Current,
		})
	}
	var sackCounts map[string]int
	if profileData.SackCounts != nil {
		sackCounts = profileData.SackCounts
	} else if profileData.Inventory != nil {
		sackCounts = profileData.Inventory.Sacks
	}
	for item, amount := range sackCounts {
		if amount <= 0 {
			continue
		}
		items.Sacks = append(items.Sacks, &models.BasicItem{
			Id:     item,
			Amount: amount,
		})
	}

	if profileData.Pets != nil {
		for _, pet := range profileData.Pets.Pets {
			items.Pets = append(items.Pets, &pet)
		}
	}
	return nil
}
