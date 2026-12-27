package api

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/iliaatmazhitov/nexus/internal/httpx"
	"github.com/iliaatmazhitov/nexus/internal/identity"
)

type SessionResolver interface {
	FindActive(ctx context.Context, token string) (*identity.Session, error)
}

func requireSession(resolver SessionResolver) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			headers := r.Header.Values("Authorization")

			if len(headers) != 1 {
				w.Header().Set("WWW-Authenticate", "Bearer")
				httpx.SetRequestError(r.Context(), "unauthenticated", nil)
				httpx.WriteError(r.Context(), w, http.StatusUnauthorized, "unauthenticated", "missing or invalid token")
				return
			}

			parts := strings.Fields(headers[0])

			if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") {
				w.Header().Set("WWW-Authenticate", "Bearer")
				httpx.SetRequestError(r.Context(), "unauthenticated", nil)
				httpx.WriteError(r.Context(), w, http.StatusUnauthorized, "unauthenticated", "missing or invalid token")
				return
			}

			token := parts[1]
			session, err := resolver.FindActive(r.Context(), token)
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
					logErr = errors.New("session: session resolution failed")
				}

				httpx.SetRequestError(r.Context(), code, logErr)
				httpx.WriteError(r.Context(), w, status, code, message)
				return
			}
			ctx := withUserID(r.Context(), session.UserID)
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}
