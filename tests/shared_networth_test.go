package tests

import (
	"reflect"
	"testing"

	skycrypttypes "github.com/SkyCryptWebsite/SkyCrypt-Types"
	skyhelpernetworthgo "github.com/SkyCryptWebsite/SkyHelper-Networth-Go"
	"github.com/SkyCryptWebsite/SkyHelper-Networth-Go/internal/lib"
	"github.com/SkyCryptWebsite/SkyHelper-Networth-Go/internal/models"
)

func TestNetworthAndNonCosmeticMatchSequential(t *testing.T) {
	member := loadTestMember(t)
	items, err := lib.ParseItems(&member, nil)
	if err != nil {
		t.Fatal(err)
	}

	// Fixed prices for every item and gem in the fixture, so the run is offline and repeatable.
	prices := map[string]float64{}
	for _, group := range [][]*skycrypttypes.Item{items.Inventory, items.Enderchest, items.Armor, items.Equipment, items.Storage, items.Accessories} {
		for _, item := range group {
			if item == nil || item.Tag == nil || item.Tag.ExtraAttributes == nil {
				continue
			}
			prices[item.Tag.ExtraAttributes.Id] = 1_000_000
		}
	}
	for _, tier := range []string{"ROUGH", "FLAWED", "FINE", "FLAWLESS", "PERFECT"} {
		for _, gem := range []string{"RUBY", "AMBER", "SAPPHIRE", "JADE", "AMETHYST", "TOPAZ", "JASPER", "OPAL", "AQUAMARINE", "CITRINE", "ONYX", "PERIDOT"} {
			prices[tier+"_"+gem+"_GEM"] = 50_000
		}
	}

	calculator := &skyhelpernetworthgo.ProfileNetworthCalculator{Items: items, Prices: prices}
	options := skyhelpernetworthgo.NetworthOptions{OnlyNetworth: true}
	wantNormal := calculator.GetNetworth(options)
	wantNonCosmetic := calculator.GetNonCosmeticNetworth(options)
	if wantNormal.Networth == 0 {
		t.Fatal("fixture priced at zero; the test would prove nothing")
	}

	normal, nonCosmetic := calculator.GetNetworthAndNonCosmetic(options)
	if !closeEnough(normal.Networth, wantNormal.Networth) || !closeEnough(nonCosmetic.Networth, wantNonCosmetic.Networth) {
		t.Fatalf("shared %v/%v, separate %v/%v", normal.Networth, nonCosmetic.Networth, wantNormal.Networth, wantNonCosmetic.Networth)
	}
}

// Every kind of item whose two prices differ, or that non-cosmetic networth leaves out, next to ones worth the same
// in both. Compared item by item, so two mistakes can't cancel out in the total.
func TestSharedItemsMatchSeparatePasses(t *testing.T) {
	item := func(id, name string, change func(*skycrypttypes.ExtraAttributes)) *skycrypttypes.Item {
		attributes := &skycrypttypes.ExtraAttributes{Id: id}
		if change != nil {
			change(attributes)
		}
		return &skycrypttypes.Item{Tag: &skycrypttypes.Tag{ExtraAttributes: attributes, Display: skycrypttypes.Display{Name: name}}}
	}
	items := &models.ParsedItems{Inventory: []*skycrypttypes.Item{
		item("HYPERION", "§6Heroic Hyperion", nil),
		item("HYPERION", "§6Hyperion", func(a *skycrypttypes.ExtraAttributes) { a.Recombobulated = 1 }),
		item("NECRON_HELMET", "Necron's Helmet", func(a *skycrypttypes.ExtraAttributes) { a.Skin = "NECRON_DIAMOND_KNIGHT" }),
		item("NECRON_BOOTS", "Necron's Boots", func(a *skycrypttypes.ExtraAttributes) { a.DyeItem = "DYE_AQUA" }),
		item("NECRON_LEGGINGS", "Necron's Leggings", func(a *skycrypttypes.ExtraAttributes) { a.Runes = map[string]int{"MUSIC": 3} }),
		item("RUNE", "◆ Music Rune III", func(a *skycrypttypes.ExtraAttributes) { a.Runes = map[string]int{"MUSIC": 3} }),
		item("DYE_AQUA", "Aqua Dye", nil),
		item("ENCHANTED_BOOK", "Enchanted Book", func(a *skycrypttypes.ExtraAttributes) { a.Enchantments = map[string]int{"ultimate_wise": 5} }),
	}}
	calculator := &skyhelpernetworthgo.ProfileNetworthCalculator{Items: items, Prices: map[string]float64{
		"HYPERION": 900e6, "RECOMBOBULATOR_3000": 9e6, "NECRON_HELMET": 20e6, "NECRON_HELMET_SKINNED_NECRON_DIAMOND_KNIGHT": 95e6,
		"NECRON_BOOTS": 15e6, "DYE_AQUA": 50e6, "NECRON_LEGGINGS": 18e6, "RUNE_MUSIC_3": 30e6, "ENCHANTMENT_ULTIMATE_WISE_5": 2e6,
	}}

	options := skyhelpernetworthgo.NetworthOptions{IncludeItemData: true, KeepInvalidItems: true}
	wantNormal, wantNonCosmetic := calculator.GetNetworth(options), calculator.GetNonCosmeticNetworth(options)
	if wantNormal.Networth <= wantNonCosmetic.Networth || wantNonCosmetic.Networth == 0 {
		t.Fatalf("fixture has no cosmetics to tell apart: %v/%v", wantNormal.Networth, wantNonCosmetic.Networth)
	}

	normal, nonCosmetic := calculator.GetNetworthAndNonCosmetic(options)
	if !reflect.DeepEqual(normal.Types, wantNormal.Types) {
		t.Errorf("normal networth differs from a separate pass")
	}
	if !reflect.DeepEqual(nonCosmetic.Types, wantNonCosmetic.Types) {
		t.Errorf("non-cosmetic networth differs from a separate pass")
	}
}

// closeEnough allows for summation order, which follows map iteration.
func closeEnough(a, b float64) bool {
	diff := a - b
	if diff < 0 {
		diff = -diff
	}
	return diff < 0.01
}
