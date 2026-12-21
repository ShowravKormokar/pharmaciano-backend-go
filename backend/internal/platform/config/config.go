package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/joho/godotenv"
	"github.com/spf13/viper"
)

// LoadOption controls where the loader looks for files
type LoadOptions struct {
	// ConfigDir is the directory containing config.yml
	// If empty, the loader searches in multiple locations.
	ConfigDir string
	// EnvOverride forces APP_ENV. Empty = read from env or fall back to "dev".
	EnvOverride string
}

// Load reads defaults, overlays per-env YAML, then applies environment variables.
// It searches for config.yaml and .env in several locations.
func Load(opts LoadOptions) (*Config, error) {
	// ---- Locate and load .env ----
	// Build a list of candidate .env paths
	envCandidates := []string{
		".env",
		"../.env",
		"../../.env",
	}
	if opts.ConfigDir != "" {
		envCandidates = append(envCandidates, filepath.Join(opts.ConfigDir, ".env"))
	}
	// Relative to executable
	if exe, err := os.Executable(); err == nil {
		exeDir := filepath.Dir(exe)
		envCandidates = append(envCandidates,
			filepath.Join(exeDir, ".env"),
			filepath.Join(exeDir, "..", ".env"),
		)
	}
	// Current working directory
	if wd, err := os.Getwd(); err == nil {
		envCandidates = append(envCandidates, filepath.Join(wd, ".env"))
	}

	var envLoaded bool
	for _, path := range envCandidates {
		if _, err := os.Stat(path); err == nil {
			if err := godotenv.Load(path); err == nil {
				envLoaded = true
				break
			}
		}
	}
	if !envLoaded {
		// Not fatal â€“ environment variables may already be set
	}

	// ---- Determine environment ----
	env := strings.ToLower(strings.TrimSpace(opts.EnvOverride))
	if env == "" {
		env = strings.ToLower(strings.TrimSpace(os.Getenv("APP_ENV")))
	}
	if env == "" {
		env = "dev"
	}

	// ---- Locate config.yaml ----
	baseDir := opts.ConfigDir
	if baseDir == "" {
		baseDir = "config"
	}

	candidates := []string{
		filepath.Join(baseDir, "config.yaml"),
		filepath.Join("..", baseDir, "config.yaml"),
		filepath.Join("..", "..", baseDir, "config.yaml"),
	}
	// Relative to executable
	if exe, err := os.Executable(); err == nil {
		exeDir := filepath.Dir(exe)
		candidates = append(candidates,
			filepath.Join(exeDir, baseDir, "config.yaml"),
			filepath.Join(exeDir, "..", baseDir, "config.yaml"),
		)
	}
	// Current working directory
	if wd, err := os.Getwd(); err == nil {
		candidates = append(candidates, filepath.Join(wd, baseDir, "config.yaml"))
	}

	v := viper.New()
	v.SetConfigType("yaml")

	var usedConfigFile string
	var found bool
	for _, path := range candidates {
		if _, err := os.Stat(path); err == nil {
			usedConfigFile = path
			found = true
			break
		}
	}
	if !found {
		return nil, fmt.Errorf("config: could not find config.yaml in any of the searched paths: %v", candidates)
	}

	v.SetConfigFile(usedConfigFile)
	if err := v.ReadInConfig(); err != nil {
		return nil, fmt.Errorf("config: read %s: %w", usedConfigFile, err)
	}

	// ---- Environment overlay (config.<env>.yaml) ----
	envDir := filepath.Dir(usedConfigFile)
	envFile := filepath.Join(envDir, "config."+env+".yaml")
	if _, err := os.Stat(envFile); err == nil {
		vEnv := viper.New()
		vEnv.SetConfigType("yaml")
		vEnv.SetConfigFile(envFile)
		if err := vEnv.ReadInConfig(); err != nil {
			return nil, fmt.Errorf("config: read %s: %w", envFile, err)
		}
		if err := v.MergeConfigMap(vEnv.AllSettings()); err != nil {
			return nil, fmt.Errorf("config: merge %s: %w", envFile, err)
		}
	}

	// ---- Environment variables ----
	v.SetEnvPrefix("")
	v.SetEnvKeyReplacer(strings.NewReplacer(".", "_"))
	v.AutomaticEnv()
	bindEnvVars(v)

	// ---- Apply defaults ----
	applyDefaults(v)
	applyAsynqQueueEnvironment(v)

	// ---- Unmarshal ----
	cfg := &Config{}
	if err := v.Unmarshal(cfg, decoderOptions...); err != nil {
		return nil, fmt.Errorf("config: unmarshal: %w", err)
	}
	cfg.App.Env = env
	cfg.raw = v

	// ---- Validate ----
	if err := cfg.Validate(); err != nil {
		return nil, err
	}

	return cfg, nil
}

