package geo

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"
)

// fastGeocoder builds an OnlineGeocoder pointed at a test server with a
// negligible rate-limit gap so tests don't sleep.
func fastGeocoder(endpoint string) *OnlineGeocoder {
	return NewOnlineGeocoder(OnlineOptions{
		Endpoint: endpoint,
		MinGap:   time.Millisecond,
		Timeout:  2 * time.Second,
	})
}

func TestOnlinePlaceFormatting(t *testing.T) {
	cases := []struct {
		name string
		body string
		want string
	}{
		{
			name: "poi and city",
			body: `{"name":"Alhambra","address":{"tourism":"La Alhambra","city":"Granada","country":"España"}}`,
			want: "La Alhambra, Granada",
		},
		{
			name: "neighbourhood and city",
			body: `{"name":"Triana","address":{"neighbourhood":"Triana","city":"Sevilla"}}`,
			want: "Triana, Sevilla",
		},
		{
			name: "city only",
			body: `{"name":"Granada","address":{"city":"Granada","country":"España"}}`,
			want: "Granada",
		},
		{
			name: "town fallback",
			body: `{"address":{"town":"Ronda"}}`,
			want: "Ronda",
		},
		{
			name: "spec equals city collapses case-insensitively",
			body: `{"address":{"suburb":"madrid","city":"Madrid"}}`,
			want: "Madrid",
		},
		{
			name: "name fallback when no city",
			body: `{"name":"Picos de Europa","address":{"state":"Asturias"}}`,
			want: "Picos de Europa",
		},
		{
			name: "county fallback",
			body: `{"address":{"county":"Granada"}}`,
			want: "Granada",
		},
		{
			name: "state fallback",
			body: `{"address":{"state":"Asturias"}}`,
			want: "Asturias",
		},
		{
			name: "island as locality",
			body: `{"address":{"island":"Formentera","state":"Illes Balears"}}`,
			want: "Formentera",
		},
		{
			name: "rural isolated dwelling as locality",
			body: `{"address":{"isolated_dwelling":"El Cortijo","county":"Granada"}}`,
			want: "El Cortijo",
		},
		{
			name: "road fallback when no locality or name",
			body: `{"address":{"road":"Calle Garganta de Alardos","county":"Cáceres","state":"Extremadura"}}`,
			want: "Calle Garganta de Alardos",
		},
		{
			name: "country-only response yields empty (no downgrade)",
			body: `{"address":{"country":"España","country_code":"es"}}`,
			want: "",
		},
		{
			name: "ocean error yields empty",
			body: `{"error":"Unable to geocode"}`,
			want: "",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()

			g := fastGeocoder(srv.URL)
			got, err := g.Place(context.Background(), 37.17, -3.58)
			if err != nil {
				t.Fatalf("Place: %v", err)
			}
			if got != tc.want {
				t.Errorf("Place = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestOnlineRequestShapeAndCache(t *testing.T) {
	var (
		mu          sync.Mutex
		calls       int
		lastUA      string
		lastZoom    string
		lastLat     string
		lastLon     string
		lastLang    string
		lastLangHdr string
		lastFormat  string
		lastAddr    string
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		calls++
		q := r.URL.Query()
		lastUA = r.Header.Get("User-Agent")
		lastZoom = q.Get("zoom")
		lastLat = q.Get("lat")
		lastLon = q.Get("lon")
		lastLang = q.Get("accept-language")
		lastLangHdr = r.Header.Get("Accept-Language")
		lastFormat = q.Get("format")
		lastAddr = q.Get("addressdetails")
		mu.Unlock()
		_, _ = w.Write([]byte(`{"address":{"city":"Granada"}}`))
	}))
	defer srv.Close()

	g := NewOnlineGeocoder(OnlineOptions{
		Endpoint:  srv.URL,
		UserAgent: "orbe-test/9.9",
		MinGap:    time.Millisecond,
		Timeout:   2 * time.Second,
	})

	for i := 0; i < 3; i++ {
		if _, err := g.Place(context.Background(), 37.176100, -3.588100); err != nil {
			t.Fatalf("Place #%d: %v", i, err)
		}
	}

	mu.Lock()
	defer mu.Unlock()
	if calls != 1 {
		t.Errorf("server hit %d times, want 1 (results must be cached by coordinate)", calls)
	}
	if lastUA != "orbe-test/9.9" {
		t.Errorf("User-Agent = %q, want orbe-test/9.9", lastUA)
	}
	if lastZoom != "16" {
		t.Errorf("zoom = %q, want 16", lastZoom)
	}
	if lastLat != "37.176100" || lastLon != "-3.588100" {
		t.Errorf("lat/lon = %q/%q, want 37.176100/-3.588100", lastLat, lastLon)
	}
	if lastFormat != "jsonv2" {
		t.Errorf("format = %q, want jsonv2", lastFormat)
	}
	if lastAddr != "1" {
		t.Errorf("addressdetails = %q, want 1", lastAddr)
	}
	if lastLang != "es" || lastLangHdr != "es" {
		t.Errorf("accept-language query/header = %q/%q, want es/es (localized names)", lastLang, lastLangHdr)
	}
}

func TestOnlineNon200IsError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "slow down", http.StatusTooManyRequests)
	}))
	defer srv.Close()

	g := fastGeocoder(srv.URL)
	if _, err := g.Place(context.Background(), 1, 1); err == nil {
		t.Error("expected an error on HTTP 429, got nil")
	}
}

