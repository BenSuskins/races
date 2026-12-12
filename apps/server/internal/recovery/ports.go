package recovery

import (
	"context"
	"time"

	"github.com/bensuskins/races/server/internal/domain"
	"github.com/bensuskins/races/server/internal/rating"
	"github.com/bensuskins/races/server/internal/tracking"
)

type RetainedCard struct {
	Race       domain.Race
	PayloadID  int64
	CapturedAt time.Time
}

type History interface {
	RetainedCards(context.Context) ([]RetainedCard, error)
	SealedServerTips(context.Context) ([]tracking.Tip, error)
	Weights(context.Context, string) (*rating.Weights, error)
	SealSnapshot(context.Context, string) (*domain.MarketSnapshot, error)
	ResultFactsKnownBefore(context.Context, time.Time) ([]domain.RaceResult, error)
}

type SealCardStore interface {
	SealCard(context.Context, string) (*domain.Race, error)
	SaveRecoveredSealCard(ctx context.Context, race domain.Race, payloadID int64, capturedAt, recoveredAt time.Time) (bool, error)
}
