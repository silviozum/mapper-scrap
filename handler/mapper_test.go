package handler

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"testing/iotest"
	"time"

	"mapper/model"
	"mapper/scraper"
	"mapper/service"
)

type fakeScraper struct {
	places []model.Place
	err    error

	calls       int
	city        string
	segment     string
	limit       int
	ctxErr      error
	deadline    time.Time
	hasDeadline bool
}

func (f *fakeScraper) Search(ctx context.Context, city, segment string, limit int) ([]model.Place, error) {
	f.calls++
	f.city, f.segment, f.limit = city, segment, limit
	f.ctxErr = ctx.Err()
	f.deadline, f.hasDeadline = ctx.Deadline()
	return f.places, f.err
}

func newHandler(f *fakeScraper) *MapperHandler {
	return NewMapperHandler(service.NewMapperService(f))
}

func TestCreateMethodNotAllowed(t *testing.T) {
	for _, method := range []string{http.MethodGet, http.MethodPut, http.MethodPatch, http.MethodDelete, http.MethodHead} {
		t.Run(method, func(t *testing.T) {
			f := &fakeScraper{}
			req := httptest.NewRequest(method, "/mapper/", strings.NewReader(`{"city":"a","segment":"b"}`))
			rec := httptest.NewRecorder()

			newHandler(f).Create(rec, req)

			if rec.Code != http.StatusMethodNotAllowed {
				t.Errorf("status = %d, want %d", rec.Code, http.StatusMethodNotAllowed)
			}
			if got := rec.Header().Get("Allow"); got != http.MethodPost {
				t.Errorf("Allow = %q, want %q", got, http.MethodPost)
			}
			if f.calls != 0 {
				t.Errorf("scraper called %d times, want 0", f.calls)
			}
		})
	}
}

func TestCreateBadRequest(t *testing.T) {
	tests := []struct {
		name     string
		body     io.Reader
		wantBody string
	}{
		{"body read error", iotest.ErrReader(errors.New("read failed")), "failed to read body"},
		{"empty body", strings.NewReader(""), "invalid json"},
		{"truncated json", strings.NewReader(`{"city":"a"`), "invalid json"},
		{"not json", strings.NewReader(`city=a`), "invalid json"},
		{"wrong type for limit", strings.NewReader(`{"city":"a","segment":"b","limit":"5"}`), "invalid json"},
		{"trailing data", strings.NewReader(`{"city":"a","segment":"b"} {}`), "invalid json"},
		{"json null", strings.NewReader(`null`), "city is required"},
		{"empty object", strings.NewReader(`{}`), "city is required"},
		{"blank city", strings.NewReader(`{"city":"  ","segment":"b"}`), "city is required"},
		{"missing segment", strings.NewReader(`{"city":"a"}`), "segment is required"},
		{"limit above max", strings.NewReader(`{"city":"a","segment":"b","limit":101}`), "limit must be <= 100"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := &fakeScraper{}
			req := httptest.NewRequest(http.MethodPost, "/mapper/", tt.body)
			rec := httptest.NewRecorder()

			newHandler(f).Create(rec, req)

			if rec.Code != http.StatusBadRequest {
				t.Errorf("status = %d, want %d", rec.Code, http.StatusBadRequest)
			}
			if got := strings.TrimSpace(rec.Body.String()); got != tt.wantBody {
				t.Errorf("body = %q, want %q", got, tt.wantBody)
			}
			if f.calls != 0 {
				t.Errorf("scraper called %d times, want 0", f.calls)
			}
		})
	}
}

func TestCreateScraperError(t *testing.T) {
	f := &fakeScraper{err: errors.New("google maps blocked scraping (captcha)")}
	req := httptest.NewRequest(http.MethodPost, "/mapper/", strings.NewReader(`{"city":"a","segment":"b","limit":3}`))
	rec := httptest.NewRecorder()

	newHandler(f).Create(rec, req)

	if rec.Code != http.StatusBadGateway {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusBadGateway)
	}
	if got := strings.TrimSpace(rec.Body.String()); got != "google maps blocked scraping (captcha)" {
		t.Errorf("body = %q", got)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/plain") {
		t.Errorf("Content-Type = %q, want text/plain", ct)
	}
}

