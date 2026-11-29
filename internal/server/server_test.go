package server

import (
	"bytes"
	"encoding/json"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/go-chi/chi/v5"

	"profitofexile/internal/exchange"
	"profitofexile/internal/lab"
	"profitofexile/internal/league"
	"profitofexile/internal/mercenary"
	"profitofexile/internal/server/handlers"
	"profitofexile/internal/trade"
)

// Keep fixtures executable on both sides of the sealed nullable-field change.
func fontFixtureFloat[T float64 | *float64](value float64, field T) T {
	if _, ok := any(field).(float64); ok {
		return any(value).(T)
	}
	return any(&value).(T)
}

func TestNewRouter_HealthRoute(t *testing.T) {
	t.Setenv("SOURCE_COMMIT", "fedcba9876543210fedcba9876543210fedcba98")
	router := NewRouter(handlers.NopPinger{}, nil, RouterConfig{})

	req := httptest.NewRequest(http.MethodGet, "/api/health", nil)
	w := httptest.NewRecorder()

	router.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("GET /api/health status = %d, want %d", w.Code, http.StatusOK)
	}

	contentType := w.Header().Get("Content-Type")
	if contentType != "application/json" {
		t.Errorf("Content-Type = %q, want %q", contentType, "application/json")
	}

	var body struct {
		Status  string `json:"status"`
		Version string `json:"version"`
	}
	if err := json.NewDecoder(w.Body).Decode(&body); err != nil {
		t.Fatalf("failed to decode response body: %v", err)
	}
	if body.Status != "ok" {
		t.Errorf("status = %q, want %q", body.Status, "ok")
	}
	if body.Version != "fedcba9876543210fedcba9876543210fedcba98" {
		t.Errorf("version = %q, want full SOURCE_COMMIT revision", body.Version)
	}
}

func TestNewRouter_HealthTakesPrecedenceOverStaticCatchAll(t *testing.T) {
	frontendFS := fstest.MapFS{
		"index.html": &fstest.MapFile{
			Data: []byte("<html><body>SPA</body></html>"),
		},
	}
	router := NewRouter(handlers.NopPinger{}, frontendFS, RouterConfig{})

	req := httptest.NewRequest(http.MethodGet, "/api/health", nil)
	w := httptest.NewRecorder()

	router.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("GET /api/health status = %d, want %d", w.Code, http.StatusOK)
	}

	contentType := w.Header().Get("Content-Type")
	if contentType != "application/json" {
		t.Errorf("Content-Type = %q, want %q", contentType, "application/json")
	}

	var body struct {
		Status string `json:"status"`
	}
	if err := json.NewDecoder(w.Body).Decode(&body); err != nil {
		t.Fatalf("failed to decode response body: %v", err)
	}
	if body.Status != "ok" {
		t.Errorf("status = %q, want %q", body.Status, "ok")
	}
}

func TestNewRouter_StaticCatchAllServesFiles(t *testing.T) {
	frontendFS := fstest.MapFS{
		"index.html": &fstest.MapFile{
			Data: []byte("<html><body>ProfitOfExile</body></html>"),
		},
	}
	router := NewRouter(handlers.NopPinger{}, frontendFS, RouterConfig{})

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	w := httptest.NewRecorder()

	router.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("GET / status = %d, want %d", w.Code, http.StatusOK)
	}

	body, err := io.ReadAll(w.Body)
	if err != nil {
		t.Fatalf("failed to read response body: %v", err)
	}
	if !strings.Contains(string(body), "ProfitOfExile") {
		t.Errorf("GET / body = %q, want it to contain %q", string(body), "ProfitOfExile")
	}
}

func TestNewRouter_SPAFallbackForUnknownNonAPIPaths(t *testing.T) {
	const shell = "<html><body>ProfitOfExile</body></html>"
	frontendFS := fstest.MapFS{"200.html": &fstest.MapFile{Data: []byte(shell)}}
	router := NewRouter(handlers.NopPinger{}, frontendFS, RouterConfig{})

	for _, path := range []string{"/strategies/lab", "/apiary"} {
		t.Run(path, func(t *testing.T) {
			w := httptest.NewRecorder()
			router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
			if w.Code != http.StatusOK {
				t.Fatalf("GET %s status = %d, want 200", path, w.Code)
			}
			if got := w.Header().Get("Content-Type"); got != "text/html; charset=utf-8" {
				t.Errorf("Content-Type = %q, want HTML", got)
			}
			if got := w.Body.String(); got != shell {
				t.Errorf("GET %s body = %q, want %q", path, got, shell)
			}
		})
	}
}

