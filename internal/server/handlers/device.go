package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"profitofexile/internal/bossloot"
	"profitofexile/internal/device"
	"profitofexile/internal/ratelimit"
	"profitofexile/internal/retention"
	"profitofexile/internal/server/middleware"
)

// identifyRequest is the expected JSON body for POST /api/device/identify.
type identifyRequest struct {
	Alias string `json:"alias"`
}

// DeviceIdentify handles POST /api/device/identify. Reads the device from
// request context (set by DeviceMiddleware) and updates its alias.
// Returns 400 if no device is in context (no X-Device-ID header).
func DeviceIdentify(repo device.AliasSetter) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		d := middleware.DeviceFromContext(r.Context())
		if d == nil {
			jsonError(w, http.StatusBadRequest, "X-Device-ID header required")
			return
		}

		r.Body = http.MaxBytesReader(w, r.Body, 4096)
		var body identifyRequest
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			jsonError(w, http.StatusBadRequest, "invalid JSON body")
			return
		}

		body.Alias = strings.TrimSpace(body.Alias)

		if body.Alias == "" {
			jsonError(w, http.StatusBadRequest, "alias is required")
			return
		}

		if utf8.RuneCountInString(body.Alias) > 64 {
			jsonError(w, http.StatusBadRequest, "alias too long (max 64 characters)")
			return
		}

		if err := repo.SetAlias(r.Context(), d.Fingerprint, body.Alias); err != nil {
			slog.Error("device identify: set alias failed",
				"fingerprint", d.Fingerprint,
				"alias", body.Alias,
				"error", err,
			)
			jsonError(w, http.StatusInternalServerError, "failed to update alias")
			return
		}

		slog.Info("device identified",
			"fingerprint", d.Fingerprint,
			"alias", body.Alias,
		)

		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]string{
			"status":      "identified",
			"fingerprint": d.Fingerprint,
			"alias":       body.Alias,
		})
	}
}

// deviceMeResponse is the JSON body of GET /api/device/me. Features is always
// encoded, and always as an array — see device.Entitlements. Alias is the
// device's registered name (null while unregistered, and always null for an
// anonymous request) so the identify dialog can say whether THIS device is
// known to the server, not only what it is entitled to.
type deviceMeResponse struct {
	Role     string   `json:"role"`
	Alias    *string  `json:"alias"`
	Channel  string   `json:"channel"`
	Features []string `json:"features"`
}

// DeviceMe handles GET /api/device/me. It reports the calling device's role
// together with its update channel and visible features, so the desktop app
// can gate its features and updater on one answer. Every device gets temple.
//
// It needs no repository: the device record is whatever DeviceMiddleware
// attached to the context. A request with no X-Device-ID header — and a server
// started without a device repository, where the middleware is not installed at
// all — therefore reads as no device, which maps to the same stable channel and
// temple-only feature list an unrecognised role gets. That is deliberate: the
// handler itself has no error path, so a missing or unknown device is answered
// rather than rejected. DeviceMiddleware can still reject the request before the
// handler runs — 400 for a malformed X-Device-ID, 403 for a banned device (see
// internal/server/middleware/device.go).
//
// The answer is per-device, so it is sent Cache-Control: no-store to keep a
// proxy from handing one device's entitlements to another.
func DeviceMe() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		role := ""
		var alias *string
		if d := middleware.DeviceFromContext(r.Context()); d != nil {
			role = d.Role
			// The middleware serves a cached record, so an alias set by
			// /api/device/identify can read stale here for up to the cache
			// TTL — the dialog shows the identify response's own answer for
			// that window, so this is display data, never a gate.
			alias = d.Alias
		}

		channel, features := device.Entitlements(role)

		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		json.NewEncoder(w).Encode(deviceMeResponse{
			Role:     role,
			Alias:    alias,
			Channel:  channel,
			Features: features,
		})
	}
}

// DeviceLinkLimits shares one device budget across issuance and redemption.
type DeviceLinkLimits struct {
	perDevice *ratelimit.RateLimiter
	global    *ratelimit.RateLimiter
}

