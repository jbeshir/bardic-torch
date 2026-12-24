package mysql

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/jbeshir/bardic-torch/internal/datasources"
	"github.com/jbeshir/bardic-torch/internal/datasources/mysql/queries"
	"github.com/jbeshir/bardic-torch/internal/domain"
)

// GetPublicPiece retrieves a public piece by slug with everything its page shows, returning
// datasources.ErrNotFound if no public piece has the slug. Visibility is decided by the queries: unapproved
// entities, references to them and hidden links are filtered out in SQL.
func (r *Repository) GetPublicPiece(ctx context.Context, slug string) (domain.Piece, error) {
	var piece domain.Piece
	err := r.readOnly(ctx, func(tx queries.DBTX) error {
		q := queries.New(tx)
		var err error
		piece, err = loadPiece(ctx, q, slug)
		return err
	})
	if err != nil {
		return domain.Piece{}, fmt.Errorf("getting public piece [%s]: %w", slug, err)
	}

	return piece, nil
}

// GetPublicPerson retrieves a public person by slug, returning datasources.ErrNotFound if no public person has
// the slug. The profile of a person who prefers not to have a page is not read at all.
func (r *Repository) GetPublicPerson(ctx context.Context, slug string) (domain.Person, error) {
	var person domain.Person
	err := r.readOnly(ctx, func(tx queries.DBTX) error {
		q := queries.New(tx)
		var err error
		person, err = loadPerson(ctx, q, slug)
		return err
	})
	if err != nil {
		return domain.Person{}, fmt.Errorf("getting public person [%s]: %w", slug, err)
	}

	return person, nil
}

// readOnly runs f in one read-only transaction, so that the several queries of one read see one consistent snapshot.
// If the server stops one for running too long, the error wraps datasources.ErrQueryTimeout.
func (r *Repository) readOnly(ctx context.Context, f func(tx queries.DBTX) error) error {
	tx, err := r.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return fmt.Errorf("beginning read-only transaction: %w", unavailableIfDisconnected(err))
	}
	defer func() { _ = tx.Rollback() }()

	if err := f(tx); err != nil {
		return queryError(err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("committing read-only transaction: %w", err)
	}

	return nil
}

// lookupError returns datasources.ErrNotFound for no rows, and err described otherwise.
func lookupError(what string, err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return datasources.ErrNotFound
	}

	return fmt.Errorf("fetching %s: %w", what, err)
}

// convertRows converts each of rows. The result of no rows is empty, not nil.
func convertRows[R, T any](rows []R, convert func(R) T) []T {
	converted := make([]T, 0, len(rows))
	for _, row := range rows {
		converted = append(converted, convert(row))
	}

	return converted
}

// someID returns an ID as the type of the nullable ID columns.
func someID(id int64) sql.NullInt64 {
	return sql.NullInt64{Int64: id, Valid: true}
}

func loadPiece(ctx context.Context, q *queries.Queries, slug string) (domain.Piece, error) {
	row, err := q.GetPublicPiece(ctx, slug)
	if err != nil {
		return domain.Piece{}, lookupError("piece", err)
	}
	creditNames, err := loadCreditNames(ctx, q, []string{row.Slug})
	if err != nil {
		return domain.Piece{}, err
	}
	piece := domain.Piece{
		PieceSummary: domain.PieceSummary{Slug: row.Slug, Title: row.Title, Kind: row.Kind,
			CreditNames: creditNames[row.Slug], ConservationStatus: row.ConservationStatus, IsStub: row.IsStub},
		UpdatedAt:        row.UpdatedAt,
		NotesMD:          stringPtr(row.NotesMd),
		VersionNotesMD:   stringPtr(row.VersionNotesMd),
		LicensingStatus:  row.LicensingStatus,
		LicensingNotesMD: stringPtr(row.LicensingNotesMd),
	}
	if piece.Aliases, err = loadPieceAliases(ctx, q, row.ID); err != nil {
		return domain.Piece{}, err
	}
	if piece.Terms, err = loadPieceTerms(ctx, q, row.ID); err != nil {
		return domain.Piece{}, err
	}
	if piece.Credits, err = loadPieceCredits(ctx, q, row.ID); err != nil {
		return domain.Piece{}, err
	}
	if piece.Links, err = loadPieceLinks(ctx, q, row.ID); err != nil {
		return domain.Piece{}, err
	}

	return piece, nil
}

// maxCreditNames is how many credited persons a piece summary names.
const maxCreditNames = 5

