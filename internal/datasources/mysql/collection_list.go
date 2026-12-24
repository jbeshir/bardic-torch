package mysql

import (
	"context"
	"fmt"

	"github.com/jbeshir/bardic-torch/internal/datasources"
	"github.com/jbeshir/bardic-torch/internal/datasources/mysql/queries"
	"github.com/jbeshir/bardic-torch/internal/domain"
)

// ListPublicCollections lists one page of the public collections matching query, by sort name and ID, with
// the total and the letter counts, in one read-only transaction.
func (r *Repository) ListPublicCollections(
	ctx context.Context, query datasources.CollectionQuery,
) (domain.CollectionList, error) {
	var list domain.CollectionList
	err := r.readOnly(ctx, func(tx queries.DBTX) error {
		q := queries.New(tx)
		var err error
		list, err = loadCollectionList(ctx, q, query)
		return err
	})
	if err != nil {
		return domain.CollectionList{}, fmt.Errorf("listing public collections: %w", err)
	}

	return list, nil
}

func loadCollectionList(
	ctx context.Context, q *queries.Queries, query datasources.CollectionQuery,
) (domain.CollectionList, error) {
	anyKind := len(query.Kinds) == 0
	params := queries.ListPublicCollectionsParams{AnyKind: anyKind, Kinds: query.Kinds,
		AnyLetter: query.Letter == nil, Limit: query.Page.Limit, Offset: query.Page.Offset}
	if query.Letter != nil {
		params.Letter = *query.Letter
	}
	rows, err := q.ListPublicCollections(ctx, params)
	if err != nil {
		return domain.CollectionList{}, fmt.Errorf("fetching collections: %w", err)
	}
	countRows, err := q.CountPublicCollectionsByLetter(ctx,
		queries.CountPublicCollectionsByLetterParams{AnyKind: anyKind, Kinds: query.Kinds})
	if err != nil {
		return domain.CollectionList{}, fmt.Errorf("fetching collection counts: %w", err)
	}

	letters := convertRows(countRows, func(row queries.CountPublicCollectionsByLetterRow) domain.LetterCount {
		return domain.LetterCount{Letter: row.SortLetter, Count: row.Count}
	})

	return domain.CollectionList{
		Collections: convertRows(rows, func(row queries.ListPublicCollectionsRow) domain.CollectionSummary {
			return domain.CollectionSummary{ID: row.ID, Name: row.Name, Kind: row.Kind, URL: stringPtr(row.Url)}
		}),
		Letters: letters,
		Total:   letterTotal(letters, query.Letter),
	}, nil
}
