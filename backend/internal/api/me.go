package api

import (
	"context"
	"errors"
	"net/http"
	"strconv"

	"github.com/iliaatmazhitov/nexus/internal/httpx"
	"github.com/iliaatmazhitov/nexus/internal/identity"
)

type meResponse struct {
	ID        string `json:"id"`
	FirstName string `json:"first_name"`
	LastName  string `json:"last_name"`
	Email     string `json:"email"`
	Username  string `json:"username"`
}

type ProfileGetter interface {
	GetProfile(ctx context.Context, userID uint64) (*identity.Profile, error)
}

func handleMe(service ProfileGetter) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		userID, ok := userIDFromContext(r.Context())
		if !ok {
			w.Header().Set("WWW-Authenticate", "Bearer")
			httpx.SetRequestError(r.Context(), "unauthenticated", nil)
			httpx.WriteError(r.Context(), w, http.StatusUnauthorized, "unauthenticated", "missing or invalid token")
			return
		}
		profile, err := service.GetProfile(r.Context(), userID)
		if err != nil {
			status := http.StatusInternalServerError
			code := "internal"
			message := "internal error"

			if errors.Is(err, identity.ErrUserNotFound) {
				status = http.StatusUnauthorized
				code = "unauthenticated"
				message = "missing or invalid token"

				w.Header().Set("WWW-Authenticate", "Bearer")
			}

			var logErr error
			if status == http.StatusInternalServerError {
				logErr = errors.New("profile: failed to get user")
			}

			httpx.SetRequestError(r.Context(), code, logErr)
			httpx.WriteError(r.Context(), w, status, code, message)
			return
		}

		response := meResponse{
			ID:        strconv.FormatUint(profile.ID, 10),
			FirstName: profile.FirstName,
			LastName:  profile.LastName,
			Email:     profile.Email,
			Username:  profile.Username,
		}

		httpx.WriteJSON(r.Context(), w, http.StatusOK, response)
	}
}