// loadCreditNames returns the names of up to five public persons credited on each of the pieces with slugs, in
// credit order and without repeats, by piece slug.
func loadCreditNames(ctx context.Context, q *queries.Queries, slugs []string) (map[string][]string, error) {
	rows, err := q.ListPieceCreditNames(ctx, slugs)
	if err != nil {
		return nil, fmt.Errorf("fetching credit names: %w", err)
	}

	names := make(map[string][]string)
	seen := make(map[[2]string]bool)
	for _, row := range rows {
		key := [2]string{row.PieceSlug, row.PersonSlug}
		if seen[key] || len(names[row.PieceSlug]) == maxCreditNames {
			continue
		}
		seen[key] = true
		names[row.PieceSlug] = append(names[row.PieceSlug], row.PersonName)
	}

	return names, nil
}

// optionalPieceSummary returns the summary of a public piece from LEFT JOINed columns, with its credit names among
// creditNames (by piece slug), or nil if there is none.
func optionalPieceSummary(
	creditNames map[string][]string, slug, title sql.NullString, kind *domain.PieceKind,
	status *domain.ConservationStatus, isStub sql.NullBool,
) *domain.PieceSummary {
	if !slug.Valid {
		return nil
	}

	return &domain.PieceSummary{Slug: slug.String, Title: title.String, Kind: *kind,
		CreditNames: creditNames[slug.String], ConservationStatus: *status, IsStub: isStub.Bool}
}

// personSummary returns the summary of a public person where another entity refers to them: one who prefers no
// page is a stub, named without a link.
func personSummary(
	slug, name string, kind domain.PersonKind, isStub bool, status domain.PersonStatus,
) domain.PersonSummary {
	return domain.PersonSummary{Slug: slug, Name: name, Kind: kind, IsStub: domain.PersonIsStub(isStub, status),
		NoLink: status == domain.PersonStatusPrefersNoPage}
}

// optionalPersonSummary is personSummary for LEFT JOINed columns, returning nil if there is no person.
func optionalPersonSummary(
	slug, name sql.NullString, kind *domain.PersonKind, isStub sql.NullBool, status *domain.PersonStatus,
) *domain.PersonSummary {
	if !slug.Valid {
		return nil
	}
	summary := personSummary(slug.String, name.String, *kind, isStub.Bool, *status)

	return &summary
}

// optionalTermSummary returns the summary of a public term from LEFT JOINed columns, or nil if there is none.
func optionalTermSummary(slug sql.NullString, facet *domain.Facet, displayName sql.NullString) *domain.TermSummary {
	if !slug.Valid {
		return nil
	}

	return &domain.TermSummary{Slug: slug.String, Facet: *facet, DisplayName: displayName.String}
}

// optionalEventSummary returns the summary of a public event from LEFT JOINed columns, or nil if there is none.
func optionalEventSummary(slug, name sql.NullString) *domain.EventSummary {
	if !slug.Valid {
		return nil
	}

	return &domain.EventSummary{Slug: slug.String, Name: name.String}
}

func loadPieceAliases(ctx context.Context, q *queries.Queries, pieceID int64) ([]domain.PieceAlias, error) {
	rows, err := q.ListPieceAliases(ctx, pieceID)
	if err != nil {
		return nil, fmt.Errorf("fetching aliases: %w", err)
	}

	return convertRows(rows, func(row queries.ListPieceAliasesRow) domain.PieceAlias {
		return domain.PieceAlias(row)
	}), nil
}

func loadPieceTerms(ctx context.Context, q *queries.Queries, pieceID int64) ([]domain.TermSummary, error) {
	rows, err := q.ListPublicPieceTerms(ctx, pieceID)
	if err != nil {
		return nil, fmt.Errorf("fetching terms: %w", err)
	}

	return convertRows(rows, func(row queries.ListPublicPieceTermsRow) domain.TermSummary {
		return domain.TermSummary(row)
	}), nil
}

func loadPieceCredits(ctx context.Context, q *queries.Queries, pieceID int64) ([]domain.PieceCredit, error) {
	rows, err := q.ListPublicPieceCredits(ctx, pieceID)
	if err != nil {
		return nil, fmt.Errorf("fetching credits: %w", err)
	}

	return convertRows(rows, func(row queries.ListPublicPieceCreditsRow) domain.PieceCredit {
		return domain.PieceCredit{Role: row.Role, Attribution: row.Attribution, Certainty: row.Certainty,
			Person: optionalPersonSummary(row.PersonSlug, row.PersonName, row.PersonKind, row.PersonIsStub,
				row.PersonStatus)}
	}), nil
}

