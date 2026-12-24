package skyhelpernetworthgo

import (
	"errors"
	"fmt"
	"runtime"
	"slices"
	"sort"
	"strings"
	"sync"

	skycrypttypes "github.com/SkyCryptWebsite/SkyCrypt-Types"
	"github.com/SkyCryptWebsite/SkyHelper-Networth-Go/internal/calculators"
	"github.com/SkyCryptWebsite/SkyHelper-Networth-Go/internal/constants"
	"github.com/SkyCryptWebsite/SkyHelper-Networth-Go/internal/lib"
	"github.com/SkyCryptWebsite/SkyHelper-Networth-Go/internal/models"
	"github.com/bytedance/sonic"
)

var json = sonic.Config{
	UseNumber:  false,
	UseInt64:   true,
	CopyString: false, // Zero-copy strings (unsafe but faster)
}.Froze()

// ErrPricesUnavailable is wrapped by errors from calculators and GetPrices when prices have never loaded.
var ErrPricesUnavailable = lib.ErrPricesUnavailable

type ProfileNetworthCalculator struct {
	ProfileData         *skycrypttypes.Member
	MuseumData          *skycrypttypes.Museum
	Bank                float64
	Purse               float64
	PersonalBankBalance float64
	Items               *models.ParsedItems
	Prices              map[string]float64
}

func NewProfileNetworthCalculator(userProfile *skycrypttypes.Member, museumData *skycrypttypes.Museum, bankBalance float64) (*ProfileNetworthCalculator, error) {
	items, err := lib.ParseItems(userProfile, museumData)
	if err != nil {
		return nil, fmt.Errorf("failed to parse items: %w", err)
	}

	prices, err := lib.GetPrices(true, 5*60, 3)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch prices: %w", err)
	}

	_, err = lib.GetItems(true, 12*60*60, 3)
	if err != nil {
		return nil, fmt.Errorf("failed to get Hypixel items: %w", err)
	}

	if userProfile.Profile == nil {
		userProfile.Profile = &skycrypttypes.ProfileData{}
	}

	return &ProfileNetworthCalculator{
		ProfileData:         userProfile,
		MuseumData:          museumData,
		Bank:                bankBalance,
		Purse:               float64(userProfile.Currencies.CoinPurse),
		PersonalBankBalance: userProfile.Profile.BankAccount,
		Items:               items,
		Prices:              prices,
	}, nil
}

func (p *ProfileNetworthCalculator) GetNetworth(opts ...NetworthOptions) *models.NetworthResult {
	var opt NetworthOptions
	if len(opts) > 0 {
		opt = opts[0]
	}

	return p.calculate(opt.ToInternal(), nil)
}

func (p *ProfileNetworthCalculator) GetNonCosmeticNetworth(opts ...NetworthOptions) *models.NetworthResult {
	var opt NetworthOptions
	if len(opts) > 0 {
		opt = opts[0]
	}

	opt.NonCosmetic = true
	return p.calculate(opt.ToInternal(), nil)
}

// sharedItem is an item the normal pass priced to the same result the non-cosmetic pass would.
type sharedItem struct {
	result   models.NetworthItemResult
	cosmetic bool // left out of non-cosmetic networth
}

// GetNetworthAndNonCosmetic calculates normal and non-cosmetic networth. Most items have no cosmetics and are worth
// the same in both, so the second pass takes those from the first. That beats running both in full side by side.
func (p *ProfileNetworthCalculator) GetNetworthAndNonCosmetic(opts NetworthOptions) (normal, nonCosmetic *models.NetworthResult) {
	options := opts.ToInternal()
	shared := make(map[*skycrypttypes.Item]sharedItem, 512)

	options.NonCosmetic = false
	normal = p.calculate(options, shared)
	options.NonCosmetic = true
	nonCosmetic = p.calculate(options, shared)
	return normal, nonCosmetic
}

