package mysql

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/jbeshir/bardic-torch/internal/datasources"
	"github.com/jbeshir/bardic-torch/internal/datasources/mysql/queries"
	"github.com/jbeshir/bardic-torch/internal/domain"
)

// errNotSlugAddressed is returned for a history request by slug for an entity type addressed otherwise.
var errNotSlugAddressed = errors.New("entity type is not addressed by slug")

// ListPublicHistory lists one page of the approved revisions of the public piece, person, term or event with
// slug, newest first, returning datasources.ErrNotFound if no public entity of entityType has the slug.
func (r *Repository) ListPublicHistory(
	ctx context.Context, entityType domain.SlugEntityType, slug string, page domain.Page,
) (domain.RevisionHistory, error) {
	var history domain.RevisionHistory
	err := r.readOnly(ctx, func(tx queries.DBTX) error {
		q := queries.New(tx)
		id, err := publicEntityID(ctx, q, entityType, slug)
		if err != nil {
			return err
		}
		history, err = loadHistory(ctx, q, entityType.EntityType(), id, page)
		return err
	})
	if err != nil {
		return domain.RevisionHistory{}, fmt.Errorf("listing public history of %s [%s]: %w", entityType, slug, err)
	}

	return history, nil
}

// ListPublicCollectionHistory lists one page of the approved revisions of the public collection with id, newest
// first, returning datasources.ErrNotFound if no public collection has the ID.
func (r *Repository) ListPublicCollectionHistory(
	ctx context.Context, id int64, page domain.Page,
) (domain.RevisionHistory, error) {
	var history domain.RevisionHistory
	err := r.readOnly(ctx, func(tx queries.DBTX) error {
		q := queries.New(tx)
		if _, err := q.GetPublicCollectionID(ctx, id); err != nil {
			return lookupError("collection", err)
		}
		var err error
		history, err = loadHistory(ctx, q, domain.EntityTypeCollection, id, page)
		return err
	})
	if err != nil {
		return domain.RevisionHistory{}, fmt.Errorf("listing public history of collection [%d]: %w", id, err)
	}

	return history, nil
}

// publicEntityID returns the ID of the public entity of entityType with slug.
func publicEntityID(
	ctx context.Context, q *queries.Queries, entityType domain.SlugEntityType, slug string,
) (int64, error) {
	var lookup func(context.Context, string) (int64, error)
	switch entityType {
	case domain.SlugEntityTypePiece:
		lookup = q.GetPublicPieceID
	case domain.SlugEntityTypePerson:
		lookup = q.GetPublicPersonID
	case domain.SlugEntityTypeTerm:
		lookup = q.GetPublicTermID
	case domain.SlugEntityTypeEvent:
		lookup = q.GetPublicEventID
	default:
		return 0, fmt.Errorf("%w [%s]", errNotSlugAddressed, entityType)
	}

	id, err := lookup(ctx, slug)
	if err != nil {
		return 0, lookupError(entityType.String(), err)
	}

	return id, nil
}

// loadHistory returns one page of the approved revisions of the entity of entityType with id, newest first.
func loadHistory(
	ctx context.Context, q *queries.Queries, entityType domain.EntityType, id int64, page domain.Page,
) (domain.RevisionHistory, error) {
	rows, err := q.ListApprovedRevisions(ctx, queries.ListApprovedRevisionsParams{
		EntityType: entityType, EntityID: someID(id), Limit: page.Limit, Offset: page.Offset})
	if err != nil {
		return domain.RevisionHistory{}, fmt.Errorf("fetching revisions: %w", err)
	}
	ids := make([]int64, 0, len(rows))
	for _, row := range rows {
		ids = append(ids, row.ID)
	}
	contributors, err := loadContributors(ctx, q, ids)
	if err != nil {
		return domain.RevisionHistory{}, err
	}
	revisions := convertRows(rows, func(row queries.ListApprovedRevisionsRow) domain.RevisionSummary {
		return revisionSummary(contributors, row.ID, row.Source, row.Summary, row.CreatedAt, row.AuthorDisplayName)
	})
	total, err := q.CountApprovedRevisions(ctx,
		queries.CountApprovedRevisionsParams{EntityType: entityType, EntityID: someID(id)})
	if err != nil {
		return domain.RevisionHistory{}, fmt.Errorf("fetching revision count: %w", err)
	}

	return domain.RevisionHistory{Revisions: revisions, Total: total}, nil
}

