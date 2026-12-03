package main

import (
	"time"

	"dragonsnshit/server/duel"
)

// This file is the text-command adapter for the Actor API. Its whole job is to
// turn what a player typed into a typed duel.Intent; the Manager validates it
// and applies the one authoritative transition table. There is deliberately no
// second validation path here.

func applyDuelIntent(it duel.Intent) duel.IntentResult {
	return gw.duelMgr.ApplyIntent(it, time.Now())
}

func duelIntentText(res duel.IntentResult) string {
	if res.Err != nil {
		return res.Err.Error()
	}
	return string(res.RejectReason)
}