// calculate prices every item. The normal pass records in shared, when given, the items a non-cosmetic pass over the
// same items and prices can reuse; that pass reads them back.
func (p *ProfileNetworthCalculator) calculate(options models.NetworthOptions, shared map[*skycrypttypes.Item]sharedItem) *models.NetworthResult {
	if options.Prices != nil {
		p.Prices = options.Prices
	}

	calculatorService := calculators.NewCalculatorService()

	categories := map[string]models.CategoryInfo{
		"armor":                   {Items: p.Items.Armor, Type: "decoded"},
		"equipment":               {Items: p.Items.Equipment, Type: "decoded"},
		"wardrobe":                {Items: p.Items.Wardrobe, Type: "decoded"},
		"inventory":               {Items: p.Items.Inventory, Type: "decoded"},
		"enderchest":              {Items: p.Items.Enderchest, Type: "decoded"},
		"accessories":             {Items: p.Items.Accessories, Type: "decoded"},
		"personal_vault":          {Items: p.Items.PersonalVault, Type: "decoded"},
		"fishing_bag":             {Items: p.Items.FishingBag, Type: "decoded"},
		"potion_bag":              {Items: p.Items.PotionBag, Type: "decoded"},
		"sacks_bag":               {Items: p.Items.SacksBag, Type: "decoded"},
		"candy_inventory":         {Items: p.Items.CandyInventory, Type: "decoded"},
		"carnival_mask_inventory": {Items: p.Items.CarnivalMaskInventory, Type: "decoded"},
		"quiver":                  {Items: p.Items.Quiver, Type: "decoded"},
		"storage":                 {Items: p.Items.Storage, Type: "decoded"},
		"sacks":                   {Items: p.Items.Sacks, Type: "basic"},
		"essence":                 {Items: p.Items.Essence, Type: "basic"},
		"pets":                    {Items: p.Items.Pets, Type: "pets"},
		"museum":                  {Items: p.Items.Museum, Type: "decoded"},
		"farming_toolkit":         {Items: p.Items.FarmingToolkit, Type: "decoded"},
		"hunting_toolkit":         {Items: p.Items.HuntingToolkit, Type: "decoded"},
	}

	totalNetworth, totalUnsoulboundNetworth := 0.0, 0.0
	output := make(map[string]*models.NetworthType, len(categories))

	for categoryId := range categories {
		output[categoryId] = &models.NetworthType{
			Total:            0,
			UnsoulboundTotal: 0,
			Items:            make([]models.NetworthItemResult, 0, 64),
		}
	}

	// Modifiers already counted for ITEMS_WITH_UNIQUE_MODIFIERS, per item ID, across every category.
	countedModifiers := map[string]map[string]bool{}

	// Upstream's order. Totals don't depend on it, but which copy of an ITEMS_WITH_UNIQUE_MODIFIERS item keeps its
	// modifiers does, so a fixed order keeps each category's total the same as upstream's and the same every run.
	for _, categoryId := range categoryOrder {
		categoryInfo := categories[categoryId]
		switch categoryInfo.Type {
		case "decoded":
			decodedItems := categoryInfo.Items.([]*skycrypttypes.Item)
			for _, item := range decodedItems {
				if item == nil {
					continue
				}

				if item.Tag == nil || item.Tag.ExtraAttributes == nil {
					if options.KeepInvalidItems {
						output[categoryId].Items = append(output[categoryId].Items, models.NetworthItemResult{
							ItemData: func() *skycrypttypes.Item {
								if options.IncludeItemData {
									return item
								}
								return nil
							}(),
						})
					}

					continue
				}

				var result models.NetworthItemResult

				if item.Tag.ExtraAttributes.PetInfo != "" {
					var petData *skycrypttypes.Pet
					err := json.Unmarshal([]byte(item.Tag.ExtraAttributes.PetInfo), &petData)
					if err != nil {
						if options.KeepInvalidItems {
							output[categoryId].Items = append(output[categoryId].Items, models.NetworthItemResult{
								PetData: func() *skycrypttypes.Pet {
									if options.IncludeItemData {
										return petData
									}
									return nil
								}(),
								ItemData: func() *skycrypttypes.Item {
									if options.IncludeItemData {
										return item
									}
									return nil
								}(),
							})
						}

						continue
					}

					petCalculator := calculatorService.NewSkyBlockPetCalculator(petData, p.Prices, options)
					calculatorService.CalculatePet(petCalculator)

					result = models.NetworthItemResult{
						Name:             petCalculator.PetName,
						LoreName:         petCalculator.PetName,
						Id:               petCalculator.PetData.Type,
						CustomId:         petCalculator.GetPetId(),
						Price:            petCalculator.Price + petCalculator.BasePrice,
						SoulboundPortion: 0, // Pets don't have soulbound portions in the same way
						BasePrice:        petCalculator.BasePrice,
						Calculation:      petCalculator.GetCalculation(),
						Count:            1,
						Soulbound:        petCalculator.IsSoulbound(),
						Cosmetic:         petCalculator.IsCosmetic(),
					}

					if options.IncludeItemData {
						result.PetData = petData
						result.ItemData = item
					}
				} else if known, ok := shared[item]; ok && options.NonCosmetic {
					if known.cosmetic {
						continue
					}
					result = known.result
				} else {
					itemCalculator := calculatorService.NewSkyBlockItemCalculator(item, p.Prices, options)
					// Checked before pricing: the enchanted book handler renames the item.
					cosmetic := itemCalculator.IsCosmetic()
					if cosmetic && options.NonCosmetic {
						continue
					}

					calculatorService.CalculateItem(itemCalculator)

					result = models.NetworthItemResult{
						Name:             itemCalculator.ItemName,
						LoreName:         item.Tag.Display.Name,
						Id:               itemCalculator.ExtraAttributes.Id,
						CustomId:         itemCalculator.ItemId,
						Price:            itemCalculator.GetPrice(),
						SoulboundPortion: itemCalculator.SoulboundPortion,
						BasePrice:        itemCalculator.BasePrice,
						Calculation:      itemCalculator.GetCalculation(),
						Count:            itemCalculator.Count,
						Soulbound:        itemCalculator.IsSoulbound(),
						Cosmetic:         itemCalculator.IsCosmetic(),
					}

					if options.IncludeItemData {
						result.ItemData = item
					}

					if shared != nil && !options.NonCosmetic && itemCalculator.SameWithoutCosmetics() {
						shared[item] = sharedItem{result: result, cosmetic: cosmetic}
					}
				}

				if result.Price != 0 && slices.Contains(constants.ITEMS_WITH_UNIQUE_MODIFIERS, result.Id) {
					dropCountedModifiers(&result, countedModifiers)
				}

				if result.Price == 0 {
					if options.KeepInvalidItems {
						output[categoryId].Items = append(output[categoryId].Items, models.NetworthItemResult{
							ItemData: func() *skycrypttypes.Item {
								if options.IncludeItemData {
									return item
								}
								return nil
							}(),
						})
					}

					continue
				}

				sort.Slice(result.Calculation, func(i, j int) bool {
					return result.Calculation[i].Price > result.Calculation[j].Price
				})

				totalNetworth += result.Price
				output[categoryId].Total += result.Price
				if !result.Soulbound {
					output[categoryId].UnsoulboundTotal += result.Price - result.SoulboundPortion
					totalUnsoulboundNetworth += result.Price - result.SoulboundPortion
				}

				if !options.OnlyNetworth {
					output[categoryId].Items = append(output[categoryId].Items, result)
				}
			}

		case "basic":
			basicItems := categoryInfo.Items.([]*models.BasicItem)
			for _, item := range basicItems {
				if strings.HasPrefix(item.Id, "RUNE_") && options.NonCosmetic {
					continue
				}

				itemCalculator := calculatorService.NewBasicItemCalculator(item, p.Prices)
				calculatorService.CalculateBasicItem(itemCalculator)

				result := models.NetworthItemResult{
					Name:             itemCalculator.ItemName,
					LoreName:         itemCalculator.ItemName, // Basic items don't have display names
					Id:               itemCalculator.ItemId,
					CustomId:         itemCalculator.ItemId,
					Price:            itemCalculator.Price + itemCalculator.BasePrice,
					SoulboundPortion: itemCalculator.SoulboundPortion,
					BasePrice:        itemCalculator.BasePrice,
					Calculation:      itemCalculator.Calculation,
					Count:            itemCalculator.Amount,
					Soulbound:        false, // Basic items are not soulbound
					Cosmetic:         false, // Basic items are not cosmetic
				}

				if result.Price == 0 {
					continue
				}

				sort.Slice(result.Calculation, func(i, j int) bool {
					return result.Calculation[i].Price > result.Calculation[j].Price
				})

				totalNetworth += result.Price
				output[categoryId].Total += result.Price
				if !result.Soulbound {
					output[categoryId].UnsoulboundTotal += result.Price - result.SoulboundPortion
					totalUnsoulboundNetworth += result.Price - result.SoulboundPortion
				}

				if !options.OnlyNetworth {
					output[categoryId].Items = append(output[categoryId].Items, result)
				}
			}

		case "pets":
			pets := categoryInfo.Items.([]*skycrypttypes.Pet)
			for _, pet := range pets {
				petCalculator := calculatorService.NewSkyBlockPetCalculator(pet, p.Prices, options)
				calculatorService.CalculatePet(petCalculator)

				result := models.NetworthItemResult{
					Name:             petCalculator.PetName,
					LoreName:         petCalculator.PetName,
					Id:               petCalculator.PetData.Type,
					CustomId:         petCalculator.GetPetId(),
					Price:            petCalculator.Price + petCalculator.BasePrice,
					SoulboundPortion: 0, // Pets don't have soulbound portions in the same way
					BasePrice:        petCalculator.BasePrice,
					Calculation:      petCalculator.GetCalculation(),
					Count:            1,
					Soulbound:        petCalculator.IsSoulbound(),
					Cosmetic:         petCalculator.IsCosmetic(),
				}

				if options.IncludeItemData {
					result.PetData = pet
				}

				if result.Price == 0 {
					continue
				}

				sort.Slice(result.Calculation, func(i, j int) bool {
					return result.Calculation[i].Price > result.Calculation[j].Price
				})

				totalNetworth += result.Price
				output[categoryId].Total += result.Price
				if !result.Soulbound {
					output[categoryId].UnsoulboundTotal += result.Price - result.SoulboundPortion
					totalUnsoulboundNetworth += result.Price - result.SoulboundPortion
				}

				if !options.OnlyNetworth {
					output[categoryId].Items = append(output[categoryId].Items, result)
				}
			}
		}

		if options.SortItems {
			sort.Slice(output[categoryId].Items, func(i, j int) bool {
				return output[categoryId].Items[i].Price > output[categoryId].Items[j].Price
			})
		}

		if options.StackItems {
			var stackedItems []models.NetworthItemResult

			for _, item := range output[categoryId].Items {
				found := false
				for i := range stackedItems {
					existing := &stackedItems[i]

					if (existing.CustomId == item.CustomId || existing.Id == item.Id) &&
						existing.Price/float64(existing.Count) == item.Price/float64(item.Count) &&
						existing.Soulbound == item.Soulbound {

						existing.Price += item.Price
						existing.Count += item.Count

						if existing.BasePrice == 0 {
							existing.BasePrice = item.BasePrice
						}
						if len(existing.Calculation) == 0 {
							existing.Calculation = item.Calculation
						}

						found = true
						break
					}
				}

				if !found {
					stackedItems = append(stackedItems, item)
				}

				output[categoryId].Items = stackedItems
			}

		}
	}

	return &models.NetworthResult{
		Networth:            totalNetworth + p.Purse + p.Bank + p.PersonalBankBalance,
		UnsoulboundNetworth: totalUnsoulboundNetworth + p.Purse + p.Bank + p.PersonalBankBalance,
		NoInventory:         p.Items == nil,
		IsNonCosmetic:       options.NonCosmetic,
		Purse:               p.Purse,
		Bank:                p.Bank,
		PersonalBank:        p.PersonalBankBalance,
		Types:               output,
	}
}