func TestNewRouter_CurrencyExchangeRouteIsServedWithoutTheLabStack(t *testing.T) {
	// Currency exchange is a separate pillar: its own collector, tables and
	// cache, sharing nothing with LabRepo. Registering it inside the
	// `if cfg.LabRepo != nil` block would make a lab-less server 404 on it —
	// and the cache the route answers from is the one in the config, which is
	// what the league and the play count below prove.
	cache := exchange.NewCache()
	cache.Set(exchange.DefaultHorizon, exchange.Result{
		League: "Mirage",
		Hours:  6,
		To:     time.Date(2026, 8, 19, 7, 0, 0, 0, time.UTC),
		Plays:  []exchange.Play{{Key: "direct:a", Mode: exchange.ModeDirect}},
	})
	router := NewRouter(handlers.NopPinger{}, nil, RouterConfig{
		League:        league.Historical("Mirage"),
		ExchangeCache: cache,
	})

	req := httptest.NewRequest(http.MethodGet, "/api/currency-exchange/plays", nil)
	w := httptest.NewRecorder()

	router.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("GET /api/currency-exchange/plays status = %d, want %d (body: %s)",
			w.Code, http.StatusOK, w.Body.String())
	}
	var body struct {
		League string `json:"league"`
		Warm   bool   `json:"warm"`
		Count  int    `json:"count"`
	}
	if err := json.NewDecoder(w.Body).Decode(&body); err != nil {
		t.Fatalf("failed to decode response body: %v", err)
	}
	if body.League != "Mirage" {
		t.Errorf("league = %q, want %q — the route must read the configured cache", body.League, "Mirage")
	}
	if !body.Warm {
		t.Error("warm = false, want true")
	}
	if body.Count != 1 {
		t.Errorf("count = %d, want 1", body.Count)
	}
}

func TestNewRouter_CurrencyExchangeRouteIsRegisteredWithoutACache(t *testing.T) {
	// A server started without the pillar leaves ExchangeCache nil; the route
	// still answers, cold, rather than 404ing.
	router := NewRouter(handlers.NopPinger{}, nil, RouterConfig{})

	req := httptest.NewRequest(http.MethodGet, "/api/currency-exchange/plays", nil)
	w := httptest.NewRecorder()

	router.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("GET /api/currency-exchange/plays status = %d, want %d (body: %s)",
			w.Code, http.StatusOK, w.Body.String())
	}
	var body struct {
		Warm  bool `json:"warm"`
		Count int  `json:"count"`
	}
	if err := json.NewDecoder(w.Body).Decode(&body); err != nil {
		t.Fatalf("failed to decode response body: %v", err)
	}
	if body.Warm {
		t.Error("warm = true, want false")
	}
	if body.Count != 0 {
		t.Errorf("count = %d, want 0", body.Count)
	}
}

func TestNewRouter_NilFrontendFSReturns404ForNonAPIPaths(t *testing.T) {
	router := NewRouter(handlers.NopPinger{}, nil, RouterConfig{})

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	w := httptest.NewRecorder()

	router.ServeHTTP(w, req)

	// With no frontendFS, non-API paths should return 404 or 405.
	if w.Code == http.StatusOK {
		t.Errorf("GET / with nil frontendFS status = %d, want non-200 (404 or 405)", w.Code)
	}
}

// currencyExchangeIconPath is the escaped-id path clients request, built the way
// exchange.IconPath builds it: the whole metadata id is ONE route segment, so
// its slashes arrive as %2F.
const currencyExchangeIconPath = "/api/icon/currency-exchange/Metadata%2FItems%2FCurrency%2FCurrencyNotInTheAssetYet"

