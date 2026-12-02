package scraper

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/chromedp/chromedp"

	"mapper/model"
)

// findChrome returns a Chrome/Chromium binary or skips the test.
func findChrome(t *testing.T) string {
	t.Helper()
	if testing.Short() {
		t.Skip("requires chrome")
	}
	if p := os.Getenv("CHROME_PATH"); p != "" {
		return p
	}
	for _, name := range []string{"google-chrome", "chromium", "chromium-browser"} {
		if p, err := exec.LookPath(name); err == nil {
			return p
		}
	}
	t.Skip("requires chrome: none of CHROME_PATH, google-chrome, chromium, chromium-browser found")
	return ""
}

// newBrowser starts a headless browser and returns the browser context
// (owner of the process) plus a ctx bounded by a test timeout.
func newBrowser(t *testing.T) context.Context {
	t.Helper()
	execPath := findChrome(t)

	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	t.Cleanup(cancel)

	opts := append(chromedp.DefaultExecAllocatorOptions[:],
		chromedp.ExecPath(execPath),
		chromedp.Flag("headless", true),
		chromedp.Flag("disable-gpu", true),
		chromedp.Flag("no-sandbox", true),
		chromedp.Flag("disable-dev-shm-usage", true),
	)
	allocCtx, allocCancel := chromedp.NewExecAllocator(ctx, opts...)
	t.Cleanup(allocCancel)

	browserCtx, browserCancel := chromedp.NewContext(allocCtx)
	t.Cleanup(browserCancel)
	if err := chromedp.Run(browserCtx); err != nil {
		t.Skipf("requires chrome: failed to start %s: %v", execPath, err)
	}
	return browserCtx
}

func readFixture(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	return string(b)
}

