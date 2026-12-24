package mysql

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strconv"

	"github.com/jbeshir/bardic-torch/internal/datasources"
	"github.com/jbeshir/bardic-torch/internal/datasources/mysql/queries"
	"github.com/jbeshir/bardic-torch/internal/domain"
)

// slugEntityTypes are the entity types addressed by slug.
var slugEntityTypes = map[domain.EntityType]domain.SlugEntityType{
	domain.EntityTypePiece: domain.SlugEntityTypePiece, domain.EntityTypePerson: domain.SlugEntityTypePerson,
	domain.EntityTypeTerm: domain.SlugEntityTypeTerm, domain.EntityTypeEvent: domain.SlugEntityTypeEvent,
}

// GetEditable returns the editable document of a public entity: the caller's own pending revision of it, or its
// current revision, in the editor format without hidden links.
func (r *Repository) GetEditable(
	ctx context.Context, entityType domain.EntityType, key, userID string,
) (datasources.Editable, error) {
	var editable datasources.Editable
	err := r.readOnly(ctx, func(tx queries.DBTX) error {
		q := queries.New(tx)
		id, err := editableEntityID(ctx, q, entityType, key)
		if err != nil {
			return err
		}
		var snapshot []byte
		pending, err := q.GetOwnPendingRevision(ctx, queries.GetOwnPendingRevisionParams{EntityType: entityType,
			EntityID: someID(id), AuthorUserID: sql.NullString{String: userID, Valid: true}})
		switch {
		case err == nil:
			editable.PendingRevisionID = &pending.ID
			editable.BaseRevisionID = pending.BaseRevisionID.Int64
			snapshot = pending.SnapshotJson
		case errors.Is(err, sql.ErrNoRows):
			current, err := currentRevisionID(ctx, q, entityType, someID(id))
			if err != nil {
				return err
			}
			row, err := getRevision(ctx, q, *current)
			if err != nil {
				return err
			}
			editable.BaseRevisionID = *current
			snapshot = row.SnapshotJson
		default:
			return fmt.Errorf("fetching pending revision: %w", err)
		}
		doc, err := decodeDocument(entityType, snapshot)
		if err != nil {
			return err
		}
		vis, err := loadVisibility(ctx, q, documentReferences(doc, id))
		if err != nil {
			return err
		}
		editable.Document = editorDocument(doc, vis)
		return nil
	})
	if err != nil {
		return datasources.Editable{}, fmt.Errorf("getting editable %s [%s]: %w", entityType, key, err)
	}

	return editable, nil
}

// editableEntityID returns the ID of the public entity of entityType with key, a slug or a collection's ID.
func editableEntityID(
	ctx context.Context, q *queries.Queries, entityType domain.EntityType, key string,
) (int64, error) {
	if t, ok := slugEntityTypes[entityType]; ok {
		return publicEntityID(ctx, q, t, key)
	}
	id, err := strconv.ParseInt(key, 10, 64)
	if entityType != domain.EntityTypeCollection || err != nil {
		return 0, datasources.ErrNotFound
	}
	found, err := q.GetPublicCollectionID(ctx, id)
	if err != nil {
		return 0, lookupError("collection", err)
	}

	return found, nil
}

// GetRevisionBase returns an approved revision of an entity of entityType, as a submission's base.
func (r *Repository) GetRevisionBase(
	ctx context.Context, entityType domain.EntityType, baseRevisionID int64,
) (datasources.RevisionBase, error) {
	var base datasources.RevisionBase
	err := r.readOnly(ctx, func(tx queries.DBTX) error {
		q := queries.New(tx)
		row, err := getRevision(ctx, q, baseRevisionID)
		if err != nil {
			return err
		}
		if row.Status != domain.RevisionStatusApproved || row.EntityType != entityType ||
			!row.EntityID.Valid {
			return datasources.ErrNotFound
		}
		doc, err := decodeDocument(row.EntityType, row.SnapshotJson)
		if err != nil {
			return err
		}
		base = datasources.RevisionBase{EntityID: row.EntityID.Int64, Document: doc}
		return nil
	})
	if err != nil {
		return datasources.RevisionBase{}, fmt.Errorf("getting base revision [%d]: %w", baseRevisionID, err)
	}

	return base, nil
}

// documentReferences returns what a document of the entity entityID references.
func documentReferences(doc document, entityID int64) domain.SnapshotReferences {
	var refs domain.SnapshotReferences
	switch d := doc.(type) {
	case domain.PieceDocument:
		d.AddReferences(&refs)
	case domain.PersonDocument:
		d.AddReferences(entityID, &refs)
	case domain.TermDocument:
		d.AddReferences(&refs)
	case domain.CollectionDocument:
		d.AddReferences(&refs)
	}

	return refs
}