type SpecifiedInventory map[string]skycrypttypes.EncodedItems

type decodedInventoryResult struct {
	id    string
	items []skycrypttypes.Item
	err   error
}

type inventoryResult struct {
	id   string
	data *models.NetworthType
	err  error
}

// categoryOrder is the order SkyHelper-networth's parseItems creates the categories in.
var categoryOrder = []string{
	"armor", "equipment", "inventory", "enderchest", "accessories", "personal_vault", "fishing_bag", "potion_bag",
	"sacks_bag", "candy_inventory", "carnival_mask_inventory", "quiver", "wardrobe", "storage", "museum",
	"farming_toolkit", "hunting_toolkit", "sacks", "essence", "pets",
}

// dropCountedModifiers removes from result the modifiers an earlier copy of the same item already counted, so a
// modifier that shows on several copies of a combined item counts once. The item's base price stays.
func dropCountedModifiers(result *models.NetworthItemResult, counted map[string]map[string]bool) {
	seen := counted[result.Id]
	if seen == nil {
		seen = map[string]bool{}
		counted[result.Id] = seen
	}
	kept := result.Calculation[:0:0]
	for _, calculation := range result.Calculation {
		key := calculation.Type + ":" + calculation.Id
		if seen[key] {
			result.Price -= calculation.Price
			if calculation.Soulbound {
				result.SoulboundPortion -= calculation.Price
			}
			continue
		}
		seen[key] = true
		kept = append(kept, calculation)
	}
	result.Calculation = kept
}

