package mysql

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strings"

	"github.com/huandu/go-sqlbuilder"

	"github.com/jbeshir/bardic-torch/internal/datasources"
	"github.com/jbeshir/bardic-torch/internal/datasources/mysql/queries"
	"github.com/jbeshir/bardic-torch/internal/domain"
)

// ListPublicPieces searches the public pieces, returning one page of them with the total and the facet counts.
// A term slug that no public piece term has gives a datasources.UnknownTermError.
//
// Every statement runs in one read-only transaction, so the page and the counts agree.
func (r *Repository) ListPublicPieces(ctx context.Context, query datasources.PieceQuery) (domain.PieceList, error) {
	var list domain.PieceList
	err := r.readOnlyTx(ctx, func(tx queries.DBTX) error {
		var err error
		list, err = searchPieces(ctx, tx, query)
		return err
	})
	if err != nil {
		return domain.PieceList{}, fmt.Errorf("listing public pieces: %w", err)
	}

	return list, nil
}

func searchPieces(ctx context.Context, tx queries.DBTX, query datasources.PieceQuery) (domain.PieceList, error) {
	if query.Sort == domain.PieceSortRelevance && query.Search == nil {
		return domain.PieceList{}, errRelevanceWithoutSearch
	}

	groups, err := loadTermGroups(ctx, queries.New(tx), query.TermSlugs, false)
	if err != nil {
		return domain.PieceList{}, err
	}
	search := pieceSearch{query: query, groups: groups}
	pieces, err := search.items(ctx, tx)
	if err != nil {
		return domain.PieceList{}, err
	}
	facets, err := search.facets(ctx, tx)
	if err != nil {
		return domain.PieceList{}, err
	}

	return domain.PieceList{Pieces: pieces, Facets: facets, Total: letterTotal(facets.Letters, query.Letter)}, nil
}

// pieceSearch is a piece search whose terms are resolved to groups.
type pieceSearch struct {
	query  datasources.PieceQuery
	groups []termGroup
}

// from returns a SELECT, without its columns, of the pieces p matching every filter of the search. If the search
// has a query, m.score is how well the piece matches it.
func (ps pieceSearch) from() *sqlbuilder.SelectBuilder {
	q := ps.query
	sb := sqlbuilder.MySQL.NewSelectBuilder()
	sb.From("pieces p").Where("p.current_revision_id IS NOT NULL")
	if q.Search != nil {
		matched := matching(*q.Search,
			searchedText{table: "pieces t", id: "t.id", columns: "t.title, t.notes_md", prefixColumn: "t.title"},
			searchedText{table: "piece_aliases a", id: "a.piece_id", columns: "a.text", prefixColumn: "a.text"})
		sb.Join(sb.BuilderAs(matched, "m"), "m.id = p.id")
	}
	if q.Stub != nil {
		sb.Where(sb.EQ("p.is_stub", *q.Stub))
	}
	for _, group := range ps.groups {
		sb.Where(sb.Exists(taggedWith("piece_terms", "piece_id", group.ids)))
	}
	if len(q.Kinds) > 0 {
		sb.Where(sb.In("p.kind", sqlbuilder.List(q.Kinds)))
	}
	if len(q.ConservationStatuses) > 0 {
		sb.Where(sb.In("p.conservation_status", sqlbuilder.List(q.ConservationStatuses)))
	}
	if q.Letter != nil {
		sb.Where(sb.EQ("p.sort_letter", string(*q.Letter)))
	}

	return sb
}

// items returns the page of matching pieces, by score if by relevance, then sort title and ID.
func (ps pieceSearch) items(ctx context.Context, tx queries.DBTX) ([]domain.PieceSummary, error) {
	sb := ps.from().Select("p.slug", "p.title", "p.kind", "p.conservation_status", "p.is_stub")
	if ps.query.Sort == domain.PieceSortRelevance {
		sb.OrderBy("m.score DESC")
	}
	sb.OrderBy("p.sort_title", "p.id").Limit(int(ps.query.Page.Limit)).Offset(int(ps.query.Page.Offset))

	pieces, err := selectRows(ctx, tx, "pieces", sb, func(rows *sql.Rows) (domain.PieceSummary, error) {
		var slug, title string
		var kind queries.PiecesKind
		var status queries.PiecesConservationStatus
		var isStub bool
		if err := rows.Scan(&slug, &title, &kind, &status, &isStub); err != nil {
			return domain.PieceSummary{}, err
		}
		return pieceSummary(nil, slug, title, kind, status, isStub)
	})
	if err != nil {
		return nil, err
	}

	slugs := make([]string, len(pieces))
	for i, p := range pieces {
		slugs[i] = p.Slug
	}
	names, err := loadCreditNames(ctx, queries.New(tx), slugs)
	if err != nil {
		return nil, err
	}
	for i := range pieces {
		pieces[i].CreditNames = names[pieces[i].Slug]
	}

	return pieces, nil
}

