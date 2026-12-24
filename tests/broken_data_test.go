package tests

import (
	"runtime"
	"testing"

	skycrypttypes "github.com/SkyCryptWebsite/SkyCrypt-Types"
	skyhelpernetworthgo "github.com/SkyCryptWebsite/SkyHelper-Networth-Go"
	"github.com/SkyCryptWebsite/SkyHelper-Networth-Go/internal/calculators/handlers"
	"github.com/SkyCryptWebsite/SkyHelper-Networth-Go/internal/lib"
	"github.com/SkyCryptWebsite/SkyHelper-Networth-Go/internal/models"
)

const brokenInventory = "H4sIbroken"

func TestParseItemsLeavesOutAnUnreadableInventory(t *testing.T) {
	member := loadTestMember(t)
	want, err := lib.ParseItems(&member, nil)
	if err != nil {
		t.Fatal(err)
	}

	member.Inventory.PersonalVault.Data = brokenInventory
	got, err := lib.ParseItems(&member, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.PersonalVault) != 0 || len(got.Inventory) != len(want.Inventory) || len(got.Storage) != len(want.Storage) {
		t.Fatalf("vault %d, inventory %d/%d, storage %d/%d", len(got.PersonalVault), len(got.Inventory), len(want.Inventory), len(got.Storage), len(want.Storage))
	}

	onlyBroken := skycrypttypes.Member{Inventory: &skycrypttypes.Inventory{Armor: skycrypttypes.EncodedItems{Data: brokenInventory}}}
	if _, err := lib.ParseItems(&onlyBroken, nil); err == nil {
		t.Fatal("expected an error when no inventory is readable")
	}
}

func TestSpecifiedInventoriesLeaveOutAnUnreadableOne(t *testing.T) {
	member := loadTestMember(t)
	options := models.NetworthOptions{Prices: map[string]float64{"HYPERION": 1}}

	// Both the parallel path and the one-CPU path.
	for _, procs := range []int{1, 4} {
		setMaxProcs(t, procs)
		result, err := skyhelpernetworthgo.CalculateFromSpecifiedInventories(skyhelpernetworthgo.SpecifiedInventory{
			"good":   member.Inventory.Inventory,
			"broken": {Data: brokenInventory},
		}, options)
		if err != nil {
			t.Fatalf("%d procs: %v", procs, err)
		}
		if result.Types["good"] == nil || result.Types["broken"] != nil {
			t.Fatalf("%d procs: types = %v", procs, result.Types)
		}

		if _, err := skyhelpernetworthgo.CalculateFromSpecifiedInventories(skyhelpernetworthgo.SpecifiedInventory{"broken": {Data: brokenInventory}}, options); err == nil {
			t.Fatalf("%d procs: expected an error when no inventory is readable", procs)
		}
	}
}

func TestMasterStarsIgnoresAnEmptyLevel(t *testing.T) {
	item := &models.NetworthItem{
		ExtraAttributes: &skycrypttypes.ExtraAttributes{DungeonItemLevel: "", UpgradeLevel: ""},
		SkyblockItem:    &models.HypixelItem{UpgradeCosts: [][]models.UpgradeCost{{}}},
	}
	if (handlers.MasterStarsHandler{}).Applies(item) {
		t.Fatal("an empty level has no master stars")
	}
}

func setMaxProcs(t *testing.T, procs int) {
	t.Helper()
	previous := runtime.GOMAXPROCS(procs)
	t.Cleanup(func() { runtime.GOMAXPROCS(previous) })
}
