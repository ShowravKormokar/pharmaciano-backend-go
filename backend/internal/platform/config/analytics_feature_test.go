package config

import (
	"strings"
	"testing"

	"github.com/spf13/viper"
)

func TestAnalyticsReadAPIFeatureDefaultsDisabled(t *testing.T) {
	settings := viper.New()
	applyDefaults(settings)

	if settings.GetBool("features.analytics_read_api") {
		t.Fatal("features.analytics_read_api defaulted to enabled")
	}
}

func TestAnalyticsReadAPIRequiresExplicitConfiguration(t *testing.T) {
	t.Setenv("FEATURES_ANALYTICS_READ_API", "true")
	settings := viper.New()
	settings.SetEnvKeyReplacer(strings.NewReplacer(".", "_"))
	settings.AutomaticEnv()
	applyDefaults(settings)

	var cfg Config
	if err := settings.Unmarshal(&cfg, decoderOptions...); err != nil {
		t.Fatalf("unmarshal feature config: %v", err)
	}
	if !cfg.Features.AnalyticsReadAPI {
		t.Fatal("explicit FEATURES_ANALYTICS_READ_API=true was not applied")
	}
}

func TestOutboxConfigIsDisabledByDefaultAndEnvironmentOverridable(t *testing.T) {
	settings := viper.New()
	settings.SetEnvKeyReplacer(strings.NewReplacer(".", "_"))
	settings.AutomaticEnv()
	applyDefaults(settings)

	var cfg Config
	if err := settings.Unmarshal(&cfg, decoderOptions...); err != nil {
		t.Fatalf("unmarshal defaults: %v", err)
	}
	if cfg.Outbox.Enabled {
		t.Fatal("outbox worker defaulted to enabled before handlers are wired")
	}
	if cfg.Outbox.MaxAttempts <= 0 || cfg.Outbox.LeaseDuration <= cfg.Outbox.HandlerTimeout {
		t.Fatalf("invalid outbox defaults: %+v", cfg.Outbox)
	}

	t.Setenv("OUTBOX_ENABLED", "true")
	settings.AutomaticEnv()
	if err := settings.Unmarshal(&cfg, decoderOptions...); err != nil {
		t.Fatalf("unmarshal environment override: %v", err)
	}
	if !cfg.Outbox.Enabled {
		t.Fatal("OUTBOX_ENABLED=true was not applied")
	}
}

func TestAIForecastingFeatureIsEnvironmentOverridable(t *testing.T) {
	t.Setenv("AI_ENABLED", "true")
	t.Setenv("FEATURES_AI_FORECASTING", "true")
	settings := viper.New()
	settings.SetEnvKeyReplacer(strings.NewReplacer(".", "_"))
	settings.AutomaticEnv()
	bindEnvVars(settings)
	applyDefaults(settings)

	var cfg Config
	if err := settings.Unmarshal(&cfg, decoderOptions...); err != nil {
		t.Fatalf("unmarshal AI feature config: %v", err)
	}
	if !cfg.AI.Enabled || !cfg.Features.AIForecasting {
		t.Fatalf("AI feature env vars were not applied: ai.enabled=%t features.ai_forecasting=%t",
			cfg.AI.Enabled, cfg.Features.AIForecasting)
	}
}

