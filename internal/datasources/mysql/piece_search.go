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
	err := r.readOnly(ctx, func(c *catalogueReader) error {
		list = c.pieceList(ctx, query)
		return c.err
	})
	if err != nil {
		return domain.PieceList{}, fmt.Errorf("listing public pieces: %w", err)
	}

	return list, nil
}

func (c *catalogueReader) pieceList(ctx context.Context, query datasources.PieceQuery) domain.PieceList {
	if query.Sort == domain.PieceSortRelevance && query.Search == nil {
		c.fail(errRelevanceWithoutSearch)
		return domain.PieceList{}
	}

	search := pieceSearch{query: query, groups: c.termGroups(ctx, query.TermSlugs, false)}
	if c.err != nil {
		return domain.PieceList{}
	}
	list := domain.PieceList{Pieces: c.pieceSearchItems(ctx, search), Facets: c.pieceSearchFacets(ctx, search)}
	list.Total = letterTotal(list.Facets.Letters, query.Letter)

	return list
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

// pieceSearchItems returns the page of matching pieces, by score if by relevance, then sort title and ID.
func (c *catalogueReader) pieceSearchItems(ctx context.Context, search pieceSearch) []domain.PieceSummary {
	sb := search.from().Select("p.slug", "p.title", "p.kind", "p.conservation_status", "p.is_stub")
	if search.query.Sort == domain.PieceSortRelevance {
		sb.OrderBy("m.score DESC")
	}
	sb.OrderBy("p.sort_title", "p.id").Limit(int(search.query.Page.Limit)).Offset(int(search.query.Page.Offset))

	pieces := selectRows(ctx, c, "pieces", sb, func(rows *sql.Rows) (domain.PieceSummary, error) {
		var slug, title string
		var kind queries.PiecesKind
		var status queries.PiecesConservationStatus
		var isStub bool
		if err := rows.Scan(&slug, &title, &kind, &status, &isStub); err != nil {
			return domain.PieceSummary{}, err
		}
		return c.pieceSummary(nil, slug, title, kind, status, isStub), nil
	})

	slugs := make([]string, len(pieces))
	for i, p := range pieces {
		slugs[i] = p.Slug
	}
	names := c.creditNames(ctx, slugs)
	for i := range pieces {
		pieces[i].CreditNames = names[pieces[i].Slug]
	}

	return pieces
}

// pieceSearchFacets counts the matching pieces by term, kind, conservation status and sort letter. Each count
// ignores the search's own filter on what it counts by, so that it says what choosing another value would find.
// Terms are in slug order, kinds and statuses in their ENUMs' order, and letters alphabetically after "0".
func (c *catalogueReader) pieceSearchFacets(ctx context.Context, search pieceSearch) domain.PieceFacets {
	countBy := func(search pieceSearch, column string) []valueCount {
		return selectRows(ctx, c, "piece counts",
			search.from().Select(column, "COUNT(*)").GroupBy(column).OrderBy(column), scanValueCount)
	}

	anyKind, anyStatus, anyLetter := search, search, search
	anyKind.query.Kinds = nil
	anyStatus.query.ConservationStatuses = nil
	anyLetter.query.Letter = nil

	facets := domain.PieceFacets{
		Terms:                c.pieceTermCounts(ctx, search),
		Kinds:                []domain.PieceKindCount{},
		ConservationStatuses: []domain.ConservationStatusCount{},
		Letters:              c.letterCounts(countBy(anyLetter, "p.sort_letter")),
	}
	for _, count := range countBy(anyKind, "p.kind") {
		facets.Kinds = append(facets.Kinds, domain.PieceKindCount{
			Kind: enumOf[domain.PieceKind](c, queries.PiecesKind(count.value)), Count: count.n,
		})
	}
	for _, count := range countBy(anyStatus, "p.conservation_status") {
		facets.ConservationStatuses = append(facets.ConservationStatuses, domain.ConservationStatusCount{
			ConservationStatus: enumOf[domain.ConservationStatus](c, queries.PiecesConservationStatus(count.value)),
			Count:              count.n,
		})
	}

	return facets
}

// pieceTermCounts counts, for each public term of a piece facet, the matching pieces tagged with it or a
// descendant, ignoring the search's terms of that facet.
func (c *catalogueReader) pieceTermCounts(ctx context.Context, search pieceSearch) []domain.TermCount {
	countTerms := func(search pieceSearch, ofFacets func(sb *sqlbuilder.SelectBuilder) string) []valueCount {
		sb := search.from()
		sb.Select("t.slug", "COUNT(DISTINCT p.id)").
			Join("piece_terms pt", "pt.piece_id = p.id").
			Join("term_ancestors ta", "ta.descendant_id = pt.term_id").
			Join("public_terms dt", "dt.id = ta.descendant_id").
			Join("terms t", "t.id = ta.ancestor_id").
			Where(ofFacets(sb)).
			GroupBy("t.id", "t.slug")
		return selectRows(ctx, c, "piece term counts", sb, scanValueCount)
	}

	// Every filter applies to the terms of the facets the search does not filter on, so one query counts them all.
	otherThan := []domain.Facet{domain.FacetAffiliation}
	for _, group := range search.groups {
		otherThan = append(otherThan, group.facet)
	}
	counts := countTerms(search, func(sb *sqlbuilder.SelectBuilder) string {
		return sb.NotIn("t.facet", sqlbuilder.List(otherThan))
	})
	for i, group := range search.groups {
		anyOfFacet := search
		anyOfFacet.groups = slices.Delete(slices.Clone(search.groups), i, i+1)
		counts = append(counts, countTerms(anyOfFacet, func(sb *sqlbuilder.SelectBuilder) string {
			return sb.EQ("t.facet", string(group.facet))
		})...)
	}

	slices.SortFunc(counts, func(a, b valueCount) int { return strings.Compare(a.value, b.value) })
	terms := make([]domain.TermCount, 0, len(counts))
	for _, count := range counts {
		terms = append(terms, domain.TermCount{Slug: count.value, Count: count.n})
	}

	return terms
}
