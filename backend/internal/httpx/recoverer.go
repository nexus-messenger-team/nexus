package httpx

import (
	"fmt"
	"net/http"

	"github.com/go-chi/chi/v5/middleware"
)

func Recoverer(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ww := middleware.NewWrapResponseWriter(w, r.ProtoMajor)
		defer func() {
			if v := recover(); v != nil {
				if v == http.ErrAbortHandler { //nolint:errorlint
					panic(v)
				}

				SetRequestError(r.Context(), "internal", fmt.Errorf("%v", v))
				state, ok := r.Context().Value(requestLogKey{}).(*requestLog)
				if ok && state != nil {
					state.isPanic = true
				}

				if ww.Status() != 0 {
					panic(http.ErrAbortHandler)
				}

				ww.Header().Del("Content-Length")
				ww.Header().Del("Content-Encoding")
				WriteError(r.Context(), ww, http.StatusInternalServerError, "internal", "internal server error")
			}
		}()

		next.ServeHTTP(ww, r)
	})
}
