package postgres

import (
	"database/sql"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
)

func toPgTimestamptz(t time.Time) pgtype.Timestamptz {
	return pgtype.Timestamptz{Time: t, Valid: true}
}

func nullTimeToPgTimestamptz(t sql.NullTime) pgtype.Timestamptz {
	if !t.Valid {
		return pgtype.Timestamptz{}
	}
	return toPgTimestamptz(t.Time)
}

func pgTimestamptzToNullTime(t pgtype.Timestamptz) sql.NullTime {
	return sql.NullTime{
		Time:  t.Time,
		Valid: t.Valid,
	}
}
