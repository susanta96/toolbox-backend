package handler

import (
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/cors"
	"github.com/go-chi/httprate"
	"github.com/susanta96/toolbox-backend/internal/middleware"
)

// NewRouter sets up all HTTP routes and middleware.
func NewRouter(pdfHandler *PDFHandler, currencyHandler *CurrencyHandler, pasteHandler *PasteHandler, railwayHandler *RailwayHandler, maxBodyBytes int64, rateLimitRPM int, rateLimitWindow time.Duration, trustProxyIPHeader bool) *chi.Mux {
	r := chi.NewRouter()

	// Global middleware
	r.Use(middleware.Recoverer)
	r.Use(middleware.Logger)
	r.Use(cors.Handler(cors.Options{
		AllowedOrigins:   []string{"*"},
		AllowedMethods:   []string{"GET", "HEAD", "POST", "OPTIONS"},
		AllowedHeaders:   []string{"Accept", "Content-Type", "Authorization"},
		ExposedHeaders:   []string{"Content-Disposition", "Content-Length", "X-PDF-Min-Bytes", "X-PDF-Clamped"},
		AllowCredentials: false,
		MaxAge:           300,
	}))
	r.Use(middleware.MaxBodySize(maxBodyBytes))

	// Rate limiting — per-IP sliding window
	r.Use(httprate.LimitByIP(rateLimitRPM, rateLimitWindow))

	// Routes
	r.Get("/hello", Hello)

	// API docs
	r.Get("/docs", ServeScalarDocs)
	r.Get("/openapi.yaml", ServeOpenAPISpec)

	// API v1
	r.Route("/api/v1", func(api chi.Router) {
		api.Route("/pdf", func(pdf chi.Router) {
			pdf.Post("/lock", pdfHandler.LockPDF)
			pdf.Post("/unlock", pdfHandler.UnlockPDF)
			pdf.Post("/compress", pdfHandler.CompressPDF)
			pdf.Post("/merge", pdfHandler.MergePDF)
			pdf.Post("/split", pdfHandler.SplitPDF)
			pdf.With(httprate.Limit(10, time.Hour, httprate.WithKeyFuncs(clientIPKey(trustProxyIPHeader)))).Get("/dummy", pdfHandler.DummyPDF)
			pdf.Head("/dummy", pdfHandler.DummyPDF)
			pdf.Get("/download/{id}", pdfHandler.Download)
			// Browsers / link-preview tools often probe with HEAD before GET.
			// http.ServeFile handles HEAD natively (headers only, no body).
			pdf.Head("/download/{id}", pdfHandler.Download)
		})

		api.Route("/currency", func(curr chi.Router) {
			curr.Get("/supported", currencyHandler.Supported)
			curr.Get("/convert", currencyHandler.Convert)
			curr.Get("/historical", currencyHandler.Historical)
		})

		api.Route("/paste", func(paste chi.Router) {
			// Strict per-route rate limit: 10 paste creations per IP per hour
			paste.With(httprate.LimitByIP(10, time.Hour)).Post("/", pasteHandler.Create)
			// Archive uploads are limited per client IP; behind a reverse proxy the
			// IP comes from X-Real-IP (only when trustProxyIPHeader is set).
			paste.With(httprate.Limit(5, time.Hour, httprate.WithKeyFuncs(clientIPKey(trustProxyIPHeader)))).Post("/archive", pasteHandler.CreateArchive)
			paste.Get("/{id}", pasteHandler.GetByID)
		})

		api.Route("/railway", func(railway chi.Router) {
			railway.With(httprate.LimitByIP(5, time.Minute)).Post("/pnr", railwayHandler.LookupPNR)
			railway.With(httprate.LimitByIP(10, time.Minute)).Get("/train/{trainNumber}", railwayHandler.LookupTrainInfo)
		})
	})

	setRouteProvider(func() []routeMeta {
		return collectRouteMeta(r)
	})

	return r
}

func collectRouteMeta(r chi.Routes) []routeMeta {
	if r == nil {
		return nil
	}

	routes := make([]routeMeta, 0)
	seen := make(map[string]struct{})

	_ = chi.Walk(r, func(method string, route string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		key := method + " " + route
		if _, exists := seen[key]; exists {
			return nil
		}
		seen[key] = struct{}{}
		routes = append(routes, routeMeta{Method: method, Path: route})
		return nil
	})

	return routes
}
