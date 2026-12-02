package main

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestCalendarFetchCache(t *testing.T) {
	var logs bytes.Buffer
	previousLogger := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(previousLogger) })

	calls := 0
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls++
		if calls == 1 {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		_, _ = w.Write([]byte("BEGIN:VCALENDAR\nVERSION:2.0\nEND:VCALENDAR\n"))
	}))
	defer upstream.Close()
	mux := http.NewServeMux()
	registerPublicRoutes(mux, RuntimeConfig{Calendars: []Calendar{{
		Name: "test", Public: true, FeedURL: upstream.URL, CacheTTL: 20 * time.Millisecond,
	}}}, nil, nil)
	request := func() int {
		rr := httptest.NewRecorder()
		mux.ServeHTTP(rr, testRequest(t, "/calendars/test/feed"))
		return rr.Code
	}
	if got := request(); got != http.StatusBadGateway {
		t.Fatal("first fetch should fail")
	}
	for i := 0; i < 2; i++ {
		if got := request(); got != http.StatusOK {
			t.Fatalf("status = %d, want 200", got)
		}
	}
	if calls != 2 {
		t.Fatalf("upstream calls = %d, want 2", calls)
	}
	if got := logs.String(); !strings.Contains(got, `msg="calendar feed read from cache" calendar=test`) {
		t.Fatalf("missing cache hit debug log: %s", got)
	}
	time.Sleep(25 * time.Millisecond)
	if got := request(); got != http.StatusOK || calls != 3 {
		t.Fatalf("expired fetch: status = %d, calls = %d", got, calls)
	}
}

func TestRegisterPublicRoutesCachesPerCalendar(t *testing.T) {
	calls := map[string]int{}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls[r.URL.Path]++
		_, _ = w.Write([]byte("BEGIN:VCALENDAR\nVERSION:2.0\nEND:VCALENDAR\n"))
	}))
	defer upstream.Close()
	mux := http.NewServeMux()
	metrics := newPrometheusMetrics(true)
	registerPublicRoutes(mux, RuntimeConfig{Calendars: []Calendar{
		{Name: "cached", Public: true, FeedURL: upstream.URL + "/cached", CacheTTL: time.Minute},
		{Name: "uncached", Public: true, FeedURL: upstream.URL + "/uncached"},
	}}, metrics, nil)
	for i := 0; i < 2; i++ {
		for _, name := range []string{"cached", "uncached"} {
			rr := httptest.NewRecorder()
			mux.ServeHTTP(rr, testRequest(t, "/calendars/"+name+"/feed"))
			if rr.Code != http.StatusOK {
				t.Fatalf("%s status = %d, want 200", name, rr.Code)
			}
		}
	}
	if calls["/cached"] != 1 || calls["/uncached"] != 2 {
		t.Fatalf("upstream calls = %v, want cached:1 uncached:2", calls)
	}
	got := scrapeMetrics(t, metrics)
	for _, want := range []string{
		`ical_filter_proxy_calendar_upstream_fetches_total{calendar="cached",result="success"} 1`,
		`ical_filter_proxy_calendar_upstream_fetches_total{calendar="uncached",result="success"} 2`,
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("metrics missing %q", want)
		}
	}
}

func TestRegisterPublicRoutesRegistersCalendarFeeds(t *testing.T) {
	mux := http.NewServeMux()
	registerPublicRoutes(mux, RuntimeConfig{
		Calendars: []Calendar{
			{
				Name:  "private",
				Token: "secret",
			},
		},
	}, nil, nil)

	req := testRequest(t, "/calendars/private/feed")
	rr := httptest.NewRecorder()

	mux.ServeHTTP(rr, req)

	if rr.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want %d", rr.Code, http.StatusUnauthorized)
	}
}

func TestRegisterInternalRoutesRegistersHealthEndpoints(t *testing.T) {
	tests := []struct {
		name string
		path string
	}{
		{
			name: "liveness",
			path: "/liveness",
		},
		{
			name: "readiness",
			path: "/readiness",
		},
	}

	mux := http.NewServeMux()
	registerInternalRoutes(mux, nil)

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := testRequest(t, tt.path)
			rr := httptest.NewRecorder()

			mux.ServeHTTP(rr, req)

			if rr.Code != http.StatusOK {
				t.Fatalf("status = %d, want %d", rr.Code, http.StatusOK)
			}
		})
	}
}

func TestPublicAndInternalRoutesCanUseSeparateMuxes(t *testing.T) {
	publicMux := http.NewServeMux()
	registerPublicRoutes(publicMux, RuntimeConfig{
		Calendars: []Calendar{
			{
				Name:  "private",
				Token: "secret",
			},
		},
	}, nil, nil)

	internalMux := http.NewServeMux()
	registerInternalRoutes(internalMux, nil)

	req := testRequest(t, "/liveness")
	rr := httptest.NewRecorder()
	publicMux.ServeHTTP(rr, req)

	if rr.Code != http.StatusNotFound {
		t.Fatalf("public mux status = %d, want %d", rr.Code, http.StatusNotFound)
	}

	req = testRequest(t, "/calendars/private/feed")
	rr = httptest.NewRecorder()
	internalMux.ServeHTTP(rr, req)

	if rr.Code != http.StatusNotFound {
		t.Fatalf("internal mux status = %d, want %d", rr.Code, http.StatusNotFound)
	}
}

func TestRegisterInternalRoutesMetricsDisabled(t *testing.T) {
	mux := http.NewServeMux()
	registerInternalRoutes(mux, nil)

	req := testRequest(t, "/metrics")
	rr := httptest.NewRecorder()

	mux.ServeHTTP(rr, req)

	if rr.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want %d", rr.Code, http.StatusNotFound)
	}
}

func TestRegisterInternalRoutesMetricsEnabled(t *testing.T) {
	mux := http.NewServeMux()
	registerInternalRoutes(mux, newPrometheusMetrics(false))

	req := testRequest(t, "/metrics")
	rr := httptest.NewRecorder()

	mux.ServeHTTP(rr, req)

	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rr.Code, http.StatusOK)
	}
}
