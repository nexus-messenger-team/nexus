package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"

	"github.com/iliaatmazhitov/nexus/internal/httpx"
	"github.com/iliaatmazhitov/nexus/internal/identity"
)

type Register interface {
	RegisterUser(ctx context.Context, request identity.RegisterParams) (*identity.User, error)
}
type registerRequest struct {
	FirstName string `json:"first_name"`
	LastName  string `json:"last_name"`
	Email     string `json:"email"`
	Password  string `json:"password"`
}

type registerResponse struct {
	ID        string `json:"id"`
	FirstName string `json:"first_name"`
	LastName  string `json:"last_name"`
	Email     string `json:"email"`
	Username  string `json:"username"`
}

func handleUserRegistration(service Register) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		// Ограничиваем тело запроса 16 Кб. При превышении лимита чтение вернёт ошибку,
		// которую ниже обработаем ответом 400 invalid_request.
		// Возможно, стоит задуматься над ограничением и поставить более жесткие границы.
		// Взял с запасом, для обычного JSON хватит точно.
		r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
		var req registerRequest
		dec := json.NewDecoder(r.Body)
		dec.DisallowUnknownFields()

		if err := dec.Decode(&req); err != nil {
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

		registerParams := identity.RegisterParams{
			FirstName: req.FirstName,
			LastName:  req.LastName,
			Email:     req.Email,
			Password:  req.Password,
		}

		user, err := service.RegisterUser(r.Context(), registerParams)
		if err != nil {
			status := http.StatusInternalServerError
			code := "internal"
			message := "internal error"

			switch {
			case errors.Is(err, identity.ErrInvalidRegistration):
				status = http.StatusBadRequest
				code = "invalid_request"
				message = "invalid request"

			case errors.Is(err, identity.ErrEmailTaken):
				status = http.StatusConflict
				code = "email_taken"
				message = "email already registered"

			case errors.Is(err, identity.ErrUsernameCandidatesExhausted):
				status = http.StatusConflict
				code = "username_taken"
				message = "all username candidates are taken"
			}

			var logErr error
			if status == http.StatusInternalServerError {
				logErr = errors.New("registration: failed to create user")
			}

			httpx.SetRequestError(r.Context(), code, logErr)
			httpx.WriteError(r.Context(), w, status, code, message)
			return
		}

		response := registerResponse{
			ID:        strconv.FormatUint(user.ID, 10),
			FirstName: user.FirstName,
			LastName:  user.LastName,
			Email:     user.Email,
			Username:  user.Username,
		}
		httpx.WriteJSON(r.Context(), w, http.StatusCreated, response)
	}
}