func NewDeviceLinkLimits() *DeviceLinkLimits {
	const window = 10 * time.Minute
	return &DeviceLinkLimits{
		perDevice: ratelimit.NewRateLimiter(10, window, 10_000),
		global:    ratelimit.NewRateLimiter(300, window, 1),
	}
}

func deviceLinkEndpoint(handler func(http.ResponseWriter, *http.Request, string)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		d := middleware.DeviceFromContext(r.Context())
		if d == nil {
			jsonError(w, http.StatusBadRequest, "X-Device-ID header required")
			return
		}
		handler(w, r, d.Fingerprint)
	}
}

func DeviceLinkCode(repo *device.Repository, limits *DeviceLinkLimits) http.HandlerFunc {
	return deviceLinkEndpoint(func(w http.ResponseWriter, r *http.Request, fingerprint string) {
		if !allowDeviceWrite(w, limits.perDevice, fingerprint) {
			return
		}
		code, err := repo.IssueLinkCode(r.Context(), fingerprint)
		if err != nil {
			deviceLinkError(w, err)
			return
		}
		writeDeviceLinkJSON(w, http.StatusOK, code)
	})
}

func DeviceGroup(repo *device.Repository) http.HandlerFunc {
	return deviceLinkEndpoint(func(w http.ResponseWriter, r *http.Request, fingerprint string) {
		devices, err := repo.GroupDevices(r.Context(), fingerprint)
		if err != nil {
			deviceLinkError(w, err)
			return
		}
		writeDeviceLinkJSON(w, http.StatusOK, map[string][]device.GroupDevice{"devices": devices})
	})
}

type deviceLinkCounts struct {
	BossLoot   int `json:"boss_loot"`
	Lab        int `json:"lab"`
	Renumbered int `json:"renumbered"`
}

type deviceLinkDuplicate struct {
	Boss       string  `json:"boss"`
	ProfileKey string  `json:"profile_key"`
	RunNumbers []int64 `json:"run_numbers"`
}

type deviceLinkResult struct {
	Linked     bool                  `json:"linked"`
	Devices    []device.GroupDevice  `json:"devices"`
	Runs       deviceLinkCounts      `json:"runs"`
	Duplicates []deviceLinkDuplicate `json:"duplicates"`
}

func DeviceLink(pool *pgxpool.Pool, limits *DeviceLinkLimits) http.HandlerFunc {
	purger := retention.NewPurger(pool)
	return deviceLinkEndpoint(func(w http.ResponseWriter, r *http.Request, joiner string) {
		if !allowDeviceWrite(w, limits.perDevice, joiner) || !allowDeviceWrite(w, limits.global, "link") {
			return
		}
		var body struct {
			Code  string `json:"code"`
			Apply *bool  `json:"apply"`
		}
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
		if err := decoder.Decode(&body); err != nil || body.Apply == nil || decoder.Decode(new(any)) != io.EOF {
			jsonError(w, http.StatusBadRequest, "A code and apply choice are required.")
			return
		}
		code := device.NormalizeLinkCode(body.Code)
		if code == "" {
			jsonError(w, http.StatusBadRequest, "Enter an eight-character link code.")
			return
		}

		apply := *body.Apply
		for attempt := range 2 {
			result, err := redeemDeviceLink(r.Context(), pool, code, joiner, apply, purger.Cutoff())
			if err == nil {
				writeDeviceLinkJSON(w, http.StatusOK, result)
				return
			}
			var pgErr *pgconn.PgError
			deadlock := errors.As(err, &pgErr) && pgErr.Code == "40P01"
			if attempt == 0 && (errors.Is(err, device.ErrOwnerChanged) || (apply && deadlock)) {
				continue
			}
			deviceLinkError(w, err)
			return
		}
	})
}

