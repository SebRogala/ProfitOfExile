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

	"profitofexile/internal/device"
	"profitofexile/internal/ratelimit"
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

type betaSetter interface {
	SetOwnBeta(ctx context.Context, fingerprint string, beta bool) (*device.Device, error)
}

// DeviceBeta handles POST /api/device/beta.
func DeviceBeta(repo betaSetter) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		d := middleware.DeviceFromContext(r.Context())
		if d == nil {
			jsonError(w, http.StatusBadRequest, "X-Device-ID header required")
			return
		}

		r.Body = http.MaxBytesReader(w, r.Body, 4096)
		decoder := json.NewDecoder(r.Body)
		var body map[string]json.RawMessage
		if err := decoder.Decode(&body); err != nil || decoder.Decode(new(json.RawMessage)) != io.EOF {
			jsonError(w, http.StatusBadRequest, "invalid JSON body")
			return
		}

		var beta *bool
		if err := json.Unmarshal(body["beta"], &beta); err != nil || beta == nil {
			jsonError(w, http.StatusBadRequest, "invalid JSON body")
			return
		}

		updated, err := repo.SetOwnBeta(r.Context(), d.Fingerprint, *beta)
		switch {
		case errors.Is(err, device.ErrNotRegistered):
			jsonError(w, http.StatusForbidden, "register this device first")
		case errors.Is(err, device.ErrRoleNotSelfManaged):
			jsonError(w, http.StatusConflict, "device role cannot change beta access")
		case errors.Is(err, device.ErrBetaStateChanged):
			jsonError(w, http.StatusConflict, "device beta eligibility changed, retry the request")
		case err != nil:
			slog.Error("device beta self-set failed", "error", err)
			jsonError(w, http.StatusInternalServerError, "failed to update beta access")
		default:
			slog.Info("device beta self-set", "fingerprint", d.Fingerprint, "from", d.Role, "to", updated.Role)
			writeDeviceEntitlements(w, updated.Role, updated.Alias)
		}
	}
}

// deviceMeResponse is the JSON body of a device entitlements response. Features is always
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

		writeDeviceEntitlements(w, role, alias)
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

type deviceLinkRedeemer interface {
	Redeem(ctx context.Context, code, joiner string, apply bool, cutoff time.Time) (device.LinkResult, error)
}

func DeviceLink(redeemer deviceLinkRedeemer, cutoff func() time.Time, limits *DeviceLinkLimits) http.HandlerFunc {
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

		result, err := redeemer.Redeem(r.Context(), code, joiner, *body.Apply, cutoff())
		if err != nil {
			deviceLinkError(w, err)
			return
		}
		writeDeviceLinkJSON(w, http.StatusOK, deviceLinkResult{
			Linked:  result.Linked,
			Devices: result.Devices,
			Runs: deviceLinkCounts{
				BossLoot:   result.BossLoot,
				Lab:        result.Lab,
				Renumbered: len(result.Renumbered),
			},
			Duplicates: deviceLinkDuplicates(result.Renumbered),
		})
	})
}

func deviceLinkDuplicates(mapping []device.LinkRenumbered) []deviceLinkDuplicate {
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
	case errors.Is(err, device.ErrLinkJoinerBanned):
		jsonError(w, http.StatusForbidden, "device is banned")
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
		if state := device.SQLState(err); state != "" {
			slog.Error("device link database operation failed", "sqlstate", state)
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

func writeDeviceEntitlements(w http.ResponseWriter, role string, alias *string) {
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