// The icon route is registered whenever the cache root resolves. An unknown id
// is what proves it without a network call: the icon handler answers its own 404
// and stamps it no-store, where an unregistered route falls through to chi's
// NotFound, which sets no Cache-Control at all. Drop the r.Get and this fails on
// the header.
func TestNewRouter_CurrencyExchangeIconRouteIsRegisteredWhenACacheRootIsConfigured(t *testing.T) {
	frontend := fstest.MapFS{"200.html": &fstest.MapFile{Data: []byte("<html>SPA shell</html>")}}
	router := NewRouter(handlers.NopPinger{}, frontend, RouterConfig{
		IconSets: BuildIconSets(t.TempDir()),
	})

	req := httptest.NewRequest(http.MethodGet, currencyExchangeIconPath, nil)
	w := httptest.NewRecorder()

	router.ServeHTTP(w, req)

	if w.Code != http.StatusNotFound {
		t.Fatalf("GET %s status = %d, want %d (body: %s)",
			currencyExchangeIconPath, w.Code, http.StatusNotFound, w.Body.String())
	}
	if got := w.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control = %q, want %q — the icon handler answered this 404, chi's NotFound would not have set it",
			got, "no-store")
	}
}

// Without IconSets the icon routes are not registered: the request falls through
// to the JSON 404, which carries none of the icon handler's no-store stamp.
func TestNewRouter_IconRoutesAreAbsentWithoutIconSets(t *testing.T) {
	router := NewRouter(handlers.NopPinger{}, nil, RouterConfig{})

	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/icon/gems/Absolution", nil))

	assertAPINotFound(t, w)
	if got := w.Header().Get("Cache-Control"); got != "" {
		t.Errorf("Cache-Control = %q, want none — the icon handler answered, so the route is registered", got)
	}
}

func TestNewRouter_UnknownAPIPathReturnsJSON(t *testing.T) {
	frontends := map[string]fs.FS{
		"embedded": fstest.MapFS{"200.html": &fstest.MapFile{Data: []byte("<html>SPA shell</html>")}},
		"absent":   nil,
	}
	for name, frontend := range frontends {
		t.Run(name, func(t *testing.T) {
			router := NewRouter(handlers.NopPinger{}, frontend, RouterConfig{})
			for _, path := range []string{
				"/api", "/api/", "/api/does-not-exist",
				"/api/currency-exchange/icon/Metadata%2FItems%2FCurrency%2FCurrencyNotInTheAssetYet",
			} {
				t.Run(path, func(t *testing.T) {
					w := httptest.NewRecorder()
					router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
					assertAPINotFound(t, w)
				})
			}
		})
	}
}

func TestNewRouter_UnsupportedAPIMethodReturns405(t *testing.T) {
	for name, frontend := range map[string]fs.FS{
		"embedded": fstest.MapFS{"200.html": &fstest.MapFile{Data: []byte("<html>SPA shell</html>")}},
		"absent":   nil,
	} {
		t.Run(name, func(t *testing.T) {
			router := NewRouter(handlers.NopPinger{}, frontend, RouterConfig{})
			w := httptest.NewRecorder()
			router.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/health", nil))
			if w.Code != http.StatusMethodNotAllowed {
				t.Fatalf("status = %d, want 405 (body: %s)", w.Code, w.Body.String())
			}
			if got := w.Header().Get("Allow"); got != "GET" {
				t.Errorf("Allow = %q, want GET", got)
			}
			if got := w.Body.String(); got != "" {
				t.Errorf("body = %q, want empty method rejection", got)
			}
		})
	}
}

func TestNewRouter_MountedAPIRouteRemainsReachable(t *testing.T) {
	router := routerWithAPIMount(t)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/mounted/known", nil))
	if w.Code != http.StatusOK || w.Body.String() != "mounted route" {
		t.Errorf("response = %d %q, want 200 mounted route", w.Code, w.Body.String())
	}
}

func TestNewRouter_UnknownMountedAPIPathReturnsJSON(t *testing.T) {
	router := routerWithAPIMount(t)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/mounted/missing", nil))
	assertAPINotFound(t, w)
}

func TestNewRouter_UnsupportedMountedAPIMethodReturns405(t *testing.T) {
	router := routerWithAPIMount(t)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/mounted/known", nil))
	if w.Code != http.StatusMethodNotAllowed || w.Header().Get("Allow") != "GET" || w.Body.Len() != 0 {
		t.Errorf("response = %d Allow=%q body=%q, want 405 Allow=GET with empty body",
			w.Code, w.Header().Get("Allow"), w.Body.String())
	}
}

