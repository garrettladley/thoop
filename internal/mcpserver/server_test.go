package mcpserver

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/garrettladley/thoop/internal/cache"
	"github.com/garrettladley/thoop/internal/client/whoop"
	"github.com/garrettladley/thoop/internal/keyring"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const testDate = "2026-05-22"

type fakeCache struct {
	cache.CacheService

	cycle      *whoop.Cycle
	recovery   *whoop.Recovery
	recoveries []whoop.Recovery
	workouts   []whoop.Workout
	workoutErr error
}

func (c *fakeCache) GetCycleForDate(context.Context, time.Time) (*cache.CacheResult[*whoop.Cycle], error) {
	return &cache.CacheResult[*whoop.Cycle]{Data: c.cycle}, nil
}

func (c *fakeCache) GetRecoveryForCycle(context.Context, int64) (*cache.CacheResult[*whoop.Recovery], error) {
	return &cache.CacheResult[*whoop.Recovery]{Data: c.recovery}, nil
}

func (c *fakeCache) GetRecoveriesForRange(context.Context, time.Time, time.Time) (*cache.DateRangeResult[whoop.Recovery], error) {
	return &cache.DateRangeResult[whoop.Recovery]{Records: c.recoveries}, nil
}

func (c *fakeCache) GetWorkoutsForDateRange(context.Context, time.Time, time.Time) (*cache.CacheResult[[]whoop.Workout], error) {
	return &cache.CacheResult[[]whoop.Workout]{Data: c.workouts}, c.workoutErr
}

func (c *fakeCache) GetHistoricalData(context.Context, time.Time, int) (*cache.HistoricalData, error) {
	return &cache.HistoricalData{}, nil
}

func TestGetLatestMetricsIncludesLatestWorkout(t *testing.T) {
	t.Parallel()

	start := time.Date(2026, 5, 22, 12, 0, 0, 0, time.UTC)
	server := New(&fakeCache{workouts: []whoop.Workout{
		{ID: "older", Start: start, End: start.Add(time.Hour)},
		{ID: "newer", Start: start.Add(2 * time.Hour), End: start.Add(3 * time.Hour)},
	}}, nil)

	result, _, err := server.getLatestMetrics(t.Context(), nil, emptyInput{})
	if err != nil {
		t.Fatal(err)
	}
	assertContainsAll(t, resultText(t, result), "id: newer")
}

func TestGetCycleAndRecoveryUseDocumentedFields(t *testing.T) {
	t.Parallel()

	server := New(&fakeCache{
		cycle: &whoop.Cycle{
			ID: 1, TimezoneOffset: "-05:00", ScoreState: whoop.ScoreStateScored,
			Score: &whoop.CycleScore{Strain: 12.5, Kilojoule: 4184, AverageHeartRate: 60},
		},
		recovery: &whoop.Recovery{
			CycleID: 1, ScoreState: whoop.ScoreStateScored,
			Score: &whoop.RecoveryScore{UserCalibrating: true, RecoveryScore: 72, HRVRmssdMilli: 67.4},
		},
	}, nil)

	result, _, err := server.getCycle(t.Context(), nil, dateInput{Date: testDate})
	if err != nil {
		t.Fatal(err)
	}
	assertContainsAll(t, resultText(t, result), "score_state: SCORED", "strain: 12.5", "kilocalorie: 1000", "average_heart_rate: 60")

	result, _, err = server.getRecovery(t.Context(), nil, cycleOrDateInput{CycleID: 1})
	if err != nil {
		t.Fatal(err)
	}
	assertContainsAll(t, resultText(t, result), "score_state: SCORED", "recovery_score_pct: 72%", "hrv_rmssd_milli: 67.4", "user_calibrating: true")

	empty := New(&fakeCache{}, nil)
	result, _, err = empty.getCycle(t.Context(), nil, dateInput{Date: testDate})
	if err != nil {
		t.Fatal(err)
	}
	assertContainsAll(t, resultText(t, result), "<YAML_DATA>\nnull\n")
}

