package oauth

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/garrettladley/thoop/internal/api"
	"github.com/garrettladley/thoop/internal/keyring"
	litesqlc "github.com/garrettladley/thoop/internal/sqlite/sqlc"
	"golang.org/x/oauth2"
)

var _ TokenSource = (*ProxyTokenSource)(nil)

// ProxyTokenSource implements oauth2.TokenSource and TokenChecker,
// refreshing tokens via the server's /auth/refresh endpoint.
// Secrets are stored in the OS keyring, metadata in SQLite.
type ProxyTokenSource struct {
	querier litesqlc.Querier
	keyring keyring.Store
	api     *api.ClientWithResponses
	mu      sync.Mutex
	token   *oauth2.Token
	unsaved *unsavedToken
}

// unsavedToken is a refreshed token that could not be stored. The refresh revoked the
// stored one, so it is kept to be stored later unless the stored one is replaced first.
type unsavedToken struct {
	token          *oauth2.Token
	replacesExpiry time.Time
}

func NewProxyTokenSource(serverURL string, querier litesqlc.Querier, kr keyring.Store) *ProxyTokenSource {
	return &ProxyTokenSource{
		querier: querier,
		keyring: kr,
		api:     api.New(serverURL, &http.Client{Timeout: 10 * time.Second}),
	}
}

func (s *ProxyTokenSource) Token() (*oauth2.Token, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	token, err := s.currentToken(ctx)
	if err != nil {
		return nil, err
	}

	if token.Valid() {
		return token, nil
	}

	return s.refresh(ctx, token)
}

// currentToken returns the cached token, or the stored credentials when the
// cached token is invalid or no longer the stored one: another thoop process
// refreshing, logging in or logging out revokes it. s.mu must be held.
func (s *ProxyTokenSource) currentToken(ctx context.Context) (*oauth2.Token, error) {
	if s.unsaved != nil {
		if err := s.retrySave(ctx); err != nil {
			return nil, err
		}
	}

	if s.token.Valid() {
		metadata, err := s.querier.GetTokenMetadata(ctx)
		if (err == nil && metadata.Expiry.Equal(s.token.Expiry)) || (err != nil && !errors.Is(err, sql.ErrNoRows)) {
			return s.token, nil
		}
	}

	s.token = nil
	token, err := s.loadCredentials(ctx)
	if err != nil {
		return nil, err
	}
	s.token = token
	return token, nil
}

// retrySave stores the unsaved token, or drops it if the credentials it replaces are
// no longer the stored ones, as after a login or logout. s.mu must be held.
func (s *ProxyTokenSource) retrySave(ctx context.Context) error {
	metadata, err := s.querier.GetTokenMetadata(ctx)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("failed to load token metadata: %w", err)
	}
	if err == nil && metadata.Expiry.Equal(s.unsaved.replacesExpiry) {
		if err := s.saveCredentials(ctx, s.unsaved.token); err != nil {
			return fmt.Errorf("failed to save refreshed token: %w", err)
		}
		s.token = s.unsaved.token
	}
	s.unsaved = nil
	return nil
}

// refresh exchanges and stores the token via the proxy. s.mu must be held.
func (s *ProxyTokenSource) refresh(ctx context.Context, token *oauth2.Token) (*oauth2.Token, error) {
	if token.RefreshToken == "" {
		return nil, ErrTokenExpired
	}

	newToken, err := s.refreshViaProxy(ctx, token.RefreshToken)
	if err != nil {
		return nil, fmt.Errorf("failed to refresh token: %w", err)
	}
	if newToken.RefreshToken == "" {
		newToken.RefreshToken = token.RefreshToken
	}

	s.token = nil // revoked by the refresh
	if err := s.saveCredentials(ctx, newToken); err != nil {
		s.unsaved = &unsavedToken{token: newToken, replacesExpiry: token.Expiry}
		return nil, fmt.Errorf("failed to save refreshed token: %w", err)
	}

	s.token = newToken
	return newToken, nil
}