// MustLoad is Load that panics on error.
func MustLoad(opts LoadOptions) *Config {
	c, err := Load(opts)
	if err != nil {
		fmt.Fprintf(os.Stderr, "FATAL: %v\n", err)
		os.Exit(2)
	}
	return c
}

// applyDefaults sets fallback values.
func applyDefaults(v *viper.Viper) {
	v.SetDefault("app.name", "pharmaciano-erp")
	v.SetDefault("app.timezone", "Asia/Dhaka")
	v.SetDefault("app.version", "0.0.0")

	v.SetDefault("server.host", "0.0.0.0")
	v.SetDefault("server.port", 8080)
	v.SetDefault("server.read_timeout", 15*time.Second)
	v.SetDefault("server.write_timeout", 30*time.Second)
	v.SetDefault("server.idle_timeout", 60*time.Second)
	v.SetDefault("server.shutdown_timeout", 20*time.Second)
	v.SetDefault("server.body_limit_mb", 5)
	v.SetDefault("server.upload_limit_mb", 25)

	v.SetDefault("database.pool.max_conns", 25)
	v.SetDefault("database.pool.min_conns", 2)
	v.SetDefault("database.pool.max_conn_lifetime", time.Hour)
	v.SetDefault("database.pool.max_conn_idle_time", 30*time.Minute)
	v.SetDefault("database.pool.health_check_period", time.Minute)
	v.SetDefault("database.statement_timeout", 30*time.Second)

	v.SetDefault("redis.pool_size", 20)
	v.SetDefault("redis.min_idle_conns", 2)
	v.SetDefault("redis.dial_timeout", 5*time.Second)
	v.SetDefault("redis.read_timeout", 3*time.Second)
	v.SetDefault("redis.write_timeout", 3*time.Second)

	v.SetDefault("outbox.enabled", false)
	v.SetDefault("outbox.poll_interval", 500*time.Millisecond)
	v.SetDefault("outbox.dispatch_batch_size", 100)
	v.SetDefault("outbox.lease_duration", time.Minute)
	v.SetDefault("outbox.handler_timeout", 30*time.Second)
	v.SetDefault("outbox.max_attempts", 10)
	v.SetDefault("outbox.retry_min", time.Second)
	v.SetDefault("outbox.retry_max", 15*time.Minute)
	v.SetDefault("outbox.max_payload_bytes", 64*1024)

	v.SetDefault("jwt.algorithm", "HS256")
	v.SetDefault("jwt.access_token_ttl", 15*time.Minute)
	v.SetDefault("jwt.refresh_token_ttl", 168*time.Hour)
	v.SetDefault("jwt.clock_skew", 30*time.Second)

	v.SetDefault("password.argon2.memory_kb", 65536)
	v.SetDefault("password.argon2.time", 3)
	v.SetDefault("password.argon2.parallelism", 2)
	v.SetDefault("password.argon2.key_length", 32)
	v.SetDefault("password.argon2.salt_length", 16)

	v.SetDefault("logging.level", "info")
	v.SetDefault("logging.format", "json")
	v.SetDefault("logging.output", "stdout")

	v.SetDefault("pagination.default_limit", 20)
	v.SetDefault("pagination.max_limit", 100)

	v.SetDefault("ai.enabled", false)
	v.SetDefault("ai.provider", "gemini")
	v.SetDefault("ai.model", "gemini-2.5-flash")
	v.SetDefault("ai.base_url", "https://generativelanguage.googleapis.com/v1beta")
	v.SetDefault("ai.timeout", 30*time.Second)
	v.SetDefault("ai.max_retries", 3)
	v.SetDefault("ai.retry_base_delay", 500*time.Millisecond)
	v.SetDefault("ai.max_tokens", 2048)
	v.SetDefault("ai.temperature", 0.2)
	v.SetDefault("ai.cost_cap_usd_per_day", 5.0)
	v.SetDefault("ai.forecast_cache_ttl", 6*time.Hour)
	v.SetDefault("ai.circuit_breaker.error_threshold", 5)
	v.SetDefault("ai.circuit_breaker.timeout", time.Minute)
	v.SetDefault("ai.circuit_breaker.half_open_max", 3)

	v.SetDefault("storage.fsync_on_write", true)

	v.SetDefault("report.enabled", false)
	v.SetDefault("report.storage_namespace", "reports")
	v.SetDefault("report.default_page_size", 20)
	v.SetDefault("report.max_page_size", 100)
	v.SetDefault("report.max_export_rows", 100000)
	v.SetDefault("report.max_execution_seconds", 300)
	v.SetDefault("report.max_file_size_mb", 25)
	v.SetDefault("report.max_date_range_days", 90)
	v.SetDefault("report.max_concurrency_per_org", 5)
	v.SetDefault("report.default_retention_days", 7)
	v.SetDefault("report.hmac_key_version", 1)

	v.SetDefault("idempotency.ttl", 24*time.Hour)
	v.SetDefault("idempotency.key_max_length", 128)

	v.SetDefault("security.hsts.enabled", true)
	v.SetDefault("security.hsts.max_age", 31536000)
	v.SetDefault("security.hsts.include_subdomains", true)
	v.SetDefault("security.hsts.preload", false) // opt-in: preload is a near-irreversible global commitment
	v.SetDefault("security.csp", "default-src 'self'; frame-ancestors 'none'")
	v.SetDefault("security.x_frame_options", "DENY")
	v.SetDefault("security.x_content_type_options", "nosniff")
	v.SetDefault("security.referrer_policy", "strict-origin-when-cross-origin")
	v.SetDefault("security.origin_check.enabled", true)

	// Audit â€” durable Postgres store + optional Loki observability stream.
	v.SetDefault("audit.enabled", true)
	v.SetDefault("audit.partition_by", "month")
	v.SetDefault("audit.retention_days", 365)
	v.SetDefault("audit.archive_after_days", 90)
	v.SetDefault("audit.loki.enabled", false)
	v.SetDefault("audit.loki.batch_size", 256)
	v.SetDefault("audit.loki.flush_interval", 500*time.Millisecond)
	v.SetDefault("audit.loki.timeout", 3*time.Second)

	// Cleanup / retention worker
	v.SetDefault("cleanup.enabled", true)
	v.SetDefault("cleanup.interval", time.Hour)
	v.SetDefault("cleanup.batch_size", 500)
	v.SetDefault("cleanup.sessions_grace", 24*time.Hour)
	v.SetDefault("cleanup.refresh_tokens_grace", 24*time.Hour)
	v.SetDefault("cleanup.password_resets_grace", 24*time.Hour)
	v.SetDefault("cleanup.mfa_challenges_grace", 24*time.Hour)

	v.SetDefault("asynq.retry.max_delay", 15*time.Minute)

	// Purchase reads target a normalized schema that is not yet part of the
	// verified migration lineage. Keep the API unmounted unless explicitly enabled.
	v.SetDefault("features.purchase_read_api", false)
	// Analytics remains unmounted until its source, projection and outbox
	// contracts are implemented and reconciled.
	v.SetDefault("features.analytics_read_api", false)
	v.SetDefault("features.ai_forecasting", false)
}

