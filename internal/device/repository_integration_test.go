//go:build integration

package device_test

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"profitofexile/internal/device"
	"profitofexile/internal/server"
)

type betaEntitlements struct {
	Role     string   `json:"role"`
	Alias    *string  `json:"alias"`
	Channel  string   `json:"channel"`
	Features []string `json:"features"`
}

func betaTestPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	dbURL := os.Getenv("DATABASE_URL")
	if dbURL == "" {
		t.Fatal("DATABASE_URL is required for the device beta integration tests")
	}
	pool, err := pgxpool.New(context.Background(), dbURL)
	if err != nil {
		t.Fatal("could not configure the integration database pool")
	}
	t.Cleanup(pool.Close)
	return pool
}

func insertBetaFixture(t *testing.T, pool *pgxpool.Pool, role string, alias *string) string {
	t.Helper()
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		t.Fatalf("generate synthetic fingerprint: %v", err)
	}
	fp := hex.EncodeToString(raw[:])
	if _, err := pool.Exec(context.Background(), "INSERT INTO devices (fingerprint, role, alias) VALUES ($1, $2, $3)", fp, role, alias); err != nil {
		t.Fatalf("insert beta test device: %v", err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if _, err := pool.Exec(ctx, "DELETE FROM devices WHERE fingerprint = $1", fp); err != nil {
			t.Errorf("delete beta test device: %v", err)
		}
	})
	return fp
}

func requestBetaTestDevice(router http.Handler, method, path, fp, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("X-Device-ID", fp)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	return w
}

func assertBetaEntitlements(t *testing.T, w *httptest.ResponseRecorder, want betaEntitlements) {
	t.Helper()
	if w.Code != http.StatusOK {
		t.Errorf("status = %d, want 200 with role %q; body: %s", w.Code, want.Role, w.Body.String())
		return
	}
	var got betaEntitlements
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Errorf("decode entitlements: %v", err)
		return
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("entitlements = %s, want role %q, alias %q, channel %q and features %v", w.Body.String(), want.Role, *want.Alias, want.Channel, want.Features)
	}
}

