package model

import "testing"

func TestMapperRequestValidate(t *testing.T) {
	tests := []struct {
		name    string
		in      MapperRequest
		want    MapperRequest
		wantErr string
	}{
		{
			name: "valid request is trimmed",
			in:   MapperRequest{City: "  São Paulo ", Segment: "\tpadaria\n", Limit: 20},
			want: MapperRequest{City: "São Paulo", Segment: "padaria", Limit: 20},
		},
		{
			name: "zero limit uses default",
			in:   MapperRequest{City: "a", Segment: "b"},
			want: MapperRequest{City: "a", Segment: "b", Limit: DefaultLimit},
		},
		{
			name: "negative limit uses default",
			in:   MapperRequest{City: "a", Segment: "b", Limit: -1},
			want: MapperRequest{City: "a", Segment: "b", Limit: DefaultLimit},
		},
		{
			name: "limit one",
			in:   MapperRequest{City: "a", Segment: "b", Limit: 1},
			want: MapperRequest{City: "a", Segment: "b", Limit: 1},
		},
		{
			name: "limit at max",
			in:   MapperRequest{City: "a", Segment: "b", Limit: MaxLimit},
			want: MapperRequest{City: "a", Segment: "b", Limit: MaxLimit},
		},
		{
			name:    "limit above max",
			in:      MapperRequest{City: "a", Segment: "b", Limit: MaxLimit + 1},
			wantErr: "limit must be <= 100",
		},
		{
			name:    "empty city",
			in:      MapperRequest{Segment: "b"},
			wantErr: "city is required",
		},
		{
			name:    "blank city",
			in:      MapperRequest{City: "   ", Segment: "b"},
			wantErr: "city is required",
		},
		{
			name:    "city checked before segment",
			in:      MapperRequest{},
			wantErr: "city is required",
		},
		{
			name:    "blank segment",
			in:      MapperRequest{City: "a", Segment: " \t "},
			wantErr: "segment is required",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := tt.in
			err := r.Validate()
			if tt.wantErr != "" {
				if err == nil || err.Error() != tt.wantErr {
					t.Fatalf("Validate() error = %v, want %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("Validate() unexpected error: %v", err)
			}
			if r != tt.want {
				t.Errorf("after Validate() = %+v, want %+v", r, tt.want)
			}
		})
	}
}
