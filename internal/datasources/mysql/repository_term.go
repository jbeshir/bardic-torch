package mysql

import (
	"context"
	"fmt"

	"github.com/jbeshir/bardic-torch/internal/datasources/mysql/queries"
	"github.com/jbeshir/bardic-torch/internal/domain"
)

// ListPublicTerms lists the public terms of facet, or of every facet if it is nil, in tree order: by facet, each
// parent before its children, and siblings by position, display name and ID. A term whose parent is not listed,
// being of another facet, is listed as a root.
func (r *Repository) ListPublicTerms(ctx context.Context, facet *domain.Facet) ([]domain.TermListItem, error) {
	var params queries.ListPublicTermsParams
	if facet != nil {
		params.Facet = queries.NullTermsFacet{TermsFacet: queries.TermsFacet(*facet), Valid: true}
	}

	var terms []domain.TermListItem
	err := r.readOnly(ctx, func(q *queries.Queries) error {
		rows, err := q.ListPublicTerms(ctx, params)
		if err != nil {
			return fmt.Errorf("fetching terms: %w", err)
		}
		ids := make([]int64, 0, len(rows))
		for _, row := range rows {
			ids = append(ids, row.ID)
		}
		counts, err := loadTermCounts(ctx, q, ids)
		if err != nil {
			return err
		}
		terms, err = termTree(rows, counts)
		return err
	})
	if err != nil {
		return nil, fmt.Errorf("listing public terms: %w", err)
	}

	return terms, nil
}

// GetPublicTerm retrieves a public term by slug with one page, members, of its pieces or persons, returning
// datasources.ErrNotFound if no public term has the slug.
func (r *Repository) GetPublicTerm(ctx context.Context, slug string, members domain.Page) (domain.Term, error) {
	var term domain.Term
	err := r.readOnly(ctx, func(q *queries.Queries) error {
		var err error
		term, err = loadTerm(ctx, q, slug, members)
		return err
	})
	if err != nil {
		return domain.Term{}, fmt.Errorf("getting public term [%s]: %w", slug, err)
	}

	return term, nil
}

// termTree orders rows, which are ordered by facet, position, display name and ID, so that each term comes
// right after its parent and its earlier siblings' subtrees, with its counts.
func termTree(
	rows []queries.ListPublicTermsRow, counts map[int64]domain.TermCounts,
) ([]domain.TermListItem, error) {
	listed := make(map[string]bool, len(rows))
	for _, row := range rows {
		listed[row.Slug] = true
	}

	var roots []int
	children := make(map[string][]int)
	for i, row := range rows {
		if row.ParentSlug.Valid && listed[row.ParentSlug.String] {
			children[row.ParentSlug.String] = append(children[row.ParentSlug.String], i)
		} else {
			roots = append(roots, i)
		}
	}

	ordered := make([]queries.ListPublicTermsRow, 0, len(rows))
	var visit func(i int)
	visit = func(i int) {
		ordered = append(ordered, rows[i])
		for _, child := range children[rows[i].Slug] {
			visit(child)
		}
	}
	for _, root := range roots {
		visit(root)
	}

	return convertRows(ordered, func(row queries.ListPublicTermsRow) (domain.TermListItem, error) {
		summary, err := termSummary(row.Slug, row.Facet, row.DisplayName)
		return domain.TermListItem{
			TermSummary: summary,
			Name:        row.Name,
			ParentSlug:  stringPtr(row.ParentSlug),
			TermCounts:  counts[row.ID],
		}, err
	})
}

func loadTerm(ctx context.Context, q *queries.Queries, slug string, members domain.Page) (domain.Term, error) {
	row, err := q.GetPublicTerm(ctx, slug)
	if err != nil {
		return domain.Term{}, lookupError("term", err)
	}

	term := domain.Term{UpdatedAt: row.UpdatedAt, Name: row.Name, DescriptionMD: stringPtr(row.DescriptionMd)}
	if term.TermSummary, err = termSummary(row.Slug, row.Facet, row.DisplayName); err != nil {
		return domain.Term{}, err
	}
	if term.Ancestors, err = loadTermAncestors(ctx, q, row.ID); err != nil {
		return domain.Term{}, err
	}
	if term.TermCounts, term.Children, err = loadTermChildren(ctx, q, row.ID); err != nil {
		return domain.Term{}, err
	}
	if row.RelatedSlug.Valid {
		related, err := termSummary(row.RelatedSlug.String, row.RelatedFacet.TermsFacet, row.RelatedDisplayName.String)
		if err != nil {
			return domain.Term{}, err
		}
		term.RelatedAffiliation = &related
	}
	if term.Facet == domain.FacetAffiliation {
		term.Persons, err = loadTermPersons(ctx, q, row.ID, members)
	} else {
		term.Pieces, err = loadTermPieces(ctx, q, row.ID, members)
	}
	if err != nil {
		return domain.Term{}, err
	}

	return term, nil
}

