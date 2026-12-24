package mysql

import (
	"context"
	"database/sql"

	"github.com/huandu/go-sqlbuilder"

	"github.com/jbeshir/bardic-torch/internal/datasources/mysql/queries"
)

// RunSlowSearch runs, in a read-only transaction of db, a SELECT that takes far longer than the connections'
// execution time limit, as the searches run theirs.
func RunSlowSearch(ctx context.Context, db *sql.DB) error {
	return New(db).readOnlyTx(ctx, func(tx queries.DBTX) error {
		sb := sqlbuilder.MySQL.NewSelectBuilder()
		sb.Select("COUNT(*)").
			From("information_schema.columns a", "information_schema.columns b", "information_schema.columns c")
		_, err := selectRows(ctx, tx, "slow search", sb, func(rows *sql.Rows) (int64, error) {
			var n int64
			err := rows.Scan(&n)
			return n, err
		})
		return err
	})
}
