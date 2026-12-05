package handler

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/susanta96/toolbox-backend/internal/service"
	"github.com/susanta96/toolbox-backend/pkg/response"
)

const maxConcurrentDummyStreams = 4

func (h *PDFHandler) dummySemaphore() chan struct{} {
	h.dummySemOnce.Do(func() {
		if h.dummySem == nil {
			h.dummySem = make(chan struct{}, maxConcurrentDummyStreams)
		}
	})
	return h.dummySem
}

// DummyPDF handles GET/HEAD /api/v1/pdf/dummy.
// Streams a valid PDF 1.4 document of an exact byte size (up to 2 GiB) without
// writing to disk or Postgres.
func (h *PDFHandler) DummyPDF(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()

	pages := 1
	if rawPages := strings.TrimSpace(q.Get("pages")); rawPages != "" {
		v, err := strconv.Atoi(rawPages)
		if err != nil {
			response.Error(w, http.StatusBadRequest, "invalid pages parameter")
			return
		}
		pages = v
	}

	targetBytes, err := service.ParseDummyByteCount(q.Get("bytes"))
	if err != nil {
		response.Error(w, http.StatusBadRequest, err.Error())
		return
	}

	opts := service.DummyPDFOptions{
		Pages:       pages,
		PageSize:    q.Get("page_size"),
		Orientation: q.Get("orientation"),
		TargetBytes: targetBytes,
		Label:       q.Get("label"),
		Title:       q.Get("title"),
		Author:      q.Get("author"),
		Subject:     q.Get("subject"),
		Creator:     q.Get("creator"),
	}

	plan, err := service.PlanDummyPDF(opts)
	if err != nil {
		response.Error(w, http.StatusBadRequest, err.Error())
		return
	}

	downloadName := sanitizeDummyFilename(q.Get("filename"), plan.TotalBytes, plan.Pages)
	w.Header().Set("Content-Type", "application/pdf")
	w.Header().Set("Content-Disposition", formatContentDisposition(downloadName))
	w.Header().Set("Content-Length", strconv.FormatInt(plan.TotalBytes, 10))
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-PDF-Min-Bytes", strconv.FormatInt(plan.MinBytes, 10))
	w.Header().Set("X-PDF-Clamped", strconv.FormatBool(plan.Clamped))

	if r.Method == http.MethodHead {
		w.WriteHeader(http.StatusOK)
		return
	}

	sem := h.dummySemaphore()
	select {
	case sem <- struct{}{}:
		defer func() { <-sem }()
	default:
		response.Error(w, http.StatusServiceUnavailable, "too many concurrent PDF streams — please retry in a moment")
		return
	}

	w.WriteHeader(http.StatusOK)

	rc := http.NewResponseController(w)
	chunkCount := 0
	onChunk := func() {
		// Refresh write deadline every ~1 MB so slow 2 GiB downloads do not hit WriteTimeout.
		if chunkCount%16 == 0 {
			_ = rc.SetWriteDeadline(time.Now().Add(2 * time.Minute))
		}
		chunkCount++
	}

	if err := service.StreamDummyPDF(r.Context(), w, plan, onChunk); err != nil {
		if errors.Is(err, context.Canceled) {
			slog.Info("dummy pdf stream cancelled by client", "bytes", plan.TotalBytes)
			return
		}
		slog.Warn("dummy pdf stream failed", "bytes", plan.TotalBytes, "error", err)
	}
}

func sanitizeDummyFilename(raw string, totalBytes int64, pages int) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return fmt.Sprintf("dummy-%dp-%dB.pdf", pages, totalBytes)
	}
	raw = filepath.Base(raw)
	replacer := strings.NewReplacer(
		"\x00", "",
		"\r", "",
		"\n", "",
		`"`, "",
		"/", "_",
		"\\", "_",
	)
	clean := strings.TrimSpace(replacer.Replace(raw))
	if clean == "" || clean == "." || clean == ".." {
		return fmt.Sprintf("dummy-%dp-%dB.pdf", pages, totalBytes)
	}
	if len(clean) > 255 {
		ext := filepath.Ext(clean)
		if len(ext) > 16 {
			ext = ".pdf"
		}
		clean = clean[:255-len(ext)] + ext
	}
	return clean
}

func formatContentDisposition(filename string) string {
	var ascii strings.Builder
	hasNonASCII := false
	for _, r := range filename {
		if r >= 32 && r <= 126 && r != '"' && r != '\\' {
			ascii.WriteRune(r)
		} else {
			hasNonASCII = true
			ascii.WriteByte('_')
		}
	}
	fallback := ascii.String()
	if fallback == "" {
		fallback = "dummy.pdf"
	}
	if !hasNonASCII {
		return fmt.Sprintf(`attachment; filename="%s"`, fallback)
	}
	encoded := url.PathEscape(filename)
	return fmt.Sprintf(`attachment; filename="%s"; filename*=UTF-8''%s`, fallback, encoded)
}
