package config

import (
	"strings"
	"testing"

	"github.com/igor-zatochniy/cryptopulse-telegram-bot/internal/workers"
)

func TestLoadUsesDefaultTelegramUpdateWorkerCount(t *testing.T) {
	setRequiredEnvironment(t)
	t.Setenv("TELEGRAM_UPDATE_WORKERS", "")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	if cfg.TelegramUpdateWorkers != workers.DefaultTelegramUpdateWorkerCount {
		t.Fatalf(
			"update workers = %d, want %d",
			cfg.TelegramUpdateWorkers,
			workers.DefaultTelegramUpdateWorkerCount,
		)
	}
}

func TestLoadAcceptsConfiguredTelegramUpdateWorkerCount(t *testing.T) {
	setRequiredEnvironment(t)
	t.Setenv("TELEGRAM_UPDATE_WORKERS", "4")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	if cfg.TelegramUpdateWorkers != 4 {
		t.Fatalf("update workers = %d, want 4", cfg.TelegramUpdateWorkers)
	}
}

func TestLoadRejectsTelegramUpdateWorkerCountAboveConnectionBudget(t *testing.T) {
	setRequiredEnvironment(t)
	t.Setenv("TELEGRAM_UPDATE_WORKERS", "5")

	if _, err := Load(); err == nil {
		t.Fatal("expected invalid worker count error")
	}
}

func TestLoadRejectsMissingMetricsSecret(t *testing.T) {
	setRequiredEnvironment(t)
	t.Setenv("METRICS_SECRET", "")

	if _, err := Load(); err == nil {
		t.Fatal("expected missing METRICS_SECRET error")
	}
}

func TestLoadRejectsMetricsSecretMatchingCronSecret(t *testing.T) {
	setRequiredEnvironment(t)
	t.Setenv("METRICS_SECRET", "cron-secret")

	if _, err := Load(); err == nil {
		t.Fatal("expected shared metrics and cron secret error")
	}
}

func setRequiredEnvironment(t *testing.T) {
	t.Helper()

	t.Setenv("DATABASE_URL", "postgres://example")
	t.Setenv("TELEGRAM_APITOKEN", "test-token")
	t.Setenv("WEBHOOK_SECRET_TOKEN", "webhook-secret")
	t.Setenv("CRON_SECRET", "cron-secret")
	t.Setenv("METRICS_SECRET", "metrics-secret")
	t.Setenv("PRICE_ALERTS_ENABLED", "")
	t.Setenv("PRICE_CARDS_ENABLED", "")
	t.Setenv("OWNER_CHAT_ID", "")
	t.Setenv("HEALTH_SIGNAL_URL", "")
}

func TestOwnerChatIDIsOptionalPrivateChat(t *testing.T) {
	setRequiredEnvironment(t)
	for value, want := range map[string]int64{"": 0, "123456789": 123456789} {
		t.Setenv("OWNER_CHAT_ID", value)
		if cfg, err := Load(); err != nil || cfg.OwnerChatID != want {
			t.Fatalf("%q: owner=%d, err=%v", value, cfg.OwnerChatID, err)
		}
	}
	for _, value := range []string{"-100", "0", "@name"} {
		t.Setenv("OWNER_CHAT_ID", value)
		if _, err := Load(); err == nil {
			t.Fatalf("accepted OWNER_CHAT_ID %q", value)
		}
	}
}

func TestPriceCardsAreOnUnlessDisabled(t *testing.T) {
	setRequiredEnvironment(t)
	for value, want := range map[string]bool{"": true, "true": true, "false": false} {
		t.Setenv("PRICE_CARDS_ENABLED", value)
		if cfg, err := Load(); err != nil || cfg.PriceCardsEnabled != want {
			t.Fatalf("flag %q: enabled=%v, err=%v", value, cfg.PriceCardsEnabled, err)
		}
	}
	t.Setenv("PRICE_CARDS_ENABLED", "invalid")
	if _, err := Load(); err == nil {
		t.Fatal("accepted invalid PRICE_CARDS_ENABLED")
	}
}

func TestPriceAlertsRequireExplicitEnablement(t *testing.T) {
	setRequiredEnvironment(t)
	for _, value := range []string{"", "false", "true", "invalid"} {
		t.Setenv("PRICE_ALERTS_ENABLED", value)
		cfg, err := Load()
		if value == "invalid" {
			if err == nil {
				t.Fatal("accepted invalid PRICE_ALERTS_ENABLED")
			}
			continue
		}
		if err != nil || cfg.PriceAlertsEnabled != (value == "true") {
			t.Fatalf("flag %q: enabled=%v, err=%v", value, cfg.PriceAlertsEnabled, err)
		}
	}
}

func TestLoadKeepsTheWebhookUnlessPollingIsRequested(t *testing.T) {
	setRequiredEnvironment(t)
	for value, want := range map[string]bool{"": false, "false": false, "true": true} {
		t.Setenv("TELEGRAM_POLLING", value)
		cfg, err := Load()
		if err != nil || cfg.TelegramPolling != want {
			t.Errorf("TELEGRAM_POLLING=%q: polling = %v, error = %v", value, cfg.TelegramPolling, err)
		}
	}
	t.Setenv("TELEGRAM_POLLING", "yes please")
	if _, err := Load(); err == nil {
		t.Error("expected an error for a value that is not a boolean")
	}
}

func TestHealthSignalURL(t *testing.T) {
	setRequiredEnvironment(t)
	for value, valid := range map[string]bool{
		"":                                      true,
		"https://checks.example.com/ping/code1": true,
		"https://checks.example.com:8443/ping/code1":  true,
		"http://host.docker.internal:8080/ping/code1": true,
		"http://checks.example.com/ping/code1":        false,
		"checks.example.com/ping/code1":               false,
		"https:///ping/code1":                         false,
		"https://checks.example.com/ping?code=code1":  false,
	} {
		t.Setenv("HEALTH_SIGNAL_URL", value)
		cfg, err := Load()
		if valid && (err != nil || cfg.HealthSignalURL != value) {
			t.Errorf("%q must be accepted, got %q and %v", value, cfg.HealthSignalURL, err)
		}
		if !valid && (err == nil || strings.Contains(err.Error(), "code1")) {
			t.Errorf("%q must be refused without showing it, got %v", value, err)
		}
	}
}
