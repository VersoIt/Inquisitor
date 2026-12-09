package research_test

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	app "github.com/VersoIt/Inquisitor/internal/app/research"
	domainhypothesis "github.com/VersoIt/Inquisitor/internal/hypothesis"
	"github.com/VersoIt/Inquisitor/internal/marketdata"
	"github.com/VersoIt/Inquisitor/internal/research"
	"github.com/shopspring/decimal"
)

func archivedHoldingFixture(t *testing.T) holdingFixture {
	t.Helper()
	f := exactHoldingFixture(t)
	f.req.CandleArchiveVersion = research.HoldingCandleArchiveVersion
	return f
}

func TestHoldingSourceCandlesCoverWholeWindowIncludingSkippedTestsAndSurviveRepositoryMutation(t *testing.T) {
	for _, empty := range []bool{false, true} {
		f := archivedHoldingFixture(t)
		if empty {
			f.regimes.statesByKey["BTCUSDT|1"] = nil
		}
		r, err := f.service.EvaluateHoldingWalkForward(context.Background(), f.req)
		if err != nil {
			t.Fatal(err)
		}
		q := f.candles.queries[0]
		if r.CandleArchive == nil || len(r.CandleArchive.Candles) != 6 || !q.Start.Equal(f.run.WindowStart) || !q.End.Equal(f.run.WindowEnd) || q.Limit != 6 {
			t.Fatal("source archive not complete", q)
		}
		f.candles.candles[0].Open = decimal.NewFromInt(999)
		proof, err := app.VerifyHoldingReviewConsistency(context.Background(), reviewDiagnostic(t, r))
		if err != nil || proof.SourceCandles != 6 || proof.CandleReferenceTrades != proof.TrainTrades+proof.TestTrades || proof.CandleArchiveSHA256 != r.CandleArchive.SHA256 || proof.CandleArchiveVersion != research.HoldingCandleArchiveVersion || r.PaperTradingAllowed || r.LiveTradingAllowed || f.recorder.result.RunID != "" {
			t.Fatal("archive depended on later source changes or granted authority", proof, err)
		}
		if empty && (proof.CandleReferenceTrades != 0 || r.SkippedWindows != 2 || len(f.candles.queries) != 1) {
			t.Fatal("empty evaluation lost complete candle archive", proof)
		}
		if !empty && (proof.CandleReferenceTrades != 9 || len(f.candles.queries) != 7) {
			t.Fatal("unexpected capture reads/reference coverage", proof)
		}
	}
}

func TestHoldingArchivedCandleClaimsRejectRehashedPriceContradictions(t *testing.T) {
	for _, stage := range []string{"entry_price", "exit_price", "missing", "unmarked", "digest"} {
		t.Run(stage, func(t *testing.T) {
			f := archivedHoldingFixture(t)
			r, err := f.service.EvaluateHoldingWalkForward(context.Background(), f.req)
			if err != nil {
				t.Fatal(err)
			}
			switch stage {
			case "entry_price":
				r.CandleArchive.Candles[0].Open = decimal.NewFromInt(101)
			case "exit_price":
				r.CandleArchive.Candles[3].Close = decimal.NewFromInt(104)
			case "missing":
				r.CandleArchive = nil
			case "unmarked":
				r.Settings.CandleArchiveVersion = ""
			case "digest":
				r.CandleArchive.SHA256 = strings.Repeat("a", 64)
			}
			if stage == "entry_price" || stage == "exit_price" {
				a, err := research.NewHoldingCandleArchive(context.Background(), r.SourceRun, r.CandleArchive.Candles)
				if err != nil {
					t.Fatal(err)
				}
				r.CandleArchive = &a
			}
			if stage == "unmarked" {
				r.SettingsSHA256, err = research.ExperimentHash(struct {
					Version  string
					Run      research.Run
					Settings app.HoldingWalkForwardRequest
				}{research.HoldingWalkForwardVersion, r.SourceRun, r.Settings})
				if err != nil {
					t.Fatal(err)
				}
			}
			proof, err := app.VerifyHoldingReviewConsistency(context.Background(), reviewDiagnostic(t, r))
			if err == nil || !strings.Contains(err.Error(), "candle") || !reflect.DeepEqual(proof, app.HoldingReviewConsistency{}) {
				t.Fatal("contradictory candle evidence verified", proof, err)
			}
		})
	}
}

