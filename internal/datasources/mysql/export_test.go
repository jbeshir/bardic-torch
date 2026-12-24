package mysql

import (
	"context"
	"database/sql"

	"github.com/huandu/go-sqlbuilder"
)

// RunSlowSearch runs, in a read-only transaction of db, a SELECT that takes far longer than the connections'
// execution time limit, as the searches run theirs.
func RunSlowSearch(ctx context.Context, db *sql.DB) error {
	return New(db).readOnly(ctx, func(c *catalogueReader) error {
		sb := sqlbuilder.MySQL.NewSelectBuilder()
		sb.Select("COUNT(*)").
			From("information_schema.columns a", "information_schema.columns b", "information_schema.columns c")
		selectRows(ctx, c, "slow search", sb, func(rows *sql.Rows) (int64, error) {
			var n int64
			err := rows.Scan(&n)
			return n, err
		})
		return c.err
	})
}
