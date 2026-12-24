package mysql

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	mysqldriver "github.com/go-sql-driver/mysql"
	"github.com/huandu/go-sqlbuilder"

	"github.com/jbeshir/bardic-torch/internal/datasources"
	"github.com/jbeshir/bardic-torch/internal/datasources/mysql/queries"
	"github.com/jbeshir/bardic-torch/internal/domain"
)

// The piece and person searches join, filter and sort by whichever parameters a request sets, so they are built
// with go-sqlbuilder; every other query is sqlc's. The builder takes expressions as strings: write them as
// constants, and pass every value through the builder (Var, In, EQ, ...), which makes it a ? placeholder.

// erQueryTimeout is MySQL's ER_QUERY_TIMEOUT: a statement exceeded its maximum execution time.
const erQueryTimeout = 3024

// queryError returns err, marked as datasources.ErrQueryTimeout if the server stopped the statement for running
// too long.
func queryError(err error) error {
	var mysqlErr *mysqldriver.MySQLError
	if errors.As(err, &mysqlErr) && mysqlErr.Number == erQueryTimeout {
		return fmt.Errorf("%w: %w", datasources.ErrQueryTimeout, err)
	}

	return err
}

// selectRows runs a built SELECT and returns scan's result for each row, in order, or nil if the reader has
// already failed. A failure fails the reader.
func selectRows[T any](
	ctx context.Context, c *catalogueReader, what string, sb *sqlbuilder.SelectBuilder,
	scan func(rows *sql.Rows) (T, error),
) []T {
	if c.err != nil {
		return nil
	}

	results, err := queryRows(ctx, c.tx, sb, scan)
	if err != nil {
		c.fail(fmt.Errorf("querying %s: %w", what, queryError(err)))
		return nil
	}

	return results
}

