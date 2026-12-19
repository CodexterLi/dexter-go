package postgres

import (
	"testing"
	"uuid"

	"github.com/jackc/pgx/v5/pgtype"
)

// TestUUIDCodec_RoundTrip guards the assumption the repositories rely on: pgx
// encodes and decodes the standard library uuid.UUID for PostgreSQL uuid
// columns out of the box (through its [16]byte underlying type), so no custom
// codec has to be registered on the connection pool.
func TestUUIDCodec_RoundTrip(t *testing.T) {
	tests := []struct {
		name   string
		format int16
	}{
		{name: "binary format", format: pgtype.BinaryFormatCode},
		{name: "text format", format: pgtype.TextFormatCode},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			typeMap := pgtype.NewMap()
			want := uuid.NewV7()

			encoded, err := typeMap.Encode(pgtype.UUIDOID, tt.format, want, nil)
			if err != nil {
				t.Fatalf("Encode() error = %v", err)
			}

			var got uuid.UUID
			if err := typeMap.Scan(pgtype.UUIDOID, tt.format, encoded, &got); err != nil {
				t.Fatalf("Scan() error = %v", err)
			}
			if got != want {
				t.Fatalf("round trip = %s, want %s", got, want)
			}
		})
	}
}

func TestUUIDCodec_TextEncodingIsCanonical(t *testing.T) {
	typeMap := pgtype.NewMap()
	id := uuid.MustParse("0198f2b4-7c1a-7d3e-9a51-3f2b6c8d9e10")

	encoded, err := typeMap.Encode(pgtype.UUIDOID, pgtype.TextFormatCode, id, nil)
	if err != nil {
		t.Fatalf("Encode() error = %v", err)
	}
	if string(encoded) != id.String() {
		t.Fatalf("text encoding = %q, want %q", encoded, id.String())
	}
}
