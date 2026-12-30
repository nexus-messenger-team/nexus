package api

import (
	"errors"
	"log/slog"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	"github.com/iliaatmazhitov/nexus/internal/health"
	"github.com/iliaatmazhitov/nexus/internal/httpx"
)

var (
	ErrHealthRequired       = errors.New("api: Health is required")
	ErrLoggerRequired       = errors.New("api: Logger is required")
	ErrRegistrationRequired = errors.New("api: Registration is required")
	ErrLoginRequired        = errors.New("api: Login is required")
	ErrLogoutRequired       = errors.New("api: Logout is required")
	ErrProfileRequired      = errors.New("api: Profile is required")
	ErrSessionRequired      = errors.New("api: Session is required")
	ErrChatsRequired        = errors.New("api: Chats is required")
	ErrMessagesRequired     = errors.New("api: Messages is required")
)

// Dependencies: тут будет все, что нужно роутеру извне
type Dependencies struct {
	Health       *health.Health
	Logger       *slog.Logger
	Registration Register
	Login        Login
	Logout       Logout
	Profile      ProfileGetter
	Session      SessionResolver
	Chats        ChatService
	Messages     MessageService
}

// Собирает http роутинг приложения
//
//nolint:gocritic // Зависимости передаются один раз при сборке роутера.
func NewRouter(d Dependencies) (http.Handler, error) {
	// TODO: нужно будет вынести эти проверки в отдельную функцию, чтобы тут не было каши (задача для Егора)
	if d.Health == nil {
		return nil, ErrHealthRequired
	}

	if d.Logger == nil {
		return nil, ErrLoggerRequired
	}

	if d.Registration == nil {
		return nil, ErrRegistrationRequired
	}

	if d.Login == nil {
		return nil, ErrLoginRequired
	}

	if d.Logout == nil {
		return nil, ErrLogoutRequired
	}

	if d.Profile == nil {
		return nil, ErrProfileRequired
	}

	if d.Session == nil {
		return nil, ErrSessionRequired
	}

	if d.Chats == nil {
		return nil, ErrChatsRequired
	}

	if d.Messages == nil {
		return nil, ErrMessagesRequired
	}

	r := chi.NewRouter()
	r.Use(middleware.RequestID, middleware.ClientIPFromRemoteAddr, httpx.AccessLog(d.Logger), httpx.Recoverer)

	r.NotFound(handleNotFound)
	r.MethodNotAllowed(handleMethodNotAllowed)

	r.Get("/livez", d.Health.Live)
	r.Get("/readyz", d.Health.Ready)

	r.Route("/api/v1", func(r chi.Router) {
		r.Post("/register", handleUserRegistration(d.Registration))
		r.Post("/login", handleLogin(d.Login))
		r.Post("/logout", handleLogout(d.Logout))

		r.Group(func(r chi.Router) {
			r.Use(requireSession(d.Session))
			r.Get("/me", handleMe(d.Profile))
			r.Post("/chats", handleCreateChat(d.Chats))
			r.Get("/chats", handleListChats(d.Chats))
			r.Post("/chats/{chat_id}/messages", handleSendMessage(d.Messages))
			r.Get("/chats/{chat_id}/messages", handleListMessages(d.Messages))
		})
	})

	return r, nil
}

func handleNotFound(w http.ResponseWriter, r *http.Request) {
	httpx.SetRequestError(r.Context(), "not_found", nil)
	httpx.WriteError(r.Context(), w, http.StatusNotFound, "not_found", "route not found")
}

func handleMethodNotAllowed(w http.ResponseWriter, r *http.Request) {
	httpx.SetRequestError(r.Context(), "method_not_allowed", nil)
	httpx.WriteError(r.Context(), w, http.StatusMethodNotAllowed, "method_not_allowed", "method not allowed")
}
