package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"go.uber.org/zap"

	"backend/internal/middleware"
	"backend/internal/modules/ai"
	"backend/internal/modules/analytics"
	auditmodule "backend/internal/modules/audit"
	"backend/internal/modules/auth"
	"backend/internal/modules/branch"
	"backend/internal/modules/brand"
	"backend/internal/modules/customer"
	"backend/internal/modules/inventory"
	"backend/internal/modules/ledger"
	"backend/internal/modules/masterdata"
	"backend/internal/modules/medicine"
	"backend/internal/modules/notification"
	"backend/internal/modules/organization"
	purchasemodule "backend/internal/modules/purchase"
	"backend/internal/modules/rbac"
	"backend/internal/modules/report"
	reportports "backend/internal/modules/report/ports"
	"backend/internal/modules/settings"
	"backend/internal/modules/supplier"
	"backend/internal/modules/user"
	"backend/internal/modules/warehouse"
	"backend/internal/platform/audit"
	"backend/internal/platform/config"
	"backend/internal/platform/db"
	"backend/internal/platform/logger"
	"backend/internal/platform/outbox"
	"backend/internal/platform/redis"
	"backend/internal/platform/retention"
	"backend/internal/platform/storage"
	"backend/internal/platform/telemetry"
	"backend/internal/platform/validator"
	"backend/internal/router"
	"backend/pkg/crypto"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintf(os.Stderr, "fatal: %v\n", err)
		os.Exit(1)
	}
}

