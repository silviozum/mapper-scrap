package scraper

import (
	"reflect"
	"testing"
	"time"

	"mapper/model"
)

func TestTimeoutFor(t *testing.T) {
	const (
		floor = 6 * time.Minute
		// 100 places -> 20 rounds of 5 workers -> 4m + 20*10s.
		maxEffective = 7*time.Minute + 20*time.Second
	)

	tests := []struct {
		name  string
		limit int
		want  time.Duration
	}{
		{"negative uses default limit", -5, maxEffective},
		{"zero uses default limit", 0, maxEffective},
		{"one hits floor", 1, floor},
		{"exactly one round hits floor", 5, floor},
		{"two rounds hits floor", 6, floor},
		{"11 rounds still below floor", 55, floor},
		{"12 rounds equals floor", 60, floor},
		{"13 rounds above floor", 61, 6*time.Minute + 10*time.Second},
		{"max places", 100, maxEffective},
		{"above max is clamped", 101, maxEffective},
		{"far above max is clamped", 10000, maxEffective},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := TimeoutFor(tt.limit); got != tt.want {
				t.Errorf("TimeoutFor(%d) = %s, want %s", tt.limit, got, tt.want)
			}
		})
	}
}

func TestTimeoutForBounds(t *testing.T) {
	prev := time.Duration(0)
	for limit := -10; limit <= 1000; limit++ {
		got := TimeoutFor(limit)
		if got < 6*time.Minute || got > 15*time.Minute {
			t.Fatalf("TimeoutFor(%d) = %s, outside [6m, 15m]", limit, got)
		}
		if limit >= 1 && limit <= maxPlaces {
			if got < prev {
				t.Fatalf("TimeoutFor not monotonic: TimeoutFor(%d)=%s < TimeoutFor(%d)=%s", limit, got, limit-1, prev)
			}
			prev = got
		}
	}
	// NOTE: with maxPlaces=100 and enrichWorkers=5 the largest value is 7m20s,
	// so the 15m ceiling in TimeoutFor is currently unreachable.
}

func TestPlaceLinkKey(t *testing.T) {
	tests := []struct {
		name string
		href string
		want string
	}{
		{
			name: "ChIJ id wins and keeps case",
			href: "https://www.google.com/maps/place/Padaria+Exemplo/data=!4m7!3m6!1s0x94CE59C8:0xABCDEF12!8m2!3d-23.5!4d-46.6!16s%2Fg%2F11x!19sChIJAbC-12_xYz?authuser=0&hl=pt-BR",
			want: "ChIJAbC-12_xYz",
		},
		{
			name: "hex id is lowercased",
			href: "https://www.google.com/maps/place/Padaria+Exemplo/data=!4m7!3m6!1s0x94CE59C8:0xABCDEF12!8m2!3d-23.5!4d-46.6?authuser=0",
			want: "0x94ce59c8:0xabcdef12",
		},
		{
			name: "place path only is lowercased",
			href: "https://www.google.com/maps/place/Padaria+P%C3%A3o+Quente/@-23.5,-46.6,17z?hl=pt-BR",
			want: "padaria+p%c3%a3o+quente",
		},
		{
			name: "no pattern strips query and fragment",
			href: "https://www.google.com/maps/search/Padaria?hl=pt-BR#frag",
			want: "https://www.google.com/maps/search/padaria",
		},
		{
			name: "place path without trailing slash falls back to url",
			href: "https://www.google.com/maps/place/Padaria?hl=pt-BR",
			want: "https://www.google.com/maps/place/padaria",
		},
		{
			name: "unparseable url is lowercased as is",
			href: "HTTP://%ZZ?A=B",
			want: "http://%zz?a=b",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := placeLinkKey(tt.href); got != tt.want {
				t.Errorf("placeLinkKey(%q) = %q, want %q", tt.href, got, tt.want)
			}
		})
	}
}

func TestPlaceLinkKeyDedupe(t *testing.T) {
	t.Run("same hex id with different query and case collides", func(t *testing.T) {
		a := placeLinkKey("https://www.google.com/maps/place/X/data=!1s0xAB:0xCD!8m2?authuser=0")
		b := placeLinkKey("https://www.google.com/maps/place/X/data=!1s0xab:0xcd!8m2?authuser=1&hl=en")
		if a != b {
			t.Errorf("keys differ: %q vs %q", a, b)
		}
	})
	t.Run("different hex ids do not collide", func(t *testing.T) {
		a := placeLinkKey("https://www.google.com/maps/place/X/data=!1s0xab:0xcd")
		b := placeLinkKey("https://www.google.com/maps/place/X/data=!1s0xab:0xce")
		if a == b {
			t.Errorf("keys unexpectedly equal: %q", a)
		}
	})
	t.Run("same name without ids collides", func(t *testing.T) {
		// LIMITATION: when a link has neither ChIJ nor !1s0x..:0x.., the key is the
		// place name only, so two branches with the same name are deduplicated.
		a := placeLinkKey("https://www.google.com/maps/place/Farmacia+Rede/@-23.1,-46.1,17z")
		b := placeLinkKey("https://www.google.com/maps/place/Farmacia+Rede/@-22.9,-43.2,17z")
		if a != b {
			t.Errorf("keys differ: %q vs %q", a, b)
		}
	})
}

