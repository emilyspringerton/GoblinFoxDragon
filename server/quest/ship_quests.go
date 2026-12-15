package quest

// ShipQuests is the first-ship chain at Handington Docks (zone 19), given by the shipyard NPCs in
// apps2/mud/shipyard_npcs.go. It ends with a Skiff Deed. Each step requires the one before it.
var ShipQuests = []*Quest{
	{ID: "ship-harbour-papers", Title: "Harbour Papers", Desc: "Dockwarden Ysolde won't register a captain who can't keep the docks clear. Drive off 6 harbour crabs.",
		GiverNPCID: "harbourmaster-ysolde", RequireKills: map[string]int{"harbour-crab": 6}, RewardFlow: 300},
	{ID: "ship-skiff-hull", Title: "A Hull of Your Own", Desc: "Shipwright Garrow needs 8 Driftwood Planks and 2 Pitch to lay the hull.",
		GiverNPCID: "shipwright-garrow", RequireItems: map[string]int{"driftwood-planks": 8, "pitch": 2}, RewardFlow: 200,
		Requires: []string{"ship-harbour-papers"}},
	{ID: "ship-skiff-rigging", Title: "Rope and Canvas", Desc: "Bring Garrow 4 Tarred Rope and 3 Sailcloth to rig the mast. Then the skiff is yours.",
		GiverNPCID: "shipwright-garrow", RequireItems: map[string]int{"tarred-rope": 4, "sailcloth": 3}, RewardFlow: 200, RewardItem: "skiff-deed",
		Requires: []string{"ship-skiff-hull"}},
}