func applyAsynqQueueEnvironment(v *viper.Viper) {
	// Viper's Unmarshal does not overlay automatic environment values inside maps.
	for queue := range v.GetStringMap("asynq.queues") {
		key := "asynq.queues." + queue
		v.Set(key, v.GetInt(key))
	}
}

// bindEnvVars maps env var names that don't map cleanly to dotted keys.
func bindEnvVars(v *viper.Viper) {
	binds := map[string]string{
		"app.env":      "APP_ENV",
		"app.name":     "APP_NAME",
		"app.version":  "APP_VERSION",
		"app.timezone": "APP_TIMEZONE",

		"database.host":                  "DB_HOST",
		"database.port":                  "DB_PORT",
		"database.name":                  "DB_NAME",
		"database.user":                  "DB_USER",
		"database.password":              "DB_PASSWORD",
		"database.sslmode":               "DB_SSLMODE",
		"database.read_replica.host":     "DB_READ_HOST",
		"database.read_replica.port":     "DB_READ_PORT",
		"database.read_replica.user":     "DB_READ_USER",
		"database.read_replica.password": "DB_READ_PASSWORD",

		"redis.host":     "REDIS_HOST",
		"redis.port":     "REDIS_PORT",
		"redis.password": "REDIS_PASSWORD",
		"redis.db":       "REDIS_DB",

		"outbox.enabled":             "OUTBOX_ENABLED",
		"outbox.poll_interval":       "OUTBOX_POLL_INTERVAL",
		"outbox.dispatch_batch_size": "OUTBOX_DISPATCH_BATCH_SIZE",
		"outbox.lease_duration":      "OUTBOX_LEASE_DURATION",
		"outbox.handler_timeout":     "OUTBOX_HANDLER_TIMEOUT",
		"outbox.max_attempts":        "OUTBOX_MAX_ATTEMPTS",
		"outbox.retry_min":           "OUTBOX_RETRY_MIN",
		"outbox.retry_max":           "OUTBOX_RETRY_MAX",
		"outbox.max_payload_bytes":   "OUTBOX_MAX_PAYLOAD_BYTES",

		"asynq.redis_db":          "ASYNQ_REDIS_DB",
		"asynq.concurrency":       "ASYNQ_CONCURRENCY",
		"asynq.queues.critical":   "ASYNQ_QUEUES_CRITICAL",
		"asynq.queues.default":    "ASYNQ_QUEUES_DEFAULT",
		"asynq.queues.low":        "ASYNQ_QUEUES_LOW",
		"asynq.retry.max_retries": "ASYNQ_RETRY_MAX_RETRIES",

		"jwt.secret":           "JWT_SECRET",
		"jwt.key_id":           "JWT_KEY_ID",
		"jwt.algorithm":        "JWT_ALGORITHM",
		"jwt.private_key_path": "JWT_PRIVATE_KEY_PATH",
		"jwt.public_key_path":  "JWT_PUBLIC_KEY_PATH",

		"password.pepper.current_id":  "PEPPER_CURRENT_ID",
		"password.pepper.current":     "PEPPER_CURRENT",
		"password.pepper.previous_id": "PEPPER_PREVIOUS_ID",
		"password.pepper.previous":    "PEPPER_PREVIOUS",

		"encryption.current_key_id": "FIELD_ENCRYPTION_KEY_ID",
		"encryption.current_key":    "FIELD_ENCRYPTION_KEY",

		"ai.api_key":                         "AI_API_KEY",
		"ai.enabled":                         "AI_ENABLED",
		"ai.provider":                        "AI_PROVIDER",
		"ai.base_url":                        "AI_BASE_URL",
		"ai.model":                           "AI_MODEL",
		"ai.timeout":                         "AI_TIMEOUT",
		"ai.max_retries":                     "AI_MAX_RETRIES",
		"ai.retry_base_delay":                "AI_RETRY_BASE_DELAY",
		"ai.max_tokens":                      "AI_MAX_TOKENS",
		"ai.temperature":                     "AI_TEMPERATURE",
		"ai.cost_cap_usd_per_day":            "AI_COST_CAP_USD_PER_DAY",
		"ai.forecast_cache_ttl":              "AI_FORECAST_CACHE_TTL",
		"ai.circuit_breaker.error_threshold": "AI_CIRCUIT_BREAKER_ERROR_THRESHOLD",
		"ai.circuit_breaker.timeout":         "AI_CIRCUIT_BREAKER_TIMEOUT",
		"ai.circuit_breaker.half_open_max":   "AI_CIRCUIT_BREAKER_HALF_OPEN_MAX",

		"super_admin.email":            "SUPER_ADMIN_EMAIL",
		"super_admin.initial_password": "SUPER_ADMIN_INITIAL_PASSWORD",

		"telemetry.metrics.enabled":    "METRICS_ENABLED",
		"telemetry.metrics.path":       "METRICS_PATH",
		"telemetry.metrics.listen":     "METRICS_LISTEN",
		"telemetry.metrics.auth_token": "METRICS_AUTH_TOKEN",

		"telemetry.tracing.enabled":        "TRACING_ENABLED",
		"telemetry.tracing.service_name":   "OTEL_SERVICE_NAME",
		"telemetry.tracing.endpoint":       "OTEL_EXPORTER_OTLP_ENDPOINT",
		"telemetry.tracing.insecure":       "OTEL_EXPORTER_OTLP_INSECURE",
		"telemetry.tracing.sampling_ratio": "OTEL_SAMPLING_RATIO",

		"mailer.driver":     "MAILER_DRIVER",
		"mailer.from_email": "MAILER_FROM_EMAIL",
		"mailer.from_name":  "MAILER_FROM_NAME",

		"audit.loki.enabled": "AUDIT_LOKI_ENABLED",
		"audit.loki.url":     "AUDIT_LOKI_URL",

		"storage.fsync_on_write":         "STORAGE_FSYNC_ON_WRITE",
		"report.enabled":                 "REPORT_ENABLED",
		"report.storage_namespace":       "REPORT_STORAGE_NAMESPACE",
		"report.default_page_size":       "REPORT_DEFAULT_PAGE_SIZE",
		"report.max_page_size":           "REPORT_MAX_PAGE_SIZE",
		"report.max_export_rows":         "REPORT_MAX_EXPORT_ROWS",
		"report.max_execution_seconds":   "REPORT_MAX_EXECUTION_SECONDS",
		"report.max_file_size_mb":        "REPORT_MAX_FILE_SIZE_MB",
		"report.max_date_range_days":     "REPORT_MAX_DATE_RANGE_DAYS",
		"report.max_concurrency_per_org": "REPORT_MAX_CONCURRENT_PER_ORG",
		"report.default_retention_days":  "REPORT_DEFAULT_RETENTION_DAYS",
		"report.hmac_key_version":        "REPORT_HMAC_KEY_VERSION",
		"report.hmac_secret":             "REPORT_HMAC_SECRET",

		"pagination.cursor_signing_key": "CURSOR_SIGNING_KEY",

		"features.analytics_read_api":      "FEATURES_ANALYTICS_READ_API",
		"features.ai_forecasting":          "FEATURES_AI_FORECASTING",
		"features.websocket_notifications": "FEATURES_WEBSOCKET_NOTIFICATIONS",
		"features.ledger_autopost":         "FEATURES_LEDGER_AUTOPOST",
		"features.branch_transfers":        "FEATURES_BRANCH_TRANSFERS",

		"telemetry.health.expose_errors": "HEALTH_EXPOSE_ERRORS",

		"rate_limit.enabled":                     "RATE_LIMIT_ENABLED",
		"rate_limit.policies.pos_checkout.limit": "RATE_LIMIT_POS_CHECKOUT_RPM",
		"rate_limit.policies.export.limit":       "RATE_LIMIT_EXPORT_PER_HOUR",
		"idempotency.ttl":                        "IDEMPOTENCY_TTL",
		"idempotency.key_max_length":             "IDEMPOTENCY_KEY_MAX_LENGTH",
	}

	for key, env := range binds {
		_ = v.BindEnv(key, env)
	}
}