func TestRegexes(t *testing.T) {
	tests := []struct {
		name  string
		re    string
		input string
		want  []string // submatches without full match; nil = no match
	}{
		{"coords negative", "coords", "https://x/maps/place/A/@-23.5505,-46.6333,17z", []string{"-23.5505", "-46.6333"}},
		{"coords positive", "coords", "/@40.7128,74.0060,15z", []string{"40.7128", "74.0060"}},
		{"coords integer not matched", "coords", "/@-23,-46,17z", nil},
		{"coords absent", "coords", "https://x/maps/search/a", nil},
		{"3d4d", "3d4d", "data=!3m1!4b1!4m6!3m5!8m2!3d-23.5612!4d-46.6559!16s", []string{"-23.5612", "-46.6559"}},
		{"3d4d absent", "3d4d", "data=!3d-23.5612", nil},
		{"2d3d", "2d3d", "!1m3!2d-46.6559!3d-23.5612!4m2", []string{"-46.6559", "-23.5612"}},
		{"2d3d absent", "2d3d", "!2d-46!3d-23", nil},
		{"ChIJ", "chij", "!19sChIJN1t_tDeuEmsRUsoyG83frY4?authuser=0", []string{"ChIJN1t_tDeuEmsRUsoyG83frY4"}},
		{"ChIJ with dash", "chij", "place_id:ChIJab-cd_EF", []string{"ChIJab-cd_EF"}},
		{"ChIJ absent", "chij", "!1s0xab:0xcd", nil},
		{"hex", "hex", "!4m7!3m6!1s0x94ce59c8da0aa315:0xd59f9431f2c9776a!8m2", []string{"0x94ce59c8da0aa315:0xd59f9431f2c9776a"}},
		{"hex mixed case", "hex", "!1s0xAB:0xcD!", []string{"0xAB:0xcD"}},
		{"hex without !1s", "hex", "0xab:0xcd", nil},
		{"place path", "path", "https://x/maps/place/Padaria+Exemplo/@-23,-46", []string{"Padaria+Exemplo"}},
		{"place path stops at @", "path", "/maps/place/Nome@x/", nil},
		{"place path absent", "path", "/maps/search/padaria/", nil},
	}
	res := map[string]interface {
		FindStringSubmatch(string) []string
	}{
		"coords": reMapsCoords,
		"3d4d":   reMapsPlace3d4d,
		"2d3d":   reMapsPlace2d3d,
		"chij":   rePlaceIDCh,
		"hex":    rePlaceIDHex,
		"path":   rePlacePath,
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := res[tt.re].FindStringSubmatch(tt.input)
			var got []string
			if m != nil {
				got = m[1:]
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("%s on %q = %#v, want %#v", tt.re, tt.input, got, tt.want)
			}
		})
	}
}

func TestEnrichFromURL(t *testing.T) {
	tests := []struct {
		name  string
		place model.Place
		href  string
		want  model.Place
	}{
		{
			name: "ChIJ and 3d4d",
			href: "https://x/maps/place/A/data=!3d-23.5612!4d-46.6559!19sChIJabc",
			want: model.Place{ID: "ChIJabc", Lat: -23.5612, Lng: -46.6559},
		},
		{
			name: "ChIJ preferred over hex",
			href: "https://x/maps/place/A/data=!1s0xAB:0xCD!19sChIJabc",
			want: model.Place{ID: "ChIJabc"},
		},
		{
			// Same normalization as placeLinkKey: hex IDs are lowercased.
			name: "hex id is lowercased",
			href: "https://x/maps/place/A/data=!1s0xAB:0xCD!8m2",
			want: model.Place{ID: "0xab:0xcd"},
		},
		{
			name: "3d4d preferred over viewport @",
			href: "https://x/maps/place/A/@-23.0000,-46.0000,17z/data=!3d-23.5612!4d-46.6559",
			want: model.Place{Lat: -23.5612, Lng: -46.6559},
		},
		{
			name: "2d3d is lng then lat",
			href: "https://x/data=!2d-46.6559!3d-23.5612",
			want: model.Place{Lat: -23.5612, Lng: -46.6559},
		},
		{
			name: "@ fallback",
			href: "https://x/maps/place/A/@-22.9068,-43.1729,15z",
			want: model.Place{Lat: -22.9068, Lng: -43.1729},
		},
		{
			name:  "existing id is not overwritten",
			place: model.Place{ID: "keep"},
			href:  "https://x/!19sChIJabc",
			want:  model.Place{ID: "keep"},
		},
		{
			name:  "existing coords are not overwritten",
			place: model.Place{Lat: 1.5, Lng: 2.5},
			href:  "https://x/data=!3d-23.5612!4d-46.6559",
			want:  model.Place{Lat: 1.5, Lng: 2.5},
		},
		{
			name:  "only lat set is treated as having coords",
			place: model.Place{Lat: 1.5},
			href:  "https://x/data=!3d-23.5612!4d-46.6559",
			want:  model.Place{Lat: 1.5},
		},
		{
			name:  "no patterns leaves place untouched",
			place: model.Place{Name: "A"},
			href:  "https://x/maps/search/a",
			want:  model.Place{Name: "A"},
		},
		{
			name: "empty href",
			href: "",
			want: model.Place{},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := tt.place
			enrichFromURL(&p, tt.href)
			if p != tt.want {
				t.Errorf("enrichFromURL() = %+v, want %+v", p, tt.want)
			}
		})
	}
}

