package mysql

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/huandu/go-sqlbuilder"

	"github.com/jbeshir/bardic-torch/internal/datasources"
	"github.com/jbeshir/bardic-torch/internal/datasources/mysql/queries"
	"github.com/jbeshir/bardic-torch/internal/domain"
)

// ListPublicPersons searches the public persons, returning one page of them with the total and the letter
// counts. Persons who prefer no page are listed as stubs, match a query by name only, and match no role or
// affiliation filter. An affiliation slug that no public affiliation term has gives a
// datasources.UnknownTermError.
//
// Every statement runs in one read-only transaction, so the page and the counts agree.
func (r *Repository) ListPublicPersons(
	ctx context.Context, query datasources.PersonQuery,
) (domain.PersonList, error) {
	var list domain.PersonList
	err := r.readOnlyTx(ctx, func(tx queries.DBTX) error {
		var err error
		list, err = searchPersons(ctx, tx, query)
		return err
	})
	if err != nil {
		return domain.PersonList{}, fmt.Errorf("listing public persons: %w", err)
	}

	return list, nil
}

func searchPersons(
	ctx context.Context, tx queries.DBTX, query datasources.PersonQuery,
) (domain.PersonList, error) {
	if query.Sort == domain.PersonSortRelevance && query.Search == nil {
		return domain.PersonList{}, errRelevanceWithoutSearch
	}

	search := personSearch{query: query}
	if query.AffiliationSlug != nil {
		groups, err := loadTermGroups(ctx, queries.New(tx), []string{*query.AffiliationSlug}, true)
		if err != nil {
			return domain.PersonList{}, err
		}
		// The slug names one term, so it resolves to one group.
		search.affiliationIDs = groups[0].ids
	}
	persons, err := search.items(ctx, tx)
	if err != nil {
		return domain.PersonList{}, err
	}
	letters, err := search.letterCounts(ctx, tx)
	if err != nil {
		return domain.PersonList{}, err
	}

	return domain.PersonList{Persons: persons, Letters: letters, Total: letterTotal(letters, query.Letter)}, nil
}

// personSearch is a person search whose affiliation, if any, is resolved to affiliationIDs.
type personSearch struct {
	query          datasources.PersonQuery
	affiliationIDs []int64
}

// from returns a SELECT, without its columns, of the persons p matching every filter of the search. If the search
// has a query, m.score is how well the person's name or an alias matches it. The aliases of persons who prefer no
// page are not searched.
func (ps personSearch) from() *sqlbuilder.SelectBuilder {
	q := ps.query
	sb := sqlbuilder.MySQL.NewSelectBuilder()
	sb.From("persons p").Where("p.current_revision_id IS NOT NULL")
	if q.Search != nil {
		matched := matching(*q.Search,
			searchedText{table: "persons n", id: "n.id", columns: "n.name", prefixColumn: "n.name"},
			searchedText{table: "person_aliases a JOIN listed_persons ap ON ap.id = a.person_id", id: "a.person_id",
				columns: "a.name", prefixColumn: "a.name"})
		sb.Join(sb.BuilderAs(matched, "m"), "m.id = p.id")
	}
	if len(q.Kinds) > 0 {
		sb.Where(sb.In("p.kind", sqlbuilder.List(q.Kinds)))
	}
	if q.Stub != nil {
		sb.Where("(p.is_stub OR " + sb.EQ("p.status", string(domain.PersonStatusPrefersNoPage)) + ") = " + sb.Var(*q.Stub))
	}
	if len(q.Roles) > 0 || len(ps.affiliationIDs) > 0 {
		sb.Where("p.id IN (SELECT id FROM listed_persons)")
	}
	if len(q.Roles) > 0 {
		roles := sqlbuilder.MySQL.NewSelectBuilder()
		roles.Select("1").From("person_roles r").
			Where("r.person_id = p.id", roles.In("r.role", sqlbuilder.List(q.Roles)))
		sb.Where(sb.Exists(roles))
	}
	if len(ps.affiliationIDs) > 0 {
		sb.Where(sb.Exists(taggedWith("person_affiliations", "person_id", ps.affiliationIDs)))
	}
	if q.Letter != nil {
		sb.Where(sb.EQ("p.sort_letter", string(*q.Letter)))
	}

	return sb
}

// items returns the page of matching persons, by score if by relevance, then sort name and ID.
func (ps personSearch) items(ctx context.Context, tx queries.DBTX) ([]domain.PersonSummary, error) {
	sb := ps.from().Select("p.slug", "p.name", "p.kind", "p.status", "p.is_stub")
	if ps.query.Sort == domain.PersonSortRelevance {
		sb.OrderBy("m.score DESC")
	}
	sb.OrderBy("p.sort_name", "p.id").Limit(int(ps.query.Page.Limit)).Offset(int(ps.query.Page.Offset))

	return selectRows(ctx, tx, "persons", sb, func(rows *sql.Rows) (domain.PersonSummary, error) {
		var slug, name string
		var kind queries.PersonsKind
		var status queries.PersonsStatus
		var isStub bool
		if err := rows.Scan(&slug, &name, &kind, &status, &isStub); err != nil {
			return domain.PersonSummary{}, err
		}
		person, err := personSummary(slug, name, kind, isStub, status)
		// The list shows a person who prefers no page as a stub, but links to them.
		person.NoLink = false
		return person, err
	})
}

// letterCounts counts the matching persons by sort letter, ignoring the search's letter.
func (ps personSearch) letterCounts(ctx context.Context, tx queries.DBTX) ([]domain.LetterCount, error) {
	ps.query.Letter = nil
	sb := ps.from().Select("p.sort_letter", "COUNT(*)").GroupBy("p.sort_letter").OrderBy("p.sort_letter")

	return selectRows(ctx, tx, "person counts", sb, scanLetterCount)
}