func TestOnlineContextCancelled(t *testing.T) {
	// Handler blocks until the client's request context is cancelled, so the
	// best-effort fallback path (caller keeps the offline place) is exercised.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
	}))
	defer srv.Close()

	g := fastGeocoder(srv.URL)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	if _, err := g.Place(ctx, 1, 2); err == nil {
		t.Error("expected an error when the context is cancelled, got nil")
	}
}

func TestOnlineThrottleSpacing(t *testing.T) {
	var (
		mu    sync.Mutex
		times []time.Time
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		times = append(times, time.Now())
		mu.Unlock()
		_, _ = w.Write([]byte(`{"address":{"city":"X"}}`))
	}))
	defer srv.Close()

	gap := 40 * time.Millisecond
	g := NewOnlineGeocoder(OnlineOptions{Endpoint: srv.URL, MinGap: gap, Timeout: 2 * time.Second})
	// Distinct coordinates → distinct cache keys → both reach the server.
	if _, err := g.Place(context.Background(), 1, 1); err != nil {
		t.Fatalf("Place 1: %v", err)
	}
	if _, err := g.Place(context.Background(), 2, 2); err != nil {
		t.Fatalf("Place 2: %v", err)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(times) != 2 {
		t.Fatalf("server hit %d times, want 2", len(times))
	}
	if d := times[1].Sub(times[0]); d < gap {
		t.Errorf("requests spaced %v apart, want >= minGap %v", d, gap)
	}
}

func TestOnline429ArmsBackoff(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "2")
		http.Error(w, "slow down", http.StatusTooManyRequests)
	}))
	defer srv.Close()

	g := fastGeocoder(srv.URL) // minGap 1ms
	if _, err := g.Place(context.Background(), 1, 1); err == nil {
		t.Fatal("expected a 429 error")
	}
	// The 429 with Retry-After: 2 must push the next-allowed time ~2s out,
	// far beyond the 1ms minGap — without sleeping in the test.
	if wait := time.Until(g.nextAt); wait < 1500*time.Millisecond {
		t.Errorf("429 did not arm backoff: next request allowed in %v, want ~2s", wait)
	}
}

func TestOnlinePenalizeDelaysNextRequest(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"address":{"city":"X"}}`))
	}))
	defer srv.Close()

	g := NewOnlineGeocoder(OnlineOptions{Endpoint: srv.URL, MinGap: time.Millisecond, Timeout: 2 * time.Second})
	g.penalize(60 * time.Millisecond)
	start := time.Now()
	if _, err := g.Place(context.Background(), 1, 1); err != nil {
		t.Fatalf("Place: %v", err)
	}
	if d := time.Since(start); d < 50*time.Millisecond {
		t.Errorf("request went out after %v, want >= ~60ms (penalty not honored)", d)
	}
}

func TestRetryAfterParsing(t *testing.T) {
	def := 5 * time.Second
	cases := []struct {
		header string
		want   time.Duration
	}{
		{"3", 3 * time.Second},
		{" 7 ", 7 * time.Second},
		{"", def},
		{"abc", def},
		{"0", def},
		{"-1", def},
	}
	for _, tc := range cases {
		resp := &http.Response{Header: http.Header{}}
		if tc.header != "" {
			resp.Header.Set("Retry-After", tc.header)
		}
		if got := retryAfter(resp, def); got != tc.want {
			t.Errorf("retryAfter(%q) = %v, want %v", tc.header, got, tc.want)
		}
	}
}
