// Package config завантажує та перевіряє конфігурацію процесу.
package config

import (
	"fmt"
	"os"
	"strconv"

	"github.com/joho/godotenv"

	"github.com/igor-zatochniy/cryptopulse-telegram-bot/internal/workers"
)

const defaultPort = "8080"

// Config містить обов'язкові runtime-параметри застосунку.
type Config struct {
	DatabaseURL           string
	TelegramToken         string
	WebhookSecret         string
	CronSecret            string
	MetricsSecret         string
	Port                  string
	TelegramUpdateWorkers int
	PriceAlertsEnabled    bool
	PriceCardsEnabled     bool
	// TelegramPolling: процес сам забирає updates через getUpdates і веде розклад, тому webhook, /cron і публічна адреса не потрібні.
	TelegramPolling bool
	// OwnerChatID — особистий чат, якому доступний звіт /stats; 0 вимикає звіт.
	OwnerChatID int64
}

// Load читає локальний .env, якщо він існує, та перевіряє обов'язкові змінні.
func Load() (Config, error) {
	_ = godotenv.Load()

	updateWorkers, err := optionalPositiveInt(
		"TELEGRAM_UPDATE_WORKERS",
		workers.DefaultTelegramUpdateWorkerCount,
	)
	if err != nil {
		return Config{}, err
	}
	if updateWorkers > workers.MaxTelegramUpdateWorkerCount {
		return Config{}, fmt.Errorf(
			"TELEGRAM_UPDATE_WORKERS must not exceed %d",
			workers.MaxTelegramUpdateWorkerCount,
		)
	}

	alertsEnabled, err := optionalBool("PRICE_ALERTS_ENABLED", false)
	if err != nil {
		return Config{}, err
	}
	cardsEnabled, err := optionalBool("PRICE_CARDS_ENABLED", true)
	if err != nil {
		return Config{}, err
	}
	polling, err := optionalBool("TELEGRAM_POLLING", false)
	if err != nil {
		return Config{}, err
	}
	ownerChatID, err := optionalChatID("OWNER_CHAT_ID")
	if err != nil {
		return Config{}, err
	}
	cfg := Config{
		DatabaseURL:           os.Getenv("DATABASE_URL"),
		TelegramToken:         os.Getenv("TELEGRAM_APITOKEN"),
		WebhookSecret:         os.Getenv("WEBHOOK_SECRET_TOKEN"),
		CronSecret:            os.Getenv("CRON_SECRET"),
		MetricsSecret:         os.Getenv("METRICS_SECRET"),
		Port:                  Port(),
		TelegramUpdateWorkers: updateWorkers,
		PriceAlertsEnabled:    alertsEnabled,
		PriceCardsEnabled:     cardsEnabled,
		TelegramPolling:       polling,
		OwnerChatID:           ownerChatID,
	}

	required := []struct {
		name  string
		value string
	}{
		{"DATABASE_URL", cfg.DatabaseURL},
		{"TELEGRAM_APITOKEN", cfg.TelegramToken},
		{"WEBHOOK_SECRET_TOKEN", cfg.WebhookSecret},
		{"CRON_SECRET", cfg.CronSecret},
		{"METRICS_SECRET", cfg.MetricsSecret},
	}
	for _, variable := range required {
		if variable.value == "" {
			return Config{}, fmt.Errorf("required environment variable %s is missing", variable.name)
		}
	}
	if cfg.MetricsSecret == cfg.CronSecret {
		return Config{}, fmt.Errorf("METRICS_SECRET must differ from CRON_SECRET")
	}

	return cfg, nil
}

// Port повертає HTTP-порт із безпечним значенням за замовчуванням.
func Port() string {
	if port := os.Getenv("PORT"); port != "" {
		return port
	}
	return defaultPort
}

func optionalBool(name string, defaultValue bool) (bool, error) {
	raw := os.Getenv(name)
	if raw == "" {
		return defaultValue, nil
	}

	value, err := strconv.ParseBool(raw)
	if err != nil {
		return false, fmt.Errorf("%s must be a boolean", name)
	}
	return value, nil
}

func optionalChatID(name string) (int64, error) {
	raw := os.Getenv(name)
	if raw == "" {
		return 0, nil
	}
	value, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || value < 1 {
		return 0, fmt.Errorf("%s must be the ID of a private chat", name)
	}
	return value, nil
}

func optionalPositiveInt(name string, defaultValue int) (int, error) {
	raw := os.Getenv(name)
	if raw == "" {
		return defaultValue, nil
	}

	value, err := strconv.Atoi(raw)
	if err != nil || value < 1 {
		return 0, fmt.Errorf("%s must be a positive integer", name)
	}
	return value, nil
}