// fixtureServer serves testdata fixtures. Any /maps/place/... path serves
// place.html; the optional ?name= query replaces the fixture's place name.
func fixtureServer(t *testing.T, placeHook func(r *http.Request) bool) *httptest.Server {
	t.Helper()
	feed := readFixture(t, "feed.html")
	place := readFixture(t, "place.html")
	captcha := readFixture(t, "captcha.html")
	empty := readFixture(t, "empty.html")

	serve := func(body string) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write([]byte(body))
		}
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/feed", serve(feed))
	mux.HandleFunc("/captcha", serve(captcha))
	mux.HandleFunc("/empty", serve(empty))
	mux.HandleFunc("/maps/place/", func(w http.ResponseWriter, r *http.Request) {
		if placeHook != nil && !placeHook(r) {
			return
		}
		body := place
		if name := r.URL.Query().Get("name"); name != "" {
			body = strings.Replace(body, "Padaria Exemplo", name, 1)
		}
		serve(body)(w, r)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func navigate(t *testing.T, ctx context.Context, url string) {
	t.Helper()
	if err := chromedp.Run(ctx, chromedp.Navigate(url), chromedp.WaitReady("body", chromedp.ByQuery)); err != nil {
		t.Fatalf("navigate %s: %v", url, err)
	}
}

func TestExtractionAgainstFixtures(t *testing.T) {
	browserCtx := newBrowser(t)
	srv := fixtureServer(t, nil)

	const placePath = "/maps/place/Padaria+Exemplo/@-23.0000,-46.0000,17z/data=!4m6!3m5!1s0x94ce59c8:0xd59f9431!8m2!3d-23.5612!4d-46.6559"

	t.Run("feed links", func(t *testing.T) {
		tab, cancel := chromedp.NewContext(browserCtx)
		defer cancel()
		navigate(t, tab, srv.URL+"/feed")

		got, err := extractFeedLinks(tab)
		if err != nil {
			t.Fatal(err)
		}
		want := []string{
			srv.URL + "/maps/place/Padaria+Um/data=!4m7!3m6!1s0x1:0xa!8m2!3d-23.1!4d-46.1?authuser=0",
			srv.URL + "/maps/place/Padaria+Dois/data=!4m7!3m6!1s0x2:0xb!8m2!3d-23.2!4d-46.2?authuser=0",
			srv.URL + "/maps/place/Padaria+Tres/data=!4m7!3m6!1s0x3:0xc!8m2!3d-23.3!4d-46.3?authuser=0",
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("extractFeedLinks() =\n%q\nwant\n%q", got, want)
		}
		if n := feedAnchorCount(tab); n != 4 {
			t.Errorf("feedAnchorCount() = %d, want 4 (raw anchors incl. duplicate)", n)
		}

		ended, err := isFeedEnded(tab)
		if err != nil || !ended {
			t.Errorf("isFeedEnded() = %v, %v; want true, nil", ended, err)
		}
		mode, err := waitForResults(tab)
		if err != nil || mode != "feed" {
			t.Errorf("waitForResults() = %q, %v; want feed", mode, err)
		}
		if blocked, reason := isBlocked(tab); blocked {
			t.Errorf("isBlocked() = true (%s), want false", reason)
		}
	})

	t.Run("place details", func(t *testing.T) {
		tab, cancel := chromedp.NewContext(browserCtx)
		defer cancel()
		navigate(t, tab, srv.URL+placePath)

		mode, err := waitForResults(tab)
		if err != nil || mode != "place" {
			t.Errorf("waitForResults() = %q, %v; want place", mode, err)
		}
		ended, err := isFeedEnded(tab)
		if err != nil || ended {
			t.Errorf("isFeedEnded() = %v, %v; want false, nil", ended, err)
		}

		got, err := extractPlaceDetails(tab)
		if err != nil {
			t.Fatal(err)
		}
		if got == nil {
			t.Fatal("extractPlaceDetails() = nil")
		}
		want := model.Place{
			ID:       "0x94ce59c8:0xd59f9431",
			Name:     "Padaria Exemplo",
			Phone:    "(11) 0000-0000",
			Email:    "contato@example.com",
			Address:  "Rua Exemplo, 123 - Centro, Cidade - SP",
			Lat:      -23.5612, // !3d!4d preferred over the @ viewport center
			Lng:      -46.6559,
			Website:  "https://www.example.com/",
			Category: "Padaria",
			Rating:   4.6,
			PhotoURL: srv.URL + "/p/photo.jpg",
		}
		if *got != want {
			t.Errorf("extractPlaceDetails() =\n%+v\nwant\n%+v", *got, want)
		}
	})

	t.Run("page without h1", func(t *testing.T) {
		tab, cancel := chromedp.NewContext(browserCtx)
		defer cancel()
		navigate(t, tab, srv.URL+"/empty")

		got, err := extractPlaceDetails(tab)
		if err != nil || got != nil {
			t.Errorf("extractPlaceDetails() = %+v, %v; want nil, nil", got, err)
		}
		links, err := extractFeedLinks(tab)
		if err != nil || len(links) != 0 {
			t.Errorf("extractFeedLinks() = %q, %v; want empty", links, err)
		}
	})

	t.Run("captcha is blocked", func(t *testing.T) {
		tab, cancel := chromedp.NewContext(browserCtx)
		defer cancel()
		navigate(t, tab, srv.URL+"/captcha")

		blocked, reason := isBlocked(tab)
		if !blocked || reason != "captcha" {
			t.Errorf("isBlocked() = %v, %q; want true, captcha", blocked, reason)
		}
	})
}

func TestEnrichPlacesParallel(t *testing.T) {
	browserCtx := newBrowser(t)

	t.Run("distinct places keep link order", func(t *testing.T) {
		srv := fixtureServer(t, nil)
		var links, want []string
		for i, id := range []string{"0x1:0xa", "0x2:0xb", "0x3:0xc", "0x4:0xd", "0x5:0xe", "0x6:0xf", "0x7:0x10"} {
			name := "Place" + string(rune('A'+i))
			links = append(links, srv.URL+"/maps/place/"+name+"/data=!3d-23.1!4d-46.1!1s"+id+"?name="+name)
			want = append(want, name)
		}
		places := enrichPlacesParallel(browserCtx, browserCtx, links)
		var got []string
		for _, p := range places {
			got = append(got, p.Name)
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("names = %q, want %q", got, want)
		}
	})

	t.Run("duplicate id keeps first link", func(t *testing.T) {
		// Server-side gates make completion order deterministic without sleeps:
		// every link with hold=1 blocks until the 6th link (signal=1) is requested.
		// With 5 workers, the 6th job can only be taken by the worker that
		// processed the only non-held link (the duplicate at index 1), so its
		// result reaches the collector before the original at index 0.
		release := make(chan struct{})
		done := make(chan struct{})
		var once sync.Once
		srv := fixtureServer(t, func(r *http.Request) bool {
			q := r.URL.Query()
			if q.Get("signal") == "1" {
				once.Do(func() { close(release) })
			}
			if q.Get("hold") == "1" {
				select {
				case <-release:
				case <-done:
					return false
				case <-r.Context().Done():
					return false
				}
			}
			return true
		})
		t.Cleanup(func() { close(done) }) // runs before srv.Close (LIFO)

		link := func(name, id, extra string) string {
			return srv.URL + "/maps/place/" + name + "/data=!3d-23.1!4d-46.1!1s" + id + "?name=" + name + extra
		}
		links := []string{
			link("Original", "0x1:0xa", "&hold=1"),
			link("Duplicate", "0x1:0xa", ""),
			link("X1", "0x2:0xb", "&hold=1"),
			link("X2", "0x3:0xc", "&hold=1"),
			link("X3", "0x4:0xd", "&hold=1"),
			link("Signal", "0x5:0xe", "&signal=1"),
		}

		places := enrichPlacesParallel(browserCtx, browserCtx, links)
		var got []string
		for _, p := range places {
			got = append(got, p.Name)
		}

		// The duplicate finishes first, but dedupe follows link order, so the
		// original (index 0) must win regardless of completion order.
		want := []string{"Original", "X1", "X2", "X3", "Signal"}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("names = %q, want %q", got, want)
		}
	})

	t.Run("cancelled ctx returns no places", func(t *testing.T) {
		srv := fixtureServer(t, nil)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		links := []string{srv.URL + "/maps/place/A/data=!3d-23.1!4d-46.1!1s0x1:0xa"}
		if places := enrichPlacesParallel(ctx, browserCtx, links); len(places) != 0 {
			t.Errorf("places = %+v, want none", places)
		}
	})

	t.Run("no links", func(t *testing.T) {
		if places := enrichPlacesParallel(browserCtx, browserCtx, nil); len(places) != 0 {
			t.Errorf("places = %+v, want none", places)
		}
	})
}