func loadTermAncestors(ctx context.Context, q *queries.Queries, termID int64) ([]domain.TermSummary, error) {
	rows, err := q.ListTermAncestors(ctx, termID)
	if err != nil {
		return nil, fmt.Errorf("fetching ancestors: %w", err)
	}

	return convertRows(rows, func(row queries.ListTermAncestorsRow) (domain.TermSummary, error) {
		return termSummary(row.Slug, row.Facet, row.DisplayName)
	})
}

// loadTermChildren returns the counts of a term, and its children with theirs.
func loadTermChildren(
	ctx context.Context, q *queries.Queries, termID int64,
) (domain.TermCounts, []domain.TermChild, error) {
	rows, err := q.ListPublicTermChildren(ctx, someID(termID))
	if err != nil {
		return domain.TermCounts{}, nil, fmt.Errorf("fetching children: %w", err)
	}
	ids := []int64{termID}
	for _, row := range rows {
		ids = append(ids, row.ID)
	}
	counts, err := loadTermCounts(ctx, q, ids)
	if err != nil {
		return domain.TermCounts{}, nil, err
	}
	children, err := convertRows(rows, func(row queries.ListPublicTermChildrenRow) (domain.TermChild, error) {
		summary, err := termSummary(row.Slug, row.Facet, row.DisplayName)
		return domain.TermChild{Term: summary, TermCounts: counts[row.ID]}, err
	})

	return counts[termID], children, err
}

func loadTermPieces(
	ctx context.Context, q *queries.Queries, termID int64, page domain.Page,
) ([]domain.PieceSummary, error) {
	rows, err := q.ListPublicTermPieces(ctx,
		queries.ListPublicTermPiecesParams{TermID: termID, Limit: page.Limit, Offset: page.Offset})
	if err != nil {
		return nil, fmt.Errorf("fetching pieces: %w", err)
	}
	slugs := make([]string, 0, len(rows))
	for _, row := range rows {
		slugs = append(slugs, row.Slug)
	}
	creditNames, err := loadCreditNames(ctx, q, slugs)
	if err != nil {
		return nil, err
	}

	return convertRows(rows, func(row queries.ListPublicTermPiecesRow) (domain.PieceSummary, error) {
		return pieceSummary(creditNames, row.Slug, row.Title, row.Kind, row.ConservationStatus, row.IsStub)
	})
}

func loadTermPersons(
	ctx context.Context, q *queries.Queries, termID int64, page domain.Page,
) ([]domain.PersonSummary, error) {
	rows, err := q.ListPublicTermPersons(ctx,
		queries.ListPublicTermPersonsParams{TermID: termID, Limit: page.Limit, Offset: page.Offset})
	if err != nil {
		return nil, fmt.Errorf("fetching persons: %w", err)
	}

	return convertRows(rows, func(row queries.ListPublicTermPersonsRow) (domain.PersonSummary, error) {
		kind, err := enumOf[domain.PersonKind](row.Kind)
		return domain.PersonSummary{Slug: row.Slug, Name: row.Name, Kind: kind, IsStub: row.IsStub}, err
	})
}

// Members a term count row counts, as ListPublicTermCounts labels them.
const (
	termCountPieces  = "piece"
	termCountPersons = "person"
)

// loadTermCounts returns the counts of the public terms with ids, by ID. A term with no members has no row, and
// so counts of 0. It runs no statement for no IDs.
func loadTermCounts(ctx context.Context, q *queries.Queries, ids []int64) (map[int64]domain.TermCounts, error) {
	counts := make(map[int64]domain.TermCounts, len(ids))
	if len(ids) == 0 {
		return counts, nil
	}
	rows, err := q.ListPublicTermCounts(ctx,
		queries.ListPublicTermCountsParams{PieceTermIds: ids, PersonTermIds: ids})
	if err != nil {
		return nil, fmt.Errorf("fetching term counts: %w", err)
	}

	for _, row := range rows {
		count := counts[row.TermID]
		switch row.Member {
		case termCountPieces:
			count.PieceCount = row.N
		case termCountPersons:
			count.PersonCount = row.N
		default:
			return nil, fmt.Errorf("unexpected term count member [%s]", row.Member)
		}
		counts[row.TermID] = count
	}

	return counts, nil
}
