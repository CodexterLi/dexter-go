package common

import (
	"testing"
	"uuid"

	"github.com/gin-gonic/gin/binding"
)

func TestIDParam_BindUri(t *testing.T) {
	valid := uuid.NewV7()

	tests := []struct {
		name    string
		raw     string
		want    uuid.UUID
		wantErr bool
	}{
		{name: "uuid v7", raw: valid.String(), want: valid},
		{name: "upper case is accepted", raw: "0198F2B4-7C1A-7D3E-9A51-3F2B6C8D9E10", want: uuid.MustParse("0198f2b4-7c1a-7d3e-9a51-3f2b6c8d9e10")},
		{name: "nil uuid is rejected", raw: uuid.Nil().String(), wantErr: true},
		{name: "legacy integer id is rejected", raw: "123", wantErr: true},
		{name: "malformed", raw: "not-a-uuid", wantErr: true},
		{name: "empty", raw: "", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var param IDParam

			err := binding.Uri.BindUri(map[string][]string{"id": {tt.raw}}, &param)

			if tt.wantErr {
				if err == nil {
					t.Fatalf("BindUri(%q) error = nil, want error (got ID %s)", tt.raw, param.ID)
				}
				return
			}
			if err != nil {
				t.Fatalf("BindUri(%q) unexpected error: %v", tt.raw, err)
			}
			if param.ID != tt.want {
				t.Fatalf("ID = %s, want %s", param.ID, tt.want)
			}
		})
	}
}