func CalculateFromSpecifiedInventories(inventories SpecifiedInventory, opts ...models.NetworthOptions) (*models.NetworthResult, error) {
	var opt NetworthOptions
	if len(opts) > 0 {
		opt = NetworthOptions(opts[0])
	}
	options := opt.ToInternal()

	prices := options.Prices
	if prices == nil {
		var err error
		prices, err = lib.GetPrices(true, 5*60, 3)
		// Callers use this to decode items for display, so keep decoding with no prices rather than fail the page.
		if errors.Is(err, lib.ErrPricesUnavailable) {
			prices = map[string]float64{}
		} else if err != nil {
			return nil, fmt.Errorf("failed to fetch prices: %w", err)
		}
	}

	if _, err := lib.GetItems(true, 12*60*60, 3); err != nil {
		return nil, fmt.Errorf("failed to get Hypixel items: %w", err)
	}

	onlyNetworth := options.OnlyNetworth
	keepInvalid := options.KeepInvalidItems
	nonCosmetic := options.NonCosmetic
	includeItemData := options.IncludeItemData

	output := make(map[string]*models.NetworthType, len(inventories))

	// One unreadable inventory is left out of the result; it is an error only when none could be read.
	var decodeErr error

	nonEmptyCount := 0
	for _, inventoryData := range inventories {
		if inventoryData.Data != "" {
			nonEmptyCount++
		}
	}

	// Decode and price inventories side by side, unless there is one CPU to run them on.
	if nonEmptyCount > 1 && runtime.GOMAXPROCS(0) > 1 {
		decodeResults := make(chan decodedInventoryResult, len(inventories))
		var decodeWg sync.WaitGroup

		for inventoryId, inventoryData := range inventories {
			if inventoryData.Data == "" {
				continue
			}

			decodeWg.Add(1)
			go func(id string, data string) {
				defer decodeWg.Done()
				// An unrecovered panic here would crash the whole host process.
				defer func() {
					if r := recover(); r != nil {
						decodeResults <- decodedInventoryResult{id: id, err: fmt.Errorf("panic decoding inventory %s: %v", id, r)}
					}
				}()

				decodedData, err := lib.DecodeInventory(data)
				if err != nil {
					decodeResults <- decodedInventoryResult{
						id:  id,
						err: fmt.Errorf("failed to decode inventory %s: %w", id, err),
					}
					return
				}

				decodeResults <- decodedInventoryResult{
					id:    id,
					items: decodedData.Items,
					err:   nil,
				}
			}(inventoryId, inventoryData.Data)
		}

		go func() {
			decodeWg.Wait()
			close(decodeResults)
		}()

		processResults := make(chan inventoryResult, len(inventories))
		var processWg sync.WaitGroup

		for decodeResult := range decodeResults {
			if decodeResult.err != nil {
				decodeErr = decodeResult.err
				continue
			}

			processWg.Add(1)
			go func(id string, items []skycrypttypes.Item) {
				defer processWg.Done()
				defer func() {
					if r := recover(); r != nil {
						processResults <- inventoryResult{id: id, err: fmt.Errorf("panic processing inventory %s: %v", id, r)}
					}
				}()

				networthType := processDecodedInventory(items, prices, options, onlyNetworth, keepInvalid, nonCosmetic, includeItemData)
				processResults <- inventoryResult{
					id:   id,
					data: networthType,
					err:  nil,
				}
			}(decodeResult.id, decodeResult.items)
		}

		go func() {
			processWg.Wait()
			close(processResults)
		}()

		for result := range processResults {
			if result.err != nil {
				return nil, result.err
			}
			output[result.id] = result.data
		}
	} else {
		for inventoryId, inventoryData := range inventories {
			if inventoryData.Data == "" {
				continue
			}

			networthType, err := processInventory(inventoryId, inventoryData, prices, options, onlyNetworth, keepInvalid, nonCosmetic, includeItemData)
			if err != nil {
				decodeErr = err
				continue
			}
			output[inventoryId] = networthType
		}
	}

	if decodeErr != nil && len(output) == 0 {
		return nil, decodeErr
	}

	return &models.NetworthResult{
		Types: output,
	}, nil
}

