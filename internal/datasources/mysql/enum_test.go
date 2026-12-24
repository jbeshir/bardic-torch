package mysql

import (
	"testing"

	"github.com/jbeshir/bardic-torch/internal/datasources/mysql/queries"
	"github.com/jbeshir/bardic-torch/internal/domain"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestEnumOf(t *testing.T) {
	t.Parallel()

	facet, err := enumOf[domain.Facet](queries.TermsFacetMood)
	require.NoError(t, err)
	assert.Equal(t, domain.FacetMood, facet)

	// A column converted to the wrong domain type is an error, though the value is a valid one of the column.
	_, err = enumOf[domain.PieceKind](queries.TermsFacetMood)
	require.ErrorIs(t, err, domain.ErrUnknownEnumValue)

	_, err = enumOf[domain.PieceKind](queries.PiecesKind("ballad"))
	require.ErrorIs(t, err, domain.ErrUnknownEnumValue)
}
