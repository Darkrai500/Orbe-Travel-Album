package geo

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// DefaultNominatimEndpoint is the public OpenStreetMap reverse-geocoding
// endpoint. The public instance enforces a max of 1 request/second and
// requires an identifying User-Agent; for heavy use, self-host Nominatim and
// override the endpoint.
const DefaultNominatimEndpoint = "https://nominatim.openstreetmap.org/reverse"

// OnlineGeocoder resolves a fine-grained, human-readable place label
// (e.g. "La Alhambra, Granada") for a coordinate using a Nominatim-compatible
// reverse-geocoding service. It is safe for concurrent use.
//
// Online lookups are best-effort: callers fall back to the offline
// country-level place when Place returns an error or an empty string. A small
// in-memory cache (keyed by rounded coordinates) and a request spacer keep the
// public Nominatim usage policy happy when re-geocoding clustered photos.
type OnlineGeocoder struct {
	endpoint  string
	userAgent string
	lang      string
	client    *http.Client
	minGap    time.Duration

	rlMu   sync.Mutex // serializes requests and enforces spacing/backoff
	nextAt time.Time  // earliest wall-clock time the next request may go out

	cacheMu sync.Mutex
	cache   map[string]string
}

// OnlineOptions configures an OnlineGeocoder. Zero-value fields take sensible
// defaults (public Nominatim, Spanish names, 1 req/s, 10s timeout).
type OnlineOptions struct {
	Endpoint  string        // reverse endpoint; default DefaultNominatimEndpoint
	UserAgent string        // identifies the app to Nominatim; default "orbe-photo-album/1.0"
	Lang      string        // Accept-Language for names; default "es"
	MinGap    time.Duration // minimum spacing between requests; default 1s
	Timeout   time.Duration // per-request timeout; default 10s
}

// NewOnlineGeocoder builds an OnlineGeocoder from opts, filling defaults.
func NewOnlineGeocoder(o OnlineOptions) *OnlineGeocoder {
	if o.Endpoint == "" {
		o.Endpoint = DefaultNominatimEndpoint
	}
	if o.UserAgent == "" {
		o.UserAgent = "orbe-photo-album/1.0"
	}
	if o.Lang == "" {
		o.Lang = "es"
	}
	if o.MinGap == 0 {
		o.MinGap = time.Second
	}
	if o.Timeout == 0 {
		o.Timeout = 10 * time.Second
	}
	return &OnlineGeocoder{
		endpoint:  o.Endpoint,
		userAgent: o.UserAgent,
		lang:      o.Lang,
		client:    &http.Client{Timeout: o.Timeout},
		minGap:    o.MinGap,
		cache:     make(map[string]string),
	}
}

// Place returns a fine-grained place label for the coordinate, or "" when the
// service has no result (e.g. open ocean). Results are cached by coordinate
// (~11m granularity) so re-geocoding clustered photos hits the network once.
func (g *OnlineGeocoder) Place(ctx context.Context, lat, lng float64) (string, error) {
	key := coordKey(lat, lng)

	g.cacheMu.Lock()
	if v, ok := g.cache[key]; ok {
		g.cacheMu.Unlock()
		return v, nil
	}
	g.cacheMu.Unlock()

	place, err := g.fetch(ctx, lat, lng)
	if err != nil {
		return "", err
	}

	g.cacheMu.Lock()
	g.cache[key] = place
	g.cacheMu.Unlock()
	return place, nil
}

