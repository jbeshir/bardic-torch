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
	err := r.readOnly(ctx, func(c *catalogueReader) error {
		list = c.collectionList(ctx, query)
		return c.err
	})
	if err != nil {
		return domain.CollectionList{}, fmt.Errorf("listing public collections: %w", err)
	}

	return list, nil
}

func (c *catalogueReader) collectionList(
	ctx context.Context, query datasources.CollectionQuery,
) domain.CollectionList {
	kinds := make([]queries.CollectionsKind, 0, len(query.Kinds))
	for _, kind := range query.Kinds {
		kinds = append(kinds, queries.CollectionsKind(kind))
	}
	anyKind := len(kinds) == 0
	var letter sql.NullString
	if query.Letter != nil {
		letter = sql.NullString{String: string(*query.Letter), Valid: true}
	}

	list := domain.CollectionList{Collections: []domain.CollectionSummary{}}
	for _, row := range fetch(ctx, c, "collections", c.q.ListPublicCollections, queries.ListPublicCollectionsParams{
		AnyKind: anyKind, Kinds: kinds, Letter: letter, Limit: query.Page.Limit, Offset: query.Page.Offset,
	}) {
		list.Collections = append(list.Collections, c.collectionSummary(c.signedID(row.ID), row.Name, row.Kind, row.Url))
	}

	var counts []valueCount
	for _, row := range fetch(ctx, c, "collection counts", c.q.CountPublicCollectionsByLetter,
		queries.CountPublicCollectionsByLetterParams{AnyKind: anyKind, Kinds: kinds}) {
		counts = append(counts, valueCount{value: row.SortLetter, n: row.Count})
	}
	list.Letters = c.letterCounts(counts)
	list.Total = letterTotal(list.Letters, query.Letter)

	return list
}