func routerWithAPIMount(t *testing.T) http.Handler {
	t.Helper()
	frontend := fstest.MapFS{"200.html": &fstest.MapFile{Data: []byte("<html>SPA shell</html>")}}
	router := NewRouter(handlers.NopPinger{}, frontend, RouterConfig{}).(*chi.Mux)
	router.Route("/api/mounted", func(r chi.Router) {
		r.Get("/known", func(w http.ResponseWriter, r *http.Request) {
			w.Write([]byte("mounted route"))
		})
	})
	return router
}

func assertAPINotFound(t *testing.T, w *httptest.ResponseRecorder) {
	t.Helper()
	if w.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404 (body: %s)", w.Code, w.Body.String())
	}
	if got := w.Header().Get("Content-Type"); got != "application/json" {
		t.Errorf("Content-Type = %q, want application/json", got)
	}
	var body map[string]string
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode error response: %v (body: %s)", err, w.Body.String())
	}
	if !reflect.DeepEqual(body, map[string]string{"error": "not found"}) {
		t.Errorf("body = %#v, want error: not found", body)
	}
}

// An unset root is not an unconfigured icon set (POE-221): there is one root for
// every set, it has a default, and the sub-directory split — not the presence of
// a second configured directory — is what keeps the two filename spaces apart.
// The fallback to DefaultIconCacheDir is what this pins, and only a seeded file
// makes it observable: the test runs in an empty working directory and writes
// one icon under the default root's currency-exchange sub-directory, so a 200
// carrying those exact bytes can only have been read from that root.
//
// Delete the `root == ""` branch in BuildIconSets and this fails — but not the
// way a missing route fails, which is why the assertion is on the bytes and not
// on a status or a header. filepath.Join("", "currency-exchange") is
// "currency-exchange": non-empty, so no constructor rejects it and the route is
// still registered. The cache simply lands in a working-directory-relative
// `currency-exchange` (and `gems`) instead of under the default root, misses the
// seeded file, and answers with anything but these bytes.
func TestNewRouter_CurrencyExchangeIconRouteServesFromTheDefaultRootWhenNoneIsConfigured(t *testing.T) {
	chdirToEmptyDir(t)

	// The seed path restates DefaultIconCacheDir's value and icons's filename
	// scheme literally, as an independent oracle: deriving it from the constant
	// would move the seed in lockstep with the value under test. The suffix is
	// the first 16 hex characters of the SHA-256 of the URL the embedded item
	// map holds for this id — the same vector the sub-directory test pins.
	const itemID = "Metadata/Items/Currency/CurrencyRerollRare"
	itemBytes := []byte("\x89PNG\r\n\x1a\nseeded-under-the-default-icon-cache-root")
	// sha256("https://www.poewiki.net/images/9/9c/Chaos_Orb_inventory_icon.png")[:8]
	seedPath := filepath.Join("data", "icons-cache", "currency-exchange",
		"Metadata_Items_Currency_CurrencyRerollRare-41db757a2f323113.png")
	writeIconFile(t, seedPath, itemBytes)

	router := NewRouter(handlers.NopPinger{}, nil, RouterConfig{IconSets: BuildIconSets("")})

	itemURL := "/api/icon/currency-exchange/" + url.PathEscape(itemID)
	req := httptest.NewRequest(http.MethodGet, itemURL, nil)
	w := httptest.NewRecorder()

	router.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("GET %s status = %d, want %d — the icon route did not read %q (body: %s)",
			itemURL, w.Code, http.StatusOK, seedPath, w.Body.String())
	}
	if !bytes.Equal(w.Body.Bytes(), itemBytes) {
		t.Errorf("route served %q, want the bytes seeded at %q — other bytes mean the cache resolved somewhere other than the default root",
			w.Body.Bytes(), seedPath)
	}
}