func TestPepperAndFeatureEnvironmentAliases(t *testing.T) {
	t.Setenv("PEPPER_CURRENT_ID", "current-test")
	t.Setenv("PEPPER_CURRENT", "test-current-pepper-secret")
	t.Setenv("PEPPER_PREVIOUS_ID", "previous-test")
	t.Setenv("PEPPER_PREVIOUS", "test-previous-pepper-secret")
	t.Setenv("FEATURES_WEBSOCKET_NOTIFICATIONS", "false")
	t.Setenv("FEATURES_LEDGER_AUTOPOST", "false")
	t.Setenv("FEATURES_BRANCH_TRANSFERS", "false")

	settings := viper.New()
	settings.SetConfigType("yaml")
	settings.SetEnvKeyReplacer(strings.NewReplacer(".", "_"))
	settings.AutomaticEnv()
	if err := settings.ReadConfig(strings.NewReader(`
password:
  pepper:
    current_id: ""
    current: ""
    previous_id: ""
    previous: ""
features:
  websocket_notifications: true
  ledger_autopost: true
  branch_transfers: true
`)); err != nil {
		t.Fatalf("read config fixture: %v", err)
	}
	bindEnvVars(settings)

	var cfg Config
	if err := settings.Unmarshal(&cfg, decoderOptions...); err != nil {
		t.Fatalf("unmarshal pepper and feature config: %v", err)
	}
	if cfg.Password.Pepper.CurrentID != "current-test" ||
		cfg.Password.Pepper.Current != "test-current-pepper-secret" ||
		cfg.Password.Pepper.PreviousID != "previous-test" ||
		cfg.Password.Pepper.Previous != "test-previous-pepper-secret" {
		t.Fatal("password pepper environment aliases were not applied")
	}
	if cfg.Features.WebSocketNotifications || cfg.Features.LedgerAutopost || cfg.Features.BranchTransfers {
		t.Fatal("plural FEATURES_* environment variables were not applied")
	}
}

func TestAIProviderEnvironmentIsFullyBound(t *testing.T) {
	t.Setenv("AI_PROVIDER", "gemini")
	t.Setenv("AI_MODEL", "gemini-test")
	t.Setenv("AI_BASE_URL", "https://generativelanguage.googleapis.com/v1beta")
	t.Setenv("AI_TIMEOUT", "45s")
	t.Setenv("AI_MAX_RETRIES", "2")
	t.Setenv("AI_MAX_TOKENS", "1536")
	t.Setenv("AI_TEMPERATURE", "0.4")
	t.Setenv("AI_CIRCUIT_BREAKER_HALF_OPEN_MAX", "2")

	settings := viper.New()
	settings.SetEnvKeyReplacer(strings.NewReplacer(".", "_"))
	settings.AutomaticEnv()
	bindEnvVars(settings)
	applyDefaults(settings)

	var cfg Config
	if err := settings.Unmarshal(&cfg, decoderOptions...); err != nil {
		t.Fatalf("unmarshal AI provider config: %v", err)
	}
	if cfg.AI.Provider != "gemini" || cfg.AI.Model != "gemini-test" ||
		cfg.AI.BaseURL != "https://generativelanguage.googleapis.com/v1beta" ||
		cfg.AI.Timeout.String() != "45s" || cfg.AI.MaxRetries != 2 ||
		cfg.AI.MaxTokens != 1536 || cfg.AI.Temperature != 0.4 ||
		cfg.AI.CircuitBreaker.HalfOpenMax != 2 {
		t.Fatalf("AI config environment values were not applied: %+v", cfg.AI)
	}
}

func TestAsynqQueueWeightsAreEnvironmentOverridable(t *testing.T) {
	t.Setenv("ASYNQ_QUEUES_DEFAULT", "8")
	settings := viper.New()
	settings.SetConfigType("yaml")
	settings.SetEnvKeyReplacer(strings.NewReplacer(".", "_"))
	settings.AutomaticEnv()
	if err := settings.ReadConfig(strings.NewReader("asynq:\n  queues:\n    critical: 6\n    default: 3\n    low: 1\n")); err != nil {
		t.Fatalf("read config fixture: %v", err)
	}
	bindEnvVars(settings)
	applyAsynqQueueEnvironment(settings)

	var cfg Config
	if err := settings.Unmarshal(&cfg, decoderOptions...); err != nil {
		t.Fatalf("unmarshal Asynq config: %v", err)
	}
	if cfg.Asynq.Queues["default"] != 8 {
		t.Fatalf("default queue weight = %d, want 8", cfg.Asynq.Queues["default"])
	}
}