func processInventory(
	inventoryId string,
	inventoryData skycrypttypes.EncodedItems,
	prices map[string]float64,
	options models.NetworthOptions,
	onlyNetworth, keepInvalid, nonCosmetic, includeItemData bool,
) (*models.NetworthType, error) {
	decodedData, err := lib.DecodeInventory(inventoryData.Data)
	if err != nil {
		return nil, fmt.Errorf("failed to decode inventory %s: %w", inventoryId, err)
	}

	decodedItems := decodedData.Items
	itemCount := len(decodedItems)

	var itemResults []models.NetworthItemResult
	if !onlyNetworth {
		itemResults = make([]models.NetworthItemResult, 0, itemCount)
	}

	networthType := &models.NetworthType{
		Items: itemResults,
	}

	calculatorService := calculators.NewCalculatorService()

	for i := 0; i < itemCount; i++ {
		item := &decodedItems[i]

		tag := item.Tag
		if tag == nil || tag.ExtraAttributes == nil {
			if keepInvalid && !onlyNetworth {
				networthType.Items = append(networthType.Items, models.NetworthItemResult{
					ItemData: func() *skycrypttypes.Item {
						if includeItemData {
							return item
						}
						return nil
					}(),
				})
			}
			continue
		}

		extraAttrs := tag.ExtraAttributes

		petInfo := extraAttrs.PetInfo
		if petInfo != "" {
			var petData skycrypttypes.Pet
			if err := json.Unmarshal([]byte(petInfo), &petData); err != nil {
				if keepInvalid && !onlyNetworth {
					networthType.Items = append(networthType.Items, models.NetworthItemResult{
						PetData: func() *skycrypttypes.Pet {
							if includeItemData {
								return &petData
							}
							return nil
						}(),
						ItemData: func() *skycrypttypes.Item {
							if includeItemData {
								return item
							}
							return nil
						}(),
					})
				}
				continue
			}

			petCalculator := calculatorService.NewSkyBlockPetCalculator(&petData, prices, options)
			calculatorService.CalculatePet(petCalculator)

			price := petCalculator.Price + petCalculator.BasePrice
			if price == 0 {
				if keepInvalid && !onlyNetworth {
					networthType.Items = append(networthType.Items, models.NetworthItemResult{
						PetData:  &petData,
						ItemData: item,
					})
				}
				continue
			}

			if onlyNetworth {
				continue
			}

			result := models.NetworthItemResult{
				Price: price,
			}
			if includeItemData {
				result.PetData = &petData
				result.ItemData = item
			}
			networthType.Items = append(networthType.Items, result)
		} else {
			itemCalculator := calculatorService.NewSkyBlockItemCalculator(item, prices, options)

			if nonCosmetic && itemCalculator.IsCosmetic() {
				continue
			}

			calculatorService.CalculateItem(itemCalculator)

			price := itemCalculator.GetPrice()
			if price == 0 {
				if keepInvalid && !onlyNetworth {
					networthType.Items = append(networthType.Items, models.NetworthItemResult{
						ItemData: func() *skycrypttypes.Item {
							if includeItemData {
								return item
							}
							return nil
						}(),
					})
				}
				continue
			}

			if onlyNetworth {
				continue
			}

			result := models.NetworthItemResult{
				Price: price,
			}
			if includeItemData {
				result.ItemData = item
			}
			networthType.Items = append(networthType.Items, result)
		}
	}

	return networthType, nil
}

