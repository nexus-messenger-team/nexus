package config

import (
	"errors"
	"time"

	"github.com/caarlos0/env/v11"
)

type Config struct {
	DatabaseURL     string        `env:"DATABASE_URL,required,notEmpty"`
	AppEnv          string        `env:"APP_ENV" envDefault:"dev"`
	LogFormat       string        `env:"LOG_FORMAT" envDefault:"json"`
	LogLevel        string        `env:"LOG_LEVEL" envDefault:"INFO"`
	ShutdownDrain   time.Duration `env:"SHUTDOWN_DRAIN" envDefault:"0s"`
	ShutdownTimeout time.Duration `env:"SHUTDOWN_TIMEOUT" envDefault:"10s"`
}

func (cfg *Config) validate() error {
	if cfg.LogFormat != "json" && cfg.LogFormat != "text" {
		return errors.New("LOG_FORMAT must be json or text")
	}
	if cfg.LogLevel != "INFO" && cfg.LogLevel != "WARN" && cfg.LogLevel != "DEBUG" && cfg.LogLevel != "ERROR" {
		return errors.New("LOG_LEVEL must be one of the variations: INFO, WARN, DEBUG, ERROR")
	}
	if cfg.ShutdownDrain < 0 {
		return errors.New("SHUTDOWN_DRAIN must be non-negative")
	}
	if cfg.ShutdownTimeout <= 0 {
		return errors.New("SHUTDOWN_TIMEOUT must be positive")
	}
	return nil
}

func Load() (Config, error) {
	var cfg Config
	if err := env.Parse(&cfg); err != nil {
		return Config{}, err
	}

	if err := cfg.validate(); err != nil {
		return Config{}, err
	}

	return cfg, nil
}