// run wires everything and blocks until a shutdown signal (or a fatal server
// error) arrives. Returning an error rather than calling log.Fatal lets every
// deferred cleanup (flush spans, close pools, sync logs) actually run â€” os.Exit
// would skip them.
func run() error {
	// Cancel the root context on SIGINT/SIGTERM so in-flight startup work and the
	// serve loop can unwind cleanly.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// --- Configuration (panics via os.Exit(2) on invalid config) ---------------
	cfg := config.MustLoad(config.LoadOptions{})

	// --- Logger -----------------------------------------------------------------
	log, err := logger.New(cfg.Logging, cfg.App.Name, cfg.App.Version)
	if err != nil {
		return fmt.Errorf("logger init: %w", err)
	}
	defer func() { _ = log.Sync() }() // best effort; stderr may reject sync on some OSes

	// Pin the process clock to the configured timezone so every timestamp
	// (audit rows, logs, tokens) is consistent regardless of host TZ.
	if cfg.App.Timezone != "" {
		if loc, lerr := time.LoadLocation(cfg.App.Timezone); lerr == nil {
			time.Local = loc
		} else {
			log.Warn("invalid app.timezone; using process default",
				zap.String("timezone", cfg.App.Timezone), zap.Error(lerr))
		}
	}

	// --- Tracing (always returns a usable Tracer; Shutdown is always safe) ------
	tracer, err := telemetry.InitTracing(ctx, cfg.Telemetry, cfg.App.Name, cfg.App.Version, cfg.App.Env, log)
	if err != nil {
		return fmt.Errorf("tracing init: %w", err)
	}
	defer func() {
		sctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if serr := tracer.Shutdown(sctx); serr != nil {
			log.Warn("tracer shutdown", zap.Error(serr))
		}
	}()

	// --- Metrics ----------------------------------------------------------------
	metrics := telemetry.NewMetrics()

	// --- Postgres ---------------------------------------------------------------
	pg, err := db.New(ctx, cfg.Database, log)
	if err != nil {
		return fmt.Errorf("postgres connect: %w", err)
	}
	defer pg.Close()
	// Expose live pool saturation as Prometheus gauges.
	metrics.RegisterDBPoolStats("primary", func() (int32, int32, int32, int32) {
		s := pg.Stats()
		return s.Acquired, s.Idle, s.Total, s.MaxConns
	})

	// --- Redis ------------------------------------------------------------------
	rdb, err := redis.New(ctx, cfg.Redis, log)
	if err != nil {
		return fmt.Errorf("redis connect: %w", err)
	}
	defer func() { _ = rdb.Close() }()

	// --- Health registry --------------------------------------------------------
	// Liveness is dependency-free; readiness runs these checks (briefly cached).
	health := telemetry.NewHealth(
		cfg.App.Name, cfg.App.Version,
		cfg.Telemetry.Health.ExposeErrors, cfg.Telemetry.Health.CacheTTL, log,
	)
	health.Register("postgres", func(ctx context.Context) error { return pg.Ping(ctx) })
	health.Register("redis", func(ctx context.Context) error { return rdb.Ping(ctx) })

	// --- Retention / cleanup worker -------------------------------------------
	// Purges expired sessions, dead refresh tokens, used/expired password resets
	// and MFA challenges in bounded batches. Bound to the root ctx so a graceful
	// shutdown (signal â†’ ctx.Done()) stops it before the server drains; the
	// deferred Wait gives an in-flight DELETE up to one second to finish.
	retentionWorker := retention.New(pg.Pool(), retention.Config{
		Enabled:             cfg.Cleanup.Enabled,
		Interval:            cfg.Cleanup.Interval,
		BatchSize:           cfg.Cleanup.BatchSize,
		SessionsGrace:       cfg.Cleanup.SessionsGrace,
		RefreshTokensGrace:  cfg.Cleanup.RefreshTokensGrace,
		PasswordResetsGrace: cfg.Cleanup.PasswordResetsGrace,
		MFAChallengesGrace:  cfg.Cleanup.MFAChallengesGrace,
	}, log)
	retentionDone := make(chan struct{})
	go func() {
		defer close(retentionDone)
		_ = retentionWorker.Run(ctx) // returns ctx.Err() on shutdown; not fatal
	}()
	defer func() {
		select {
		case <-retentionDone:
		case <-time.After(time.Second):
			log.Warn("retention worker did not stop within 1s")
		}
	}()

	// --- Request validator ------------------------------------------------------
	// One shared, thread-safe validator (custom tags + json field names) for every
	// module handler. Built once here so a bad tag registration fails fast at
	// startup rather than on the first request.
	val, err := validator.New()
	if err != nil {
		return fmt.Errorf("validator init: %w", err)
	}

	// --- Shared password hasher (Argon2id) --------------------------------------
	// One tuned hasher process-wide, shared by auth (verify on login, hash on
	// reset) and user (hash on create) so the cost profile can never diverge
	// between them. pkg/crypto redeclares the parameter shape rather than importing
	// config, so the composition root maps the two field-for-field; any zero field
	// degrades to a safe default inside NewPasswordHasher.
	hasher := crypto.NewPasswordHasher(crypto.Argon2Params{
		MemoryKB:    cfg.Password.Argon2.MemoryKB,
		Time:        cfg.Password.Argon2.Time,
		Parallelism: cfg.Password.Argon2.Parallelism,
		KeyLength:   cfg.Password.Argon2.KeyLength,
		SaltLength:  cfg.Password.Argon2.SaltLength,
	})

	// Server-side pepper (ADR Â§6): mix a site secret into the password before
	// Argon2id so a leaked database dump still does not unlock passwords offline.
	// auth.New wraps this same hasher itself (buildPepperedHasher); the user module
	// does not wrap, so it must receive the peppered wrapper here â€” otherwise a user
	// created through /users would be minted with an UNPEPPERED hash that the
	// peppered login path rejects (pepperFor("") fails once a pepper is configured).
	// Building the wrapper once and handing it to BOTH keeps every hash minted in
	// this process (user create, password change, reset, super-admin seed) under the
	// exact same pepper the login path verifies against.
	pepperedHashes := crypto.NewPepperedHasher(
		hasher,
		[]byte(cfg.Password.Pepper.Current), cfg.Password.Pepper.CurrentID,
		[]byte(cfg.Password.Pepper.Previous), cfg.Password.Pepper.PreviousID,
	)

	// --- Access-control modules (construction order: rbac â†’ auth â†’ user) --------
	// These are built before the middleware container because two of them satisfy
	// ports the middleware consumes (auth is the Authenticator, rbac the
	// Authorizer). None of them need the container at construction â€” it is handed to
	// RegisterRoutes later â€” so there is no cycle.
	//
	// rbac owns the policy engine. auth borrows its ResolveAccess to snapshot the
	// caller's role + permissions into each access token. user delegates role
	// assignment to rbac's Service and session revocation to auth's Service; it
	// imports neither concretely (both are consumer-side ports).
	rbacModule := rbac.New(pg, rdb, val, metrics, log)
	// rbacModule := rbac.New(pg, val, log)

	// Plant the fixed permission/role catalogue (idempotent; self-manages its own
	// transaction + advisory lock), then warm the enforcer snapshot synchronously so
	// a policy-load failure aborts startup rather than surfacing later as blanket
	// denials â€” the enforcer fails closed until the first Load succeeds.
	if serr := rbacModule.Seeder.Seed(ctx); serr != nil {
		return fmt.Errorf("rbac seed: %w", serr)
	}
	if lerr := rbacModule.Enforcer.Load(ctx); lerr != nil {
		return fmt.Errorf("rbac enforcer initial load: %w", lerr)
	}
	// Bound staleness against out-of-band policy edits (the service also reloads
	// immediately after each mutation). The reload goroutine stops when ctx is
	// cancelled at shutdown; interval 0 applies the enforcer's 30s default.
	rbacModule.Enforcer.StartAutoReload(ctx, 0)

	// auth returns an error (unlike the leaf modules) so a mis-secured JWT config â€”
	// short/empty secret, non-positive TTL â€” fails the boot instead of minting
	// forgeable or instantly-expired tokens.
	//
	// The MFA TOTP secret is stored encrypted at rest (users.mfa_secret_encrypted)
	// under the field-encryption keyring derived from config. The current key
	// encrypts new values; retired keys are kept so existing ciphertext still
	// decrypts until it is rotated (crypto.KeyRing.Rotate). The config requires a
	// current_key_id and a 32-byte base64 current_key and is validated at load, so a
	// missing or malformed key fails the boot here (fatal) rather than at first MFA
	// verify.
	encKeys := map[string]string{cfg.Encryption.CurrentKeyID: cfg.Encryption.CurrentKey}
	for id, k := range cfg.Encryption.OldKeys {
		encKeys[id] = k
	}
	keyring, err := crypto.NewKeyRing(cfg.Encryption.CurrentKeyID, encKeys)
	if err != nil {
		return fmt.Errorf("field-encryption keyring: %w", err)
	}

	authModule, err := auth.New(pg, cfg, rdb, metrics, hasher, rbacModule.Enforcer, keyring, val, log)
	if err != nil {
		return fmt.Errorf("auth module init: %w", err)
	}

	// user is a leaf module exposing its *Handler directly (no Module wrapper): it
	// hands back nothing the composition root needs to hold. The same auth service
	// satisfies both the SessionRevoker port (status change/delete cuts sessions)
	// and the AuthzBumper port (branch assignment grants/revokes bump the epoch so
	// stale tokens lose the old scope immediately).
	userHandler := user.New(pg, val, pepperedHashes, rbacModule.Service, authModule.Service, authModule.Service, log)
	auditHandler, err := auditmodule.New(pg, cfg.Pagination.CursorSigningKey, log, metrics)
	if err != nil {
		return fmt.Errorf("audit module init: %w", err)
	}
	// medicine signs its own pagination cursors with the shared cursor signing
	// key: a module that cannot sign them would silently degrade to offset
	// pagination, so a missing or short key aborts the boot instead.
	medicineHandler, err := medicine.New(pg, cfg.Pagination.CursorSigningKey, val, log, metrics)
	if err != nil {
		return fmt.Errorf("medicine module init: %w", err)
	}
	inventoryHandler, err := inventory.New(pg, cfg.Pagination.CursorSigningKey, val, log, metrics)
	if err != nil {
		return fmt.Errorf("inventory module init: %w", err)
	}
	var purchaseHandler router.ModuleRegistrar
	if cfg.Features.PurchaseReadAPI {
		purchaseHandler, err = purchasemodule.New(pg, val, log)
		if err != nil {
			return fmt.Errorf("purchase module init: %w", err)
		}
		log.Warn("purchase read API enabled; verify the normalized Purchase schema and migration lineage before serving traffic")
	}

	// --- Middleware container ---------------------------------------------------
	// Inject the real authenticator (auth) and authorizer (rbac) so Protected
	// routes validate tokens and enforce permissions for real. The audit sink is
	// fanned out to the durable PostgreSQL audit_logs table (authority) and, when
	// audit.loki.enabled, a parallel best-effort Loki stream that powers the
	// real-time Audit dashboard. Loki failure never breaks the request path.
	pgAudit := audit.NewPostgresAuditSink(pg, log, metrics)
	lokiAudit := audit.NewLokiAuditSink(cfg.Audit.Loki, log, metrics)
	mw := middleware.New(cfg, log, rdb,
		middleware.WithAuthenticator(authModule.Service),
		// middleware.WithAuthorizer(rbacModule.Enforcer),
		middleware.WithAuthorizer(rbacModule.Authorizer),
		middleware.WithMetrics(metrics),
		middleware.WithSessionToucher(authModule.Service),
		middleware.WithAuditSink(audit.NewFanoutAuditSink(pgAudit, lokiAudit)),
	)

	// --- Domain modules ---------------------------------------------------------
	// Each module's New assembles its own repository â†’ service â†’ handler from the
	// shared Postgres pool, validator and logger, and exposes RegisterRoutes. The
	// router mounts them under /api/v1 purely through the ModuleRegistrar interface,
	// so it never imports these packages. auth and rbac are Modules whose
	// RegisterRoutes delegates to their handler; user exposes its Handler directly.
	// Listing order is cosmetic â€” the mounted paths do not overlap.
	modules := []router.ModuleRegistrar{
		organization.New(pg, val, log),
		branch.New(pg, val, log),
		ledger.New(pg, val, log),
		customer.New(pg, val, log),
		supplier.New(pg, val, log),
		masterdata.New(pg, val, log),
		brand.New(pg, val, log),
		warehouse.New(pg, val, log),
		rbacModule,
		authModule,
		settings.New(pg, val, log),
		auditHandler,
		userHandler,
		medicineHandler,
		inventoryHandler,
	}
	if purchaseHandler != nil {
		modules = append(modules, purchaseHandler)
	}

	if cfg.Features.AnalyticsReadAPI {
		analyticsHandler, err := analytics.NewWithTimezone(pg, log, cfg.App.Timezone, metrics)
		if err != nil {
			return fmt.Errorf("analytics module init: %w", err)
		}
		modules = append(modules, analyticsHandler)
		log.Warn("analytics read API enabled; serve only after migration 000032 and Sale reconciliation gates pass")
	} else {
		log.Info("analytics read API disabled by configuration")
	}

	aiOutbox, err := outbox.NewStore(pg, cfg.Outbox.MaxPayloadBytes)
	if err != nil {
		return fmt.Errorf("AI outbox store init: %w", err)
	}
	if cfg.AI.Enabled && cfg.Features.AIForecasting {
		modules = append(modules, ai.NewWithOutbox(pg, aiOutbox, val, log))
	} else {
		log.Info("AI forecasting API disabled by configuration")
	}

	// Notification module (always mounted).
	notificationHandler, nerr := notification.New(pg, []byte(cfg.Pagination.CursorSigningKey), val, log)
	if nerr != nil {
		return fmt.Errorf("notification module init: %w", nerr)
	}
	modules = append(modules, notificationHandler)

	// --- Report module (gated behind cfg.Report.Enabled; routes stay unmounted
	// until release gates pass, REPORT_CONTRACT §22) --------------------------
	var reportHandler router.ModuleRegistrar
	if cfg.Report.Enabled {
		reportStore, err := storage.New(cfg.Storage, log, metrics)
		if err != nil {
			return fmt.Errorf("report storage init: %w", err)
		}
		outboxStore, err := outbox.NewStore(pg, cfg.Outbox.MaxPayloadBytes)
		if err != nil {
			return fmt.Errorf("report outbox store init: %w", err)
		}
		registry := report.NewRegistry()
		registry.MustRegister(report.ReportDefinition{
			Code:              "sales",
			Version:           1,
			Title:             "Sales Register",
			Description:       "Finalized sale lines within a date range, grouped by branch.",
			RequiredPerms:     []string{"reports:export"},
			SourcePerms:       map[string][]string{"sales": {"sales:view"}},
			Formats:           []string{report.FormatCSV},
			MaxRows:           100000,
			MaxBytes:          50 * 1024 * 1024,
			MaxRuntimeSeconds: 300,
			RetentionDays:     cfg.Report.DefaultRetentionDays,
			ConsistencyMode:   report.ConsistencyRepeatableRead,
			DateRange:         true,
			BranchFilter:      true,
			RendererVersion:   "csv-v1",
		})
		reportRepo := report.NewRepository(pg)
		salesReader := reportports.NewSalesStore(pg)
		reportSvc := report.NewService(reportRepo, salesReader, reportStore, outboxStore,
			registry, cfg.Report, log, metrics)
		reportHandler = report.NewHandler(reportSvc, val, log)
		modules = append(modules, reportHandler)
	}

	// --- Router -----------------------------------------------------------------
	engine := router.New(router.Deps{
		Cfg:     cfg,
		Log:     log,
		Metrics: metrics,
		Health:  health,
		MW:      mw,
		Modules: modules,
	})

	// --- HTTP server ------------------------------------------------------------
	srv := &http.Server{
		Addr:           net.JoinHostPort(cfg.Server.Host, strconv.Itoa(cfg.Server.Port)),
		Handler:        engine,
		ReadTimeout:    cfg.Server.ReadTimeout,
		WriteTimeout:   cfg.Server.WriteTimeout,
		IdleTimeout:    cfg.Server.IdleTimeout,
		MaxHeaderBytes: cfg.Server.MaxHeaderBytes,
	}

	// Serve in the background so main can select between a listen failure and a
	// shutdown signal.
	serverErr := make(chan error, 1)
	go func() {
		log.Info("http server listening",
			zap.String("addr", srv.Addr),
			zap.String("env", cfg.App.Env),
			zap.String("version", cfg.App.Version),
		)
		if lerr := srv.ListenAndServe(); lerr != nil && !errors.Is(lerr, http.ErrServerClosed) {
			serverErr <- lerr
		}
	}()

	select {
	case lerr := <-serverErr:
		return fmt.Errorf("http server: %w", lerr)
	case <-ctx.Done():
		log.Info("shutdown signal received; draining connections")
	}

	// --- Graceful shutdown ------------------------------------------------------
	shutdownTimeout := cfg.Server.ShutdownTimeout
	if shutdownTimeout <= 0 {
		shutdownTimeout = 20 * time.Second
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()

	if serr := srv.Shutdown(shutdownCtx); serr != nil {
		log.Error("graceful shutdown timed out; forcing close", zap.Error(serr))
		_ = srv.Close()
		return serr
	}

	log.Info("server stopped cleanly")
	return nil
}