// chdirToEmptyDir runs the rest of the test from a fresh empty directory, so a
// relative cache path resolves somewhere the test controls and starts unseeded.
// t.Chdir would say this in one line, but it arrived in go1.24 and go.mod
// targets go1.23; no test in this package calls t.Parallel, so changing the
// process-wide working directory is safe here.
func chdirToEmptyDir(t *testing.T) {
	t.Helper()
	prev, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	if err := os.Chdir(t.TempDir()); err != nil {
		t.Fatalf("chdir to temp dir: %v", err)
	}
	t.Cleanup(func() {
		if err := os.Chdir(prev); err != nil {
			t.Fatalf("restore working directory %q: %v", prev, err)
		}
	})
}

// The two icon sets share one cache root and one cache-filename scheme, so the
// per-set sub-directory is the only thing keeping a gem name and a metadata id
// that reduce to the same safe name — and only if they also share a source URL —
// from serving each other's artwork.
//
// A pre-placed file per sub-directory is what makes that observable with no
// network at all: icons's load() returns the disk copy when it exists and only
// fetches upstream when it does not, so a 200 carrying these exact bytes can
// only have come from the directory the test wrote them to. Flatten both sets
// into the root, or swap the two sub-directory constants, and each route misses
// its file and leaves the byte comparison below.
//
// Both the sub-directory names and the two file names are written out here
// rather than taken from the production constants and helpers, deliberately, as
// an independent oracle. Seeding through the production cache helper would move
// the seed whenever the layout moved and the swap above would go undetected; the file
// names restate icons's whole cache-filename scheme — the safe name (runs of
// [^A-Za-z0-9] collapsed to "_"), a "-", the first 16 hex characters of the
// SHA-256 of the entry's SOURCE URL, and ".png" — for the same reason, and
// because the seeding script and the operator runbook both hard-depend on that
// scheme staying put. The two hashes below are of the URLs the embedded maps
// really carry for these keys, so a URL edit in either map is expected to fail
// this test: that is the point of content-addressing, and the fix is to reseed
// and repin, never to relax the assertion.
func TestNewRouter_EachIconRouteServesFromItsOwnSubdirectoryOfTheCacheRoot(t *testing.T) {
	const (
		// A key each embedded map really carries — the maps are what decide 404
		// before any directory is consulted.
		gemName = "Absolution"
		itemID  = "Metadata/Items/Currency/CurrencyRerollRare"
	)
	// The whole metadata id is ONE route segment, so its slashes are escaped —
	// the same shape exchange.IconPath builds for clients.
	itemEscapedURL := "/api/icon/currency-exchange/" + url.PathEscape(itemID)
	gemBytes := []byte("\x89PNG\r\n\x1a\nseeded-into-the-gems-subdir")
	itemBytes := []byte("\x89PNG\r\n\x1a\nseeded-into-the-currency-exchange-subdir")

	root := t.TempDir()
	gemDir := filepath.Join(root, "gems")
	itemDir := filepath.Join(root, "currency-exchange")
	// sha256("https://www.poewiki.net/images/c/c6/Absolution_inventory_icon.png")[:8]
	writeIconFile(t, filepath.Join(gemDir, "Absolution-e2b9dfdb1dd1d6a0.png"), gemBytes)
	// sha256("https://www.poewiki.net/images/9/9c/Chaos_Orb_inventory_icon.png")[:8]
	writeIconFile(t, filepath.Join(itemDir, "Metadata_Items_Currency_CurrencyRerollRare-41db757a2f323113.png"), itemBytes)

	router := NewRouter(handlers.NopPinger{}, nil, RouterConfig{IconSets: BuildIconSets(root)})

	gemW := httptest.NewRecorder()
	router.ServeHTTP(gemW, httptest.NewRequest(http.MethodGet, "/api/icon/gems/"+gemName, nil))
	if gemW.Code != http.StatusOK {
		t.Fatalf("GET /api/icon/gems/%s status = %d, want %d — the gem route did not find its file under %q (body: %s)",
			gemName, gemW.Code, http.StatusOK, gemDir, gemW.Body.String())
	}
	if !bytes.Equal(gemW.Body.Bytes(), gemBytes) {
		t.Errorf("gem route served %q, want the bytes seeded into %q",
			gemW.Body.Bytes(), gemDir)
	}

	itemW := httptest.NewRecorder()
	router.ServeHTTP(itemW, httptest.NewRequest(http.MethodGet, itemEscapedURL, nil))
	if itemW.Code != http.StatusOK {
		t.Fatalf("GET %s status = %d, want %d — the item route did not find its file under %q (body: %s)",
			itemEscapedURL, itemW.Code, http.StatusOK, itemDir, itemW.Body.String())
	}
	if !bytes.Equal(itemW.Body.Bytes(), itemBytes) {
		t.Errorf("currency-exchange route served %q, want the bytes seeded into %q — a match against the gem bytes means both sets resolved to one directory",
			itemW.Body.Bytes(), itemDir)
	}
}

