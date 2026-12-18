package api

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/iliaatmazhitov/nexus/internal/httpx"
	"github.com/iliaatmazhitov/nexus/internal/identity"
)

type Logout interface {
	Revoke(ctx context.Context, token string) error
}

func handleLogout(service Logout) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var buf [1]byte

		n, err := io.ReadFull(r.Body, buf[:])
		if n != 0 || !errors.Is(err, io.EOF) {
			httpx.SetRequestError(r.Context(), "invalid_request", nil)
			httpx.WriteError(r.Context(), w, http.StatusBadRequest,
				"invalid_request", "request body must be empty")
			return
		}

		authorization := r.Header.Get("Authorization")
		parts := strings.Fields(authorization)

		if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") {
			w.Header().Set("WWW-Authenticate", "Bearer")
			httpx.SetRequestError(r.Context(), "unauthenticated", nil)
			httpx.WriteError(r.Context(), w, http.StatusUnauthorized, "unauthenticated", "missing or invalid token")
			return
		}

		token := parts[1]
		err = service.Revoke(r.Context(), token)
		if err != nil {
			status := http.StatusInternalServerError
			code := "internal"
			message := "internal error"

			if errors.Is(err, identity.ErrSessionNotFound) {
				status = http.StatusUnauthorized
				code = "unauthenticated"
				message = "missing or invalid token"

				w.Header().Set("WWW-Authenticate", "Bearer")
			}

			var logErr error
			if status == http.StatusInternalServerError {
				logErr = errors.New("logout: session revocation failed")
			}

			httpx.SetRequestError(r.Context(), code, logErr)
			httpx.WriteError(r.Context(), w, status, code, message)
			return
		}

		w.WriteHeader(http.StatusNoContent)
	}
}
