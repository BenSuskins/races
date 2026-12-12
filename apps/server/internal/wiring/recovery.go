package wiring

import (
	"context"
	"time"

	"github.com/bensuskins/races/server/internal/domain"
	"github.com/bensuskins/races/server/internal/racingapi"
	"github.com/bensuskins/races/server/internal/rating"
	"github.com/bensuskins/races/server/internal/recovery"
	"github.com/bensuskins/races/server/internal/store"
	"github.com/bensuskins/races/server/internal/tracking"
)

type recoveryHistory struct{ store *store.Store }

func RecoveryHistory(st *store.Store) recovery.History { return recoveryHistory{store: st} }

func (h recoveryHistory) RetainedCards(ctx context.Context) ([]recovery.RetainedCard, error) {
	payloads, err := h.store.Payloads(ctx, "racingapi", "/v1/racecards/free")
	if err != nil {
		return nil, err
	}
	var cards []recovery.RetainedCard
	for _, payload := range payloads {
		if payload.Method != "GET" || payload.Status < 200 || payload.Status >= 300 {
			continue
		}
		races, err := racingapi.ParseRacecards(payload.Body, payload.FetchedAt)
		if err != nil {
			continue
		}
		for _, race := range races {
			cards = append(cards, recovery.RetainedCard{
				Race: race, PayloadID: payload.ID, CapturedAt: payload.FetchedAt,
			})
		}
	}
	return cards, nil
}

func (h recoveryHistory) SealedServerTips(ctx context.Context) ([]tracking.Tip, error) {
	rows, err := h.store.Tips(ctx, "", "")
	if err != nil {
		return nil, err
	}
	var tips []tracking.Tip
	for _, row := range rows {
		if row.Source == "server" && row.Tip.IsSealed() {
			tips = append(tips, row.Tip)
		}
	}
	return tips, nil
}

func (h recoveryHistory) Weights(ctx context.Context, id string) (*rating.Weights, error) {
	return h.store.Weights(ctx, id)
}

func (h recoveryHistory) SealSnapshot(ctx context.Context, raceID string) (*domain.MarketSnapshot, error) {
	return h.store.LatestSnapshot(ctx, raceID, "seal")
}

func (h recoveryHistory) ResultFactsKnownBefore(ctx context.Context, cutoff time.Time) ([]domain.RaceResult, error) {
	return h.store.ResultFactsKnownBefore(ctx, cutoff)
}