func (s *ProxyTokenSource) loadCredentials(ctx context.Context) (*oauth2.Token, error) {
	metadata, err := s.querier.GetTokenMetadata(ctx)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNoToken
		}
		return nil, fmt.Errorf("failed to load token metadata: %w", err)
	}

	accessToken, err := s.keyring.Get(keyring.KeyAccessToken)
	if err != nil {
		if errors.Is(err, keyring.ErrNotFound) {
			return nil, ErrNoToken
		}
		return nil, fmt.Errorf("failed to load access token from keyring: %w", err)
	}

	refreshToken, _ := s.keyring.Get(keyring.KeyRefreshToken) // optional

	return &oauth2.Token{
		AccessToken:  accessToken,
		RefreshToken: refreshToken,
		TokenType:    metadata.TokenType,
		Expiry:       metadata.Expiry,
	}, nil
}

func (s *ProxyTokenSource) saveCredentials(ctx context.Context, token *oauth2.Token) error {
	if err := s.keyring.Set(keyring.KeyAccessToken, token.AccessToken); err != nil {
		return fmt.Errorf("failed to save access token to keyring: %w", err)
	}

	if token.RefreshToken != "" {
		if err := s.keyring.Set(keyring.KeyRefreshToken, token.RefreshToken); err != nil {
			return fmt.Errorf("failed to save refresh token to keyring: %w", err)
		}
	}

	tokenType := token.TokenType
	if tokenType == "" {
		tokenType = defaultTokenType
	}

	params := litesqlc.UpsertTokenMetadataParams{
		TokenType: tokenType,
		Expiry:    token.Expiry.UTC(), // SQLite cannot read back every zone
	}
	if err := s.querier.UpsertTokenMetadata(ctx, params); err != nil {
		return fmt.Errorf("failed to save token metadata: %w", err)
	}

	return nil
}

func (s *ProxyTokenSource) refreshViaProxy(ctx context.Context, refreshToken string) (*oauth2.Token, error) {
	resp, err := s.api.RefreshTokenWithResponse(ctx, api.RefreshTokenRequest{RefreshToken: refreshToken})
	if err != nil {
		return nil, fmt.Errorf("failed to send request: %w", err)
	}
	if resp.JSON200 == nil {
		return nil, fmt.Errorf("refresh failed with status %d", resp.StatusCode())
	}

	token := &oauth2.Token{
		AccessToken: resp.JSON200.AccessToken,
		TokenType:   resp.JSON200.TokenType,
		Expiry:      time.Now().Add(time.Duration(resp.JSON200.ExpiresIn) * time.Second),
	}
	if resp.JSON200.RefreshToken != nil {
		token.RefreshToken = *resp.JSON200.RefreshToken
	}

	return token, nil
}

func (s *ProxyTokenSource) HasToken(ctx context.Context) (bool, error) {
	_, err := s.loadCredentials(ctx)
	if err != nil {
		if errors.Is(err, ErrNoToken) {
			return false, nil
		}
		return false, err
	}
	return true, nil
}

func (s *ProxyTokenSource) ExpiresWithin(ctx context.Context, d time.Duration) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.token != nil {
		return time.Until(s.token.Expiry) <= d, nil
	}

	metadata, err := s.querier.GetTokenMetadata(ctx)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return false, ErrNoToken
		}
		return false, fmt.Errorf("failed to load token metadata: %w", err)
	}

	return time.Until(metadata.Expiry) <= d, nil
}

// RefreshIfNeeded refreshes a token that expires within threshold, even if it
// is still valid. It returns nil if no refresh was needed.
func (s *ProxyTokenSource) RefreshIfNeeded(ctx context.Context, threshold time.Duration) (*oauth2.Token, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	// cancelling mid-refresh would lose the rotated refresh token
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()

	token, err := s.currentToken(ctx)
	if err != nil {
		return nil, err
	}
	if time.Until(token.Expiry) > threshold || (token.Valid() && token.RefreshToken == "") {
		return nil, nil
	}

	return s.refresh(ctx, token)
}

func (s *ProxyTokenSource) GetAPIKey() (string, error) {
	apiKey, err := s.keyring.Get(keyring.KeyAPIKey)
	if err != nil {
		return "", fmt.Errorf("failed to get API key from keyring: %w", err)
	}
	return apiKey, nil
}

func (s *ProxyTokenSource) SaveAPIKey(apiKey string) error {
	if err := s.keyring.Set(keyring.KeyAPIKey, apiKey); err != nil {
		return fmt.Errorf("failed to save API key to keyring: %w", err)
	}
	return nil
}