func TestListRecoveriesOrderIsIndependentOfSource(t *testing.T) {
	t.Parallel()

	created := time.Date(2026, 5, 22, 12, 0, 0, 0, time.UTC)
	older := whoop.Recovery{CycleID: 1, CreatedAt: created}
	newer := whoop.Recovery{CycleID: 2, CreatedAt: created.Add(24 * time.Hour)}

	// the cache returns recoveries oldest first, the API newest first
	for name, recoveries := range map[string][]whoop.Recovery{
		"cached":  {older, newer},
		"fetched": {newer, older},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			server := New(&fakeCache{recoveries: recoveries}, nil)
			result, _, err := server.listRecoveries(t.Context(), nil, rangeInput{
				StartDate: testDate, EndDate: "2026-05-23", MaxTokens: 1,
			})
			if err != nil {
				t.Fatal(err)
			}
			assertContainsAll(t, resultText(t, result), "- cycle_id: 2\n")
		})
	}
}

func TestLocalFieldsUseTimezoneOffset(t *testing.T) {
	t.Parallel()

	// WHOOP returns timestamps in UTC
	start := time.Date(2026, 5, 22, 3, 30, 0, 0, time.UTC)

	tests := []struct {
		offset, date, clock string
	}{
		{offset: "-05:00", date: "2026-05-21", clock: "22:30"},
		{offset: "+05:30", date: "2026-05-22", clock: "09:00"},
		{offset: "Z", date: "2026-05-22", clock: "03:30"},
	}

	for _, tt := range tests {
		t.Run(tt.offset, func(t *testing.T) {
			t.Parallel()

			item := mapCycles([]whoop.Cycle{{Start: start, TimezoneOffset: tt.offset}})[0]
			if item.StartLocalDate != tt.date || item.StartLocalTime != tt.clock {
				t.Errorf("local start = %s %s, want %s %s", item.StartLocalDate, item.StartLocalTime, tt.date, tt.clock)
			}
		})
	}
}

func TestMapRecoveriesOmitsUnmeasuredValues(t *testing.T) {
	t.Parallel()

	item := mapRecoveries([]whoop.Recovery{{
		ScoreState: whoop.ScoreStateScored,
		Score:      &whoop.RecoveryScore{RecoveryScore: 72},
	}})[0]
	if item.SpO2Percentage != nil || item.SpO2Pct != nil || item.SkinTempCelsius != nil || item.SkinTempFahrenheit != nil {
		t.Errorf("unmeasured values reported: %+v", item)
	}
}

// Not parallel: parseDate uses time.Local.
func TestParseRangeCoversWholeDaysAcrossDST(t *testing.T) { //nolint:paralleltest // changes time.Local
	newYork, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Skip(err)
	}
	local := time.Local
	time.Local = newYork
	t.Cleanup(func() { time.Local = local })

	// clocks go back on 2026-11-01, making it 25 hours long
	_, end, err := parseRange("2026-11-01", "2026-11-01")
	if err != nil {
		t.Fatal(err)
	}
	if want := time.Date(2026, 11, 2, 0, 0, 0, 0, newYork); !end.Equal(want) {
		t.Errorf("end = %s, want %s", end, want)
	}
}

func TestCacheForAPIKeyFollowsLogin(t *testing.T) {
	t.Parallel()

	kr := &fakeKeyring{}
	var built []string
	get := cacheForAPIKey(kr, func(apiKey string) cache.CacheService {
		built = append(built, apiKey)
		return &fakeCache{}
	})

	loggedOut := get()
	if get() != loggedOut {
		t.Error("rebuilt without a key change")
	}

	kr.apiKey = "key"
	loggedIn := get()
	if loggedIn == loggedOut || get() != loggedIn {
		t.Error("want exactly one rebuild after login")
	}
	if got := strings.Join(built, ","); got != ",key" {
		t.Errorf("built with keys %q", got)
	}
}

type fakeKeyring struct {
	keyring.Store

	apiKey string
}

func (k *fakeKeyring) Get(string) (string, error) {
	if k.apiKey == "" {
		return "", keyring.ErrNotFound
	}
	return k.apiKey, nil
}

func resultText(t *testing.T, result *mcp.CallToolResult) string {
	t.Helper()

	text, ok := result.Content[0].(*mcp.TextContent)
	if !ok {
		t.Fatalf("content = %T", result.Content[0])
	}
	return text.Text
}

func TestGetLatestMetricsSurvivesWorkoutFailure(t *testing.T) {
	t.Parallel()

	server := New(&fakeCache{workoutErr: errors.New("offline")}, nil)
	result, _, err := server.getLatestMetrics(t.Context(), nil, emptyInput{})
	if err != nil {
		t.Fatal(err)
	}
	assertContainsAll(t, resultText(t, result), "workout: null", "workout_error: offline")
}
