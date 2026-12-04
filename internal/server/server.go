package server

import (
	"context"
	"io/fs"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/go-chi/cors"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"profitofexile/internal/bossloot"
	"profitofexile/internal/device"
	"profitofexile/internal/exchange"
	"profitofexile/internal/harvest"
	"profitofexile/internal/icons"
	"profitofexile/internal/lab"
	"profitofexile/internal/league"
	"profitofexile/internal/mercenary"
	"profitofexile/internal/mercure"
	"profitofexile/internal/ratelimit"
	"profitofexile/internal/retention"
	"profitofexile/internal/server/handlers"
	devmw "profitofexile/internal/server/middleware"
	"profitofexile/internal/temple"
	"profitofexile/internal/trade"
)

func renumberLinkedBossLoot(ctx context.Context, tx pgx.Tx, ownerID int64) ([]device.LinkRenumbered, error) {
	mapping, err := bossloot.RenumberGroup(ctx, tx, ownerID)
	if err != nil {
		return nil, err
	}
	runs := make([]device.LinkRenumbered, 0, len(mapping))
	for _, run := range mapping {
		runs = append(runs, device.LinkRenumbered{
			Boss:       run.Boss,
			ProfileKey: run.ProfileKey,
			NewNumber:  run.NewNumber,
			Duplicate:  run.Duplicate,
		})
	}
	return runs, nil
}

// RouterConfig holds optional configuration for the server router.
type RouterConfig struct {
	// MercureURL is the Mercure hub URL for the debug trigger endpoint.
	MercureURL string
	// MercureSecret is the JWT signing secret for Mercure publish.
	MercureSecret string
	// DevMode enables dev-only endpoints like /debug/trigger.
	DevMode bool
	// Pool is the database connection pool for data query endpoints.
	Pool *pgxpool.Pool
	// LabRepo is the analysis repository for lab endpoints.
	LabRepo *lab.Repository
	// LabCache is the in-memory cache for pre-computed analysis results.
	// May be nil — handlers fall back to DB queries when cache is unavailable.
	LabCache *lab.Cache
	// MercureSubscriberKey is the JWT secret for generating frontend subscriber tokens.
	MercureSubscriberKey string
	// MercurePublicURL is the public Mercure hub URL for browser SSE connections.
	MercurePublicURL string
	// TradeGate is the priority gate for trade API lookups. May be nil if trade is disabled.
	TradeGate *trade.Gate
	// TradeCache is the LRU cache for trade lookup results. May be nil if trade is disabled.
	TradeCache *trade.TradeCache
	// TradeRepo is the trade lookup persistence repository. May be nil if trade is disabled.
	TradeRepo *trade.Repository
	// TradeSyncTimeout is the max time the handler blocks waiting for a fast-path response.
	TradeSyncTimeout time.Duration
	// League is the resolved scope for the process-active league. Fixed at boot;
	// every scoped handler reads and writes under it (per-request selection is POE-121).
	League league.Scope
	// Analyzer is the lab analysis engine for admin recalculation endpoint.
	Analyzer *lab.Analyzer
	// LayoutRepo is the repository for daily lab layout data.
	LayoutRepo *lab.LayoutRepository
	// LayoutPublisher announces layout uploads and room patches; nil skips
	// publishing. Must be an untyped nil when the hub is not configured.
	LayoutPublisher mercure.Publisher
	// KnownGem checks trade-name membership for the trade routes; nil skips it.
	KnownGem func(context.Context, league.Scope, string) (bool, error)
	// BossLoot serves the /api/boss-loot routes under the boot scope; nil
	// leaves them unregistered.
	BossLoot *handlers.BossLoot
	// LabRunRepo stores and lists desktop lab-run timings; nil leaves
	// /api/lab/runs unregistered.
	LabRunRepo *lab.LabRunRepository
	// FontSessionRepo stores desktop font sessions; nil leaves
	// /api/desktop/font-session unregistered.
	FontSessionRepo *lab.FontSessionRepository
	// ExchangeCache holds the newest currency-exchange ranking, refreshed by
	// exchange.Service in cmd/server. May be nil — the handler then reads as
	// COLD and answers 200 with no plays rather than failing.
	ExchangeCache *exchange.Cache
	// DivineRate is the app-wide divine rate; nil reads as no rate.
	DivineRate *exchange.DivineRateReader
	// HarvestCache holds per-horizon Harvest prices and tiers; nil reads as cold.
	HarvestCache *harvest.Cache
	// AllowedOrigins for CORS (desktop app needs cross-origin access).
	// Example: ["http://localhost:1420", "tauri://localhost"]
	AllowedOrigins []string
	// DeviceRepo is the device repository for fingerprint-based identity.
	// May be nil — device middleware is skipped when nil.
	DeviceRepo *device.Repository
	// DeviceLinkLimits holds the shared process budgets for device linking.
	DeviceLinkLimits *handlers.DeviceLinkLimits
	// FenceChecker reports the liveness of the server's process fence (the held
	// advisory-lock connection). May be nil — health then reflects the DB ping
	// alone. A failed check degrades /api/health to 503, which stays the HTTP
	// signal of a lost fence; the mid-life loss itself is acted on in cmd/server,
	// which cancels the writers' context and exits non-zero (ADR-009, POE-118
	// amendment).
	FenceChecker handlers.LivenessChecker
	// IconSets serves /api/icon/{type}/{name} and /api/gem-icon/{name}; build it
	// with BuildIconSets. Nil leaves both icon routes unregistered.
	IconSets *icons.Sets
	// MercTemplateRepo is the shared mercenary icon-template pool (POE-200).
	// May be nil — the /api/desktop/merc-templates routes are then not
	// registered, which the desktop's pull already treats as "keep the local
	// store" rather than as an error.
	MercTemplateRepo *mercenary.Repository
	// MercLimiter is the one device budget shared by the merc upload and
	// tombstone writes; nil leaves the merc routes unregistered.
	MercLimiter *ratelimit.RateLimiter
	// MercCorpus is the one corpus cache shared by all three merc routes (the
	// writes invalidate the read); nil leaves the merc routes unregistered.
	MercCorpus *handlers.MercCorpusCache
	// TempleCache holds the newest computed temple market, refreshed by
	// temple.Service in cmd/server on each of the seven poe.ninja item ticks.
	// May be nil — the handler then reads as COLD and answers 200 with the
	// static recipe table and no observations, rather than failing.
	TempleCache *temple.Cache
	// WriterContext is the service context background writers started by the
	// router (the trade submit writer) persist on; cancelling it stops their
	// writes (POE-118). Nil means context.Background().
	WriterContext context.Context
}