// loadContributors returns the contributors of each of the revisions, in order, by revision ID.
func loadContributors(ctx context.Context, q *queries.Queries, revisionIDs []int64) (map[int64][]string, error) {
	contributors := make(map[int64][]string)
	if len(revisionIDs) == 0 {
		return contributors, nil
	}
	rows, err := q.ListRevisionContributors(ctx, revisionIDs)
	if err != nil {
		return nil, fmt.Errorf("fetching contributors: %w", err)
	}
	for _, row := range rows {
		contributors[row.RevisionID] = append(contributors[row.RevisionID], row.Name)
	}

	return contributors, nil
}

func revisionSummary(
	contributors map[int64][]string, id int64, source domain.RevisionSource, summary string,
	createdAt time.Time, author sql.NullString,
) domain.RevisionSummary {
	revision := domain.RevisionSummary{
		ID:           id,
		Source:       source,
		Summary:      summary,
		Contributors: contributors[id],
		CreatedAt:    createdAt,
	}
	if author.Valid {
		revision.Author = &domain.RevisionAuthor{DisplayName: author.String}
	}

	return revision
}

// GetPublicRevision retrieves an approved revision of a public entity with its snapshot views, returning
// datasources.ErrNotFound if there is none with id. A snapshot that cannot be decoded fails the read.
func (r *Repository) GetPublicRevision(ctx context.Context, id int64) (domain.Revision, error) {
	var revision domain.Revision
	err := r.readOnly(ctx, func(tx queries.DBTX) error {
		q := queries.New(tx)
		row, err := getRevision(ctx, q, id)
		if err != nil {
			return err
		}
		if row.Status != domain.RevisionStatusApproved {
			return datasources.ErrNotFound
		}
		// This is decided before the revision's snapshots are decoded, so a revision of an entity that is not public
		// is not found whatever its snapshots hold.
		entity, err := loadVisibility(ctx, q, entityReferences(row.EntityType, row.EntityID))
		if err != nil {
			return err
		}
		if !holdsEntity(entity, row.EntityID.Int64) {
			return datasources.ErrNotFound
		}
		_, revision, err = loadRevisionView(ctx, q, row, entity, false)
		return err
	})
	if err != nil {
		return nil, fmt.Errorf("getting public revision [%d]: %w", id, err)
	}

	return revision, nil
}

// getRevision returns the revision id, or datasources.ErrNotFound.
func getRevision(ctx context.Context, q *queries.Queries, id int64) (queries.GetRevisionRow, error) {
	row, err := q.GetRevision(ctx, id)
	if err != nil {
		return queries.GetRevisionRow{}, lookupError("revision", err)
	}

	return row, nil
}

// holdsEntity reports whether vis, loaded for the entity id alone, holds it: whether the entity is public.
func holdsEntity(vis domain.SnapshotVisibility, id int64) bool {
	_, piece := vis.Pieces[id]
	_, person := vis.Persons[id]
	_, term := vis.Terms[id]
	_, collection := vis.Collections[id]
	_, event := vis.Events[id]

	return piece || person || term || collection || event
}

// loadRevisionView returns the views of a revision, as its author sees it or, if moderator, as a moderator does, and
// as the public sees it, which is nil if its entity is not public. entity is the visibility of its entity alone.
func loadRevisionView(
	ctx context.Context, q *queries.Queries, row queries.GetRevisionRow, entity domain.SnapshotVisibility,
	moderator bool,
) (domain.RevisionView, domain.Revision, error) {
	switch row.EntityType {
	case domain.EntityTypePiece:
		return views(loadEntityView(ctx, q, row, entity.Pieces, pieceSnapshots, moderator))
	case domain.EntityTypePerson:
		// A revision links to its own person's page, which a person who prefers no page has too.
		persons := map[int64]domain.PersonSummary{}
		if person, ok := entity.Persons[row.EntityID.Int64]; ok {
			person.NoLink = false
			persons[row.EntityID.Int64] = person
		}
		return views(loadEntityView(ctx, q, row, persons, personSnapshots(row.EntityID.Int64), moderator))
	case domain.EntityTypeTerm:
		return views(loadEntityView(ctx, q, row, entity.Terms, termSnapshots, moderator))
	case domain.EntityTypeCollection:
		collections := make(map[int64]domain.CollectionRef, len(entity.Collections))
		for id, collection := range entity.Collections {
			collections[id] = domain.CollectionRef{ID: collection.ID, Name: collection.Name}
		}
		return views(loadEntityView(ctx, q, row, collections, collectionSnapshots, moderator))
	case domain.EntityTypeEvent:
		return views(loadEntityView(ctx, q, row, entity.Events, eventSnapshots, moderator))
	default:
		return nil, nil, fmt.Errorf("%w [%s] of revision entity type", domain.ErrUnknownEnumValue, row.EntityType)
	}
}