// loadLinks returns the visible links attached to a piece or a person, whichever of the IDs is not NULL, one Link per
// link in the order of its first attachment, with its roles in attachment order. It also returns the links' IDs, in
// the same order.
func loadLinks(
	ctx context.Context, q *queries.Queries, attachedTo queries.ListPublicLinksParams,
) ([]domain.Link, []int64, error) {
	rows, err := q.ListPublicLinks(ctx, attachedTo)
	if err != nil {
		return nil, nil, fmt.Errorf("fetching links: %w", err)
	}

	var (
		links []domain.Link
		ids   []int64
		index = make(map[int64]int)
	)
	for _, row := range rows {
		i, seen := index[row.ID]
		if !seen {
			i = len(links)
			index[row.ID] = i
			ids = append(ids, row.ID)
			links = append(links, linkOf(row))
		}
		links[i].Roles = append(links[i].Roles, row.Role)
	}

	return links, ids, nil
}

// linkOf returns the link of an attachment row, without its roles.
func linkOf(row queries.ListPublicLinksRow) domain.Link {
	link := domain.Link{
		URL:           row.Url,
		Title:         stringPtr(row.Title),
		Description:   stringPtr(row.Description),
		Platform:      stringPtr(row.Platform),
		PlaceType:     row.PlaceType,
		Locator:       stringPtr(row.Locator),
		Liveness:      row.Liveness,
		LastCheckedAt: timePtr(row.LastCheckedAt),
		ArchivedURL:   stringPtr(row.ArchivedUrl),
	}
	if row.CollectionID.Valid {
		link.Collection = &domain.CollectionRef{ID: row.CollectionID.Int64, Name: row.CollectionName.String}
	}

	return link
}

// loadPieceLinks returns the visible links of a piece, each with the piece's performances it records.
func loadPieceLinks(ctx context.Context, q *queries.Queries, pieceID int64) ([]domain.PieceLink, error) {
	links, linkIDs, err := loadLinks(ctx, q, queries.ListPublicLinksParams{PieceID: someID(pieceID)})
	if err != nil {
		return nil, err
	}
	rows, err := q.ListPublicPiecePerformances(ctx, someID(pieceID))
	if err != nil {
		return nil, fmt.Errorf("fetching performances: %w", err)
	}

	performanceIDs := make([]int64, 0, len(rows))
	for _, row := range rows {
		performanceIDs = append(performanceIDs, row.ID)
	}
	performers, err := loadPerformers(ctx, q, performanceIDs)
	if err != nil {
		return nil, err
	}

	byLink := make(map[int64][]domain.PiecePerformance)
	for _, row := range rows {
		byLink[row.LinkID] = append(byLink[row.LinkID], domain.PiecePerformance{
			Year:                int16Ptr(row.Year),
			Uploader:            stringPtr(row.Uploader),
			DescriptionVerbatim: row.DescriptionVerbatim,
			Event:               optionalEventSummary(row.EventSlug, row.EventName),
			Performers:          performers[row.ID],
		})
	}

	pieceLinks := make([]domain.PieceLink, 0, len(links))
	for i, link := range links {
		pieceLinks = append(pieceLinks, domain.PieceLink{Link: link, Performances: byLink[linkIDs[i]]})
	}

	return pieceLinks, nil
}

// loadPerformers returns the public performers of each of the performances, in position order, by performance ID.
func loadPerformers(
	ctx context.Context, q *queries.Queries, performanceIDs []int64,
) (map[int64][]domain.PersonSummary, error) {
	performers := make(map[int64][]domain.PersonSummary)
	if len(performanceIDs) == 0 {
		return performers, nil
	}
	rows, err := q.ListPublicPerformers(ctx, performanceIDs)
	if err != nil {
		return nil, fmt.Errorf("fetching performers: %w", err)
	}
	for _, row := range rows {
		performers[row.PerformanceID] = append(performers[row.PerformanceID],
			personSummary(row.Slug, row.Name, row.Kind, row.IsStub, row.Status))
	}

	return performers, nil
}

func loadPerson(ctx context.Context, q *queries.Queries, slug string) (domain.Person, error) {
	row, err := q.GetPublicPerson(ctx, slug)
	if err != nil {
		return domain.Person{}, lookupError("person", err)
	}

	person := domain.Person{
		UpdatedAt: row.UpdatedAt,
		PersonSummary: domain.PersonSummary{
			Slug:   row.Slug,
			Name:   row.Name,
			Kind:   row.Kind,
			IsStub: domain.PersonIsStub(row.IsStub, row.Status),
		},
		Status:  row.Status,
		NotesMD: stringPtr(row.NotesMd),
	}
	if row.Status != domain.PersonStatusPrefersNoPage {
		if person.Profile, err = loadPersonProfile(ctx, q, row); err != nil {
			return domain.Person{}, err
		}
	}

	return person, nil
}