// NewRouter creates a chi router with middleware and mounted routes.
// The pinger must not be nil. The frontendFS parameter provides the embedded
// SvelteKit build output; if nil, no static file serving is configured.
func NewRouter(pinger handlers.Pinger, frontendFS fs.FS, cfg RouterConfig) http.Handler {
	r := chi.NewRouter()

	r.Use(middleware.RequestID)
	// AccessLog replaces chi's middleware.Logger: one structured line per
	// request with route, status and duration_ms, so a slow route is greppable
	// instead of needing someone to suspect it and curl it (POE-155).
	r.Use(devmw.AccessLog(slog.Default()))
	// A request deadline is what turns pool exhaustion into a fast local
	// failure. pgxpool.Acquire blocks on the caller's context and nothing else,
	// so without a deadline a saturated pool (see internal/db/db.go on the
	// pgbouncer ceiling) is an open-ended hang that the client eventually gives
	// up on and nobody logs. With one, the waiter is cancelled, AccessLog
	// records a 504 with its duration, and the pileup is visible in
	// /debug/pprof/goroutine as goroutines parked in Acquire.
	//
	// 20s sits above every measured worst case (6.35s under the POE-152 burst;
	// icons's upstream fetch caps itself at 10s) and below the server's 30s
	// WriteTimeout, so the timeout fires while the connection can still carry
	// the response. chi's Timeout only cancels the context and writes 504 after
	// the handler returns, so it cannot race a handler's own writes.
	r.Use(middleware.Timeout(20 * time.Second))
	r.Use(handlers.SlogRecoverer)

	if len(cfg.AllowedOrigins) > 0 {
		r.Use(cors.Handler(cors.Options{
			AllowedOrigins:   cfg.AllowedOrigins,
			AllowedMethods:   []string{"GET", "POST", "PATCH", "OPTIONS"},
			AllowedHeaders:   []string{"Content-Type", "Authorization", "X-Device-ID", "X-App-Version"},
			AllowCredentials: false,
			MaxAge:           300,
		}))
	}

	if cfg.DeviceRepo != nil {
		r.Use(devmw.DeviceMiddleware(cfg.DeviceRepo))
	}

	r.Get("/api/health", handlers.Health(pinger, cfg.FenceChecker))

	// Icons: public, static, no league scope or auth.
	if cfg.IconSets != nil {
		r.Get("/api/icon/{type}/{name}", cfg.IconSets.Handler())
		r.Get("/api/gem-icon/{name}", cfg.IconSets.AliasHandler())
	}

	// The whole /api/snapshots/* family is gone. /stats went first (POE-150):
	// three unbounded full-relation aggregates, 14.7 s of DB time and 168 MB of
	// temp spill per unauthenticated request, with no consumer. Its /gems,
	// /currency and /fragments siblings followed (POE-157): also unauthenticated
	// raw-hypertable reads whose 24h window was only a default, so
	// ?from=1970-01-01&limit=10000 bypassed it. They existed so an agent could
	// pull prod data without SSH; the real prod->local path is the SSH pipe,
	// which authenticates with a key and can COPY a full dump. Do not re-add an
	// HTTP export — write a CLI around SSH + psql instead. Nothing replaces
	// /stats: it returned row counts and snapshot timestamps, and the "Market
	// overview" mapping in docs/FRONTEND-DESIGN.md:231 is a historical UI-section
	// label, not a data equivalence.

	if cfg.LabRepo != nil {
		r.Get("/api/analysis/transfigure", handlers.TransfigureAnalysis(cfg.LabRepo, cfg.LabCache, cfg.League))
		r.Get("/api/analysis/font", handlers.FontAnalysis(cfg.LabRepo, cfg.LabCache, cfg.TradeCache, cfg.League))
		r.Get("/api/analysis/dedication", handlers.DedicationAnalysis(cfg.LabRepo, cfg.LabCache, cfg.League))
		r.Get("/api/analysis/double-corrupt", handlers.DoubleCorruptAnalysis(cfg.LabRepo, cfg.LabCache, cfg.League))
		r.Get("/api/analysis/quality", handlers.QualityAnalysis(cfg.LabRepo, cfg.LabCache, cfg.League))
		r.Get("/api/analysis/trends", handlers.TrendAnalysis(cfg.LabRepo, cfg.LabCache, cfg.League))
		r.Get("/api/analysis/collective", handlers.CollectiveAnalysis(cfg.LabRepo, cfg.LabCache, cfg.League))
		r.Get("/api/analysis/compare", handlers.CompareAnalysis(cfg.LabRepo, cfg.LabCache, cfg.TradeCache, cfg.League))
		r.Get("/api/analysis/gems/names", handlers.GemNamesAutocomplete(cfg.LabRepo, cfg.LabCache, cfg.League))
		r.Get("/api/analysis/gems/dictionary", handlers.GemDictionary(cfg.LabRepo, cfg.LabCache, cfg.League))
		r.Get("/api/analysis/status", handlers.AnalysisStatus(cfg.LabCache, cfg.DivineRate, cfg.League))
		r.Get("/api/analysis/history", handlers.SignalHistory(cfg.LabRepo, cfg.LabCache, cfg.League))
		r.Get("/api/analysis/history/bulk", handlers.SignalHistoryBulk(cfg.LabRepo, cfg.LabCache, cfg.League))
		r.Get("/api/analysis/exceptional-supports", handlers.ExceptionalSupportPrices(lab.NewExceptionalSupportCache(cfg.LabRepo.ExceptionalSupportPrices, cfg.LabCache), cfg.DivineRate, cfg.League))

		r.Get("/api/analysis/market-overview", handlers.MarketOverview(cfg.LabCache, cfg.LabRepo, cfg.DivineRate, cfg.League))
		// Sibling of market-overview, not a section of it: one aggregated,
		// league-keyed, cache-backed object per consumer, so the temple module's
		// poll cannot be widened by a change made for the gem dashboard. It reads
		// neither the lab repository nor the lab cache — its own cache is filled
		// by the item ticks — and is registered here only to sit beside the
		// endpoint it is modelled on.
		r.Get("/api/analysis/temple-market", handlers.TempleMarket(cfg.TempleCache, cfg.League))

		// V2 pre-computed analysis endpoints
		r.Get("/api/analysis/market-context", handlers.MarketContextAnalysis(cfg.LabRepo, cfg.LabCache, cfg.League))
		r.Get("/api/analysis/gem-features", handlers.GemFeaturesAnalysis(cfg.LabRepo, cfg.LabCache, cfg.League))
		r.Get("/api/analysis/gem-signals", handlers.GemSignalsAnalysis(cfg.LabRepo, cfg.LabCache, cfg.League))

		// Admin operations (recalculation, etc.) are intentionally NOT exposed
		// over HTTP. Operator triggers run as CLI binaries inside the server
		// container (e.g. `docker exec server /recalculate`), which publish
		// Mercure events the running subscriber consumes.
	}

	// Currency exchange is a separate pillar from the lab/gem stack: it has its
	// own collector, its own tables and its own cache, and shares nothing with
	// LabRepo. The route is therefore registered UNCONDITIONALLY, outside the
	// `if cfg.LabRepo != nil` block above — a server started without lab
	// analysis still serves currency-exchange plays. The handler treats a nil
	// ExchangeCache as cold, so registration never depends on the wiring. A
	// paged request (ADR-030) reads the stored plays; without a pool it answers
	// cold as well.
	var exchangePager exchange.PlaysPager
	if cfg.Pool != nil {
		exchangePager = exchange.ScopedPlaysPager{Repo: exchange.NewRepository(cfg.Pool), Scope: cfg.League}
	}
	r.Get("/api/currency-exchange/plays", handlers.CurrencyExchangePlaysPaged(cfg.ExchangeCache, exchangePager))
	r.Get("/api/currency-exchange/divine-rate", handlers.CurrencyExchangeDivineRate(cfg.DivineRate))
	r.Get("/api/harvest", handlers.Harvest(cfg.HarvestCache, cfg.DivineRate))

	// Entitlements come from the device record the middleware attached, so this
	// route needs no repository and is registered UNCONDITIONALLY — outside the
	// `cfg.DeviceRepo != nil` block below. With no device repository the
	// middleware above is never installed, the handler sees no device, and the
	// answer is stable/no-features: the same answer an unrecognised role gets.
	// The desktop app calls this once at startup and gates its beta module on
	// the reply, so the handler has no error path of its own. DeviceMiddleware
	// still applies when it is installed and can reject first — 400 on a
	// malformed X-Device-ID, 403 on a banned device.
	r.Get("/api/device/me", handlers.DeviceMe())

	if cfg.DeviceRepo != nil {
		r.Post("/api/device/identify", handlers.DeviceIdentify(cfg.DeviceRepo))
		if cfg.Pool != nil {
			limits := cfg.DeviceLinkLimits
			if limits == nil {
				limits = handlers.NewDeviceLinkLimits()
			}
			r.Post("/api/device/link-code", handlers.DeviceLinkCode(cfg.DeviceRepo, limits))
			redeemer := device.NewLinkRedeemer(cfg.Pool, renumberLinkedBossLoot)
			r.Post("/api/device/link", handlers.DeviceLink(redeemer, retention.NewPurger(cfg.Pool).Cutoff, limits))
			r.Get("/api/device/group", handlers.DeviceGroup(cfg.DeviceRepo))
		}
		r.Post("/api/device/beta", handlers.DeviceBeta(cfg.DeviceRepo))
	}

	// Both trade routes share name membership and dictionary warmth. Keep it
	// available for contributions even when the live server gate is disabled.
	knownGem := cfg.KnownGem
	if cfg.TradeGate != nil {
		r.Post("/api/trade/lookup", handlers.TradeLookup(cfg.TradeGate, cfg.TradeCache, cfg.League, cfg.TradeSyncTimeout, cfg.LabCache, knownGem))
		// Trade refresh ticks arrive over Mercure (poe/collector/trade-tick),
		// not HTTP. See cmd/server subscriber + internal/server/trade_tick.go.
	}

	// Trade submit: available whenever trade cache exists (desktop can submit
	// even when the server-side gate is disabled).
	if cfg.TradeCache != nil {
		writerCtx := cfg.WriterContext
		if writerCtx == nil {
			writerCtx = context.Background()
		}
		r.Post("/api/trade/submit", handlers.TradeSubmit(writerCtx, cfg.TradeCache, cfg.TradeRepo, cfg.League, cfg.LabCache, knownGem))
	}

	r.Get("/api/mercure/token", handlers.MercureToken(cfg.MercureSubscriberKey, cfg.MercurePublicURL))

	if cfg.MercureURL != "" && cfg.MercureSecret != "" {
		r.Post("/api/desktop/gems", handlers.DesktopGems(cfg.MercureURL, cfg.MercureSecret))
	}

	if bossLoot := cfg.BossLoot; bossLoot != nil {
		r.Post("/api/boss-loot/runs", bossLoot.Submit)
		r.Get("/api/boss-loot/runs", bossLoot.List)
		r.Patch("/api/boss-loot/runs/{id}", bossLoot.Edit)
		r.Post("/api/boss-loot/runs/{id}/delete", bossLoot.Delete)
		r.Get("/api/boss-loot/stats", bossLoot.Stats)
	}

	if cfg.FontSessionRepo != nil {
		r.Post("/api/desktop/font-session", handlers.FontSession(cfg.FontSessionRepo))
	}

	if cfg.LabRunRepo != nil {
		r.Post("/api/lab/runs", handlers.StoreLabRun(cfg.LabRunRepo))
		r.Get("/api/lab/runs", handlers.ListLabRuns(cfg.LabRunRepo))
	}

	if cfg.LayoutRepo != nil {
		layoutPub := cfg.LayoutPublisher
		r.Get("/api/lab/layout/{difficulty}", handlers.GetLayout(cfg.LayoutRepo))
		r.Post("/api/lab/layout/{difficulty}", handlers.UploadLayout(cfg.LayoutRepo, layoutPub))
		r.Patch("/api/lab/layout/{difficulty}/room/{roomId}", handlers.PatchRoom(cfg.LayoutRepo, layoutPub))
	}

	if cfg.MercTemplateRepo != nil && cfg.MercLimiter != nil && cfg.MercCorpus != nil {
		mercLimiter, mercCorpus := cfg.MercLimiter, cfg.MercCorpus
		r.Get("/api/desktop/merc-templates", handlers.MercTemplatesServe(cfg.MercTemplateRepo, mercCorpus))
		r.Post("/api/desktop/merc-templates", handlers.MercTemplatesUpload(cfg.MercTemplateRepo, mercLimiter, mercCorpus))
		r.Post("/api/desktop/merc-templates/tombstone", handlers.MercTemplatesTombstone(cfg.MercTemplateRepo, mercLimiter, mercCorpus))
	}

	if cfg.DevMode {
		r.Post("/debug/trigger", handlers.DebugTrigger(cfg.MercureURL, cfg.MercureSecret, cfg.League))
	}

	// Profiling: unauthenticated in dev, token-gated elsewhere, absent unless
	// one of those holds. See mountPprof in pprof.go for why neither the
	// DevMode gate nor the device middleware was used on its own.
	mountPprof(r, cfg.DevMode)

	// Use NotFound rather than a wildcard route: chi otherwise falls back to
	// that route for unsupported methods too, bypassing MethodNotAllowed.
	var frontend http.Handler
	if frontendFS != nil {
		frontend = StaticHandler(frontendFS)
	}
	r.NotFound(func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path == "/api" || strings.HasPrefix(req.URL.Path, "/api/") {
			handlers.APINotFound(w, req)
			return
		}
		if frontend != nil {
			frontend.ServeHTTP(w, req)
			return
		}
		http.NotFound(w, req)
	})

	return r
}