type archiveCandleReader struct {
	marketdata.CandleRepository
	read func(context.Context, marketdata.CandleQuery) ([]marketdata.Candle, error)
}

func (r archiveCandleReader) ListCandles(ctx context.Context, q marketdata.CandleQuery) ([]marketdata.Candle, error) {
	return r.read(ctx, q)
}

func TestHoldingCandleCaptureRejectsReadDriftOrCancellationWithNoPartialReport(t *testing.T) {
	for _, canceled := range []bool{false, true} {
		f := archivedHoldingFixture(t)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		calls := 0
		reader := archiveCandleReader{CandleRepository: f.candles, read: func(ctx context.Context, q marketdata.CandleQuery) ([]marketdata.Candle, error) {
			rows, err := f.candles.ListCandles(ctx, q)
			calls++
			if calls == 1 {
				if canceled {
					cancel()
				} else {
					for i := range f.candles.candles {
						c := &f.candles.candles[i]
						c.Close = c.Close.Add(decimal.NewFromInt(10))
						c.High = c.High.Add(decimal.NewFromInt(10))
					}
				}
			}
			return rows, err
		}}
		h := singleMarketHypothesisRecord(t, f.run.PlannedAt)
		s := app.NewService(&fakeHypothesisRepository{records: []domainhypothesis.Record{h}}, f.runs, app.WithCandleRepository(reader), app.WithRegimeRepository(f.regimes), app.WithFeatureAssembler(f.features))
		r, err := s.EvaluateHoldingWalkForward(ctx, f.req)
		if err == nil || !reflect.DeepEqual(r, app.HoldingWalkForwardResult{}) {
			t.Fatal("source drift/cancellation emitted partial archive", r, err)
		}
		if canceled && !errors.Is(err, context.Canceled) {
			t.Fatal("cancellation lost", err)
		}
		if !canceled && !strings.Contains(err.Error(), "differs from candle archive") {
			t.Fatal("drift was not detected through source references", err)
		}
	}
}

func TestHoldingCandleArchiveDoesNotClaimFeatureReplay(t *testing.T) {
	f := archivedHoldingFixture(t)
	r, err := f.service.EvaluateHoldingWalkForward(context.Background(), f.req)
	if err != nil {
		t.Fatal(err)
	}
	r.CandleArchive.Candles[0].Volume = r.CandleArchive.Candles[0].Volume.Add(decimal.NewFromInt(1))
	a, err := research.NewHoldingCandleArchive(context.Background(), r.SourceRun, r.CandleArchive.Candles)
	if err != nil {
		t.Fatal(err)
	}
	r.CandleArchive = &a
	if _, err := app.VerifyHoldingReviewConsistency(context.Background(), reviewDiagnostic(t, r)); err != nil {
		t.Fatal("candle-price check unexpectedly claimed feature-input replay", err)
	}
}

func TestHoldingCandleArchiveRejectsInvalidRequestsAndIncompleteReadsEarly(t *testing.T) {
	for _, stage := range []string{"unknown_version", "missing_execution", "missing_candle", "read_error"} {
		t.Run(stage, func(t *testing.T) {
			f := archivedHoldingFixture(t)
			switch stage {
			case "unknown_version":
				f.req.CandleArchiveVersion = "future-v99"
			case "missing_execution":
				f.req.ExecutionVersion = ""
			case "missing_candle":
				f.candles.candles = f.candles.candles[:5]
			case "read_error":
				f.candles.err = errors.New("candle read unavailable")
			}
			r, err := f.service.EvaluateHoldingWalkForward(context.Background(), f.req)
			if err == nil || !reflect.DeepEqual(r, app.HoldingWalkForwardResult{}) || f.features.calls != 0 {
				t.Fatal("invalid archive reached feature evaluation or leaked evidence", stage, err)
			}
			if stage == "unknown_version" || stage == "missing_execution" {
				if len(f.candles.queries) != 0 {
					t.Fatal("invalid request read candles")
				}
			} else if len(f.candles.queries) != 1 {
				t.Fatal("archive failure continued into sample reads")
			}
			if stage == "read_error" && !errors.Is(err, f.candles.err) {
				t.Fatal("source read error lost", err)
			}
		})
	}
}
