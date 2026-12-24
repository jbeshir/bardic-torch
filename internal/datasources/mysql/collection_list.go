package mysql

import (
	"context"
	"database/sql"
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
	err := r.readOnly(ctx, func(q *queries.Queries) error {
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
	kinds := make([]queries.CollectionsKind, 0, len(query.Kinds))
	for _, kind := range query.Kinds {
		kinds = append(kinds, queries.CollectionsKind(kind))
	}
	anyKind := len(kinds) == 0
	var letter sql.NullString
	if query.Letter != nil {
		letter = sql.NullString{String: string(*query.Letter), Valid: true}
	}

	rows, err := q.ListPublicCollections(ctx, queries.ListPublicCollectionsParams{
		AnyKind: anyKind, Kinds: kinds, Letter: letter, Limit: query.Page.Limit, Offset: query.Page.Offset})
	if err != nil {
		return domain.CollectionList{}, fmt.Errorf("fetching collections: %w", err)
	}
	collections, err := convertRows(rows, func(row queries.ListPublicCollectionsRow) (domain.CollectionSummary, error) {
		return collectionSummary(row.ID, row.Name, row.Kind, row.Url)
	})
	if err != nil {
		return domain.CollectionList{}, err
	}

	countRows, err := q.CountPublicCollectionsByLetter(ctx,
		queries.CountPublicCollectionsByLetterParams{AnyKind: anyKind, Kinds: kinds})
	if err != nil {
		return domain.CollectionList{}, fmt.Errorf("fetching collection counts: %w", err)
	}
	letters, err := convertRows(countRows,
		func(row queries.CountPublicCollectionsByLetterRow) (domain.LetterCount, error) {
			return letterCount(row.SortLetter, row.Count)
		})
	if err != nil {
		return domain.CollectionList{}, err
	}

	return domain.CollectionList{
		Collections: collections, Letters: letters, Total: letterTotal(letters, query.Letter),
	}, nil
}
