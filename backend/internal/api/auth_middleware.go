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

func writeUnauthenticated(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("WWW-Authenticate", "Bearer")
	httpx.SetRequestError(r.Context(), "unauthenticated", nil)
	httpx.WriteError(r.Context(), w, http.StatusUnauthorized, "unauthenticated", "missing or invalid token")
}

func requireSession(resolver SessionResolver) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			headers := r.Header.Values("Authorization")

			if len(headers) != 1 {
				writeUnauthenticated(w, r)
				return
			}

			parts := strings.Fields(headers[0])

			if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") {
				writeUnauthenticated(w, r)
				return
			}

			token := parts[1]
			session, err := resolver.FindActive(r.Context(), token)
			if err != nil {
				if errors.Is(err, identity.ErrSessionNotFound) {
					writeUnauthenticated(w, r)
					return
				}
				httpx.SetRequestError(r.Context(), "internal", errors.New("session: session resolution failed"))
				httpx.WriteError(r.Context(), w, http.StatusInternalServerError, "internal", "internal error")
				return
			}
			ctx := withUserID(r.Context(), session.UserID)
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}