// views returns a revision's view and its public form, nil if its entity is not public.
func views[E, S any](
	v domain.EntityRevisionView[E, S], err error,
) (domain.RevisionView, domain.Revision, error) {
	if err != nil {
		return nil, nil, err
	}
	if v.Entity == nil {
		return v, nil, nil
	}

	return v, v.Public(), nil
}

// entityReferences returns the references of the entity of entityType with id alone, none for no entity.
func entityReferences(entityType domain.EntityType, id sql.NullInt64) domain.SnapshotReferences {
	var refs domain.SnapshotReferences
	if !id.Valid {
		return refs
	}
	switch entityType {
	case domain.EntityTypePiece:
		refs.PieceIDs = append(refs.PieceIDs, id.Int64)
	case domain.EntityTypePerson:
		refs.PersonIDs = append(refs.PersonIDs, id.Int64)
	case domain.EntityTypeTerm:
		refs.TermIDs = append(refs.TermIDs, id.Int64)
	case domain.EntityTypeCollection:
		refs.CollectionIDs = append(refs.CollectionIDs, id.Int64)
	case domain.EntityTypeEvent:
		refs.EventIDs = append(refs.EventIDs, id.Int64)
	}

	return refs
}

// snapshotKind is how the documents of one entity type are turned into views: what they reference, and the view
// of one given the visibility of what it references.
type snapshotKind[D domain.Document, S any] struct {
	addReferences func(D, *domain.SnapshotReferences)
	view          func(D, domain.SnapshotVisibility) (S, error)
}

var (
	pieceSnapshots = snapshotKind[domain.PieceDocument, domain.PieceSnapshot]{
		addReferences: domain.PieceDocument.AddReferences,
		view: func(d domain.PieceDocument, vis domain.SnapshotVisibility) (domain.PieceSnapshot, error) {
			return domain.NewPieceSnapshot(d, vis), nil
		},
	}
	termSnapshots = snapshotKind[domain.TermDocument, domain.TermSnapshot]{
		addReferences: domain.TermDocument.AddReferences,
		view: func(d domain.TermDocument, vis domain.SnapshotVisibility) (domain.TermSnapshot, error) {
			return domain.NewTermSnapshot(d, vis), nil
		},
	}
	collectionSnapshots = snapshotKind[domain.CollectionDocument, domain.CollectionSnapshot]{
		addReferences: domain.CollectionDocument.AddReferences,
		view: func(d domain.CollectionDocument, vis domain.SnapshotVisibility) (domain.CollectionSnapshot, error) {
			return domain.NewCollectionSnapshot(d, vis), nil
		},
	}
	eventSnapshots = snapshotKind[domain.EventDocument, domain.EventSnapshot]{
		addReferences: func(domain.EventDocument, *domain.SnapshotReferences) {},
		view: func(d domain.EventDocument, _ domain.SnapshotVisibility) (domain.EventSnapshot, error) {
			return domain.NewEventSnapshot(d), nil
		},
	}
)

// personSnapshots are the views of the documents of the person personID, or of a new person if it is 0, who is
// shown as a person with a page.
func personSnapshots(personID int64) snapshotKind[domain.PersonDocument, domain.PersonSnapshot] {
	return snapshotKind[domain.PersonDocument, domain.PersonSnapshot]{
		addReferences: func(d domain.PersonDocument, refs *domain.SnapshotReferences) {
			d.AddReferences(personID, refs)
		},
		view: func(d domain.PersonDocument, vis domain.SnapshotVisibility) (domain.PersonSnapshot, error) {
			if personID == 0 {
				vis.Persons[0] = domain.PersonSummary{Name: d.Name}
			}
			return domain.NewPersonSnapshot(personID, d, vis)
		},
	}
}