// writeIconFile seeds one cache file, creating its directory. The directory is
// created here rather than relying on NewRouter so the file is in place before
// the first request, which is what keeps the test off the network.
func writeIconFile(t *testing.T, path string, body []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("seed icon dir %q: %v", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, body, 0o644); err != nil {
		t.Fatalf("seed icon file %q: %v", path, err)
	}
}

func TestNewRouter_DeviceMeRouteIsRegisteredWithoutADeviceRepo(t *testing.T) {
	// A server started without device identity leaves DeviceRepo nil, so the
	// device middleware is never installed. The route is registered anyway and
	// answers with the stable channel and only temple, even without a device
	// repository. Beta-only features stay hidden.
	router := NewRouter(handlers.NopPinger{}, nil, RouterConfig{})

	req := httptest.NewRequest(http.MethodGet, "/api/device/me", nil)
	req.Header.Set("X-Device-ID", "aabbccddeeff00112233445566778899aabbccddeeff00112233445566778899")
	w := httptest.NewRecorder()

	router.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("GET /api/device/me status = %d, want %d (body: %s)",
			w.Code, http.StatusOK, w.Body.String())
	}
	var body struct {
		Role     string   `json:"role"`
		Channel  string   `json:"channel"`
		Features []string `json:"features"`
	}
	if err := json.NewDecoder(w.Body).Decode(&body); err != nil {
		t.Fatalf("failed to decode response body: %v", err)
	}
	if body.Role != "" {
		t.Errorf("role = %q, want empty", body.Role)
	}
	if body.Channel != "stable" {
		t.Errorf("channel = %q, want %q", body.Channel, "stable")
	}
	if !reflect.DeepEqual(body.Features, []string{"temple"}) {
		t.Errorf("features = %#v, want %#v", body.Features, []string{"temple"})
	}
}

func TestBossLootMutationCORS(t *testing.T) {
	router := NewRouter(handlers.NopPinger{}, nil, RouterConfig{AllowedOrigins: []string{"https://loot.example"}})
	for _, tc := range []struct{ method, path string }{{"PATCH", "/api/boss-loot/runs/1"}, {"POST", "/api/boss-loot/runs/1/delete"}} {
		req := httptest.NewRequest("OPTIONS", tc.path, nil)
		req.Header.Set("Origin", "https://loot.example")
		req.Header.Set("Access-Control-Request-Method", tc.method)
		req.Header.Set("Access-Control-Request-Headers", "Content-Type,X-Device-ID")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		if w.Code != 200 || w.Header().Get("Access-Control-Allow-Origin") != "https://loot.example" || !strings.Contains(w.Header().Get("Access-Control-Allow-Methods"), tc.method) {
			t.Fatalf("%s preflight %d %v", tc.method, w.Code, w.Header())
		}
	}
}

func TestBossLootRoutesReturnIdentityError(t *testing.T) {
	router := NewRouter(handlers.NopPinger{}, nil, RouterConfig{BossLoot: handlers.NewBossLoot(nil, league.Scope{}, nil)})
	for _, tc := range []struct{ method, path string }{
		{"POST", "/api/boss-loot/runs"}, {"GET", "/api/boss-loot/runs"}, {"PATCH", "/api/boss-loot/runs/1"}, {"POST", "/api/boss-loot/runs/1/delete"}, {"GET", "/api/boss-loot/stats"},
	} {
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest(tc.method, tc.path, strings.NewReader(`{}`)))
		if w.Code != 401 || !strings.Contains(w.Body.String(), `"error":"device identification required"`) {
			t.Fatalf("%s %s: %d %s", tc.method, tc.path, w.Code, w.Body.String())
		}
	}
}

func TestNewRouter_BossLootRoutesAreAbsentWithoutAHandler(t *testing.T) {
	router := NewRouter(handlers.NopPinger{}, nil, RouterConfig{})
	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/boss-loot/stats", nil))
	assertAPINotFound(t, w)
}

