package api

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"orbe/internal/auth"
	"orbe/internal/db"
	"orbe/internal/dbtest"
)

// setup builds an API handler over a fresh isolated database plus a valid
// session cookie for a seeded test user. The album is shared, so any session is
// enough to read/write.
func setup(t *testing.T) (http.Handler, *sql.DB, *http.Cookie) {
	t.Helper()
	database := dbtest.Open(t)
	h := New(Config{DB: database, Auth: auth.New(database, false)})
	return h, database, login(t, database)
}

func login(t *testing.T, database *sql.DB) *http.Cookie {
	t.Helper()
	u, _, err := db.EnsureUser(database, "tester", "Tester", true)
	if err != nil {
		t.Fatalf("seed user: %v", err)
	}
	const token = "test-session-token"
	if err := db.CreateSession(database, token, u.ID, time.Now().Add(time.Hour)); err != nil {
		t.Fatalf("create session: %v", err)
	}
	return &http.Cookie{Name: auth.CookieName, Value: token}
}

func req(method, target, body string, c *http.Cookie) *http.Request {
	var r *http.Request
	if body == "" {
		r = httptest.NewRequest(method, target, nil)
	} else {
		r = httptest.NewRequest(method, target, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
	}
	if c != nil {
		r.AddCookie(c)
	}
	return r
}

func seedPhoto(t *testing.T, database *sql.DB, p *db.Photo) *db.Photo {
	t.Helper()
	id, err := db.InsertPhoto(database, p)
	if err != nil {
		t.Fatalf("insert photo: %v", err)
	}
	p.ID = id
	return p
}

// --- auth gate ---

func TestUnauthenticatedRejected(t *testing.T) {
	h, _, _ := setup(t)
	for _, target := range []string{"/trips", "/photos", "/api/auth/me"} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req("GET", target, "", nil))
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("GET %s without session = %d, want 401", target, rec.Code)
		}
	}
}

func TestAuthFlowSetupThenLogin(t *testing.T) {
	database := dbtest.Open(t)
	h := New(Config{DB: database, Auth: auth.New(database, false)})

	// A seeded account with no password yet (first run).
	if _, _, err := db.EnsureUser(database, "owner", "Album Owner", true); err != nil {
		t.Fatalf("seed: %v", err)
	}

	// status: not authenticated, account needs setup.
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req("GET", "/api/auth/status", "", nil))
	var st struct {
		Authenticated bool `json:"authenticated"`
		Users         []struct {
			Username   string `json:"username"`
			NeedsSetup bool   `json:"needs_setup"`
		} `json:"users"`
	}
	json.NewDecoder(rec.Body).Decode(&st)
	if st.Authenticated {
		t.Error("should not be authenticated yet")
	}
	if len(st.Users) != 1 || !st.Users[0].NeedsSetup {
		t.Fatalf("expected one user needing setup, got %+v", st.Users)
	}

	// setup creates the password and logs in (sets a cookie).
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req("POST", "/api/auth/setup", `{"username":"owner","password":"correcthorse"}`, nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("setup = %d, want 200; body: %s", rec.Code, rec.Body.String())
	}
	cookies := rec.Result().Cookies()
	var session *http.Cookie
	for _, c := range cookies {
		if c.Name == auth.CookieName {
			session = c
		}
	}
	if session == nil || session.Value == "" {
		t.Fatal("setup did not set a session cookie")
	}

	// me works with the cookie.
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req("GET", "/api/auth/me", "", session))
	if rec.Code != http.StatusOK {
		t.Fatalf("me = %d, want 200", rec.Code)
	}

	// setup again must fail (already set up).
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req("POST", "/api/auth/setup", `{"username":"owner","password":"another12"}`, nil))
	if rec.Code != http.StatusConflict {
		t.Errorf("second setup = %d, want 409", rec.Code)
	}

	// login with the right password.
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req("POST", "/api/auth/login", `{"username":"owner","password":"correcthorse"}`, nil))
	if rec.Code != http.StatusOK {
		t.Errorf("login = %d, want 200", rec.Code)
	}
	// wrong password.
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req("POST", "/api/auth/login", `{"username":"owner","password":"wrong"}`, nil))
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("bad login = %d, want 401", rec.Code)
	}
}

// --- GET /trips ---

func TestListTripsEmpty(t *testing.T) {
	h, _, c := setup(t)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req("GET", "/trips", "", c))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	var trips []any
	if err := json.NewDecoder(rec.Body).Decode(&trips); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(trips) != 0 {
		t.Errorf("expected empty slice, got %d items", len(trips))
	}
}

// --- GET /photos ---

func TestListPhotosEmpty(t *testing.T) {
	h, _, c := setup(t)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req("GET", "/photos", "", c))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	var photos []any
	json.NewDecoder(rec.Body).Decode(&photos)
	if len(photos) != 0 {
		t.Errorf("expected empty slice, got %d", len(photos))
	}
}

