package mysql

import (
	"context"
	"errors"
	"fmt"
	"testing"

	mysqldriver "github.com/go-sql-driver/mysql"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/jbeshir/bardic-torch/internal/datasources"
	"github.com/jbeshir/bardic-torch/internal/domain"
)

func TestPieceSearch_RelevanceNeedsSearch(t *testing.T) {
	t.Parallel()

	c := &catalogueReader{}
	c.pieceList(t.Context(), datasources.PieceQuery{Sort: domain.PieceSortRelevance})
	require.ErrorIs(t, c.err, errRelevanceWithoutSearch)
}

func TestPersonSearch_RelevanceNeedsSearch(t *testing.T) {
	t.Parallel()

	c := &catalogueReader{}
	c.personList(t.Context(), datasources.PersonQuery{Sort: domain.PersonSortRelevance})
	require.ErrorIs(t, c.err, errRelevanceWithoutSearch)
}

func TestQueryError(t *testing.T) {
	t.Parallel()

	timeout := &mysqldriver.MySQLError{Number: erQueryTimeout, Message: "maximum statement execution time exceeded"}
	require.ErrorIs(t, queryError(fmt.Errorf("wrapped: %w", timeout)), datasources.ErrQueryTimeout)
	require.ErrorIs(t, queryError(timeout), timeout, "the server's error is kept")

	other := &mysqldriver.MySQLError{Number: 1146, Message: "table does not exist"}
	require.NotErrorIs(t, queryError(other), datasources.ErrQueryTimeout)
	require.NotErrorIs(t, queryError(errors.New("connection refused")), datasources.ErrQueryTimeout)
	assert.NoError(t, queryError(nil))
}

func TestFetch_QueryTimeout(t *testing.T) {
	t.Parallel()

	// A sqlc read the server stops, under the session limit every connection has, is a timeout as a search's is.
	c := &catalogueReader{}
	fetch(t.Context(), c, "terms", func(context.Context, int) (int, error) {
		return 0, &mysqldriver.MySQLError{Number: erQueryTimeout, Message: "maximum statement execution time exceeded"}
	}, 0)
	require.ErrorIs(t, c.err, datasources.ErrQueryTimeout)

	c = &catalogueReader{}
	fetch(t.Context(), c, "terms", func(context.Context, int) (int, error) {
		return 0, errors.New("connection refused")
	}, 0)
	require.Error(t, c.err)
	require.NotErrorIs(t, c.err, datasources.ErrQueryTimeout)
}

func TestPrefixPattern(t *testing.T) {
	t.Parallel()

	assert.Equal(t, "the%", prefixPattern("the"))
	assert.Equal(t, "!!!%!_x%", prefixPattern("!%_x"))
	assert.Equal(t, `back\slash%`, prefixPattern(`back\slash`), "backslashes are ordinary with ESCAPE '!'")
}

func TestBooleanQuery(t *testing.T) {
	t.Parallel()

	assert.Equal(t, "+wild* +heron*", booleanQuery([]string{"wild", "heron"}))
}