// loadEntityView decodes a revision's snapshot, its base's and, for a moderator when the revision is stale, its
// entity's current revision's, loads the visibility of what they reference, and returns the revision with their
// views. entities are the public entities of the revision's type.
func loadEntityView[D domain.Document, E, S any](
	ctx context.Context, q *queries.Queries, row queries.GetRevisionRow, entities map[int64]E,
	kind snapshotKind[D, S], moderator bool,
) (domain.EntityRevisionView[E, S], error) {
	var view domain.EntityRevisionView[E, S]
	if entity, ok := entities[row.EntityID.Int64]; ok && row.EntityID.Valid {
		view.Entity = &entity
	}
	docs, err := loadRevisionDocuments[D](ctx, q, row, moderator)
	if err != nil {
		return view, err
	}
	vis, err := loadDocumentsVisibility(ctx, q, docs, kind)
	if err != nil {
		return view, err
	}
	if view.RevisionSummary, err = loadRevisionSummary(ctx, q, row); err != nil {
		return view, err
	}
	view.Status, view.ReviewNote, view.ReviewedAt = row.Status, stringPtr(row.ReviewNote), timePtr(row.ReviewedAt)
	if view.Snapshot, err = kind.view(docs[0].doc, vis); err != nil {
		return view, fmt.Errorf("snapshot: %w", err)
	}
	if view.Base, err = documentView(docs[1], kind, vis); err != nil {
		return view, err
	}
	if view.Current, err = documentView(docs[2], kind, vis); err != nil {
		return view, err
	}
	if moderator {
		view.AuthorUserID = stringPtr(row.AuthorUserID)
		view.PossibleDuplicates, err = loadNewEntityDuplicates(ctx, q, row, docs[0].doc)
	}

	return view, err
}

// loadDocumentsVisibility loads the visibility of what any of a revision's documents references.
func loadDocumentsVisibility[D domain.Document, S any](
	ctx context.Context, q *queries.Queries, docs [3]*revisionDocument[D], kind snapshotKind[D, S],
) (domain.SnapshotVisibility, error) {
	var refs domain.SnapshotReferences
	for _, d := range docs {
		if d != nil {
			kind.addReferences(d.doc, &refs)
		}
	}

	return loadVisibility(ctx, q, refs)
}

func loadRevisionSummary(
	ctx context.Context, q *queries.Queries, row queries.GetRevisionRow,
) (domain.RevisionSummary, error) {
	contributors, err := loadContributors(ctx, q, []int64{row.ID})
	if err != nil {
		return domain.RevisionSummary{}, err
	}

	return revisionSummary(contributors, row.ID, row.Source, row.Summary, row.CreatedAt, row.AuthorDisplayName), nil
}

// loadNewEntityDuplicates returns the public entities a pending revision of a new entity may duplicate, and nil for
// any other revision.
func loadNewEntityDuplicates[D domain.Document](
	ctx context.Context, q *queries.Queries, row queries.GetRevisionRow, doc D,
) ([]domain.DuplicateCandidate, error) {
	if row.EntityID.Valid || row.Status != domain.RevisionStatusPending {
		return nil, nil
	}

	return loadPossibleDuplicates(ctx, q, row.EntityType, document(doc))
}

// loadRevisionDocuments returns a revision's document, its base's (nil for none) and, for a moderator when the
// revision is stale, its entity's current revision's (nil otherwise).
func loadRevisionDocuments[D domain.Document](
	ctx context.Context, q *queries.Queries, row queries.GetRevisionRow, moderator bool,
) ([3]*revisionDocument[D], error) {
	var docs [3]*revisionDocument[D]
	var err error
	if docs[0], err = decodeRevision[D](row.ID, row.SnapshotJson); err != nil {
		return docs, err
	}
	if docs[1], err = loadBaseDocument[D](ctx, q, row.ID); err != nil {
		return docs, err
	}
	if moderator {
		docs[2], err = loadStaleCurrentDocument[D](ctx, q, row)
	}

	return docs, err
}