func redeemDeviceLink(ctx context.Context, pool *pgxpool.Pool, code, joiner string, apply bool, cutoff time.Time) (deviceLinkResult, error) {
	tx, err := pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return deviceLinkResult{}, err
	}
	defer tx.Rollback(ctx)

	result, err := linkDevices(ctx, tx, code, joiner, cutoff)
	if err != nil {
		return deviceLinkResult{}, err
	}
	if apply {
		result.Linked = true
		return result, tx.Commit(ctx)
	}
	return result, tx.Rollback(ctx)
}

func linkDevices(ctx context.Context, tx pgx.Tx, code, joiner string, cutoff time.Time) (deviceLinkResult, error) {
	repo := device.NewRepository(tx)
	issuer, err := repo.ConsumeLinkCode(ctx, code)
	if err != nil {
		return deviceLinkResult{}, err
	}
	linked, err := device.CheckLink(ctx, tx, issuer, joiner, cutoff)
	if err != nil {
		return deviceLinkResult{}, err
	}

	result := deviceLinkResult{Linked: linked, Duplicates: []deviceLinkDuplicate{}}
	if !linked {
		ownerID, err := device.LinkOwner(ctx, tx, []string{issuer, joiner})
		if err != nil {
			return deviceLinkResult{}, err
		}
		mapping, err := bossloot.RenumberGroup(ctx, tx, ownerID)
		if err != nil {
			return deviceLinkResult{}, err
		}
		result.Runs.Renumbered = len(mapping)
		result.Duplicates = deviceLinkDuplicates(mapping)
	}
	result.Devices, err = repo.GroupDevices(ctx, joiner)
	if err != nil {
		return deviceLinkResult{}, err
	}
	err = tx.QueryRow(ctx, `WITH members AS (`+device.GroupDevicesSQL("$1")+`)
		SELECT (SELECT count(*) FROM boss_loot_runs WHERE device_id IN (SELECT * FROM members)),
		       (SELECT count(*) FROM lab_runs WHERE device_id IN (SELECT * FROM members))`, joiner).
		Scan(&result.Runs.BossLoot, &result.Runs.Lab)
	return result, err
}

func deviceLinkDuplicates(mapping []bossloot.Renumbering) []deviceLinkDuplicate {
	type profileKey struct{ boss, key string }
	positions := make(map[profileKey]int)
	duplicates := []deviceLinkDuplicate{}
	for _, run := range mapping {
		if run.Duplicate == "" {
			continue
		}
		key := profileKey{run.Boss, run.ProfileKey}
		index, exists := positions[key]
		if !exists {
			index = len(duplicates)
			positions[key] = index
			duplicates = append(duplicates, deviceLinkDuplicate{Boss: key.boss, ProfileKey: key.key})
		}
		duplicates[index].RunNumbers = append(duplicates[index].RunNumbers, run.NewNumber)
	}
	return duplicates
}

func deviceLinkError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, device.ErrLinkOwnCode):
		writeDeviceLinkJSON(w, http.StatusBadRequest, map[string]string{
			"code": "own_code", "error": "Enter this code on your other device.",
		})
	case errors.Is(err, device.ErrLinkCodeInvalid):
		writeDeviceLinkJSON(w, http.StatusNotFound, map[string]string{
			"code": "code_invalid", "error": "Get a new link code from your other device.",
		})
	case errors.Is(err, device.ErrLinkAlreadyLinked):
		writeDeviceLinkJSON(w, http.StatusConflict, map[string]string{
			"code": "already_linked", "error": "Issue the code on your grouped device.",
		})
	case errors.Is(err, device.ErrOwnerChanged):
		jsonError(w, http.StatusConflict, "Device ownership changed. Try linking again.")
	default:
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) {
			slog.Error("device link database operation failed", "sqlstate", pgErr.Code)
		} else {
			slog.Error("device link operation failed")
		}
		jsonError(w, http.StatusInternalServerError, "Device linking failed. Try again.")
	}
}

func writeDeviceLinkJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(payload); err != nil {
		slog.Error("device link response write failed")
	}
}
