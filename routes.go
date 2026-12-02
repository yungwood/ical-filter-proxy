package main

import (
	"log/slog"
	"net/http"
	"net/netip"
)

func registerPublicRoutes(mux *http.ServeMux, config RuntimeConfig, metrics *prometheusMetrics, trustedProxyCIDRs []netip.Prefix) {
	for _, calendar := range config.Calendars {
		if calendar.CacheTTL > 0 && calendar.cache == nil {
			calendar.cache = &calendarCache{}
		}
		calendar.metrics = metrics
		httpPath := "/calendars/" + calendar.Name + "/feed"
		slog.Debug("configuring endpoint", "calendar", calendar.Name, "path", httpPath)

		mux.HandleFunc(httpPath, calendarFeedHandlerWithFetch(calendar, calendar.fetch, trustedProxyCIDRs))
	}
}

func registerInternalRoutes(mux *http.ServeMux, metrics *prometheusMetrics) {
	mux.HandleFunc("/liveness", func(_ http.ResponseWriter, _ *http.Request) {})
	mux.HandleFunc("/readiness", func(_ http.ResponseWriter, _ *http.Request) {})
	if metrics != nil {
		mux.Handle("/metrics", metrics.handler())
	}
}