func processDecodedInventory(
	decodedItems []skycrypttypes.Item,
	prices map[string]float64,
	options models.NetworthOptions,
	onlyNetworth, keepInvalid, nonCosmetic, includeItemData bool,
) *models.NetworthType {
	itemCount := len(decodedItems)

	var itemResults []models.NetworthItemResult
	if !onlyNetworth {
		itemResults = make([]models.NetworthItemResult, 0, (itemCount*8)/10)
	}

	networthType := &models.NetworthType{
		Items: itemResults,
	}

	calculatorService := calculators.NewCalculatorService()

	for i := 0; i < itemCount; i++ {
		item := &decodedItems[i]

		tag := item.Tag
		if tag == nil {
			if keepInvalid && !onlyNetworth {
				networthType.Items = append(networthType.Items, models.NetworthItemResult{
					ItemData: func() *skycrypttypes.Item {
						if includeItemData {
							return item
						}
						return nil
					}(),
				})
			}
			continue
		}

		extraAttrs := tag.ExtraAttributes
		if extraAttrs == nil {
			if keepInvalid && !onlyNetworth {
				networthType.Items = append(networthType.Items, models.NetworthItemResult{
					ItemData: func() *skycrypttypes.Item {
						if includeItemData {
							return item
						}
						return nil
					}(),
				})
			}
			continue
		}

		petInfo := extraAttrs.PetInfo
		if len(petInfo) > 0 {
			var petData skycrypttypes.Pet
			if err := json.Unmarshal([]byte(petInfo), &petData); err != nil {
				if keepInvalid && !onlyNetworth {
					networthType.Items = append(networthType.Items, models.NetworthItemResult{
						PetData: func() *skycrypttypes.Pet {
							if includeItemData {
								return &petData
							}
							return nil
						}(),
						ItemData: func() *skycrypttypes.Item {
							if includeItemData {
								return item
							}
							return nil
						}(),
					})
				}
				continue
			}

			petCalculator := calculatorService.NewSkyBlockPetCalculator(&petData, prices, options)
			calculatorService.CalculatePet(petCalculator)

			price := petCalculator.Price + petCalculator.BasePrice
			if price == 0 {
				if keepInvalid && !onlyNetworth {
					networthType.Items = append(networthType.Items, models.NetworthItemResult{
						PetData: func() *skycrypttypes.Pet {
							if includeItemData {
								return &petData
							}
							return nil
						}(),
						ItemData: func() *skycrypttypes.Item {
							if includeItemData {
								return item
							}
							return nil
						}(),
					})
				}
				continue
			}

			if onlyNetworth {
				continue
			}

			networthType.Items = append(networthType.Items, models.NetworthItemResult{
				Price: price,
				PetData: func() *skycrypttypes.Pet {
					if includeItemData {
						return &petData
					}
					return nil
				}(),
				ItemData: func() *skycrypttypes.Item {
					if includeItemData {
						return item
					}
					return nil
				}(),
			})
		} else {
			itemCalculator := calculatorService.NewSkyBlockItemCalculator(item, prices, options)

			if nonCosmetic && itemCalculator.IsCosmetic() {
				continue
			}

			calculatorService.CalculateItem(itemCalculator)

			price := itemCalculator.GetPrice()
			if price == 0 {
				if keepInvalid && !onlyNetworth {
					networthType.Items = append(networthType.Items, models.NetworthItemResult{
						ItemData: func() *skycrypttypes.Item {
							if includeItemData {
								return item
							}
							return nil
						}(),
						Price: price,
					})
				}
				continue
			}

			if onlyNetworth {
				continue
			}

			networthType.Items = append(networthType.Items, models.NetworthItemResult{
				Price: price,
				ItemData: func() *skycrypttypes.Item {
					if includeItemData {
						return item
					}
					return nil
				}(),
			})
		}
	}

	return networthType
}