// revisionDocument is a revision's decoded snapshot.
type revisionDocument[D domain.Document] struct {
	id  int64
	doc D
}

// documentView returns the view of a revision's document, or nil for no revision.
func documentView[D domain.Document, S any](
	d *revisionDocument[D], kind snapshotKind[D, S], vis domain.SnapshotVisibility,
) (*domain.RevisionBase[S], error) {
	if d == nil {
		return nil, nil
	}
	view, err := kind.view(d.doc, vis)
	if err != nil {
		return nil, fmt.Errorf("snapshot [%d]: %w", d.id, err)
	}

	return &domain.RevisionBase[S]{ID: d.id, Snapshot: view}, nil
}

// loadBaseDocument returns the base of the revision with id, or nil if it has no base that is an approved revision of
// the same entity.
func loadBaseDocument[D domain.Document](
	ctx context.Context, q *queries.Queries, id int64,
) (*revisionDocument[D], error) {
	row, err := q.GetApprovedBaseRevision(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("fetching base revision: %w", err)
	}

	return decodeRevision[D](row.ID, row.SnapshotJson)
}

// loadStaleCurrentDocument returns the current revision of a revision's entity if the revision is stale, and nil
// otherwise.
func loadStaleCurrentDocument[D domain.Document](
	ctx context.Context, q *queries.Queries, row queries.GetRevisionRow,
) (*revisionDocument[D], error) {
	current, err := currentRevisionID(ctx, q, row.EntityType, row.EntityID)
	if err != nil || !domain.IsStale(int64Ptr(row.BaseRevisionID), current) {
		return nil, err
	}
	currentRow, err := getRevision(ctx, q, *current)
	if err != nil {
		return nil, fmt.Errorf("current revision [%d]: %w", *current, err)
	}

	return decodeRevision[D](*current, currentRow.SnapshotJson)
}

// currentRevisionID returns the current revision of the entity entityID of entityType, nil for none.
func currentRevisionID(
	ctx context.Context, q *queries.Queries, entityType domain.EntityType, entityID sql.NullInt64,
) (*int64, error) {
	if !entityID.Valid {
		return nil, nil
	}
	current, err := q.GetCurrentRevisionID(ctx, queries.GetCurrentRevisionIDParams{EntityType: string(entityType),
		ID: entityID.Int64})
	if err != nil {
		return nil, fmt.Errorf("fetching current revision: %w", err)
	}

	return int64Ptr(current), nil
}

func decodeRevision[D domain.Document](id int64, snapshot []byte) (*revisionDocument[D], error) {
	doc, err := domain.DecodeDocument[D](snapshot)
	if err != nil {
		return nil, fmt.Errorf("snapshot [%d]: %w", id, err)
	}

	return &revisionDocument[D]{id: id, doc: doc}, nil
}

// loadVisibility loads the current state of what refs references, running a query only for each kind of reference
// there is.
func loadVisibility(
	ctx context.Context, q *queries.Queries, refs domain.SnapshotReferences,
) (domain.SnapshotVisibility, error) {
	vis := domain.SnapshotVisibility{
		Pieces:      make(map[int64]domain.PieceSummary),
		Persons:     make(map[int64]domain.PersonSummary),
		Terms:       make(map[int64]domain.TermSummary),
		Collections: make(map[int64]domain.CollectionSummary),
		Events:      make(map[int64]domain.EventSummary),
		HiddenLinks: make(map[string]bool),
	}

	for _, kind := range []struct {
		ids  []int64
		load func(context.Context, *queries.Queries, []int64, domain.SnapshotVisibility) error
	}{
		{refs.PieceIDs, loadPieceVisibility},
		{refs.PersonIDs, loadPersonVisibility},
		{refs.TermIDs, loadTermVisibility},
		{refs.CollectionIDs, loadCollectionVisibility},
		{refs.EventIDs, loadEventVisibility},
	} {
		if len(kind.ids) == 0 {
			continue
		}
		if err := kind.load(ctx, q, kind.ids, vis); err != nil {
			return domain.SnapshotVisibility{}, err
		}
	}
	if err := loadLinkVisibility(ctx, q, refs.LinkURLs, vis); err != nil {
		return domain.SnapshotVisibility{}, err
	}

	return vis, nil
}

