package handler

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"time"

	"github.com/garrettladley/thoop/internal/api"
	"github.com/garrettladley/thoop/internal/oauth"
	"github.com/garrettladley/thoop/internal/service/auth"
	"github.com/garrettladley/thoop/internal/xslog"
	"golang.org/x/oauth2"
)

type Auth struct {
	service auth.Service
}

func NewAuth(service auth.Service) *Auth {
	return &Auth{service: service}
}

// HandleAuthStart handles GET /auth/start requests.
func (h *Auth) HandleAuthStart(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	localPort := r.URL.Query().Get(oauth.ParamLocalPort)

	clientState := r.URL.Query().Get(oauth.ParamClientState)

	req := auth.StartAuthRequest{
		LocalPort:     localPort,
		ClientVersion: r.URL.Query().Get(oauth.ParamClientVersion),
		ClientState:   clientState,
	}

	result, err := h.service.StartAuth(ctx, req)
	if err != nil {
		// handle version error - redirect with version info
		if verr, ok := errors.AsType[*auth.VersionError](err); ok {
			redirectWithError(w, r, localPort, clientState,
				oauth.ErrorCodeIncompatibleVersion,
				verr.Error(),
				map[string]string{oauth.ParamMinVersion: verr.MinVersion},
			)
			return
		}

		// handle invalid port
		if errors.Is(err, auth.ErrInvalidPort) {
			http.Error(w, "invalid local_port parameter", http.StatusBadRequest)
			return
		}

		if errors.Is(err, auth.ErrInvalidClientState) {
			http.Error(w, "invalid client_state parameter", http.StatusBadRequest)
			return
		}

		// generic error
		http.Error(w, "failed to start auth", http.StatusInternalServerError)
		return
	}

	http.Redirect(w, r, result.AuthURL, http.StatusTemporaryRedirect)
}

// RefreshToken handles POST /auth/refresh requests.
func (h *Auth) RefreshToken(ctx context.Context, request api.RefreshTokenRequestObject) (api.RefreshTokenResponseObject, error) {
	result, err := h.service.RefreshToken(ctx, auth.RefreshRequest{
		RefreshToken: request.Body.RefreshToken,
	})
	if err != nil {
		if errors.Is(err, auth.ErrInvalidRefreshToken) {
			return api.RefreshToken400TextResponse("invalid or missing refresh token"), nil
		}
		if errors.Is(err, auth.ErrRefreshFailed) {
			return api.RefreshToken401TextResponse("token refresh failed"), nil
		}
		xslog.FromContext(ctx).ErrorContext(ctx, "refresh token error", xslog.Error(err))
		return api.RefreshToken500TextResponse("internal server error"), nil
	}

	resp := api.RefreshToken200JSONResponse{
		AccessToken: result.Token.AccessToken,
		TokenType:   result.Token.TokenType,
		ExpiresIn:   int(time.Until(result.Token.Expiry).Seconds()),
	}
	if result.Token.RefreshToken != "" {
		resp.RefreshToken = &result.Token.RefreshToken
	}
	return resp, nil
}

// HandleAuthCallback handles GET /auth/callback requests.
func (h *Auth) HandleAuthCallback(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	logger := xslog.FromContext(ctx)

	req := auth.CallbackRequest{
		State:     r.URL.Query().Get("state"),
		Code:      r.URL.Query().Get("code"),
		ErrorCode: r.URL.Query().Get(oauth.ParamError),
		ErrorDesc: r.URL.Query().Get(oauth.ParamErrorDescription),
	}

	result, err := h.service.HandleCallback(ctx, req)
	if err != nil {
		// handle AuthError - redirect with error info
		if authErr, ok := errors.AsType[*auth.AuthError](err); ok {
			redirectWithError(w, r, authErr.LocalPort, authErr.ClientState,
				oauth.ErrorCode(authErr.ErrorCode),
				authErr.ErrorDesc,
				authErr.Extra,
			)
			return
		}

		// handle state errors without local port
		if errors.Is(err, auth.ErrInvalidState) {
			http.Error(w, "invalid or expired state parameter", http.StatusBadRequest)
			return
		}

		logger.ErrorContext(ctx, "auth callback error", xslog.Error(err))
		http.Error(w, "authentication failed", http.StatusInternalServerError)
		return
	}

	redirectWithToken(w, r, result.LocalPort, result.ClientState, result.Token, result.APIKey)
}

func redirectWithToken(w http.ResponseWriter, r *http.Request, localPort, clientState string, token *oauth2.Token, apiKey string) {
	callbackURL := fmt.Sprintf("http://localhost:%s/callback", localPort)

	u, _ := url.Parse(callbackURL)
	q := u.Query()
	if clientState != "" {
		q.Set(oauth.ParamClientState, clientState)
	}

	q.Set("access_token", token.AccessToken)
	q.Set("token_type", token.TokenType)
	q.Set("expires_in", fmt.Sprintf("%d", int(time.Until(token.Expiry).Seconds())))
	if token.RefreshToken != "" {
		q.Set("refresh_token", token.RefreshToken)
	}

	if apiKey != "" {
		q.Set("api_key", apiKey)
	}
	u.RawQuery = q.Encode()

	http.Redirect(w, r, u.String(), http.StatusTemporaryRedirect)
}

func redirectWithError(w http.ResponseWriter, r *http.Request, localPort, clientState string, errCode oauth.ErrorCode, errDesc string, extra map[string]string) {
	callbackURL := fmt.Sprintf("http://localhost:%s/callback", localPort)

	u, _ := url.Parse(callbackURL)
	q := u.Query()
	if clientState != "" {
		q.Set(oauth.ParamClientState, clientState)
	}
	q.Set(oauth.ParamError, string(errCode))
	q.Set(oauth.ParamErrorDescription, errDesc)

	for k, v := range extra {
		q.Set(k, v)
	}

	u.RawQuery = q.Encode()

	http.Redirect(w, r, u.String(), http.StatusTemporaryRedirect) //nolint:gosec // redirect target is constructed from the local callback port, not user-provided host input.
}
