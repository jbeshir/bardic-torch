package mysql

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/jbeshir/bardic-torch/internal/datasources/mysql/queries"
	"github.com/jbeshir/bardic-torch/internal/domain"
)

// GetPublicCollection retrieves a public collection by ID with its public parent, children and region and the
// first of its citations, returning datasources.ErrNotFound if no public collection has the ID.
func (r *Repository) GetPublicCollection(ctx context.Context, id int64) (domain.Collection, error) {
	var collection domain.Collection
	err := r.readOnly(ctx, func(q *queries.Queries) error {
		var err error
		collection, err = loadCollection(ctx, q, id)
		return err
	})
	if err != nil {
		return domain.Collection{}, fmt.Errorf("getting public collection [%d]: %w", id, err)
	}

	return collection, nil
}

func loadCollection(ctx context.Context, q *queries.Queries, id int64) (domain.Collection, error) {
	row, err := q.GetPublicCollection(ctx, id)
	if err != nil {
		return domain.Collection{}, lookupError("collection", err)
	}

	collection := domain.Collection{UpdatedAt: row.UpdatedAt, DescriptionMD: stringPtr(row.DescriptionMd)}
	if collection.CollectionSummary, err = collectionSummary(row.ID, row.Name, row.Kind, row.Url); err != nil {
		return domain.Collection{}, err
	}
	if collection.Citations, err = loadCitations(ctx, q, id); err != nil {
		return domain.Collection{}, err
	}
	if collection.CitationsTotal, err = q.CountPublicCollectionCitations(ctx, someID(id)); err != nil {
		return domain.Collection{}, fmt.Errorf("fetching citation count: %w", err)
	}
	if row.RegionSlug.Valid {
		region, err := termSummary(row.RegionSlug.String, row.RegionFacet.TermsFacet, row.RegionDisplayName.String)
		if err != nil {
			return domain.Collection{}, err
		}
		collection.Region = &region
	}

	return collection, nil
}

// attachmentKey identifies the attachments of one link to one piece or person, which make one citation.
type attachmentKey struct {
	linkID   int64
	pieceID  sql.NullInt64
	personID sql.NullInt64
}

// loadCitations returns the first of a collection's citations, each with the roles its link is attached to its
// piece or person with.
func loadCitations(ctx context.Context, q *queries.Queries, collectionID int64) ([]domain.Citation, error) {
	rows, err := q.ListPublicCollectionCitations(ctx, queries.ListPublicCollectionCitationsParams{
		CollectionID: someID(collectionID), Limit: domain.MaxNestedListItems})
	if err != nil {
		return nil, fmt.Errorf("fetching citations: %w", err)
	}
	linkIDs := make([]int64, 0, len(rows))
	var slugs []string
	for _, row := range rows {
		linkIDs = append(linkIDs, row.LinkID)
		if row.PieceSlug.Valid {
			slugs = append(slugs, row.PieceSlug.String)
		}
	}
	creditNames, err := loadCreditNames(ctx, q, slugs)
	if err != nil {
		return nil, err
	}
	roles, err := loadAttachmentRoles(ctx, q, linkIDs)
	if err != nil {
		return nil, err
	}

	return convertRows(rows, func(row queries.ListPublicCollectionCitationsRow) (domain.Citation, error) {
		citation := domain.Citation{
			URL:     row.Url,
			Title:   stringPtr(row.Title),
			Locator: stringPtr(row.Locator),
			Roles:   roles[attachmentKey{linkID: row.LinkID, pieceID: row.PieceID, personID: row.PersonID}],
		}
		var err error
		citation.Piece, err = optionalPieceSummary(creditNames, row.PieceSlug, row.PieceTitle, row.PieceKind,
			row.PieceConservationStatus, row.PieceIsStub)
		if err != nil {
			return domain.Citation{}, err
		}
		citation.Person, err = optionalPersonSummary(row.PersonSlug, row.PersonName, row.PersonKind,
			row.PersonIsStub, row.PersonStatus)
		return citation, err
	})
}

// loadAttachmentRoles returns the roles of the links' attachments, in order.
func loadAttachmentRoles(
	ctx context.Context, q *queries.Queries, linkIDs []int64,
) (map[attachmentKey][]domain.LinkRole, error) {
	roles := make(map[attachmentKey][]domain.LinkRole)
	if len(linkIDs) == 0 {
		return roles, nil
	}
	rows, err := q.ListLinkAttachmentRoles(ctx, linkIDs)
	if err != nil {
		return nil, fmt.Errorf("fetching citation roles: %w", err)
	}
	for _, row := range rows {
		role, err := enumOf[domain.LinkRole](row.Role)
		if err != nil {
			return nil, err
		}
		key := attachmentKey{linkID: row.LinkID, pieceID: row.PieceID, personID: row.PersonID}
		roles[key] = append(roles[key], role)
	}

	return roles, nil
}