// editorDocument returns a document in the editor format, its references by the slugs vis holds and without the
// links vis holds hidden.
func editorDocument(doc document, vis domain.SnapshotVisibility) any {
	s := domain.Slugs{Pieces: map[int64]string{}, Persons: map[int64]string{}, Terms: map[int64]string{},
		Events: map[int64]string{}}
	for id, p := range vis.Pieces {
		s.Pieces[id] = p.Slug
	}
	for id, p := range vis.Persons {
		s.Persons[id] = p.Slug
	}
	for id, t := range vis.Terms {
		s.Terms[id] = t.Slug
	}
	for id, e := range vis.Events {
		s.Events[id] = e.Slug
	}
	hidden := func(url string) bool {
		normalized, err := domain.NormalizeURL(url)
		return err == nil && vis.HiddenLinks[normalized]
	}

	switch d := doc.(type) {
	case domain.PieceDocument:
		d.Links = slices.DeleteFunc(d.Links, func(l domain.DocPieceLink) bool { return hidden(l.URL) })
		return d.ToEditor(s)
	case domain.PersonDocument:
		d.Links = slices.DeleteFunc(d.Links, func(l domain.DocPersonLink) bool { return hidden(l.URL) })
		return d.ToEditor(s)
	case domain.TermDocument:
		return d.ToEditor(s)
	case domain.CollectionDocument:
		return d.ToEditor(s)
	case domain.EventDocument:
		return d.ToEditor(s)
	}

	return nil
}

// ResolveReferences returns the IDs of the public entities with the slugs refs holds.
func (r *Repository) ResolveReferences(
	ctx context.Context, refs domain.SlugReferences,
) (domain.IDs, error) {
	ids := domain.IDs{Pieces: map[string]int64{}, Persons: map[string]int64{}, Terms: map[string]int64{},
		Events: map[string]int64{}}
	err := r.readOnly(ctx, func(tx queries.DBTX) error {
		q := queries.New(tx)
		pieces, err := q.ListPublicPieceIDsBySlug(ctx, refs.Pieces)
		if err != nil {
			return fmt.Errorf("fetching pieces: %w", err)
		}
		for _, row := range pieces {
			ids.Pieces[row.Slug] = row.ID
		}
		persons, err := q.ListPublicPersonIDsBySlug(ctx, refs.Persons)
		if err != nil {
			return fmt.Errorf("fetching persons: %w", err)
		}
		for _, row := range persons {
			ids.Persons[row.Slug] = row.ID
		}
		terms, err := q.ListPublicTermIDsBySlug(ctx, refs.Terms)
		if err != nil {
			return fmt.Errorf("fetching terms: %w", err)
		}
		for _, row := range terms {
			ids.Terms[row.Slug] = row.ID
		}
		events, err := q.ListPublicEventIDsBySlug(ctx, refs.Events)
		if err != nil {
			return fmt.Errorf("fetching events: %w", err)
		}
		for _, row := range events {
			ids.Events[row.Slug] = row.ID
		}
		return nil
	})
	if err != nil {
		return domain.IDs{}, fmt.Errorf("resolving references: %w", err)
	}

	return ids, nil
}

// ValidationContext returns every term and every collection, for validating a document of the entity
// entityID.
func (r *Repository) ValidationContext(ctx context.Context, entityID int64) (domain.ValidationContext, error) {
	var vctx domain.ValidationContext
	err := r.readOnly(ctx, func(tx queries.DBTX) error {
		q := queries.New(tx)
		var err error
		vctx, err = validationContext(ctx, q, entityID)
		return err
	})

	return vctx, err
}

func validationContext(ctx context.Context, q *queries.Queries, entityID int64) (domain.ValidationContext, error) {
	terms, err := q.ListTerms(ctx)
	if err != nil {
		return domain.ValidationContext{}, fmt.Errorf("listing terms: %w", err)
	}
	collections, err := q.ListCollectionIDs(ctx)
	if err != nil {
		return domain.ValidationContext{}, fmt.Errorf("listing collections: %w", err)
	}
	vctx := domain.ValidationContext{ID: entityID, Terms: make(map[int64]domain.TermInfo, len(terms)),
		Collections: make(map[int64]bool, len(collections))}
	for _, t := range terms {
		vctx.Terms[t.ID] = domain.TermInfo{Facet: t.Facet, ParentID: int64Ptr(t.ParentID),
			Name: t.Name}
	}
	for _, id := range collections {
		vctx.Collections[id] = true
	}

	return vctx, nil
}

