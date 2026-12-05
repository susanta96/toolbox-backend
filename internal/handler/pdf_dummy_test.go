package handler

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestDummyPDFHandler_GETAndHEAD(t *testing.T) {
	h := NewPDFHandler(nil, nil, "", time.Hour, 10)

	// HEAD returns headers + exact Content-Length with empty body
	headReq := httptest.NewRequest(http.MethodHead, "/api/v1/pdf/dummy?pages=2&bytes=4096&page_size=letter&orientation=landscape&filename=test.pdf", nil)
	headRec := httptest.NewRecorder()
	h.DummyPDF(headRec, headReq)

	if headRec.Code != http.StatusOK {
		t.Fatalf("HEAD status=%d body=%s", headRec.Code, headRec.Body.String())
	}
	if headRec.Body.Len() != 0 {
		t.Fatalf("HEAD expected empty body, got %d bytes", headRec.Body.Len())
	}
	if headRec.Header().Get("Content-Length") != "4096" {
		t.Fatalf("HEAD Content-Length=%q, want 4096", headRec.Header().Get("Content-Length"))
	}
	if got := headRec.Header().Get("Content-Disposition"); !strings.Contains(got, `filename="test.pdf"`) {
		t.Fatalf("HEAD Content-Disposition=%q", got)
	}

	// GET streams exact byte count
	getReq := httptest.NewRequest(http.MethodGet, "/api/v1/pdf/dummy?pages=2&bytes=4096&page_size=letter&orientation=mixed&title=My%20Doc", nil)
	getRec := httptest.NewRecorder()
	h.DummyPDF(getRec, getReq)

	if getRec.Code != http.StatusOK {
		t.Fatalf("GET status=%d body=%s", getRec.Code, getRec.Body.String())
	}
	if getRec.Body.Len() != 4096 {
		t.Fatalf("GET body len=%d, want 4096", getRec.Body.Len())
	}
	if !strings.HasPrefix(getRec.Body.String(), "%PDF-1.4\n") {
		t.Fatalf("GET missing PDF-1.4 header")
	}
}

func TestDummyPDFHandler_ValidationErrors(t *testing.T) {
	h := NewPDFHandler(nil, nil, "", time.Hour, 10)

	for _, url := range []string{
		"/api/v1/pdf/dummy?pages=abc",
		"/api/v1/pdf/dummy?pages=2001",
		"/api/v1/pdf/dummy?page_size=tabloid",
		"/api/v1/pdf/dummy?orientation=diagonal",
		"/api/v1/pdf/dummy?bytes=-1",
		"/api/v1/pdf/dummy?bytes=" + strconv.FormatInt(3*1024*1024*1024, 10),
	} {
		req := httptest.NewRequest(http.MethodGet, url, nil)
		rec := httptest.NewRecorder()
		h.DummyPDF(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("url=%s status=%d, want 400", url, rec.Code)
		}
	}
}

func TestDummyPDFHandler_ConcurrencyCap(t *testing.T) {
	h := NewPDFHandler(nil, nil, "", time.Hour, 10)
	// Saturate all 4 semaphore slots
	for i := 0; i < maxConcurrentDummyStreams; i++ {
		h.dummySem <- struct{}{}
	}
	defer func() {
		for i := 0; i < maxConcurrentDummyStreams; i++ {
			<-h.dummySem
		}
	}()

	req := httptest.NewRequest(http.MethodGet, "/api/v1/pdf/dummy?pages=1&bytes=2048", nil)
	rec := httptest.NewRecorder()
	h.DummyPDF(rec, req)

	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status=%d, want 503 when saturated", rec.Code)
	}
}

func TestDummyPDFHandler_RateLimitInRouter(t *testing.T) {
	h := NewPDFHandler(nil, nil, "", time.Hour, 10)
	router := NewRouter(h, nil, nil, nil, 50*1024*1024, 60, time.Minute, false)

	for i := 0; i < 10; i++ {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/pdf/dummy?pages=1", nil)
		req.RemoteAddr = "198.51.100.42:12345"
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("request %d status=%d, want 200", i+1, rec.Code)
		}
	}

	req := httptest.NewRequest(http.MethodGet, "/api/v1/pdf/dummy?pages=1", nil)
	req.RemoteAddr = "198.51.100.42:12345"
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("11th request status=%d, want 429", rec.Code)
	}
}
