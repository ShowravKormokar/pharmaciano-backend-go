package config

import (
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"backend/internal/common/constants"
)

func (c *Config) Validate() error {
	var errs errList

	// App
	if c.App.Name == "" {
		errs.add("app.name is required")
	}
	if c.App.Env == "" {
		errs.add("app.env is required")
	}
	if _, err := time.LoadLocation(c.App.Timezone); err != nil {
		errs.add("app.timezone %q is not a valid IANA timezone: %v", c.App.Timezone, err)
	}

	// Server
	if c.Server.Port < 1 || c.Server.Port > 65535 {
		errs.add("server.port must be 1..65535 (got %d)", c.Server.Port)
	}
	if c.Server.BodyLimitMB <= 0 {
		errs.add("server.body_limit_mb must be > 0")
	}

	// Database
	if c.Database.Host == "" {
		errs.add("database.host is required")
	}
	if c.Database.Port <= 0 {
		errs.add("database.port must be > 0")
	}
	if c.Database.Name == "" {
		errs.add("database.name is required")
	}
	if c.Database.User == "" {
		errs.add("database.user is required")
	}
	if c.Database.Password == "" && !c.IsDev() {
		errs.add("database.password is required outside dev (set DB_PASSWORD)")
	}
	if c.Database.Pool.MaxConns <= 0 {
		errs.add("database.pool.max_conns must be > 0")
	}
	if c.Database.Pool.MinConns < 0 || c.Database.Pool.MinConns > c.Database.Pool.MaxConns {
		errs.add("database.pool.min_conns invalid: %d (max %d)", c.Database.Pool.MinConns, c.Database.Pool.MaxConns)
	}
	if !oneOf(c.Database.SSLMode, "disable", "allow", "prefer", "require", "verify-ca", "verify-full") {
		errs.add("database.sslmode %q is invalid", c.Database.SSLMode)
	}
	if c.IsProd() && c.Database.SSLMode == "disable" {
		errs.add("database.sslmode must not be 'disable' in production")
	}

	// Redis
	if c.Redis.Host == "" {
		errs.add("redis.host is required")
	}
	if c.Redis.Port <= 0 {
		errs.add("redis.port must be > 0")
	}
	if _, err := net.LookupPort("tcp", strconv.Itoa(c.Redis.Port)); err != nil {
		errs.add("redis.port invalid: %v", err)
	}

	// Transactional outbox worker. A lease must outlive a handler transaction
	// so a second worker cannot reclaim work while the first is committing it.
	if c.Outbox.Enabled {
		if c.Asynq.Concurrency < 1 || c.Asynq.Queues[constants.QueueDefault] < 1 {
			errs.add("asynq.concurrency and a positive default queue weight are required when outbox.enabled=true")
		}
		if c.Asynq.RedisDB < 0 || c.Asynq.Retry.MaxRetries < 0 {
			errs.add("asynq.redis_db and asynq.retry.max_retries must be non-negative")
		}
		if c.Asynq.Retry.InitialDelay <= 0 ||
			c.Asynq.Retry.MaxDelay < c.Asynq.Retry.InitialDelay {
			errs.add("asynq.retry.initial_delay must be positive and max_delay must be >= initial_delay")
		}
		if c.Outbox.PollInterval <= 0 || c.Outbox.PollInterval > time.Minute {
			errs.add("outbox.poll_interval must be > 0 and ≤ 1m")
		}
		if c.Outbox.DispatchBatchSize < 1 || c.Outbox.DispatchBatchSize > 1000 {
			errs.add("outbox.dispatch_batch_size must be 1..1000")
		}
		if c.Outbox.HandlerTimeout <= 0 || c.Outbox.HandlerTimeout > 5*time.Minute {
			errs.add("outbox.handler_timeout must be > 0 and ≤ 5m")
		}
		if c.Outbox.LeaseDuration <= c.Outbox.HandlerTimeout+10*time.Second {
			errs.add("outbox.lease_duration must exceed outbox.handler_timeout by more than 10s")
		}
		if c.Outbox.MaxAttempts < 1 {
			errs.add("outbox.max_attempts must be ≥ 1")
		}
		if c.Outbox.RetryMin <= 0 || c.Outbox.RetryMax < c.Outbox.RetryMin {
			errs.add("outbox.retry_min/retry_max must be positive and retry_max ≥ retry_min")
		}
		if c.Outbox.MaxPayloadBytes < 1 || c.Outbox.MaxPayloadBytes > 1024*1024 {
			errs.add("outbox.max_payload_bytes must be 1..1048576")
		}
	}

	if c.Features.AnalyticsReadAPI && !c.Outbox.Enabled {
		errs.add("features.analytics_read_api requires outbox.enabled=true for the projection consumer")
	}

	// JWT
	alg := strings.ToUpper(c.JWT.Algorithm)
	if alg != "HS256" {
		errs.add("jwt.algorithm must be HS256")
	}
	if len(c.JWT.Secret) < 32 {
		errs.add("jwt.secret must be at least 32 bytes for HS256")
	}
	if strings.TrimSpace(c.JWT.KeyID) == "" {
		errs.add("jwt.key_id is required")
	}
	for kid, secret := range c.JWT.PreviousSecrets {
		if strings.TrimSpace(kid) == "" || kid == c.JWT.KeyID {
			errs.add("jwt.previous_secrets contains an invalid or duplicate key id")
		}
		if len(secret) < 32 {
			errs.add("jwt.previous_secrets.%s must be at least 32 bytes", kid)
		}
	}
	if c.JWT.Issuer == "" {
		errs.add("jwt.issuer is required")
	}
	if c.JWT.Audience == "" {
		errs.add("jwt.audience is required")
	}
	if c.JWT.AccessTokenTTL <= 0 || c.JWT.AccessTokenTTL > 24*time.Hour {
		errs.add("jwt.access_token_ttl must be > 0 and ≤ 24h (got %s)", c.JWT.AccessTokenTTL)
	}
	if c.JWT.RefreshTokenTTL < c.JWT.AccessTokenTTL {
		errs.add("jwt.refresh_token_ttl must be ≥ jwt.access_token_ttl")
	}

	// Encryption
	if c.Encryption.CurrentKeyID == "" {
		errs.add("encryption.current_key_id is required (set FIELD_ENCRYPTION_KEY_ID)")
	}
	if raw, err := base64.StdEncoding.DecodeString(c.Encryption.CurrentKey); err != nil {
		errs.add("encryption.current_key is not valid base64 (set FIELD_ENCRYPTION_KEY)")
	} else if len(raw) != 32 {
		errs.add("encryption.current_key must decode to 32 bytes (got %d)", len(raw))
	}

	// Cookie
	if !oneOf(strings.ToLower(c.Cookie.SameSite), "strict", "lax", "none") {
		errs.add("refresh_cookie.samesite must be strict|lax|none")
	}
	if c.IsProd() && !c.Cookie.Secure {
		errs.add("refresh_cookie.secure must be true in production")
	}
	if strings.EqualFold(c.Cookie.SameSite, "none") && !c.Cookie.Secure {
		errs.add("refresh_cookie.secure must be true when samesite=none")
	}

	// Argon2
	if c.Password.Argon2.MemoryKB < 32*1024 { // 32 MiB minimum
		errs.add("password.argon2.memory_kb must be ≥ 32768 (32 MiB)")
	}
	if c.Password.Argon2.Time < 1 {
		errs.add("password.argon2.time must be ≥ 1")
	}
	if c.Password.Argon2.Parallelism < 1 {
		errs.add("password.argon2.parallelism must be ≥ 1")
	}

	// Pepper (ADR §6). A configured current pepper must carry a non-empty id (the
	// id is embedded in each PHC string so the login path can route verification to
	// the right secret and detect rotation); a previous pepper must carry a distinct
	// id. Without these, a configured-but-id-less pepper would emit hashes tagged ""
	// that the verification path treats as unpeppered — silently disabling the
	// pepper — so fail boot rather than degrade.
	if c.Password.Pepper.Current != "" {
		if strings.TrimSpace(c.Password.Pepper.CurrentID) == "" {
			errs.add("password.pepper.current_id is required when password.pepper.current is set")
		}
		if len(c.Password.Pepper.Current) < 16 {
			errs.add("password.pepper.current must be at least 16 bytes (set PEPPER_CURRENT)")
		}
	} else {
		// A site that has ever configured a pepper cannot safely run without one:
		// every existing hash embeds a pepper id the unpeppered path cannot verify.
		if strings.TrimSpace(c.Password.Pepper.CurrentID) != "" {
			errs.add("password.pepper.current is required when password.pepper.current_id is set")
		}
	}
	if c.Password.Pepper.Previous != "" {
		if strings.TrimSpace(c.Password.Pepper.PreviousID) == "" {
			errs.add("password.pepper.previous_id is required when password.pepper.previous is set")
		}
		if c.Password.Pepper.PreviousID == c.Password.Pepper.CurrentID {
			errs.add("password.pepper.previous_id must differ from password.pepper.current_id")
		}
		if len(c.Password.Pepper.Previous) < 16 {
			errs.add("password.pepper.previous must be at least 16 bytes")
		}
	} else if strings.TrimSpace(c.Password.Pepper.PreviousID) != "" {
		errs.add("password.pepper.previous is required when password.pepper.previous_id is set")
	}

	// Logging
	if !oneOf(strings.ToLower(c.Logging.Level), "debug", "info", "warn", "error", "fatal") {
		errs.add("logging.level %q invalid", c.Logging.Level)
	}
	if !oneOf(strings.ToLower(c.Logging.Format), "json", "console") {
		errs.add("logging.format must be json|console")
	}

	// Pagination
	if len(c.Pagination.CursorSigningKey) < 32 {
		errs.add("pagination.cursor_signing_key must be at least 32 bytes (set CURSOR_SIGNING_KEY)")
	}
	if c.Pagination.MaxLimit > 0 && c.Pagination.DefaultLimit > c.Pagination.MaxLimit {
		errs.add("pagination.default_limit must not exceed pagination.max_limit")
	}

	// CORS
	for _, o := range c.CORS.AllowOrigins {
		if o == "*" && c.CORS.AllowCredentials {
			errs.add("cors.allow_origins cannot be '*' when allow_credentials=true")
		}
		if o != "*" {
			if _, err := url.Parse(o); err != nil {
				errs.add("cors.allow_origins %q not a valid URL: %v", o, err)
			}
		}
	}

	// AI
	if c.AI.Enabled {
		if strings.TrimSpace(c.AI.APIKey) == "" {
			errs.add("ai.api_key is required when ai.enabled=true")
		}
		if !oneOf(strings.ToLower(strings.TrimSpace(c.AI.Provider)), "gemini", "openai", "openai-compatible") {
			errs.add("ai.provider must be gemini, openai, or openai-compatible")
		}
		if strings.TrimSpace(c.AI.Model) == "" {
			errs.add("ai.model is required when ai.enabled=true")
		}
		if c.AI.Timeout <= 0 || c.AI.Timeout > 2*time.Minute {
			errs.add("ai.timeout must be > 0 and ≤ 2m")
		}
		if c.AI.MaxRetries < 1 || c.AI.MaxRetries > 5 {
			errs.add("ai.max_retries must be 1..5")
		}
		if c.AI.RetryBaseDelay < 0 || c.AI.RetryBaseDelay > 10*time.Second {
			errs.add("ai.retry_base_delay must be 0..10s")
		}
		if c.AI.MaxTokens < 1 || c.AI.MaxTokens > 8192 {
			errs.add("ai.max_tokens must be 1..8192")
		}
		if c.AI.Temperature < 0 || c.AI.Temperature > 2 {
			errs.add("ai.temperature must be 0..2")
		}
		if c.AI.CostCapUSDPerDay <= 0 {
			errs.add("ai.cost_cap_usd_per_day must be > 0 when ai.enabled=true")
		}
		if _, err := url.ParseRequestURI(c.AI.BaseURL); err != nil {
			errs.add("ai.base_url must be a valid provider URL")
		} else if u, _ := url.Parse(c.AI.BaseURL); u == nil || u.Host == "" ||
			u.User != nil || u.RawQuery != "" || u.Fragment != "" ||
			(u.Scheme != "https" && !(u.Scheme == "http" && !c.IsProd())) {
			errs.add("ai.base_url must be a trusted HTTPS URL (HTTP is allowed only outside production)")
		}
		if c.AI.CircuitBreaker.ErrorThreshold < 1 ||
			c.AI.CircuitBreaker.Timeout <= 0 ||
			c.AI.CircuitBreaker.HalfOpenMax < 1 {
			errs.add("ai.circuit_breaker thresholds and timeout must be positive")
		}
	}
	if c.Features.AIForecasting && !c.AI.Enabled {
		errs.add("features.ai_forecasting requires ai.enabled=true")
	}
	if c.AI.Enabled && !c.Features.AIForecasting {
		errs.add("ai.enabled requires features.ai_forecasting=true")
	}
	if c.AI.Enabled && c.Features.AIForecasting && !c.Outbox.Enabled {
		errs.add("AI forecasting requires outbox.enabled=true for durable completion notifications")
	}

	// Storage
	if c.Storage.MaxFileSizeMB <= 0 {
		errs.add("storage.max_file_size_mb must be > 0")
	}
	switch c.Storage.Driver {
	case "local":
		if c.Storage.LocalPath == "" {
			errs.add("storage.local_path is required when driver=local")
		}
	case "s3":
		s := c.Storage.S3
		if s.Bucket == "" || s.AccessKey == "" || s.SecretKey == "" {
			errs.add("storage.s3 bucket/access_key/secret_key are required when driver=s3")
		}
	case "":
		// default local
	default:
		errs.add("storage.driver %q invalid (want local|s3)", c.Storage.Driver)
	}

	// Mailer
	switch strings.ToLower(strings.TrimSpace(c.Mailer.Driver)) {
	case "", "noop", "disabled":
	default:
		errs.add("mailer.driver %q invalid (want: noop|disabled)", c.Mailer.Driver)
	}

	// Backup routes and workers are intentionally not operational yet. Reject
	// enablement instead of allowing configuration to imply a recovery
	// capability that has no durable worker, encryption pipeline, or safe
	// artifact lifecycle.
	if c.Backup.Enabled {
		errs.add("backup.enabled cannot be true: the durable worker, authenticated encryption, private artifact storage, step-up authorization, and lifecycle controls are not implemented")
	}

	// Report routes and worker task are gated behind reports.enabled. When
	// enabled, the limits must be sane and the artifact storage namespace valid.
	if c.Report.Enabled {
		if c.App.Env == "prod" || c.App.Env == "production" {
			if c.Storage.Driver == "" || c.Storage.Driver == "local" {
				errs.add("report.enabled cannot use storage.driver=local in production")
			}
		}
		if c.Outbox.Enabled == false {
			errs.add("report.enabled requires outbox.enabled=true")
		}
		if c.Report.HMACSecret == "" {
			errs.add("report.hmac_secret must be configured")
		} else if len(c.Report.HMACSecret) < 32 {
			errs.add("report.hmac_secret must be at least 32 bytes")
		}
		if c.Report.DefaultPageSize <= 0 {
			errs.add("report.default_page_size must be > 0")
		}
		if c.Report.MaxPageSize <= 0 || c.Report.DefaultPageSize > c.Report.MaxPageSize {
			errs.add("report.max_page_size must be > 0 and >= report.default_page_size")
		}
		if c.Report.MaxExportRows <= 0 {
			errs.add("report.max_export_rows must be > 0")
		}
		if c.Report.MaxExecutionSeconds <= 0 {
			errs.add("report.max_execution_seconds must be > 0")
		}
		if c.Report.MaxFileSizeMB <= 0 {
			errs.add("report.max_file_size_mb must be > 0")
		}
		if c.Report.MaxDateRangeDays <= 0 {
			errs.add("report.max_date_range_days must be > 0")
		}
		if c.Report.MaxConcurrencyPerOrg <= 0 {
			errs.add("report.max_concurrency_per_org must be > 0")
		}
		if c.Report.DefaultRetentionDays <= 0 {
			errs.add("report.default_retention_days must be > 0")
		}
		if !reportNamespaceRe.MatchString(c.Report.StorageNamespace) {
			errs.add("report.storage_namespace must match ^[a-zA-Z0-9_-]{1,64}$")
		}
	}

	// Rate limit
	if c.RateLimit.Enabled {
		for name, p := range c.RateLimit.Policies {
			if p.Limit <= 0 {
				errs.add("rate_limit.policies.%s.limit must be > 0", name)
			}
			if p.Window <= 0 {
				errs.add("rate_limit.policies.%s.window must be > 0", name)
			}
		}
	}

	// Super admin seed
	if c.Seed.AutoRunOnBoot {
		if c.SuperAdmin.Email == "" {
			errs.add("super_admin.email is required when seed runs on boot")
		}
		if c.SuperAdmin.InitialPassword == "" {
			errs.add("super_admin.initial_password is required (set SUPER_ADMIN_INITIAL_PASSWORD)")
		}
		if len(c.SuperAdmin.InitialPassword) < 10 {
			errs.add("super_admin.initial_password must be ≥ 10 chars")
		}
	}

	// Telemetry
	if c.Telemetry.Metrics.Enabled {
		if c.Telemetry.Metrics.Listen == "" {
			errs.add("telemetry.metrics.listen is required when metrics.enabled=true")
		}
		if c.Telemetry.Metrics.Path == "" {
			errs.add("telemetry.metrics.path is required when metrics.enabled=true")
		}
	}
	if c.Telemetry.Tracing.Enabled {
		if c.Telemetry.Tracing.Endpoint == "" {
			errs.add("telemetry.tracing.endpoint is required when tracing.enabled=true")
		}
		if c.Telemetry.Tracing.SamplingRatio < 0 || c.Telemetry.Tracing.SamplingRatio > 1 {
			errs.add("telemetry.tracing.sampling_ratio must be between 0 and 1 (got %v)", c.Telemetry.Tracing.SamplingRatio)
		}
	}

	if len(errs) > 0 {
		return errs.err()
	}

	return nil
}

// Small helpers
type errList []string

func (e *errList) add(format string, args ...any) {
	*e = append(*e, fmt.Sprintf(format, args...))
}

func (e errList) err() error {
	return errors.New("config: validation failed:\n  - " + strings.Join(e, "\n  - "))
}

func oneOf(v string, allowed ...string) bool {
	for _, a := range allowed {
		if v == a {
			return true
		}
	}
	return false
}

var reportNamespaceRe = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,64}$`)

// fmtSprintf is aliased so types.go can build DSN strings without importing
var fmtSprintf = fmt.Sprintf