func TestCreateSuccess(t *testing.T) {
	places := []model.Place{
		{ID: "ChIJa", Name: "Padaria A", Lat: -23.5, Lng: -46.6, Rating: 4.6},
		{ID: "0xab:0xcd", Name: "Padaria B"},
	}
	tests := []struct {
		name      string
		body      string
		wantCity  string
		wantSeg   string
		wantLimit int
	}{
		{"explicit limit", `{"city":" Campinas ","segment":" padaria ","limit":2}`, "Campinas", "padaria", 2},
		{"default limit", `{"city":"Campinas","segment":"padaria"}`, "Campinas", "padaria", model.DefaultLimit},
		{"unknown fields ignored", `{"city":"Campinas","segment":"padaria","limit":5,"extra":true}`, "Campinas", "padaria", 5},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := &fakeScraper{places: places}
			req := httptest.NewRequest(http.MethodPost, "/mapper/", strings.NewReader(tt.body))
			rec := httptest.NewRecorder()

			start := time.Now()
			newHandler(f).Create(rec, req)
			end := time.Now()

			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200; body=%q", rec.Code, rec.Body.String())
			}
			if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
				t.Errorf("Content-Type = %q, want application/json", ct)
			}
			if f.calls != 1 || f.city != tt.wantCity || f.segment != tt.wantSeg || f.limit != tt.wantLimit {
				t.Errorf("Search(%q, %q, %d) calls=%d, want (%q, %q, %d) once",
					f.city, f.segment, f.limit, f.calls, tt.wantCity, tt.wantSeg, tt.wantLimit)
			}

			// The scrape context must carry a deadline derived from TimeoutFor.
			if !f.hasDeadline {
				t.Fatal("scraper context has no deadline")
			}
			want := scraper.TimeoutFor(tt.wantLimit)
			if f.deadline.Before(start.Add(want)) || f.deadline.After(end.Add(want)) {
				t.Errorf("deadline in %s, want %s", f.deadline.Sub(start), want)
			}

			var got model.MapperResponse
			if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
				t.Fatalf("decode response: %v", err)
			}
			wantResp := model.MapperResponse{City: tt.wantCity, Count: len(places), Places: places}
			if !reflect.DeepEqual(got, wantResp) {
				t.Errorf("response = %+v, want %+v", got, wantResp)
			}
		})
	}
}

func TestCreateSuccessJSONShape(t *testing.T) {
	f := &fakeScraper{places: []model.Place{{ID: "ChIJa", Name: "A", Rating: 4.5}}}
	req := httptest.NewRequest(http.MethodPost, "/mapper/", strings.NewReader(`{"city":"X","segment":"y","limit":1}`))
	rec := httptest.NewRecorder()

	newHandler(f).Create(rec, req)

	// omitempty fields (phone, lat, ...) must be absent.
	want := `{"city":"X","count":1,"places":[{"id":"ChIJa","name":"A","rating":4.5}]}`
	if got := strings.TrimSpace(rec.Body.String()); got != want {
		t.Errorf("body = %s\nwant   %s", got, want)
	}
}

func TestCreateNilPlacesSerializesNull(t *testing.T) {
	f := &fakeScraper{places: nil}
	req := httptest.NewRequest(http.MethodPost, "/mapper/", strings.NewReader(`{"city":"X","segment":"y","limit":1}`))
	rec := httptest.NewRecorder()

	newHandler(f).Create(rec, req)

	// docs/api.md declares "places" as Place[]: never null.
	want := `{"city":"X","count":0,"places":[]}`
	if got := strings.TrimSpace(rec.Body.String()); got != want {
		t.Errorf("body = %s\nwant   %s", got, want)
	}
}

func TestCreateIgnoresClientCancellation(t *testing.T) {
	f := &fakeScraper{places: []model.Place{{Name: "A"}}}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	req := httptest.NewRequest(http.MethodPost, "/mapper/", strings.NewReader(`{"city":"X","segment":"y","limit":1}`)).WithContext(ctx)
	rec := httptest.NewRecorder()

	newHandler(f).Create(rec, req)

	if f.ctxErr != nil {
		t.Errorf("scraper ctx.Err() = %v, want nil (handler uses context.WithoutCancel)", f.ctxErr)
	}
	if rec.Code != http.StatusOK {
		t.Errorf("status = %d, want 200", rec.Code)
	}
}

func TestCreateBodyTooLarge(t *testing.T) {
	f := &fakeScraper{}
	big := `{"city":"X","segment":"y","pad":"` + strings.Repeat("a", maxBodyBytes) + `"}`
	req := httptest.NewRequest(http.MethodPost, "/mapper/", strings.NewReader(big))
	rec := httptest.NewRecorder()

	newHandler(f).Create(rec, req)

	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusRequestEntityTooLarge)
	}
	if f.calls != 0 {
		t.Errorf("scraper called %d times, want 0", f.calls)
	}
}
