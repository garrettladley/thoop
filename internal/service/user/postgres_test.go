package user

import (
	"context"
	"errors"
	"testing"

	pgsqlc "github.com/garrettladley/thoop/internal/postgres/sqlc"
	"github.com/jackc/pgx/v5"
)

// racingQuerier creates the user between GetUser and the following insert.
type racingQuerier struct{ pgsqlc.Querier }

func (racingQuerier) GetUser(context.Context, int64) (pgsqlc.User, error) {
	return pgsqlc.User{}, pgx.ErrNoRows
}

func (racingQuerier) CreateUser(context.Context, int64) (pgsqlc.User, error) {
	return pgsqlc.User{}, errors.New("duplicate key value violates unique constraint")
}

func (racingQuerier) GetOrCreateUser(_ context.Context, whoopUserID int64) (pgsqlc.User, error) {
	return pgsqlc.User{WhoopUserID: whoopUserID}, nil
}

func (racingQuerier) CreateAPIKey(context.Context, pgsqlc.CreateAPIKeyParams) (pgsqlc.ApiKey, error) {
	return pgsqlc.ApiKey{}, nil
}

func TestGetOrCreateUser_ConcurrentFirstSignIn(t *testing.T) {
	t.Parallel()

	apiKey, banned, err := NewPostgresService(racingQuerier{}).GetOrCreateUser(t.Context(), 1)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if apiKey == "" || banned {
		t.Errorf("GetOrCreateUser() = %q, %t, want an API key", apiKey, banned)
	}
}