// facets counts the matching pieces by term, kind, conservation status and sort letter. Each count ignores the
// search's own filter on what it counts by, so that it says what choosing another value would find. Terms are in
// slug order, kinds and statuses in their ENUMs' order, and letters alphabetically after "0".
func (ps pieceSearch) facets(ctx context.Context, tx queries.DBTX) (domain.PieceFacets, error) {
	anyKind, anyStatus, anyLetter := ps, ps, ps
	anyKind.query.Kinds = nil
	anyStatus.query.ConservationStatuses = nil
	anyLetter.query.Letter = nil

	var facets domain.PieceFacets
	var err error
	if facets.Terms, err = ps.termCounts(ctx, tx); err != nil {
		return domain.PieceFacets{}, err
	}
	facets.Kinds, err = selectRows(ctx, tx, "piece counts by kind", anyKind.countBy("p.kind"),
		func(rows *sql.Rows) (domain.PieceKindCount, error) {
			var kind queries.PiecesKind
			var count domain.PieceKindCount
			err := rows.Scan(&kind, &count.Count)
			if err != nil {
				return count, err
			}
			count.Kind, err = enumOf[domain.PieceKind](kind)
			return count, err
		})
	if err != nil {
		return domain.PieceFacets{}, err
	}
	facets.ConservationStatuses, err = selectRows(ctx, tx, "piece counts by conservation status",
		anyStatus.countBy("p.conservation_status"),
		func(rows *sql.Rows) (domain.ConservationStatusCount, error) {
			var status queries.PiecesConservationStatus
			var count domain.ConservationStatusCount
			err := rows.Scan(&status, &count.Count)
			if err != nil {
				return count, err
			}
			count.ConservationStatus, err = enumOf[domain.ConservationStatus](status)
			return count, err
		})
	if err != nil {
		return domain.PieceFacets{}, err
	}
	facets.Letters, err = selectRows(ctx, tx, "piece counts by letter", anyLetter.countBy("p.sort_letter"),
		scanLetterCount)
	if err != nil {
		return domain.PieceFacets{}, err
	}

	return facets, nil
}

// countBy returns a SELECT of each value of column among the matching pieces with its count, in column's order.
func (ps pieceSearch) countBy(column string) *sqlbuilder.SelectBuilder {
	return ps.from().Select(column, "COUNT(*)").GroupBy(column).OrderBy(column)
}

// termCounts counts, for each public term of a piece facet, the matching pieces tagged with it or a descendant,
// ignoring the search's terms of that facet.
func (ps pieceSearch) termCounts(ctx context.Context, tx queries.DBTX) ([]domain.TermCount, error) {
	// Every filter applies to the terms of the facets the search does not filter on, so one query counts them all.
	otherThan := []domain.Facet{domain.FacetAffiliation}
	for _, group := range ps.groups {
		otherThan = append(otherThan, group.facet)
	}
	sb := ps.countByTerm()
	counts, err := selectRows(ctx, tx, "piece counts by term",
		sb.Where(sb.NotIn("t.facet", sqlbuilder.List(otherThan))), scanTermCount)
	if err != nil {
		return nil, err
	}

	for i, group := range ps.groups {
		anyOfFacet := ps
		anyOfFacet.groups = slices.Delete(slices.Clone(ps.groups), i, i+1)
		sb := anyOfFacet.countByTerm()
		facetCounts, err := selectRows(ctx, tx, "piece counts by term",
			sb.Where(sb.EQ("t.facet", string(group.facet))), scanTermCount)
		if err != nil {
			return nil, err
		}
		counts = append(counts, facetCounts...)
	}
	slices.SortFunc(counts, func(a, b domain.TermCount) int { return strings.Compare(a.Slug, b.Slug) })

	return counts, nil
}

// countByTerm returns a SELECT of each public term t that tags a matching piece, itself or by a descendant, with
// how many it tags.
func (ps pieceSearch) countByTerm() *sqlbuilder.SelectBuilder {
	return ps.from().Select("t.slug", "COUNT(DISTINCT p.id)").
		Join("piece_terms pt", "pt.piece_id = p.id").
		Join("term_ancestors ta", "ta.descendant_id = pt.term_id").
		Join("public_terms dt", "dt.id = ta.descendant_id").
		Join("terms t", "t.id = ta.ancestor_id").
		GroupBy("t.id", "t.slug")
}

func scanTermCount(rows *sql.Rows) (domain.TermCount, error) {
	var count domain.TermCount
	err := rows.Scan(&count.Slug, &count.Count)
	return count, err
}