func TestMapRawPlace(t *testing.T) {
	tests := []struct {
		name string
		raw  map[string]any
		want model.Place
	}{
		{
			name: "full payload with trimming",
			raw: map[string]any{
				"id":       "ChIJabc",
				"name":     "  Padaria Exemplo  ",
				"phone":    "(11) 0000-0000",
				"email":    "contato@example.com",
				"address":  "Rua Exemplo, 1",
				"website":  "https://example.com/",
				"category": "Padaria",
				"photoUrl": "https://example.com/p.jpg",
				"lat":      -23.5,
				"lng":      -46.6,
				"rating":   4.6,
				"href":     "ignored",
			},
			want: model.Place{
				ID: "ChIJabc", Name: "Padaria Exemplo", Phone: "(11) 0000-0000",
				Email: "contato@example.com", Address: "Rua Exemplo, 1",
				Website: "https://example.com/", Category: "Padaria",
				PhotoURL: "https://example.com/p.jpg", Lat: -23.5, Lng: -46.6, Rating: 4.6,
			},
		},
		{
			name: "string numbers with comma",
			raw:  map[string]any{"name": "A", "rating": "4,6", "lat": "-23.5", "lng": "x"},
			want: model.Place{Name: "A", Rating: 4.6, Lat: -23.5},
		},
		{
			name: "missing fields",
			raw:  map[string]any{},
			want: model.Place{},
		},
		{
			name: "nil map",
			raw:  nil,
			want: model.Place{},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := mapRawPlace(tt.raw); got != tt.want {
				t.Errorf("mapRawPlace() = %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestAsString(t *testing.T) {
	tests := []struct {
		name string
		in   any
		want string
	}{
		{"string trimmed", "  a b  ", "a b"},
		{"empty string", "", ""},
		{"nil", nil, ""},
		{"float integer", float64(42), "42"},
		{"float fraction", 1.5, "1.5"},
		{"float negative", -23.5505, "-23.5505"},
		{"bool", true, "true"},
		{"int", 7, "7"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := asString(tt.in); got != tt.want {
				t.Errorf("asString(%#v) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

func TestAsFloat(t *testing.T) {
	tests := []struct {
		name string
		in   any
		want float64
	}{
		{"float64", 4.6, 4.6},
		{"string dot", "4.6", 4.6},
		{"string comma", "4,6", 4.6},
		{"string negative", "-23.5", -23.5},
		{"string invalid", "abc", 0},
		{"string empty", "", 0},
		// Current behavior: surrounding spaces are not trimmed, so parsing fails.
		{"string with spaces", " 4.6 ", 0},
		// Current behavior: only the first comma is replaced.
		{"string thousands", "1.234,5", 0},
		// Current behavior: only float64 and string are handled.
		{"int", 5, 0},
		{"nil", nil, 0},
		{"bool", true, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := asFloat(tt.in); got != tt.want {
				t.Errorf("asFloat(%#v) = %v, want %v", tt.in, got, tt.want)
			}
		})
	}
}

func TestAsBool(t *testing.T) {
	tests := []struct {
		name string
		in   any
		want bool
	}{
		{"true", true, true},
		{"false", false, false},
		{"string true", "true", false},
		{"number", float64(1), false},
		{"nil", nil, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := asBool(tt.in); got != tt.want {
				t.Errorf("asBool(%#v) = %v, want %v", tt.in, got, tt.want)
			}
		})
	}
}

func TestSanitizeFilePart(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{"already clean", "no_results", "no_results"},
		{"dash kept", "single-place", "single-place"},
		{"upper and spaces", "  Blocked Page ", "blocked_page"},
		{"path traversal", "../../etc/passwd", "______etc_passwd"},
		{"backslash", `a\b`, "a_b"},
		{"unicode rune becomes one underscore", "café", "caf_"},
		{"empty", "", "debug"},
		{"only spaces", "   ", "debug"},
		{"digits", "Run42", "run42"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := sanitizeFilePart(tt.in); got != tt.want {
				t.Errorf("sanitizeFilePart(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}