func (g *OnlineGeocoder) fetch(ctx context.Context, lat, lng float64) (string, error) {
	g.throttle()

	u, err := url.Parse(g.endpoint)
	if err != nil {
		return "", fmt.Errorf("geocode online: parse endpoint: %w", err)
	}
	q := u.Query()
	q.Set("lat", strconv.FormatFloat(lat, 'f', 6, 64))
	q.Set("lon", strconv.FormatFloat(lng, 'f', 6, 64))
	q.Set("format", "jsonv2")
	q.Set("zoom", "16") // neighbourhood / POI level
	q.Set("addressdetails", "1")
	q.Set("accept-language", g.lang)
	u.RawQuery = q.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return "", fmt.Errorf("geocode online: build request: %w", err)
	}
	// Nominatim's usage policy mandates an identifying User-Agent.
	req.Header.Set("User-Agent", g.userAgent)
	req.Header.Set("Accept-Language", g.lang)

	resp, err := g.client.Do(req)
	if err != nil {
		return "", fmt.Errorf("geocode online: request: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusServiceUnavailable {
		// Server is throttling us — back off (honoring Retry-After) before the
		// next request so we don't keep hammering at 1/s and earn a ban.
		g.penalize(retryAfter(resp, 5*time.Second))
		return "", fmt.Errorf("geocode online: status %d (backing off)", resp.StatusCode)
	}
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("geocode online: status %d", resp.StatusCode)
	}

	var body struct {
		Name    string `json:"name"`
		Error   string `json:"error"`
		Address struct {
			Tourism          string `json:"tourism"`
			Attraction       string `json:"attraction"`
			Neighbourhood    string `json:"neighbourhood"`
			Suburb           string `json:"suburb"`
			Quarter          string `json:"quarter"`
			CityDistrict     string `json:"city_district"`
			Hamlet           string `json:"hamlet"`
			IsolatedDwelling string `json:"isolated_dwelling"`
			Farm             string `json:"farm"`
			Village          string `json:"village"`
			Town             string `json:"town"`
			City             string `json:"city"`
			Municipality     string `json:"municipality"`
			Island           string `json:"island"`
			Road             string `json:"road"`
			County           string `json:"county"`
			State            string `json:"state"`
			Region           string `json:"region"`
			Country          string `json:"country"`
		} `json:"address"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return "", fmt.Errorf("geocode online: decode: %w", err)
	}
	if body.Error != "" {
		// No result (e.g. ocean) — not a failure; caller keeps the fallback.
		return "", nil
	}

	a := body.Address
	// Settlement-level locality, most specific first. Includes rural settlement
	// types (isolated_dwelling/farm) and islands so sparsely-populated coordinates
	// still resolve to something more useful than the bare country name.
	city := firstNonEmpty(a.City, a.Town, a.Village, a.Municipality, a.Hamlet,
		a.IsolatedDwelling, a.Farm, a.Island)
	spec := firstNonEmpty(a.Tourism, a.Attraction, a.Neighbourhood, a.Suburb, a.Quarter, a.CityDistrict)
	// Fallback ladder: never drop a populated land response to "" just because it
	// lacks a city — a named road, county, state, or region is still more specific
	// than the offline country name. We deliberately stop before country: a
	// country-only response is no improvement on the offline fallback, and
	// returning it would let a degraded Nominatim reply downgrade an existing
	// fine-grained place (see RegeocodePlaces' no-downgrade rule).
	switch {
	case spec != "" && city != "" && !strings.EqualFold(spec, city):
		return spec + ", " + city, nil
	case city != "":
		return city, nil
	case body.Name != "":
		return body.Name, nil
	case a.Road != "":
		return a.Road, nil
	case a.County != "":
		return a.County, nil
	case a.State != "":
		return a.State, nil
	case a.Region != "":
		return a.Region, nil
	default:
		return "", nil
	}
}

// throttle blocks until the next request is allowed (minGap spacing plus any
// active backoff), enforcing the Nominatim rate limit across concurrent
// callers. Holding rlMu across the sleep is intentional: it serializes callers
// so requests are genuinely spaced, not merely each delayed minGap from its own
// previous call.
func (g *OnlineGeocoder) throttle() {
	g.rlMu.Lock()
	defer g.rlMu.Unlock()
	if wait := time.Until(g.nextAt); wait > 0 {
		time.Sleep(wait)
	}
	g.nextAt = time.Now().Add(g.minGap)
}

// penalize pushes the next-allowed request time out by at least d, so callers
// back off after the server signals throttling (HTTP 429/503).
func (g *OnlineGeocoder) penalize(d time.Duration) {
	if d <= 0 {
		return
	}
	g.rlMu.Lock()
	defer g.rlMu.Unlock()
	if t := time.Now().Add(d); t.After(g.nextAt) {
		g.nextAt = t
	}
}

// retryAfter returns the backoff a 429/503 response asks for: the Retry-After
// header as delta-seconds when present and valid, otherwise def. (HTTP-date
// form is uncommon here and falls back to def.)
func retryAfter(resp *http.Response, def time.Duration) time.Duration {
	if v := resp.Header.Get("Retry-After"); v != "" {
		if secs, err := strconv.Atoi(strings.TrimSpace(v)); err == nil && secs > 0 {
			return time.Duration(secs) * time.Second
		}
	}
	return def
}

func firstNonEmpty(vs ...string) string {
	for _, v := range vs {
		if v != "" {
			return v
		}
	}
	return ""
}

// coordKey rounds to ~11m so near-identical coordinates share a cache entry.
func coordKey(lat, lng float64) string {
	return fmt.Sprintf("%.4f,%.4f", lat, lng)
}