func queryRows[T any](
	ctx context.Context, tx *sql.Tx, sb *sqlbuilder.SelectBuilder, scan func(rows *sql.Rows) (T, error),
) ([]T, error) {
	text, args := sb.Build()
	rows, err := tx.QueryContext(ctx, text, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	results := []T{}
	for rows.Next() {
		result, err := scan(rows)
		if err != nil {
			return nil, err
		}
		results = append(results, result)
	}

	return results, rows.Err()
}

// errRelevanceWithoutSearch is returned for a list ordered by relevance with no search to be relevant to.
var errRelevanceWithoutSearch = errors.New("relevance order needs a search")

// valueCount is how many entries have value.
type valueCount struct {
	value string
	n     int64
}

func scanValueCount(rows *sql.Rows) (valueCount, error) {
	var count valueCount
	err := rows.Scan(&count.value, &count.n)
	return count, err
}

// letterCounts converts counts by sort letter, failing the reader if a stored letter is not one of the index's.
func (c *catalogueReader) letterCounts(counts []valueCount) []domain.LetterCount {
	letters := make([]domain.LetterCount, 0, len(counts))
	for _, count := range counts {
		letter, err := domain.ParseLetter(count.value)
		if err != nil {
			c.fail(fmt.Errorf("sort letter [%s]: %w", count.value, err))
		}
		letters = append(letters, domain.LetterCount{Letter: letter, Count: count.n})
	}

	return letters
}

// letterTotal returns how many of the counted entries a list filtered by letter, if it is set, holds.
func letterTotal(counts []domain.LetterCount, letter *domain.Letter) int64 {
	var total int64
	for _, count := range counts {
		if letter == nil || *letter == count.Letter {
			total += count.Count
		}
	}

	return total
}

// termGroup is the public terms of one facet a search filters on.
type termGroup struct {
	facet domain.Facet
	ids   []uint64
}

// termGroups resolves slugs to the public terms they name, affiliations or (if affiliations is false) terms of
// any other facet, grouped by facet in the ENUM's order. If a slug names no such term, it fails the reader with
// an UnknownTermError for the first such slug, in slugs' order.
func (c *catalogueReader) termGroups(ctx context.Context, slugs []string, affiliations bool) []termGroup {
	if len(slugs) == 0 {
		return nil
	}

	rows := fetch(ctx, c, "terms", c.q.ListPublicTermsBySlug,
		queries.ListPublicTermsBySlugParams{Slugs: slugs, Affiliations: affiliations})
	if c.err != nil {
		return nil
	}

	var groups []termGroup
	found := make(map[string]bool, len(rows))
	for _, row := range rows {
		found[row.Slug] = true
		facet := enumOf[domain.Facet](c, row.Facet)
		if len(groups) == 0 || groups[len(groups)-1].facet != facet {
			groups = append(groups, termGroup{facet: facet})
		}
		groups[len(groups)-1].ids = append(groups[len(groups)-1].ids, row.ID)
	}

	for _, slug := range slugs {
		if !found[slug] {
			c.fail(&datasources.UnknownTermError{Slug: slug})
			return nil
		}
	}

	return groups
}

// booleanQuery returns the FULLTEXT boolean-mode query matching text with a word starting with each of tokens.
// Tokens are letters, digits and underscores only, with combining marks removed (domain.SearchQuery), so they
// hold no boolean-mode operator.
func booleanQuery(tokens []string) string {
	required := make([]string, 0, len(tokens))
	for _, token := range tokens {
		required = append(required, "+"+token+"*")
	}

	return strings.Join(required, " ")
}

// likeEscaper escapes the LIKE wildcards and the escape character itself, which statements declare with
// ESCAPE '!' so that the pattern does not depend on the NO_BACKSLASH_ESCAPES SQL mode.
var likeEscaper = strings.NewReplacer("!", "!!", "%", "!%", "_", "!_")

// prefixPattern returns the LIKE pattern, with escape character !, matching text that starts with prefix.
func prefixPattern(prefix string) string {
	return likeEscaper.Replace(prefix) + "%"
}

// searchedText is text a search matches: the FULLTEXT-indexed columns of a table expression, whose id column is
// the matched entity's. A search with no tokens matches prefixColumn by prefix instead.
type searchedText struct {
	table        string
	id           string
	columns      string
	prefixColumn string
}

// matching selects (id, score) for each entity any of texts matches search for, with its best score. Prefix
// matches all score 0, so they are ordered by sort key.
func matching(search domain.SearchQuery, texts ...searchedText) *sqlbuilder.SelectBuilder {
	hits := make([]sqlbuilder.Builder, 0, len(texts))
	for _, text := range texts {
		sb := sqlbuilder.MySQL.NewSelectBuilder()
		score, condition := "0", text.prefixColumn+" LIKE "+sb.Var(prefixPattern(search.Text))+" ESCAPE '!'"
		if len(search.Tokens) > 0 {
			score = "MATCH (" + text.columns + ") AGAINST (" + sb.Var(booleanQuery(search.Tokens)) + " IN BOOLEAN MODE)"
			condition = score
		}
		hits = append(hits, sb.Select(text.id+" AS id", score+" AS score").From(text.table).Where(condition))
	}

	sb := sqlbuilder.MySQL.NewSelectBuilder()
	return sb.Select("hits.id", "MAX(hits.score) AS score").
		From(sb.BuilderAs(sqlbuilder.MySQL.NewUnionBuilder().UnionAll(hits...), "hits")).
		GroupBy("hits.id")
}

// taggedWith selects a row if the entity whose ID is the outer query's p.id is tagged, in table by its column
// entityID, with a public term that is one of termIDs or a descendant of one.
func taggedWith(table, entityID string, termIDs []uint64) *sqlbuilder.SelectBuilder {
	sb := sqlbuilder.MySQL.NewSelectBuilder()
	return sb.Select("1").
		From(table+" tag").
		Join("term_ancestors ta", "ta.descendant_id = tag.term_id").
		Join("public_terms dt", "dt.id = ta.descendant_id").
		Where("tag."+entityID+" = p.id", sb.In("ta.ancestor_id", sqlbuilder.List(termIDs)))
}
