// Package recovery reconstructs legacy seal cards from retained racecard
// responses when the original rating can be reproduced exactly.
package recovery

import (
	"context"
	"fmt"
	"reflect"
	"sort"
	"time"

	"github.com/bensuskins/races/server/internal/rating"
	"github.com/bensuskins/races/server/internal/tracking"
)

type Status string

const (
	Recoverable   Status = "recoverable"
	Recovered     Status = "recovered"
	Ambiguous     Status = "ambiguous"
	Unrecoverable Status = "unrecoverable"
)

type Entry struct {
	RaceID     string    `json:"raceID"`
	Status     Status    `json:"status"`
	Reason     string    `json:"reason"`
	PayloadID  int64     `json:"payloadID,omitempty"`
	CapturedAt time.Time `json:"capturedAt,omitempty"`
}

type Report struct {
	TipsChecked    int     `json:"tipsChecked"`
	Recoverable    int     `json:"recoverable"`
	Recovered      int     `json:"recovered"`
	Ambiguous      int     `json:"ambiguous"`
	Unrecoverable  int     `json:"unrecoverable"`
	ApplyRequested bool    `json:"applyRequested"`
	Entries        []Entry `json:"entries"`
}

// SealCards only inserts missing cards that reproduce their stored tip exactly.
func SealCards(ctx context.Context, history History, st SealCardStore, apply bool, recoveredAt time.Time) (Report, error) {
	report := Report{ApplyRequested: apply, Entries: []Entry{}}
	retained, err := history.RetainedCards(ctx)
	if err != nil {
		return report, err
	}
	candidates := make(map[string][]RetainedCard)
	for _, card := range retained {
		candidates[card.Race.ID] = append(candidates[card.Race.ID], card)
	}
	tips, err := history.SealedServerTips(ctx)
	if err != nil {
		return report, err
	}
	for _, tip := range tips {
		card, err := st.SealCard(ctx, tip.RaceID)
		if err != nil {
			return report, err
		}
		if card != nil {
			continue
		}
		report.TipsChecked++
		entry, candidate, err := verifyCandidate(ctx, history, tip, candidates[tip.RaceID])
		if err != nil {
			return report, err
		}
		if entry.Status == Recoverable && apply {
			inserted, err := st.SaveRecoveredSealCard(ctx, candidate.Race,
				entry.PayloadID, entry.CapturedAt, recoveredAt)
			if err != nil {
				return report, fmt.Errorf("recover seal card for %s: %w", tip.RaceID, err)
			}
			if inserted {
				entry.Status = Recovered
				entry.Reason = "The stored tip exactly matches the card and its source payload is recorded."
			} else {
				entry.Status = Ambiguous
				entry.Reason = "A seal card appeared during recovery; no existing card was changed."
			}
		}
		switch entry.Status {
		case Recoverable:
			report.Recoverable++
		case Recovered:
			report.Recovered++
		case Ambiguous:
			report.Ambiguous++
		case Unrecoverable:
			report.Unrecoverable++
		}
		report.Entries = append(report.Entries, entry)
	}
	sort.Slice(report.Entries, func(i, j int) bool { return report.Entries[i].RaceID < report.Entries[j].RaceID })
	return report, nil
}

func verifyCandidate(ctx context.Context, history History, tip tracking.Tip, available []RetainedCard) (Entry, *RetainedCard, error) {
	entry := Entry{RaceID: tip.RaceID, Status: Unrecoverable, Reason: "No successful racecard payload with this race ID predates the seal."}
	if tip.SealedAt == nil {
		entry.Reason = "The tip has no seal time."
		return entry, nil, nil
	}
	var candidate *RetainedCard
	for i := range available {
		item := &available[i]
		if !item.CapturedAt.Before(tip.SealedAt.Time) {
			continue
		}
		if candidate == nil || item.CapturedAt.After(candidate.CapturedAt) ||
			(item.CapturedAt.Equal(candidate.CapturedAt) && item.PayloadID > candidate.PayloadID) {
			candidate = item
		}
	}
	if candidate == nil {
		return entry, nil, nil
	}
	entry.PayloadID = candidate.PayloadID
	entry.CapturedAt = candidate.CapturedAt
	entry.Status = Ambiguous
	entry.Reason = "Retained cards differ before the seal, so the persisted card cannot be proven."
	for _, item := range available {
		if item.CapturedAt.After(tip.SealedAt.Time) {
			continue
		}
		if !reflect.DeepEqual(item.Race, candidate.Race) {
			return entry, candidate, nil
		}
	}
	weights, err := history.Weights(ctx, tip.WeightsID)
	if err != nil {
		return entry, candidate, err
	}
	if weights == nil {
		entry.Reason = "The weight set used by this tip is no longer stored."
		return entry, candidate, nil
	}
	snapshot, err := history.SealSnapshot(ctx, tip.RaceID)
	if err != nil {
		return entry, candidate, err
	}
	facts, err := history.ResultFactsKnownBefore(ctx, tip.SealedAt.Time)
	if err != nil {
		return entry, candidate, err
	}
	archive := tracking.NewArchive()
	for _, fact := range facts {
		if fact.ID != tip.RaceID {
			archive.Ingest(fact)
		}
	}
	assessment := rating.NewRater(*weights).Rate(candidate.Race, snapshot, archive, tip.SealedAt.Time)
	recreated, ok := tracking.NewTip(assessment, candidate.Race, tip.MarketReference, tip.CreatedAt.Time)
	if !ok {
		entry.Reason = "The candidate card does not produce a selection."
		return entry, candidate, nil
	}
	recreated.SealedAt = tip.SealedAt
	recreated.Outcome = tip.Outcome
	recreated.FavouriteOutcome = tip.FavouriteOutcome
	if !reflect.DeepEqual(recreated, tip) {
		entry.Reason = "The candidate card does not reproduce the stored tip exactly."
		return entry, candidate, nil
	}
	entry.Status = Recoverable
	entry.Reason = "All retained pre-seal cards are identical, and the card reproduces every stored tip field exactly."
	return entry, candidate, nil
}
