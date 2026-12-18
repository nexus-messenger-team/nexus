package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"

	"github.com/iliaatmazhitov/nexus/internal/httpx"
	"github.com/iliaatmazhitov/nexus/internal/identity"
)

type Login interface {
	Login(ctx context.Context, params identity.LoginParams) (*identity.IssuedSession, error)
}

type loginRequest struct {
	Email    loginString `json:"email"`
	Password loginString `json:"password"`
}

type loginResponse struct {
	AccessToken string    `json:"access_token"`
	TokenType   string    `json:"token_type"`
	ExpiresAt   time.Time `json:"expires_at"`
}

type loginString string

func (s *loginString) UnmarshalJSON(data []byte) error {
	if string(data) == "null" {
		return errors.New("null is not allowed")
	}

	var value string
	if err := json.Unmarshal(data, &value); err != nil {
		return err
	}

	*s = loginString(value)
	return nil
}

func handleLogin(service Login) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		// Ограничиваем тело запроса 16 Кб. При превышении лимита чтение вернёт ошибку,
		// которую ниже обработаем ответом 400 invalid_request.
		// Возможно, стоит задуматься над ограничением и поставить более жесткие границы.
		// Взял с запасом, для обычного JSON хватит точно.
		r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
		var req *loginRequest
		dec := json.NewDecoder(r.Body)
		dec.DisallowUnknownFields()

		if err := dec.Decode(&req); err != nil || req == nil {
			httpx.SetRequestError(r.Context(), "invalid_request", err)
			httpx.WriteError(r.Context(), w, http.StatusBadRequest, "invalid_request", "invalid request")
			return
		}

		// Decode читает только одну джейсонину. Он не гарантирует, что после него тело закончилось.
		// Проверяем еще раз, мог прийти неправильный запрос, EOF - тело закончилось, второго значения нет.
		var extra json.RawMessage
		if err := dec.Decode(&extra); err != io.EOF {
			httpx.SetRequestError(r.Context(), "invalid_request", nil)
			httpx.WriteError(r.Context(), w, http.StatusBadRequest, "invalid_request", "invalid request")
			return
		}

		loginParams := identity.LoginParams{
			Email:    string(req.Email),
			Password: string(req.Password),
		}

		session, err := service.Login(r.Context(), loginParams)
		if err != nil {
			status := http.StatusInternalServerError
			code := "internal"
			message := "internal error"

			if errors.Is(err, identity.ErrInvalidCredentials) {
				status = http.StatusUnauthorized
				code = "unauthenticated"
				message = "invalid credentials"
			}

			var logErr error
			if status == http.StatusInternalServerError {
				logErr = errors.New("login: failed to login")
			}

			httpx.SetRequestError(r.Context(), code, logErr)
			httpx.WriteError(r.Context(), w, status, code, message)
			return
		}

		response := loginResponse{
			AccessToken: session.Token,
			TokenType:   "Bearer",
			ExpiresAt:   session.ExpiresAt,
		}
		w.Header().Set("Cache-Control", "no-store")
		httpx.WriteJSON(r.Context(), w, http.StatusOK, response)
	}
}