func loadPersonProfile(
	ctx context.Context, q *queries.Queries, row queries.GetPublicPersonRow,
) (*domain.PersonProfile, error) {
	profile := &domain.PersonProfile{
		LicensingStatus:  row.LicensingStatus,
		LicensingNotesMD: stringPtr(row.LicensingNotesMd),
	}
	var err error
	if profile.Aliases, err = loadPersonAliases(ctx, q, row.ID); err != nil {
		return nil, err
	}
	if profile.Roles, err = q.ListPersonRoles(ctx, row.ID); err != nil {
		return nil, fmt.Errorf("fetching roles: %w", err)
	}
	if profile.Affiliations, err = loadAffiliations(ctx, q, row.ID); err != nil {
		return nil, err
	}
	profile.Links, _, err = loadLinks(ctx, q, queries.ListPublicLinksParams{PersonID: someID(row.ID)})
	if err != nil {
		return nil, err
	}
	if err := loadPersonActivity(ctx, q, row.ID, profile); err != nil {
		return nil, err
	}

	return profile, nil
}

// loadPersonActivity sets profile's works and performances, with their totals.
func loadPersonActivity(
	ctx context.Context, q *queries.Queries, personID int64, profile *domain.PersonProfile,
) error {
	works, err := q.ListPublicPersonWorks(ctx,
		queries.ListPublicPersonWorksParams{PersonID: someID(personID), Limit: domain.MaxNestedListItems})
	if err != nil {
		return fmt.Errorf("fetching works: %w", err)
	}
	performances, err := q.ListPublicPersonPerformances(ctx, queries.ListPublicPersonPerformancesParams{
		PerformerID: personID, AttachedPersonID: someID(personID), Limit: domain.MaxNestedListItems,
	})
	if err != nil {
		return fmt.Errorf("fetching performances: %w", err)
	}

	var slugs []string
	for _, work := range works {
		slugs = append(slugs, work.Slug)
	}
	for _, performance := range performances {
		if performance.PieceSlug.Valid {
			slugs = append(slugs, performance.PieceSlug.String)
		}
	}
	creditNames, err := loadCreditNames(ctx, q, slugs)
	if err != nil {
		return err
	}
	profile.Works = personWorks(creditNames, works)
	profile.Performances = personPerformances(creditNames, performances)

	if profile.WorksTotal, err = q.CountPublicPersonWorks(ctx, someID(personID)); err != nil {
		return fmt.Errorf("fetching work count: %w", err)
	}
	profile.PerformancesTotal, err = q.CountPublicPersonPerformances(ctx,
		queries.CountPublicPersonPerformancesParams{PerformerID: personID, AttachedPersonID: someID(personID)})
	if err != nil {
		return fmt.Errorf("fetching performance count: %w", err)
	}

	return nil
}

func loadPersonAliases(ctx context.Context, q *queries.Queries, personID int64) ([]domain.PersonAlias, error) {
	rows, err := q.ListPersonAliases(ctx, personID)
	if err != nil {
		return nil, fmt.Errorf("fetching aliases: %w", err)
	}

	return convertRows(rows, func(row queries.ListPersonAliasesRow) domain.PersonAlias {
		return domain.PersonAlias(row)
	}), nil
}

func loadAffiliations(ctx context.Context, q *queries.Queries, personID int64) ([]domain.TermSummary, error) {
	rows, err := q.ListPublicPersonAffiliations(ctx, personID)
	if err != nil {
		return nil, fmt.Errorf("fetching affiliations: %w", err)
	}

	return convertRows(rows, func(row queries.ListPublicPersonAffiliationsRow) domain.TermSummary {
		return domain.TermSummary(row)
	}), nil
}

func personWorks(creditNames map[string][]string, rows []queries.ListPublicPersonWorksRow) []domain.PersonWork {
	return convertRows(rows, func(row queries.ListPublicPersonWorksRow) domain.PersonWork {
		return domain.PersonWork{
			Piece: domain.PieceSummary{Slug: row.Slug, Title: row.Title, Kind: row.Kind,
				CreditNames: creditNames[row.Slug], ConservationStatus: row.ConservationStatus, IsStub: row.IsStub},
			Role:      row.Role,
			Certainty: row.Certainty,
		}
	})
}

func personPerformances(
	creditNames map[string][]string, rows []queries.ListPublicPersonPerformancesRow,
) []domain.PersonPerformance {
	return convertRows(rows, func(row queries.ListPublicPersonPerformancesRow) domain.PersonPerformance {
		return domain.PersonPerformance{
			Link: domain.PerformanceLink{
				URL: row.Url, Title: stringPtr(row.Title), Platform: stringPtr(row.Platform),
			},
			Year: int16Ptr(row.Year),
			Piece: optionalPieceSummary(creditNames, row.PieceSlug, row.PieceTitle, row.PieceKind,
				row.PieceConservationStatus, row.PieceIsStub),
			Event:               optionalEventSummary(row.EventSlug, row.EventName),
			DescriptionVerbatim: row.DescriptionVerbatim,
		}
	})
}
