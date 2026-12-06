package config_test

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/iliaatmazhitov/nexus/internal/config"
)

/*
DatabaseURL     string
AppEnv          string
LogFormat       string
LogLevel        string
ShutdownDrain   time.Duration
ShutdownTimeout time.Duration
*/

func TestDBUrlIntegriy(t *testing.T) {
	tests := []struct {
		name             string
		databaseURL      string
		appEnv           string
		logFormat        string
		logLevel         string
		shutdownDrain    string // не time.Duration чтобы можно было передать пустую строку в Load
		shutdownTimeout  string // и отличать незаданне поля от 0s
		expectedError    bool
		unsetDatabaseURL bool
		wantErrText      string
	}{
		{
			name:          "notEmpty DatabaseUrl",
			databaseURL:   "",
			expectedError: true,
		},
		{
			name:          "correct DatabaseUrl",
			databaseURL:   "postgresql://demo:demo@127.0.0.1:5432/demo?sslmode=disable",
			expectedError: false,
		},
		{
			name:             "nil DatabaseURL",
			expectedError:    true,
			unsetDatabaseURL: true,
		},
		{
			name:            "loads explicit settings",
			databaseURL:     "notEmptyURL",
			appEnv:          "prod",
			logFormat:       "text",
			logLevel:        "WARN",
			shutdownDrain:   "5s",
			shutdownTimeout: "30s",
			expectedError:   false,
		},
		{
			name:          "accepts DEBUG log level",
			databaseURL:   "notEmptyURL",
			logLevel:      "DEBUG",
			expectedError: false,
		},
		{
			name:          "accepts ERROR log level",
			databaseURL:   "notEmptyURL",
			logLevel:      "ERROR",
			expectedError: false,
		},
		{
			name:          "uncorrect settings for optional settings",
			databaseURL:   "notEmptyURL",
			logFormat:     "cup",
			expectedError: true,
			wantErrText:   "LOG_FORMAT must be json or text",
		},
		{
			name:          "uncorrect settings for optional settings",
			databaseURL:   "notEmptyURL",
			logLevel:      "car",
			expectedError: true,
			wantErrText:   "LOG_LEVEL must be one of the variations: INFO, WARN, DEBUG, ERROR",
		},
		{
			name:          "uncorrect settings for optional settings",
			databaseURL:   "notEmptyURL",
			shutdownDrain: "-1s",
			expectedError: true,
			wantErrText:   "SHUTDOWN_DRAIN must be non-negative",
		},
		{
			name:            "uncorrect settings for optional settings",
			databaseURL:     "notEmptyURL",
			shutdownTimeout: "-2s",
			expectedError:   true,
			wantErrText:     "SHUTDOWN_TIMEOUT must be positive",
		},
		{
			name:            "uncorrect settings for optional settings",
			databaseURL:     "notEmptyURL",
			shutdownTimeout: "0s",
			expectedError:   true,
			wantErrText:     "SHUTDOWN_TIMEOUT must be positive",
		},
		{
			name:            "uncorrect settings for optional settings",
			databaseURL:     "notEmptyURL",
			shutdownTimeout: "10s.",
			expectedError:   true,
			wantErrText:     "invalid duration",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("DATABASE_URL", tc.databaseURL)
			t.Setenv("APP_ENV", tc.appEnv)
			t.Setenv("LOG_FORMAT", tc.logFormat)
			t.Setenv("LOG_LEVEL", tc.logLevel)
			t.Setenv("SHUTDOWN_DRAIN", tc.shutdownDrain)
			t.Setenv("SHUTDOWN_TIMEOUT", tc.shutdownTimeout)

			// os.Unsetenv убирает "DATABASE_URL" из окружения создавая nil случай
			if tc.unsetDatabaseURL {
				if err := os.Unsetenv("DATABASE_URL"); err != nil {
					t.Fatal("problems with test: os.Unsetenv not work, ", err)
				}
			}

			cfg, err := config.Load()
			if (err != nil) != tc.expectedError {
				t.Fatalf("Setenv error: %v", err)
			}
			if err != nil {
				// проверка ситуаций с поломанными значениями у второстепенных параметров
				if tc.wantErrText != "" && !strings.Contains(err.Error(), tc.wantErrText) {
					t.Errorf("error = %q, want it to contain %q", err, tc.wantErrText)
				}
				return
			}
			if cfg.DatabaseURL != tc.databaseURL {
				t.Errorf("DATABASE_URL: want %q, got %q", tc.databaseURL, cfg.DatabaseURL)
			}

			// проверки дефолтных значений
			if (tc.appEnv != "") && ((cfg.AppEnv != tc.appEnv) != tc.expectedError) {
				t.Errorf("APP_ENV default: want %q, got %q", tc.appEnv, cfg.AppEnv)
			}
			if (tc.logFormat != "") && ((cfg.LogFormat != tc.logFormat) != tc.expectedError) {
				t.Errorf("LOG_FORMAT default: want %q, got %q", tc.logFormat, cfg.LogFormat)
			}
			if (tc.logLevel != "") && ((cfg.LogLevel != tc.logLevel) != tc.expectedError) {
				t.Errorf("LOG_LEVEL default: want %q, got %q", tc.logLevel, cfg.LogLevel)
			}
			if (tc.shutdownDrain != "") && ((cfg.ShutdownDrain.String() != tc.shutdownDrain) != tc.expectedError) {
				t.Errorf("SHUTDOWN_DRAIN default: want %q, got %q", tc.shutdownDrain, cfg.ShutdownDrain)
			}
			if (tc.shutdownTimeout != "") && ((cfg.ShutdownTimeout.String() != tc.shutdownTimeout) != tc.expectedError) {
				t.Errorf("SHUTDOWN_TIMEOUT default: want %q, got %q", tc.shutdownTimeout, cfg.ShutdownTimeout)
			}
		})
	}
}

func TestLoadDefaults(t *testing.T) {
	databaseURL := "postgresql://demo:demo@127.0.0.1:5432/demo?sslmode=disable"
	expectedAppEnv := "dev"
	expectedLogFormat := "json"
	expectedLogLevel := "INFO"
	expectedShutdownDrain := 0 * time.Second
	expectedShutdownTimeout := 10 * time.Second
	t.Setenv("DATABASE_URL", databaseURL)
	t.Setenv("APP_ENV", "")
	t.Setenv("LOG_FORMAT", "")
	t.Setenv("LOG_LEVEL", "")
	t.Setenv("SHUTDOWN_DRAIN", "")
	t.Setenv("SHUTDOWN_TIMEOUT", "")
	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("Setenv error: %v", err)
	}
	if cfg.AppEnv != expectedAppEnv {
		t.Errorf("AppEnv: want %q, got %q", expectedAppEnv, cfg.AppEnv)
	}
	if cfg.LogFormat != expectedLogFormat {
		t.Errorf("LogFormat: want %q, got %q", expectedLogFormat, cfg.LogFormat)
	}
	if cfg.LogLevel != expectedLogLevel {
		t.Errorf("LogLevel: want %q, got %q", expectedLogLevel, cfg.LogLevel)
	}
	if cfg.ShutdownDrain != expectedShutdownDrain {
		t.Errorf("ShutdownDrain: want %q, got %q", expectedShutdownDrain, cfg.ShutdownDrain)
	}
	if cfg.ShutdownTimeout != expectedShutdownTimeout {
		t.Errorf("ShutdownTimeout: want %q, got %q", expectedShutdownTimeout, cfg.ShutdownTimeout)
	}
}