// DuplicateCandidates returns the public entities of entityType (terms of facet) with the duplicate keys of their
// current documents.
func (r *Repository) DuplicateCandidates(
	ctx context.Context, entityType domain.EntityType, facet domain.Facet,
) ([]domain.DuplicateCandidate, error) {
	var candidates []domain.DuplicateCandidate
	err := r.readOnly(ctx, func(tx queries.DBTX) error {
		q := queries.New(tx)
		var err error
		candidates, err = loadDuplicateCandidates(ctx, q, entityType, facet)
		return err
	})
	if err != nil {
		return nil, fmt.Errorf("listing duplicate candidates: %w", err)
	}

	return candidates, nil
}

func loadDuplicateCandidates(
	ctx context.Context, q *queries.Queries, entityType domain.EntityType, facet domain.Facet,
) ([]domain.DuplicateCandidate, error) {
	rows, err := q.ListCurrentDocuments(ctx, entityType)
	if err != nil {
		return nil, fmt.Errorf("fetching current documents: %w", err)
	}
	var refs domain.SnapshotReferences
	for _, row := range rows {
		r := entityReferences(entityType, row.EntityID)
		refs.PieceIDs = append(refs.PieceIDs, r.PieceIDs...)
		refs.PersonIDs = append(refs.PersonIDs, r.PersonIDs...)
		refs.TermIDs = append(refs.TermIDs, r.TermIDs...)
		refs.CollectionIDs = append(refs.CollectionIDs, r.CollectionIDs...)
		refs.EventIDs = append(refs.EventIDs, r.EventIDs...)
	}
	vis, err := loadVisibility(ctx, q, refs)
	if err != nil {
		return nil, err
	}

	var candidates []domain.DuplicateCandidate
	for _, row := range rows {
		doc, err := decodeDocument(entityType, row.SnapshotJson)
		if err != nil {
			return nil, err
		}
		candidate, ok := duplicateCandidate(entityType, doc, row.EntityID.Int64, vis, facet)
		if ok {
			candidates = append(candidates, candidate)
		}
	}

	return candidates, nil
}

// duplicateCandidate returns the current document of the entity id of entityType as a candidate, if the entity
// is public (and a term of facet).
func duplicateCandidate(
	entityType domain.EntityType, doc document, id int64, vis domain.SnapshotVisibility, facet domain.Facet,
) (domain.DuplicateCandidate, bool) {
	var slug, name string
	var public, noPage bool
	switch d := doc.(type) {
	case domain.PieceDocument:
		name, slug = d.Title, vis.Pieces[id].Slug
	case domain.PersonDocument:
		name, slug, noPage = d.Name, vis.Persons[id].Slug, d.Status == domain.PersonStatusPrefersNoPage
	case domain.TermDocument:
		if d.Facet == facet {
			name, slug = d.Name, vis.Terms[id].Slug
		}
	case domain.CollectionDocument:
		name, public = d.Name, vis.Collections[id].ID != 0
	case domain.EventDocument:
		name, slug = d.Name, vis.Events[id].Slug
	}
	candidate := domain.DuplicateCandidate{EntityType: entityType, Name: name,
		Keys: doc.DuplicateKeys(), PrefersNoPage: noPage}
	if slug != "" {
		candidate.Slug = &slug
	} else {
		candidate.CollectionID = &id
	}

	return candidate, public || slug != ""
}

// loadPossibleDuplicates returns the public entities a new entity's document may duplicate.
func loadPossibleDuplicates(
	ctx context.Context, q *queries.Queries, entityType domain.EntityType, doc document,
) ([]domain.DuplicateCandidate, error) {
	var facet domain.Facet
	if term, ok := doc.(domain.TermDocument); ok {
		facet = term.Facet
	}
	candidates, err := loadDuplicateCandidates(ctx, q, entityType, facet)
	if err != nil {
		return nil, err
	}

	return domain.MatchDuplicates(doc.DuplicateKeys(), candidates), nil
}

