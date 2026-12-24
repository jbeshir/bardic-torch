package domain_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/jbeshir/bardic-torch/internal/domain"
)

func TestEnumScan(t *testing.T) {
	t.Parallel()

	for _, src := range []any{"poem", []byte("poem")} {
		var kind domain.PieceKind
		require.NoError(t, kind.Scan(src))
		assert.Equal(t, domain.PieceKindPoem, kind)
	}

	for _, src := range []any{"ballad", ""} {
		kind := domain.PieceKindSong
		require.ErrorIs(t, kind.Scan(src), domain.ErrUnknownEnumValue)
		assert.Equal(t, domain.PieceKindSong, kind, "a failed scan leaves the value")
	}

	var letter domain.Letter
	require.NoError(t, letter.Scan("Q"))
	assert.Equal(t, domain.Letter("Q"), letter)
	require.ErrorIs(t, letter.Scan("q"), domain.ErrUnknownEnumValue)

	var kind domain.PieceKind
	require.ErrorContains(t, kind.Scan(nil), "cannot scan")
	require.ErrorContains(t, kind.Scan(int64(1)), "cannot scan")
}
