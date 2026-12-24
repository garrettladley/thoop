package storage

import (
	"context"
	"net/http"
	"testing"
	"testing/synctest"
	"time"

	"github.com/redis/go-redis/v9"
)

// redisHook replaces the network, so commands can be inspected and answered.
type redisHook struct {
	process  func(cmd redis.Cmder) error
	pipeline func(cmds []redis.Cmder) error
}

var _ redis.Hook = redisHook{}

func (h redisHook) DialHook(next redis.DialHook) redis.DialHook { return next }

func (h redisHook) ProcessHook(redis.ProcessHook) redis.ProcessHook {
	return func(_ context.Context, cmd redis.Cmder) error { return h.process(cmd) }
}

func (h redisHook) ProcessPipelineHook(redis.ProcessPipelineHook) redis.ProcessPipelineHook {
	return func(_ context.Context, cmds []redis.Cmder) error { return h.pipeline(cmds) }
}

func newHookedClient(t *testing.T, hook redisHook) *redis.Client {
	t.Helper()

	client := redis.NewClient(&redis.Options{})
	client.AddHook(hook)
	t.Cleanup(func() { _ = client.Close() })
	return client
}

func TestWhoopRedisLimiter_DeniedReset(t *testing.T) {
	t.Parallel()

	const wait = 42 * time.Second

	tests := []struct {
		reason WhoopRateLimitReason
		reset  func(*WhoopRateLimitState) time.Time
	}{
		{WhoopRateLimitReasonPerUserMinute, func(s *WhoopRateLimitState) time.Time { return s.MinuteReset }},
		{WhoopRateLimitReasonGlobalMinute, func(s *WhoopRateLimitState) time.Time { return s.MinuteReset }},
		{WhoopRateLimitReasonPerUserDay, func(s *WhoopRateLimitState) time.Time { return s.DayReset }},
		{WhoopRateLimitReasonGlobalDay, func(s *WhoopRateLimitState) time.Time { return s.DayReset }},
	}

	for _, tt := range tests {
		t.Run(string(tt.reason), func(t *testing.T) {
			t.Parallel()

			synctest.Test(t, func(t *testing.T) {
				state := &WhoopRateLimitState{}
				err := populateDeniedState(state, []any{int64(0), string(tt.reason), int64(5), int64(1), wait.Milliseconds()})
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				if got := time.Until(tt.reset(state)); got != wait {
					t.Errorf("reset in %v, want %v", got, wait)
				}
			})
		})
	}
}

func TestWhoopRedisLimiter_UpdateFromHeadersIsAtomic(t *testing.T) {
	t.Parallel()

	var names []string
	client := newHookedClient(t, redisHook{
		process: func(redis.Cmder) error { return nil },
		pipeline: func(cmds []redis.Cmder) error {
			for _, cmd := range cmds {
				names = append(names, cmd.Name())
			}
			return nil
		},
	})

	headers := http.Header{}
	headers.Set("X-Ratelimit-Limit", "100")
	headers.Set("X-Ratelimit-Remaining", "99")
	headers.Set("X-Ratelimit-Reset", "30")

	limiter := NewWhoopRedisLimiter(RedisConfig{Client: client}, WhoopRateLimiterConfig{})
	if err := limiter.UpdateFromHeaders(t.Context(), headers); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(names) == 0 || names[0] != "multi" || names[len(names)-1] != "exec" {
		t.Errorf("expected a transaction, got %v", names)
	}
}