func TestListPhotosCountryFilter(t *testing.T) {
	h, database, c := setup(t)
	iso := "ES"
	seedPhoto(t, database, &db.Photo{SourceID: "abc123", Filename: "photo.jpg", CountryISO: &iso})

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req("GET", "/photos?country=ES", "", c))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	var photos []map[string]any
	json.NewDecoder(rec.Body).Decode(&photos)
	if len(photos) != 1 {
		t.Errorf("got %d photos for country=ES, want 1", len(photos))
	}
}

func TestListPhotosInvalidTripID(t *testing.T) {
	h, _, c := setup(t)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req("GET", "/photos?trip_id=notanumber", "", c))
	if rec.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want 400", rec.Code)
	}
}

func TestListPhotosInvalidBBox(t *testing.T) {
	h, _, c := setup(t)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req("GET", "/photos?bbox=1,2,3", "", c))
	if rec.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want 400", rec.Code)
	}
}

// --- PATCH /photos/{id} ---

func TestPatchPhotoCaption(t *testing.T) {
	h, database, c := setup(t)
	iso := "ES"
	p := seedPhoto(t, database, &db.Photo{SourceID: "abc123", Filename: "photo.jpg", CountryISO: &iso})

	body := `{"caption":"Atardecer en Madrid"}`
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req("PATCH", "/photos/"+strconv.FormatInt(p.ID, 10), body, c))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body: %s", rec.Code, rec.Body.String())
	}
	var photo map[string]any
	json.NewDecoder(rec.Body).Decode(&photo)
	if photo["caption"] != "Atardecer en Madrid" {
		t.Errorf("caption = %v, want %q", photo["caption"], "Atardecer en Madrid")
	}
}

// TestPatchPhotoCoordsRegeocode covers the documented core flow: a GPS-less
// photo (no country/place) gets coordinates via PATCH and must be geocoded so it
// shows up under country filters with a place label, instead of staying NULL.
func TestPatchPhotoCoordsRegeocode(t *testing.T) {
	h, database, c := setup(t)
	p := seedPhoto(t, database, &db.Photo{SourceID: "nogps001", Filename: "wa.jpg"})

	body := `{"lat":40.4153,"lng":-3.6844}`
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req("PATCH", "/photos/"+strconv.FormatInt(p.ID, 10), body, c))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body: %s", rec.Code, rec.Body.String())
	}

	var photo map[string]any
	json.NewDecoder(rec.Body).Decode(&photo)
	if photo["country_iso"] != "ES" {
		t.Errorf("country_iso = %v, want ES (must be geocoded on coord change)", photo["country_iso"])
	}
	if photo["place"] != "España" {
		t.Errorf("place = %v, want España (offline baseline)", photo["place"])
	}

	rec2 := httptest.NewRecorder()
	h.ServeHTTP(rec2, req("GET", "/photos?country=ES", "", c))
	var photos []map[string]any
	json.NewDecoder(rec2.Body).Decode(&photos)
	if len(photos) != 1 {
		t.Errorf("country=ES returned %d photos, want 1 (placed photo must be categorized)", len(photos))
	}
}

// TestPatchPhotoCoordsNoDowngrade guards against wiping a fine-grained place: a
// small coordinate nudge within the same country must keep the existing place.
func TestPatchPhotoCoordsNoDowngrade(t *testing.T) {
	h, database, c := setup(t)
	lat, lng := 40.4153, -3.6844
	iso, place := "ES", "El Retiro, Madrid"
	p := seedPhoto(t, database, &db.Photo{
		SourceID: "fine0001", Filename: "retiro.jpg",
		Lat: &lat, Lng: &lng, CountryISO: &iso, Place: &place,
	})

	body := `{"lat":40.4155,"lng":-3.6840}` // nudged ~25m, still in Madrid
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req("PATCH", "/photos/"+strconv.FormatInt(p.ID, 10), body, c))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body: %s", rec.Code, rec.Body.String())
	}

	var photo map[string]any
	json.NewDecoder(rec.Body).Decode(&photo)
	if photo["place"] != "El Retiro, Madrid" {
		t.Errorf("place = %v, want %q (must not downgrade to country)", photo["place"], "El Retiro, Madrid")
	}
}

func TestPatchPhotoNotFound(t *testing.T) {
	h, _, c := setup(t)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req("PATCH", "/photos/9999", `{}`, c))
	if rec.Code != http.StatusNotFound {
		t.Errorf("status = %d, want 404", rec.Code)
	}
}

func TestPatchPhotoInvalidID(t *testing.T) {
	h, _, c := setup(t)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req("PATCH", "/photos/abc", `{}`, c))
	if rec.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want 400", rec.Code)
	}
}

// TestCORSCredentialed verifies the credentialed-CORS policy: a localhost dev
// origin is reflected with Allow-Credentials, and we never emit "*".
func TestCORSCredentialed(t *testing.T) {
	h, _, c := setup(t)
	r := req("GET", "/trips", "", c)
	r.Header.Set("Origin", "http://localhost:5173")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, r)

	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "http://localhost:5173" {
		t.Errorf("Allow-Origin = %q, want the reflected localhost origin", got)
	}
	if got := rec.Header().Get("Access-Control-Allow-Credentials"); got != "true" {
		t.Errorf("Allow-Credentials = %q, want true", got)
	}
}
