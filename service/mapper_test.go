package service

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"mapper/model"
	"mapper/scraper"
)

type fakeScraper struct {
	places []model.Place
	err    error

	calls   int
	city    string
	segment string
	limit   int
}

func (f *fakeScraper) Search(_ context.Context, city, segment string, limit int) ([]model.Place, error) {
	f.calls++
	f.city, f.segment, f.limit = city, segment, limit
	return f.places, f.err
}

func TestNewMapperServiceNilUsesGoogleMaps(t *testing.T) {
	s := NewMapperService(nil)
	if _, ok := s.scraper.(*scraper.GoogleMaps); !ok {
		t.Fatalf("scraper = %T, want *scraper.GoogleMaps", s.scraper)
	}
}

func TestMapperServiceProcess(t *testing.T) {
	places := []model.Place{
		{ID: "ChIJa", Name: "A"},
		{ID: "ChIJb", Name: "B"},
	}
	errScrape := errors.New("boom")

	tests := []struct {
		name    string
		fake    *fakeScraper
		req     model.MapperRequest
		want    *model.MapperResponse
		wantErr error
	}{
		{
			name: "success",
			fake: &fakeScraper{places: places},
			req:  model.MapperRequest{City: "Campinas", Segment: "padaria", Limit: 2},
			want: &model.MapperResponse{City: "Campinas", Count: 2, Places: places},
		},
		{
			name: "empty result",
			fake: &fakeScraper{places: []model.Place{}},
			req:  model.MapperRequest{City: "X", Segment: "y", Limit: 10},
			want: &model.MapperResponse{City: "X", Count: 0, Places: []model.Place{}},
		},
		{
			// A nil slice is normalized to [] so the JSON is "places": [].
			name: "nil result becomes empty slice",
			fake: &fakeScraper{places: nil},
			req:  model.MapperRequest{City: "X", Segment: "y", Limit: 10},
			want: &model.MapperResponse{City: "X", Count: 0, Places: []model.Place{}},
		},
		{
			name:    "scraper error is propagated",
			fake:    &fakeScraper{err: errScrape, places: places},
			req:     model.MapperRequest{City: "X", Segment: "y", Limit: 10},
			wantErr: errScrape,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := NewMapperService(tt.fake)
			got, err := s.Process(context.Background(), tt.req)

			if tt.fake.calls != 1 {
				t.Fatalf("Search calls = %d, want 1", tt.fake.calls)
			}
			if tt.fake.city != tt.req.City || tt.fake.segment != tt.req.Segment || tt.fake.limit != tt.req.Limit {
				t.Errorf("Search args = (%q, %q, %d), want (%q, %q, %d)",
					tt.fake.city, tt.fake.segment, tt.fake.limit, tt.req.City, tt.req.Segment, tt.req.Limit)
			}

			if tt.wantErr != nil {
				if !errors.Is(err, tt.wantErr) {
					t.Fatalf("Process() error = %v, want %v", err, tt.wantErr)
				}
				if got != nil {
					t.Errorf("Process() result = %+v, want nil on error", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("Process() unexpected error: %v", err)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("Process() = %+v, want %+v", got, tt.want)
			}
		})
	}
}
