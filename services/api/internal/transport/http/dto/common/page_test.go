package common

import (
	"encoding/json"
	"testing"
)

func TestPageRequest_DefaultPage(t *testing.T) {
	tests := []struct {
		name         string
		in           PageRequest
		wantPage     int
		wantPageSize int
	}{
		{"zero values get the defaults", PageRequest{}, 1, 20},
		{"explicit values are kept", PageRequest{Page: 3, PageSize: 50}, 3, 50},
		{"negative values get the defaults", PageRequest{Page: -1, PageSize: -5}, 1, 20},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.in.DefaultPage()

			if tt.in.Page != tt.wantPage || tt.in.PageSize != tt.wantPageSize {
				t.Errorf("DefaultPage() = page %d, size %d; want page %d, size %d",
					tt.in.Page, tt.in.PageSize, tt.wantPage, tt.wantPageSize)
			}
		})
	}
}

func TestPageRequest_Offset(t *testing.T) {
	tests := []struct {
		page, pageSize, want int
	}{
		{1, 20, 0},
		{2, 20, 20},
		{3, 50, 100},
	}

	for _, tt := range tests {
		p := PageRequest{Page: tt.page, PageSize: tt.pageSize}
		if got := p.Offset(); got != tt.want {
			t.Errorf("Offset() with page %d, size %d = %d, want %d", tt.page, tt.pageSize, got, tt.want)
		}
	}
}

// TestNewPageResponse_NilListIsAnEmptyArray is a regression test: a handler
// that found nothing and passed its nil slice sent "list": null, which breaks
// clients iterating over the documented array.
func TestNewPageResponse_NilListIsAnEmptyArray(t *testing.T) {
	var none []string

	out, err := json.Marshal(NewPageResponse(none, 0, 1, 20))
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}

	const want = `{"list":[],"total":0,"page":1,"page_size":20}`
	if string(out) != want {
		t.Errorf("NewPageResponse(nil) = %s, want %s", out, want)
	}
}

func TestNewPageResponse_KeepsItems(t *testing.T) {
	out, err := json.Marshal(NewPageResponse([]string{"a", "b"}, 7, 2, 2))
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}

	const want = `{"list":["a","b"],"total":7,"page":2,"page_size":2}`
	if string(out) != want {
		t.Errorf("NewPageResponse() = %s, want %s", out, want)
	}
}