// ListMyRevisions lists one page of a user's revisions, of a status if one is given, newest first.
func (r *Repository) ListMyRevisions(
	ctx context.Context, userID string, status *domain.RevisionStatus, page domain.Page,
) (domain.RevisionList, error) {
	author := sql.NullString{String: userID, Valid: true}
	var list domain.RevisionList
	err := r.readOnly(ctx, func(tx queries.DBTX) error {
		q := queries.New(tx)
		rows, err := q.ListAuthorRevisions(ctx, queries.ListAuthorRevisionsParams{
			AuthorUserID: author, Status: status, Limit: page.Limit, Offset: page.Offset})
		if err != nil {
			return fmt.Errorf("fetching revisions: %w", err)
		}
		for _, row := range rows {
			item := revisionListItem(row.ID, row.EntityType, row.EntityID, row.BaseRevisionID,
				row.CurrentRevisionID, row.EntitySlug, row.EntityName)
			item.Status, item.Summary, item.CreatedAt = row.Status, row.Summary, row.CreatedAt
			item.ReviewNote, item.ReviewedAt = stringPtr(row.ReviewNote), timePtr(row.ReviewedAt)
			list.Revisions = append(list.Revisions, item)
		}
		list.Total, err = q.CountAuthorRevisions(ctx,
			queries.CountAuthorRevisionsParams{AuthorUserID: author, Status: status})
		if err != nil {
			return fmt.Errorf("counting revisions: %w", err)
		}
		return nil
	})
	if err != nil {
		return domain.RevisionList{}, fmt.Errorf("listing revisions of [%s]: %w", userID, err)
	}

	return list, nil
}

// ListModerationQueue lists one page of the pending revisions, oldest first.
func (r *Repository) ListModerationQueue(ctx context.Context, page domain.Page) (domain.RevisionList, error) {
	var list domain.RevisionList
	err := r.readOnly(ctx, func(tx queries.DBTX) error {
		q := queries.New(tx)
		rows, err := q.ListPendingRevisions(ctx,
			queries.ListPendingRevisionsParams{Limit: page.Limit, Offset: page.Offset})
		if err != nil {
			return fmt.Errorf("fetching pending revisions: %w", err)
		}
		for _, row := range rows {
			item := revisionListItem(row.ID, row.EntityType, row.EntityID, row.BaseRevisionID,
				row.CurrentRevisionID, row.EntitySlug, row.EntityName)
			item.Status, item.Summary, item.CreatedAt = domain.RevisionStatusPending, row.Summary, row.CreatedAt
			item.Author = &domain.RevisionAuthorAccount{UserID: row.AuthorUserID.String,
				DisplayName: row.AuthorDisplayName}
			list.Revisions = append(list.Revisions, item)
		}
		if list.Total, err = q.CountPendingRevisions(ctx); err != nil {
			return fmt.Errorf("counting pending revisions: %w", err)
		}
		return nil
	})
	if err != nil {
		return domain.RevisionList{}, fmt.Errorf("listing the moderation queue: %w", err)
	}

	return list, nil
}

// revisionListItem returns a listed revision with its entity, nil for a new entity's revision.
func revisionListItem(
	id int64, entityType domain.EntityType, entityID, base, current sql.NullInt64, slug, name string,
) domain.RevisionListItem {
	item := domain.RevisionListItem{ID: id, EntityType: entityType,
		IsStale: domain.IsStale(int64Ptr(base), int64Ptr(current))}
	if entityID.Valid {
		item.Entity = &domain.RevisionEntity{Name: name}
		if entityType == domain.EntityTypeCollection {
			item.Entity.CollectionID = &entityID.Int64
		} else {
			item.Entity.Slug = &slug
		}
	}

	return item
}

// GetMyRevision returns a user's revision as its author sees it.
func (r *Repository) GetMyRevision(ctx context.Context, userID string, id int64) (domain.RevisionView, error) {
	var view domain.RevisionView
	err := r.readOnly(ctx, func(tx queries.DBTX) error {
		q := queries.New(tx)
		row, err := getRevision(ctx, q, id)
		if err != nil {
			return err
		}
		if !row.AuthorUserID.Valid || row.AuthorUserID.String != userID {
			return datasources.ErrNotFound
		}
		entity, err := loadVisibility(ctx, q, entityReferences(row.EntityType, row.EntityID))
		if err != nil {
			return err
		}
		view, _, err = loadRevisionView(ctx, q, row, entity, false)
		return err
	})
	if err != nil {
		return nil, fmt.Errorf("getting revision [%d] of [%s]: %w", id, userID, err)
	}

	return view, nil
}

// GetModerationRevision returns a revision as a moderator sees it.
func (r *Repository) GetModerationRevision(ctx context.Context, id int64) (domain.RevisionView, error) {
	var view domain.RevisionView
	err := r.readOnly(ctx, func(tx queries.DBTX) error {
		q := queries.New(tx)
		row, err := getRevision(ctx, q, id)
		if err != nil {
			return err
		}
		entity, err := loadVisibility(ctx, q, entityReferences(row.EntityType, row.EntityID))
		if err != nil {
			return err
		}
		view, _, err = loadRevisionView(ctx, q, row, entity, true)
		return err
	})
	if err != nil {
		return nil, fmt.Errorf("getting revision [%d] for moderation: %w", id, err)
	}

	return view, nil
}