func assertBetaRefusal(t *testing.T, w *httptest.ResponseRecorder, status int, message string) {
	t.Helper()
	if w.Code != status {
		t.Errorf("status = %d, want %d; body: %s", w.Code, status, w.Body.String())
		return
	}
	var body struct {
		Error string `json:"error"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Errorf("decode refusal: %v", err)
		return
	}
	if body.Error == "" || (message != "" && body.Error != message) {
		t.Errorf("unexpected refusal body: %s", w.Body.String())
	}
}

func assertStoredBetaRole(t *testing.T, pool *pgxpool.Pool, fp, want string) {
	t.Helper()
	var role string
	if err := pool.QueryRow(context.Background(), "SELECT role FROM devices WHERE fingerprint = $1", fp).Scan(&role); err != nil {
		t.Errorf("read stored role: %v", err)
		return
	}
	if role != want {
		t.Errorf("stored role = %q, want %q", role, want)
	}
}

func warmBetaDevice(t *testing.T, router http.Handler, fp, wantRole string) {
	t.Helper()
	w := requestBetaTestDevice(router, http.MethodGet, "/api/device/me", fp, "")
	var got betaEntitlements
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || w.Code != http.StatusOK || got.Role != wantRole {
		t.Fatalf("warm device cache: status = %d, role = %q, decode error = %v; want 200 and role %q", w.Code, got.Role, err, wantRole)
	}
}

func updateBetaFixture(t *testing.T, pool *pgxpool.Pool, query, fp string) {
	t.Helper()
	tag, err := pool.Exec(context.Background(), query, fp)
	if err != nil || tag.RowsAffected() != 1 {
		t.Fatalf("change beta fixture: affected %d rows, error = %v", tag.RowsAffected(), err)
	}
}

func TestKeepHappy_DeviceBetaPersistsChoice(t *testing.T) {
	pool := betaTestPool(t)
	router := server.NewRouter(pool, nil, server.RouterConfig{DeviceRepo: device.NewRepository(pool)})
	alias := "Test Device"

	cases := []struct {
		name        string
		initialRole string
		body        string
		want        betaEntitlements
	}{
		{"enable", device.RoleUser, `{"beta":true}`, betaEntitlements{
			Role: device.RoleBeta, Alias: &alias, Channel: device.ChannelBeta,
			Features: []string{device.FeatureMerc, device.FeatureExchange, device.FeatureTemple, device.FeatureBeta},
		}},
		{"disable", device.RoleBeta, `{"beta":false}`, betaEntitlements{
			Role: device.RoleUser, Alias: &alias, Channel: device.ChannelStable,
			Features: []string{device.FeatureTemple},
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fp := insertBetaFixture(t, pool, tc.initialRole, &alias)
			for _, name := range []string{"transition", "repeat"} {
				t.Run(name, func(t *testing.T) {
					w := requestBetaTestDevice(router, http.MethodPost, "/api/device/beta", fp, tc.body)
					assertBetaEntitlements(t, w, tc.want)
					assertStoredBetaRole(t, pool, fp, tc.want.Role)
				})
			}
		})
	}
}

// A cached or unchecked role can silently overwrite an operator-assigned role.
func TestKeepCritical_DeviceBetaPreservesNonSelfManagedRoles(t *testing.T) {
	pool := betaTestPool(t)
	repo := device.NewRepository(pool)
	router := server.NewRouter(pool, nil, server.RouterConfig{DeviceRepo: repo})
	alias := "Test Device"
	for _, role := range []string{device.RoleEditor, device.RoleAdmin, "unrecognized"} {
		for _, beta := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/beta=%t", role, beta), func(t *testing.T) {
				fp := insertBetaFixture(t, pool, role, &alias)
				w := requestBetaTestDevice(router, http.MethodPost, "/api/device/beta", fp, fmt.Sprintf(`{"beta":%t}`, beta))
				assertBetaRefusal(t, w, http.StatusConflict, "")
				assertStoredBetaRole(t, pool, fp, role)

				_, err := repo.SetOwnBeta(context.Background(), fp, beta)
				if !errors.Is(err, device.ErrRoleNotSelfManaged) {
					t.Errorf("SetOwnBeta error = %v, want %v", err, device.ErrRoleNotSelfManaged)
				}
				assertStoredBetaRole(t, pool, fp, role)
			})
		}
	}
	t.Run("cached beta with stored editor", func(t *testing.T) {
		fp := insertBetaFixture(t, pool, device.RoleBeta, &alias)
		warmBetaDevice(t, router, fp, device.RoleBeta)
		updateBetaFixture(t, pool, "UPDATE devices SET role = 'editor' WHERE fingerprint = $1", fp)
		w := requestBetaTestDevice(router, http.MethodPost, "/api/device/beta", fp, `{"beta":false}`)
		assertBetaRefusal(t, w, http.StatusConflict, "")
		assertStoredBetaRole(t, pool, fp, device.RoleEditor)
	})
}

// Accepting identity or role fields from the body can silently alter the wrong device's role.
func TestKeepCritical_DeviceBetaUsesRequestDevice(t *testing.T) {
	pool := betaTestPool(t)
	router := server.NewRouter(pool, nil, server.RouterConfig{DeviceRepo: device.NewRepository(pool)})
	alias, otherAlias := "Test Device", "Other Test Device"
	fp := insertBetaFixture(t, pool, device.RoleUser, &alias)
	other := insertBetaFixture(t, pool, device.RoleUser, &otherAlias)
	body := fmt.Sprintf(`{"beta":true,"fingerprint":%q,"role":"admin"}`, other)

	w := requestBetaTestDevice(router, http.MethodPost, "/api/device/beta", fp, body)

	assertBetaEntitlements(t, w, betaEntitlements{
		Role: device.RoleBeta, Alias: &alias, Channel: device.ChannelBeta,
		Features: []string{device.FeatureMerc, device.FeatureExchange, device.FeatureTemple, device.FeatureBeta},
	})
	assertStoredBetaRole(t, pool, fp, device.RoleBeta)
	assertStoredBetaRole(t, pool, other, device.RoleUser)
}

// Dropping a registration guard can silently grant beta to an ineligible device.
func TestKeepCritical_DeviceBetaRefusesIneligibleDevices(t *testing.T) {
	pool := betaTestPool(t)
	repo := device.NewRepository(pool)
	router := server.NewRouter(pool, nil, server.RouterConfig{DeviceRepo: repo})
	alias, emptyAlias := "Test Device", ""

	for _, tc := range []struct {
		name    string
		alias   *string
		change  string
		removed bool
	}{
		{name: "null alias"},
		{name: "empty alias", alias: &emptyAlias},
		{name: "banned", alias: &alias, change: "UPDATE devices SET banned = TRUE WHERE fingerprint = $1"},
		{name: "purged", alias: &alias, change: "DELETE FROM devices WHERE fingerprint = $1", removed: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fp := insertBetaFixture(t, pool, device.RoleUser, tc.alias)
			if tc.change != "" {
				warmBetaDevice(t, router, fp, device.RoleUser)
				updateBetaFixture(t, pool, tc.change, fp)
			}

			w := requestBetaTestDevice(router, http.MethodPost, "/api/device/beta", fp, `{"beta":true}`)

			assertBetaRefusal(t, w, http.StatusForbidden, "register this device first")
			_, err := repo.SetOwnBeta(context.Background(), fp, true)
			if !errors.Is(err, device.ErrNotRegistered) {
				t.Errorf("SetOwnBeta error = %v, want %v", err, device.ErrNotRegistered)
			}
			if tc.removed {
				var role string
				err := pool.QueryRow(context.Background(), "SELECT role FROM devices WHERE fingerprint = $1", fp).Scan(&role)
				if !errors.Is(err, pgx.ErrNoRows) {
					t.Errorf("purged device must remain absent; stored role = %q, lookup error = %v", role, err)
				}
				return
			}
			assertStoredBetaRole(t, pool, fp, device.RoleUser)
		})
	}
}