type CalculatorService struct {
	service *calculators.CalculatorService
}

func NewCalculatorService() *CalculatorService {
	return &CalculatorService{
		service: calculators.NewCalculatorService(),
	}
}

func (cs *CalculatorService) NewSkyBlockItemCalculator(item *skycrypttypes.Item, prices map[string]float64, options NetworthOptions) *models.NetworthItem {
	return cs.service.NewSkyBlockItemCalculator(item, prices, options.ToInternal())
}

func (cs *CalculatorService) NewSkyBlockPetCalculator(pet *skycrypttypes.Pet, prices map[string]float64, options NetworthOptions) *models.NetworthPet {
	return cs.service.NewSkyBlockPetCalculator(pet, prices, options.ToInternal())
}

func (cs *CalculatorService) CalculateItem(item *models.NetworthItem) {
	cs.service.CalculateItem(item)
}

func (cs *CalculatorService) CalculatePet(pet *models.NetworthPet) {
	cs.service.CalculatePet(pet)
}

func GetPrices(cache bool, cacheTimeSeconds int64, retries int) (map[string]float64, error) {
	prices, err := lib.GetPrices(cache, cacheTimeSeconds, retries)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch prices: %w", err)
	}

	return prices, nil
}

func GetItems(cache bool, cacheTimeSeconds int64, retries int) (map[string]models.HypixelItem, error) {
	items, err := lib.GetItems(cache, cacheTimeSeconds, retries)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch items: %w", err)
	}

	return items, nil
}
