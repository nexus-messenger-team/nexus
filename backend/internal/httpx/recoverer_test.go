package httpx

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/go-chi/chi/v5"
)

func TestRecovererPanicResponse(t *testing.T) {
	tests := []struct {
		name       string
		before     func(http.ResponseWriter)
		wantStatus int
		wantBody   string
		wantAbort  bool
	}{
		{
			name:       "before response",
			wantStatus: http.StatusInternalServerError,
		},
		{
			name: "after explicit status",
			before: func(w http.ResponseWriter) {
				w.WriteHeader(http.StatusAccepted)
			},
			wantStatus: http.StatusAccepted,
			wantAbort:  true,
		},
		{
			name: "after implicit status",
			before: func(w http.ResponseWriter) {
				_, _ = w.Write([]byte("partial"))
			},
			wantStatus: http.StatusOK,
			wantBody:   "partial",
			wantAbort:  true,
		},
		{
			name: "after flush",
			before: func(w http.ResponseWriter) {
				w.(http.Flusher).Flush()
			},
			wantStatus: http.StatusOK,
			wantAbort:  true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			state := &requestLog{}
			req := httptest.NewRequest(http.MethodGet, "/", nil)
			ctx := context.WithValue(req.Context(), requestLogKey{}, state)
			req = req.WithContext(ctx)
			rec := httptest.NewRecorder()

			handler := Recoverer(http.HandlerFunc(
				func(w http.ResponseWriter, _ *http.Request) {
					if tt.before != nil {
						tt.before(w)
					}
					panic("test panic")
				},
			))

			var recovered any
			func() {
				defer func() {
					recovered = recover()
				}()
				handler.ServeHTTP(rec, req)
			}()

			if tt.wantAbort {
				if recovered != http.ErrAbortHandler { //nolint:errorlint // Проверяем точное значение паники, которое ожидает net/http.
					t.Fatalf("panic: got %v, want ErrAbortHandler", recovered)
				}
			} else if recovered != nil {
				t.Fatalf("unexpected panic: %v", recovered)
			}

			if rec.Code != tt.wantStatus {
				t.Errorf("status: got %d, want %d", rec.Code, tt.wantStatus)
			}

			if !state.isPanic {
				t.Error("panic flag was not set")
			}
			if state.ErrorCode != "internal" {
				t.Errorf("error code: got %q, want internal", state.ErrorCode)
			}
			if state.Error == nil {
				t.Fatal("panic cause was not saved")
			}
			if state.Error.Error() != "test panic" {
				t.Errorf("panic cause: got %q", state.Error.Error())
			}

			if tt.wantAbort {
				if rec.Body.String() != tt.wantBody {
					t.Errorf("body: got %q, want %q", rec.Body.String(), tt.wantBody)
				}
				return
			}

			if got := rec.Header().Get("Content-Type"); got != "application/json" {
				t.Errorf("Content-Type: got %q, want application/json", got)
			}

			var body struct {
				Error struct {
					Code    string `json:"code"`
					Message string `json:"message"`
				} `json:"error"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
				t.Fatalf("invalid JSON response: %v", err)
			}
			if body.Error.Code != "internal" {
				t.Errorf("response error code: got %q", body.Error.Code)
			}
			if body.Error.Message != "internal server error" {
				t.Errorf("response message: got %q", body.Error.Message)
			}
		})
	}
}

func TestRecovererPassesThroughAbortHandler(t *testing.T) {
	state := &requestLog{}
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	ctx := context.WithValue(req.Context(), requestLogKey{}, state)
	req = req.WithContext(ctx)
	rec := httptest.NewRecorder()

	handler := Recoverer(http.HandlerFunc(
		func(_ http.ResponseWriter, _ *http.Request) {
			panic(http.ErrAbortHandler)
		},
	))

	var recovered any
	func() {
		defer func() {
			recovered = recover()
		}()
		handler.ServeHTTP(rec, req)
	}()

	if recovered != http.ErrAbortHandler { //nolint:errorlint // Проверяем точное значение паники, которое ожидает net/http.
		t.Fatalf("panic: got %v, want ErrAbortHandler", recovered)
	}
	if state.isPanic || state.Error != nil || state.ErrorCode != "" {
		t.Errorf("explicit abort changed error state: %+v", state)
	}
	if rec.Body.Len() != 0 {
		t.Errorf("explicit abort wrote a response body: %q", rec.Body.String())
	}
}

func TestRecovererPanicAfterWriteIsLoggedAsError(t *testing.T) {
	for _, path := range []string{"/example", "/readyz"} {
		t.Run(path, func(t *testing.T) {
			var output bytes.Buffer
			logger := slog.New(slog.NewJSONHandler(&output, nil))

			router := chi.NewRouter()
			router.Use(AccessLog(logger))
			router.Use(Recoverer)
			router.Get(path, func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write([]byte("partial"))
				panic("test panic")
			})

			var recovered any
			func() {
				defer func() {
					recovered = recover()
				}()
				router.ServeHTTP(
					httptest.NewRecorder(),
					httptest.NewRequest(http.MethodGet, path, nil),
				)
			}()

			if recovered != http.ErrAbortHandler { //nolint:errorlint // Проверяем точное значение паники, которое ожидает net/http.
				t.Fatalf("panic: got %v, want ErrAbortHandler", recovered)
			}

			lines := bytes.Split(bytes.TrimSpace(output.Bytes()), []byte("\n"))
			if len(lines) != 1 {
				t.Fatalf("expected one log record, got %q", output.String())
			}

			var entry struct {
				Level     string `json:"level"`
				Status    int    `json:"status"`
				ErrorCode string `json:"error_code"`
				Error     string `json:"error"`
			}
			if err := json.Unmarshal(lines[0], &entry); err != nil {
				t.Fatalf("invalid JSON log: %v", err)
			}

			if entry.Level != "ERROR" {
				t.Errorf("level: got %q, want ERROR", entry.Level)
			}
			if entry.Status != http.StatusOK {
				t.Errorf("logged status: got %d, want 200", entry.Status)
			}
			if entry.ErrorCode != "internal" {
				t.Errorf("logged error code: got %q", entry.ErrorCode)
			}
			if entry.Error != "test panic" {
				t.Errorf("logged panic cause: got %q", entry.Error)
			}
		})
	}
}
