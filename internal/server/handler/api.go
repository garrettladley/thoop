package handler

import (
	"errors"
	"net/http"

	"github.com/garrettladley/thoop/internal/api"
	"github.com/garrettladley/thoop/internal/xerrors"
)

const refreshPath = "/auth/refresh"

// apiServer implements every operation in the OpenAPI spec.
type apiServer struct {
	*Auth
	*Notifications
}

var _ api.StrictServerInterface = apiServer{}

// NewAPI returns a handler that routes every operation in the OpenAPI spec.
// Authentication and rate limiting are left to the caller.
func NewAPI(auth *Auth, notifications *Notifications) http.Handler {
	server := api.NewStrictHandlerWithOptions(
		apiServer{Auth: auth, Notifications: notifications},
		nil,
		api.StrictHTTPServerOptions{
			RequestErrorHandlerFunc:  writeBodyError,
			ResponseErrorHandlerFunc: writeError,
		},
	)
	return api.HandlerWithOptions(server, api.StdHTTPServerOptions{ErrorHandlerFunc: writeParamError})
}

func writeError(w http.ResponseWriter, r *http.Request, err error) {
	xerrors.WriteError(r.Context(), w, err)
}

// writeBodyError handles request bodies that are not valid JSON.
func writeBodyError(w http.ResponseWriter, r *http.Request, err error) {
	// the spec keeps this endpoint's errors as plain text
	if r.URL.Path == refreshPath {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return
	}
	writeError(w, r, xerrors.BadRequest(xerrors.WithMessage("invalid JSON body"), xerrors.WithCause(err)))
}

// writeParamError handles query parameters that do not parse as their type.
func writeParamError(w http.ResponseWriter, r *http.Request, err error) {
	if perr, ok := errors.AsType[*api.InvalidParamFormatError](err); ok {
		switch perr.ParamName {
		case "cursor":
			err = errInvalidCursor()
		case "limit":
			err = errInvalidLimit()
		default:
			err = xerrors.BadRequest(xerrors.WithMessage("invalid "+perr.ParamName+" parameter"), xerrors.WithCause(err))
		}
	} else {
		err = xerrors.BadRequest(xerrors.WithMessage("invalid request parameters"), xerrors.WithCause(err))
	}
	writeError(w, r, err)
}