func TestNewRouter_MercTemplateRoutesAreAbsentWithoutTheirLimiter(t *testing.T) {
	router := NewRouter(handlers.NopPinger{}, nil, RouterConfig{
		MercTemplateRepo: mercenary.NewRepository(nil),
		MercCorpus:       handlers.NewMercCorpusCache(handlers.DefaultMercCorpusTTL),
	})
	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/desktop/merc-templates", nil))
	assertAPINotFound(t, w)
}

func TestRouter_CurrencyExchangePlaysAnswersAPagedRequest(t *testing.T) {
	// The route serves the ADR-030 paged contract: a request with pageSize gets
	// the paged body (total, afterRules, itemUniverse), cold without a pool.
	router := NewRouter(handlers.NopPinger{}, nil, RouterConfig{})

	req := httptest.NewRequest(http.MethodGet, "/api/currency-exchange/plays?mode=all&horizon=recent&pageSize=50&sort=expected", nil)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d (body: %s)", w.Code, http.StatusOK, w.Body.String())
	}
	var body map[string]json.RawMessage
	if err := json.NewDecoder(w.Body).Decode(&body); err != nil {
		t.Fatalf("decode body: %v", err)
	}
	for _, key := range []string{"total", "afterRules", "afterGates", "matched", "showConvert", "itemUniverse"} {
		if _, ok := body[key]; !ok {
			t.Errorf("paged body has no %q key", key)
		}
	}
	if string(body["warm"]) != "false" {
		t.Errorf("warm = %s, want false without a pool", body["warm"])
	}
}

func TestRouter_CurrencyExchangePlaysRejectsABadPageSize(t *testing.T) {
	router := NewRouter(handlers.NopPinger{}, nil, RouterConfig{})

	req := httptest.NewRequest(http.MethodGet, "/api/currency-exchange/plays?pageSize=30", nil)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d (body: %s)", w.Code, http.StatusBadRequest, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "pageSize") {
		t.Errorf("body %s does not name pageSize", w.Body.String())
	}
}

func TestRouter_FontAnalysisCarriesTheLensCraftFromTheConfiguredTradeCache(t *testing.T) {
	scope := league.Historical("Mirage")
	labCache := lab.NewCache(scope)
	labCache.For(scope).SetFont(lab.FontAnalysis{
		Safe: []lab.FontResult{{Time: time.Now(), Color: "BLUE", Variant: "20/20", Profit: fontFixtureFloat(5, lab.FontResult{}.Profit)}},
	})
	tradeCache := trade.NewTradeCache(10, scope)
	for gem, prices := range map[string][]float64{
		trade.FixedTargetLens60Outcome: {400, 412, 450},
		trade.FixedTargetLens60Feeder:  {90, 95, 99},
	} {
		listings := make([]trade.TradeListingDetail, len(prices))
		for i, p := range prices {
			listings[i] = trade.TradeListingDetail{Price: p, Currency: "chaos"}
		}
		r := trade.BuildResult(gem, trade.FixedTargetVariantFont, scope.ID(), trade.SearchResponse{}, listings, trade.SellerCounts{}, 0)
		tradeCache.For(scope).Set(trade.CacheKey(gem, trade.FixedTargetVariantFont), r)
	}
	router := NewRouter(handlers.NopPinger{}, nil, RouterConfig{
		League:     scope,
		LabRepo:    lab.NewRepository(nil),
		LabCache:   labCache,
		TradeCache: tradeCache,
	})

	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/analysis/font?variant=20/20", nil))

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", w.Code, w.Body.String())
	}
	var body struct {
		Safe []struct {
			Color string `json:"color"`
		} `json:"safe"`
		Lens struct {
			EV *float64 `json:"ev"`
		} `json:"lens"`
	}
	if err := json.NewDecoder(w.Body).Decode(&body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(body.Safe) != 1 || body.Safe[0].Color != "BLUE" {
		t.Errorf("safe = %+v, want the one stored BLUE row", body.Safe)
	}
	if body.Lens.EV == nil || *body.Lens.EV != 317 {
		t.Errorf("lens.ev = %v, want 317", body.Lens.EV)
	}
}
