package recovery_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/bensuskins/races/server/internal/domain"
	"github.com/bensuskins/races/server/internal/rating"
	"github.com/bensuskins/races/server/internal/recovery"
	"github.com/bensuskins/races/server/internal/tracking"
)

type retainedHistory struct {
	cards   []recovery.RetainedCard
	tip     tracking.Tip
	weights *rating.Weights
}

func (h retainedHistory) RetainedCards(context.Context) ([]recovery.RetainedCard, error) {
	return h.cards, nil
}

func (h retainedHistory) SealedServerTips(context.Context) ([]tracking.Tip, error) {
	return []tracking.Tip{h.tip}, nil
}

func (h retainedHistory) Weights(context.Context, string) (*rating.Weights, error) {
	return h.weights, nil
}

func (h retainedHistory) SealSnapshot(context.Context, string) (*domain.MarketSnapshot, error) {
	return nil, nil
}

func (h retainedHistory) ResultFactsKnownBefore(context.Context, time.Time) ([]domain.RaceResult, error) {
	return nil, nil
}

type recoveryWrite struct {
	raceID      string
	payloadID   int64
	capturedAt  time.Time
	recoveredAt time.Time
}

type sealCardWriter struct {
	attempts []recoveryWrite
	err      error
}

func (*sealCardWriter) SealCard(context.Context, string) (*domain.Race, error) {
	return nil, nil
}

func (s *sealCardWriter) SaveRecoveredSealCard(_ context.Context, race domain.Race, id int64, capturedAt, recoveredAt time.Time) (bool, error) {
	s.attempts = append(s.attempts, recoveryWrite{race.ID, id, capturedAt, recoveredAt})
	return false, s.err
}

func intPointer(n int) *int { return &n }

func recoveryFixture(t *testing.T) retainedHistory {
	t.Helper()
	sealed := time.Date(2026, 9, 20, 13, 27, 0, 0, time.UTC)
	race := domain.Race{ID: "race-1", Name: "Fixture Handicap", CourseName: "Ascot",
		Date: "2026-09-20", Type: domain.RaceTypeFlat,
		Runners: []domain.Runner{
			{ID: "one", Name: "Runner One", OfficialRating: intPointer(90)},
			{ID: "two", Name: "Runner Two", OfficialRating: intPointer(80)},
		},
	}
	weights := rating.V3()
	assessment := rating.NewRater(weights).Rate(race, nil, tracking.NewArchive(), sealed)
	tip, ok := tracking.NewTip(assessment, race, nil, sealed)
	if !ok {
		t.Fatal("expected a tip")
	}
	tip.SealedAt = domain.Ptr(sealed)
	captured := sealed.Add(-time.Minute)
	return retainedHistory{tip: tip, weights: &weights, cards: []recovery.RetainedCard{
		{Race: race, PayloadID: 12, CapturedAt: captured},
		{Race: race, PayloadID: 7, CapturedAt: captured},
	}}
}

func TestRecoveryPreservesAConcurrentInsertAndUsesLatestPayloadIDForTies(t *testing.T) {
	h := recoveryFixture(t)
	now := h.tip.SealedAt.Add(time.Hour)
	st := &sealCardWriter{}
	report, err := recovery.SealCards(context.Background(), h, st, true, now)
	if err != nil || report.Ambiguous != 1 || report.Recovered != 0 || len(report.Entries) != 1 || len(st.attempts) != 1 {
		t.Fatalf("unexpected report or write attempts: %+v, %+v, %v", report, st.attempts, err)
	}
	want := recoveryWrite{h.tip.RaceID, 12, h.cards[0].CapturedAt, now}
	if st.attempts[0] != want || !strings.Contains(report.Entries[0].Reason, "appeared during recovery") {
		t.Fatalf("wrong provenance or conflict report: %+v, %+v", st.attempts, report.Entries)
	}
}

func TestRecoveryDoesNotWriteUnverifiableCards(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*retainedHistory)
		reason string
	}{
		{"conflict at seal time", func(h *retainedHistory) {
			conflict := h.cards[0]
			conflict.CapturedAt = h.tip.SealedAt.Time
			conflict.Race.Name = "Conflicting race name"
			h.cards = append(h.cards, conflict)
		}, "Retained cards differ"},
		{"original weights missing", func(h *retainedHistory) { h.weights = nil }, "weight set"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := recoveryFixture(t)
			tc.change(&h)
			st := &sealCardWriter{}
			report, err := recovery.SealCards(context.Background(), h, st, true, h.tip.SealedAt.Time)
			if err != nil || report.Ambiguous != 1 || len(st.attempts) != 0 || len(report.Entries) != 1 ||
				!strings.Contains(report.Entries[0].Reason, tc.reason) {
				t.Fatalf("unexpected report or write attempts: %+v, %+v, %v", report, st.attempts, err)
			}
		})
	}
}

func TestRecoveryReturnsWriteFailureWithRaceContext(t *testing.T) {
	h := recoveryFixture(t)
	st := &sealCardWriter{err: errors.New("write failed")}
	report, err := recovery.SealCards(context.Background(), h, st, true, h.tip.SealedAt.Time)
	if !errors.Is(err, st.err) || !strings.Contains(err.Error(), h.tip.RaceID) || report.Recovered != 0 {
		t.Fatalf("unexpected error or recovery result: %v, %+v", err, report)
	}
}