// loadPieceVisibility adds the public pieces among ids to vis.
func loadPieceVisibility(
	ctx context.Context, q *queries.Queries, ids []int64, vis domain.SnapshotVisibility,
) error {
	rows, err := q.ListPublicPiecesByID(ctx, ids)
	if err != nil {
		return fmt.Errorf("fetching referenced pieces: %w", err)
	}
	slugs := make([]string, 0, len(rows))
	for _, row := range rows {
		slugs = append(slugs, row.Slug)
	}
	creditNames, err := loadCreditNames(ctx, q, slugs)
	if err != nil {
		return err
	}
	for _, row := range rows {
		vis.Pieces[row.ID] = domain.PieceSummary{Slug: row.Slug, Title: row.Title, Kind: row.Kind,
			CreditNames: creditNames[row.Slug], ConservationStatus: row.ConservationStatus, IsStub: row.IsStub}
	}

	return nil
}

// loadPersonVisibility adds the public persons among ids to vis.
func loadPersonVisibility(
	ctx context.Context, q *queries.Queries, ids []int64, vis domain.SnapshotVisibility,
) error {
	rows, err := q.ListPublicPersonsByID(ctx, ids)
	if err != nil {
		return fmt.Errorf("fetching referenced persons: %w", err)
	}
	for _, row := range rows {
		vis.Persons[row.ID] = personSummary(row.Slug, row.Name, row.Kind, row.IsStub, row.Status)
	}

	return nil
}

// loadTermVisibility adds the public terms among ids to vis.
func loadTermVisibility(
	ctx context.Context, q *queries.Queries, ids []int64, vis domain.SnapshotVisibility,
) error {
	rows, err := q.ListPublicTermsByID(ctx, ids)
	if err != nil {
		return fmt.Errorf("fetching referenced terms: %w", err)
	}
	for _, row := range rows {
		vis.Terms[row.ID] = domain.TermSummary{Slug: row.Slug, Facet: row.Facet, DisplayName: row.DisplayName}
	}

	return nil
}

// loadCollectionVisibility adds the public collections among ids to vis.
func loadCollectionVisibility(
	ctx context.Context, q *queries.Queries, ids []int64, vis domain.SnapshotVisibility,
) error {
	rows, err := q.ListPublicCollectionsByID(ctx, ids)
	if err != nil {
		return fmt.Errorf("fetching referenced collections: %w", err)
	}
	for _, row := range rows {
		vis.Collections[row.ID] = domain.CollectionSummary{ID: row.ID, Name: row.Name, Kind: row.Kind,
			URL: stringPtr(row.Url)}
	}

	return nil
}

// loadEventVisibility adds the public events among ids to vis.
func loadEventVisibility(
	ctx context.Context, q *queries.Queries, ids []int64, vis domain.SnapshotVisibility,
) error {
	rows, err := q.ListPublicEventsByID(ctx, ids)
	if err != nil {
		return fmt.Errorf("fetching referenced events: %w", err)
	}
	for _, row := range rows {
		vis.Events[row.ID] = domain.EventSummary{Slug: row.Slug, Name: row.Name}
	}

	return nil
}

// loadLinkVisibility adds to vis which of the referenced URLs' normalized forms are hidden links'. A URL that
// does not normalize has no link, and is shown. Normalized URLs are ASCII, so none is refused by the ASCII column
// (MySQL error 3988).
func loadLinkVisibility(
	ctx context.Context, q *queries.Queries, urls []string, vis domain.SnapshotVisibility,
) error {
	normalized := make([]string, 0, len(urls))
	for _, url := range urls {
		if n, err := domain.NormalizeURL(url); err == nil {
			normalized = append(normalized, n)
		}
	}
	if len(normalized) == 0 {
		return nil
	}

	hidden, err := q.ListHiddenNormalizedURLs(ctx, normalized)
	if err != nil {
		return fmt.Errorf("fetching hidden links: %w", err)
	}
	for _, url := range hidden {
		vis.HiddenLinks[url] = true
	}

	return nil
}
