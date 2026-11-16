package mysql

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"

	"github.com/jbeshir/bardic-torch/internal/datasources/mysql/queries"
	"github.com/jbeshir/bardic-torch/internal/domain"
)

// errOutOfRange is returned, wrapped, when a value does not fit its column's type, which validation rules out.
var errOutOfRange = errors.New("value out of range for its column")

// errUnknownLink is returned, wrapped, when a document's link has no links row, which validation rules out.
var errUnknownLink = errors.New("link has no links row")

// errUnknownDocument is returned for a document that is not one of the domain document types.
var errUnknownDocument = errors.New("not a catalogue document")

// The functions below write documents into their entity rows and child rows, for the import and for approval. They
// leave a transaction to roll back if they fail.

// position returns a list index as the type of the position columns.
func position(k int) (uint16, error) {
	if k < 0 || k > math.MaxUint16 {
		return 0, fmt.Errorf("position [%d]: %w", k, errOutOfRange)
	}

	return uint16(k), nil
}

// legacyPageID returns a legacy page's ID as the type of the legacy_wiki_pageid columns, NULL for none.
func legacyPageID(p *domain.LegacyPage) (sql.NullInt32, error) {
	if p == nil || p.PageID == nil {
		return sql.NullInt32{}, nil
	}
	if *p.PageID > math.MaxInt32 {
		return sql.NullInt32{}, fmt.Errorf("legacy page ID [%d]: %w", *p.PageID, errOutOfRange)
	}

	return sql.NullInt32{Int32: int32(*p.PageID), Valid: true}, nil
}

// legacyTitle returns a legacy page's title, NULL for none.
func legacyTitle(p *domain.LegacyPage) sql.NullString {
	if p == nil {
		return sql.NullString{}
	}

	return sql.NullString{String: p.Title, Valid: true}
}

// nullableID returns an optional ID as the type of the nullable ID columns.
func nullableID(id *int64) sql.NullInt64 {
	if id == nil {
		return sql.NullInt64{}
	}

	return sql.NullInt64{Int64: *id, Valid: true}
}

func nullString(s *string) sql.NullString {
	if s == nil {
		return sql.NullString{}
	}

	return sql.NullString{String: *s, Valid: true}
}

func nullInt16(n *int16) sql.NullInt16 {
	if n == nil {
		return sql.NullInt16{}
	}

	return sql.NullInt16{Int16: *n, Valid: true}
}

// entityRow is what an entity row holds besides its document.
type entityRow struct {
	// id is the imported ID, or NULL for a new auto-increment one.
	id         sql.NullInt64
	slug       string
	sortKey    string
	revisionID int64
	legacy     *domain.LegacyPage
	// hadInlineLyrics is the piece's legacy_had_inline_lyrics.
	hadInlineLyrics bool
}

func insertTerm(
	ctx context.Context, q *queries.Queries, row entityRow, d domain.TermDocument,
) (int64, error) {
	legacyID, err := legacyPageID(row.legacy)
	if err != nil {
		return 0, err
	}
	p := queries.InsertTermParams{ID: row.id, Facet: d.Facet, Name: d.Name,
		DisplayName: d.DisplayName, Slug: row.slug, ParentID: nullableID(d.ParentID),
		RelatedAffiliationID: nullableID(d.RelatedAffiliationID), DescriptionMd: nullString(d.DescriptionMD),
		Position: d.Position, CurrentRevisionID: someID(row.revisionID),
		LegacyWikiPageid: legacyID, LegacyTitle: legacyTitle(row.legacy)}

	id, err := q.InsertTerm(ctx, p)
	if err != nil {
		return 0, fmt.Errorf("writing terms: %w", err)
	}

	return id, nil
}

func insertTermAncestors(ctx context.Context, q *queries.Queries, ancestors []domain.TermAncestor) error {
	for _, a := range ancestors {
		if a.Depth < 0 || a.Depth > math.MaxUint8 {
			return fmt.Errorf("term depth [%d]: %w", a.Depth, errOutOfRange)
		}
		err := q.InsertTermAncestor(ctx, queries.InsertTermAncestorParams{
			AncestorID: a.AncestorID, DescendantID: a.DescendantID, Depth: uint8(a.Depth)})
		if err != nil {
			return fmt.Errorf("writing term_ancestors: %w", err)
		}
	}

	return nil
}

func insertCollection(
	ctx context.Context, q *queries.Queries, row entityRow, d domain.CollectionDocument,
) (int64, error) {
	p := queries.InsertCollectionParams{ID: row.id, Name: d.Name, SortName: row.sortKey,
		SortLetter: domain.SortLetter(row.sortKey), Url: nullString(d.URL),
		Kind: d.Kind, DescriptionMd: nullString(d.DescriptionMD),
		RegionTermID: nullableID(d.RegionTermID), CurrentRevisionID: someID(row.revisionID)}

	id, err := q.InsertCollection(ctx, p)
	if err != nil {
		return 0, fmt.Errorf("writing collections: %w", err)
	}

	return id, nil
}

func insertEvent(
	ctx context.Context, q *queries.Queries, row entityRow, d domain.EventDocument,
) (int64, error) {
	legacyID, err := legacyPageID(row.legacy)
	if err != nil {
		return 0, err
	}
	p := queries.InsertEventParams{ID: row.id, Slug: row.slug, Name: d.Name, CurrentRevisionID: someID(row.revisionID),
		LegacyWikiPageid: legacyID, LegacyTitle: legacyTitle(row.legacy)}

	id, err := q.InsertEvent(ctx, p)
	if err != nil {
		return 0, fmt.Errorf("writing events: %w", err)
	}

	return id, nil
}

func insertPerson(
	ctx context.Context, q *queries.Queries, row entityRow, d domain.PersonDocument,
) (int64, error) {
	legacyID, err := legacyPageID(row.legacy)
	if err != nil {
		return 0, err
	}
	p := queries.InsertPersonParams{ID: row.id, Slug: row.slug, Name: d.Name, SortName: row.sortKey,
		SortLetter: domain.SortLetter(row.sortKey), Kind: d.Kind,
		Status: d.Status, NotesMd: nullString(d.NotesMD),
		LicensingNotesMd: nullString(d.LicensingNotesMD), LicensingStatus: d.LicensingStatus,
		IsStub: d.IsStub, CurrentRevisionID: someID(row.revisionID),
		LegacyWikiPageid: legacyID, LegacyTitle: legacyTitle(row.legacy)}

	id, err := q.InsertPerson(ctx, p)
	if err != nil {
		return 0, fmt.Errorf("writing persons: %w", err)
	}

	return id, nil
}

// insertPersonChildren inserts a person's aliases, roles and affiliations.
func insertPersonChildren(
	ctx context.Context, q *queries.Queries, personID int64, d domain.PersonDocument,
) error {
	for _, a := range d.Aliases {
		err := q.InsertPersonAlias(ctx, queries.InsertPersonAliasParams{PersonID: personID, Name: a.Name,
			Kind: a.Kind})
		if err != nil {
			return fmt.Errorf("writing person_aliases: %w", err)
		}
	}
	for _, role := range d.Roles {
		err := q.InsertPersonRole(ctx, queries.InsertPersonRoleParams{PersonID: personID,
			Role: role})
		if err != nil {
			return fmt.Errorf("writing person_roles: %w", err)
		}
	}
	for _, termID := range d.AffiliationIDs {
		err := q.InsertPersonAffiliation(ctx, queries.InsertPersonAffiliationParams{PersonID: personID, TermID: termID})
		if err != nil {
			return fmt.Errorf("writing person_affiliations: %w", err)
		}
	}

	return nil
}

func insertPiece(
	ctx context.Context, q *queries.Queries, row entityRow, d domain.PieceDocument,
) (int64, error) {
	legacyID, err := legacyPageID(row.legacy)
	if err != nil {
		return 0, err
	}
	p := queries.InsertPieceParams{ID: row.id, Slug: row.slug, Title: d.Title, SortTitle: row.sortKey,
		SortLetter: domain.SortLetter(row.sortKey), Kind: d.Kind,
		ConservationStatus: d.ConservationStatus, IsStub: d.IsStub,
		NotesMd: nullString(d.NotesMD), VersionNotesMd: nullString(d.VersionNotesMD),
		LicensingNotesMd:      nullString(d.LicensingNotesMD),
		LicensingStatus:       d.LicensingStatus,
		LegacyHadInlineLyrics: row.hadInlineLyrics,
		CurrentRevisionID:     someID(row.revisionID),
		LegacyWikiPageid:      legacyID, LegacyTitle: legacyTitle(row.legacy)}

	id, err := q.InsertPiece(ctx, p)
	if err != nil {
		return 0, fmt.Errorf("writing pieces: %w", err)
	}

	return id, nil
}

// insertPieceChildren inserts a piece's aliases, terms and credits.
func insertPieceChildren(ctx context.Context, q *queries.Queries, pieceID int64, d domain.PieceDocument) error {
	for _, a := range d.Aliases {
		err := q.InsertPieceAlias(ctx, queries.InsertPieceAliasParams{PieceID: pieceID, Text: a.Text,
			Kind: a.Kind})
		if err != nil {
			return fmt.Errorf("writing piece_aliases: %w", err)
		}
	}
	for k, termID := range d.TermIDs {
		pos, err := position(k)
		if err != nil {
			return err
		}
		err = q.InsertPieceTerm(ctx, queries.InsertPieceTermParams{PieceID: pieceID, TermID: termID, Position: pos})
		if err != nil {
			return fmt.Errorf("writing piece_terms: %w", err)
		}
	}
	for k, credit := range d.Credits {
		pos, err := position(k)
		if err != nil {
			return err
		}
		err = q.InsertPieceCredit(ctx, queries.InsertPieceCreditParams{PieceID: pieceID,
			PersonID: nullableID(credit.PersonID), Role: credit.Role,
			Attribution: credit.Attribution,
			Certainty:   credit.Certainty, Position: pos})
		if err != nil {
			return fmt.Errorf("writing piece_credits: %w", err)
		}
	}

	return nil
}

// linkIDOf returns the ID, among linkIDs by normalized URL, of the links row of a document's link.
func linkIDOf(linkIDs map[string]int64, url string) (int64, error) {
	normalized, err := domain.NormalizeURL(url)
	if err != nil {
		return 0, fmt.Errorf("link %s: %w", url, err)
	}
	id, ok := linkIDs[normalized]
	if !ok {
		return 0, fmt.Errorf("link %s: %w", url, errUnknownLink)
	}

	return id, nil
}

// insertPieceLinks inserts the attachments of a piece's links, one per role, and the performances the piece owns.
func insertPieceLinks(
	ctx context.Context, q *queries.Queries, pieceID int64, links []domain.DocPieceLink, linkIDs map[string]int64,
) error {
	for k, l := range links {
		linkID, err := linkIDOf(linkIDs, l.URL)
		if err != nil {
			return err
		}
		if err := insertAttachments(ctx, q, linkID, l.Roles, k, someID(pieceID), sql.NullInt64{}); err != nil {
			return err
		}
		for _, perf := range l.Performances {
			if err := insertPerformance(ctx, q, perf, queries.InsertPerformanceParams{LinkID: linkID,
				PieceID: someID(pieceID), OwnerPieceID: someID(pieceID)}); err != nil {
				return err
			}
		}
	}

	return nil
}

// insertPersonLinks inserts the attachments of a person's links, one per role, and the performances the person
// owns.
func insertPersonLinks(
	ctx context.Context, q *queries.Queries, personID int64, links []domain.DocPersonLink, linkIDs map[string]int64,
) error {
	for k, l := range links {
		linkID, err := linkIDOf(linkIDs, l.URL)
		if err != nil {
			return err
		}
		if err := insertAttachments(ctx, q, linkID, l.Roles, k, sql.NullInt64{}, someID(personID)); err != nil {
			return err
		}
		for _, perf := range l.Performances {
			if err := insertPerformance(ctx, q, perf.DocPerformance, queries.InsertPerformanceParams{LinkID: linkID,
				PieceID: nullableID(perf.PieceID), OwnerPersonID: someID(personID)}); err != nil {
				return err
			}
		}
	}

	return nil
}

// insertAttachments inserts the attachments of the link linkID at position k of a piece's or a person's document.
func insertAttachments(
	ctx context.Context, q *queries.Queries, linkID int64, roles []domain.LinkRole, k int,
	pieceID, personID sql.NullInt64,
) error {
	pos, err := position(k)
	if err != nil {
		return err
	}
	for _, role := range roles {
		err := q.InsertLinkAttachment(ctx, queries.InsertLinkAttachmentParams{LinkID: linkID, PieceID: pieceID,
			PersonID: personID, Role: role, Position: pos})
		if err != nil {
			return fmt.Errorf("writing link_attachments: %w", err)
		}
	}

	return nil
}

// insertPerformance inserts a document's performance with its performers in order. p holds its link, its piece if
// any, and its owner: the piece or person whose document lists it.
func insertPerformance(
	ctx context.Context, q *queries.Queries, perf domain.DocPerformance, p queries.InsertPerformanceParams,
) error {
	p.EventID, p.Year, p.Uploader = nullableID(perf.EventID), nullInt16(perf.Year), nullString(perf.Uploader)
	p.DescriptionVerbatim = perf.DescriptionVerbatim
	id, err := q.InsertPerformance(ctx, p)
	if err != nil {
		return fmt.Errorf("writing performances: %w", err)
	}
	for k, personID := range perf.PerformerIDs {
		pos, err := position(k)
		if err != nil {
			return err
		}
		err = q.InsertPerformancePerformer(ctx, queries.InsertPerformancePerformerParams{PerformanceID: id,
			PersonID: personID, Position: pos})
		if err != nil {
			return fmt.Errorf("writing performance_performers: %w", err)
		}
	}

	return nil
}

// writeDocument writes the document the revision revisionID approves into its entity, the entity entityID or, if
// it is 0, a new one, and returns the entity's ID. An existing entity's slug is kept; its child rows, link
// attachments and owned performances are replaced.
func writeDocument(
	ctx context.Context, q *queries.Queries, entityID int64, doc document, revisionID int64,
) (int64, error) {
	switch d := doc.(type) {
	case domain.PieceDocument:
		return writePiece(ctx, q, entityID, d, revisionID)
	case domain.PersonDocument:
		return writePerson(ctx, q, entityID, d, revisionID)
	case domain.TermDocument:
		return writeTerm(ctx, q, entityID, d, revisionID)
	case domain.CollectionDocument:
		return writeCollection(ctx, q, entityID, d, revisionID)
	case domain.EventDocument:
		return writeEvent(ctx, q, entityID, d, revisionID)
	default:
		return 0, fmt.Errorf("%w: %T", errUnknownDocument, doc)
	}
}

func writeCollection(
	ctx context.Context, q *queries.Queries, id int64, d domain.CollectionDocument, revisionID int64,
) (int64, error) {
	sortKey := domain.SortTitle(d.Name)
	if id == 0 {
		return insertCollection(ctx, q, entityRow{sortKey: sortKey, revisionID: revisionID}, d)
	}
	err := q.UpdateCollection(ctx, queries.UpdateCollectionParams{Name: d.Name, SortName: sortKey,
		SortLetter: domain.SortLetter(sortKey), Url: nullString(d.URL),
		Kind: d.Kind, DescriptionMd: nullString(d.DescriptionMD),
		RegionTermID: nullableID(d.RegionTermID), CurrentRevisionID: someID(revisionID), ID: id})
	if err != nil {
		return 0, fmt.Errorf("writing collections: %w", err)
	}

	return id, nil
}

func writeEvent(
	ctx context.Context, q *queries.Queries, id int64, d domain.EventDocument, revisionID int64,
) (int64, error) {
	if id == 0 {
		slug, err := newSlug(ctx, d.Name, domain.SlugEntityTypeEvent, q.ListEventSlugs)
		if err != nil {
			return 0, err
		}
		return insertEvent(ctx, q, entityRow{slug: slug, revisionID: revisionID}, d)
	}
	err := q.UpdateEvent(ctx, queries.UpdateEventParams{Name: d.Name, CurrentRevisionID: someID(revisionID), ID: id})
	if err != nil {
		return 0, fmt.Errorf("writing events: %w", err)
	}

	return id, nil
}

// newSlug returns a new entity's slug: domain.Slugify(name), or the entity type if that is empty, with the first
// free numeric suffix among the slugs taken returns.
func newSlug(
	ctx context.Context, name string, t domain.SlugEntityType, taken func(context.Context) ([]string, error),
) (string, error) {
	slugs, err := taken(ctx)
	if err != nil {
		return "", fmt.Errorf("listing %s slugs: %w", t, err)
	}
	set := make(map[string]bool, len(slugs))
	for _, s := range slugs {
		set[s] = true
	}
	base := domain.Slugify(name)
	if base == "" {
		base = t.String()
	}

	return domain.FreeSlug(base, set), nil
}

func writePiece(
	ctx context.Context, q *queries.Queries, id int64, d domain.PieceDocument, revisionID int64,
) (int64, error) {
	id, err := writePieceRow(ctx, q, id, d, revisionID)
	if err != nil {
		return 0, err
	}
	if err := insertPieceChildren(ctx, q, id, d); err != nil {
		return 0, err
	}
	links := make([]domain.DocLink, len(d.Links))
	for k, l := range d.Links {
		links[k] = l.DocLink
	}
	linkIDs, err := upsertLinks(ctx, q, links)
	if err != nil {
		return 0, err
	}
	if err := deleteLinkRows(ctx, q, someID(id), sql.NullInt64{}); err != nil {
		return 0, err
	}

	return id, insertPieceLinks(ctx, q, id, d.Links, linkIDs)
}

// writePieceRow inserts a piece's row, or if id is not 0 updates that piece's and deletes its child rows. It
// returns the piece's ID.
func writePieceRow(
	ctx context.Context, q *queries.Queries, id int64, d domain.PieceDocument, revisionID int64,
) (int64, error) {
	sortKey := domain.SortTitle(d.Title)
	if id == 0 {
		slug, err := newSlug(ctx, d.Title, domain.SlugEntityTypePiece, q.ListPieceSlugs)
		if err != nil {
			return 0, err
		}
		return insertPiece(ctx, q, entityRow{slug: slug, sortKey: sortKey, revisionID: revisionID}, d)
	}
	err := q.UpdatePiece(ctx, queries.UpdatePieceParams{Title: d.Title, SortTitle: sortKey,
		SortLetter: domain.SortLetter(sortKey), Kind: d.Kind,
		ConservationStatus: d.ConservationStatus, IsStub: d.IsStub,
		NotesMd: nullString(d.NotesMD), VersionNotesMd: nullString(d.VersionNotesMD),
		LicensingNotesMd:  nullString(d.LicensingNotesMD),
		LicensingStatus:   d.LicensingStatus,
		CurrentRevisionID: someID(revisionID), ID: id})
	if err != nil {
		return 0, fmt.Errorf("writing pieces: %w", err)
	}

	return id, deleteChildren(ctx, id, q.DeletePieceAliases, q.DeletePieceTerms, q.DeletePieceCredits)
}

func writePerson(
	ctx context.Context, q *queries.Queries, id int64, d domain.PersonDocument, revisionID int64,
) (int64, error) {
	id, err := writePersonRow(ctx, q, id, d, revisionID)
	if err != nil {
		return 0, err
	}
	if err := insertPersonChildren(ctx, q, id, d); err != nil {
		return 0, err
	}
	links := make([]domain.DocLink, len(d.Links))
	for k, l := range d.Links {
		links[k] = l.DocLink
	}
	linkIDs, err := upsertLinks(ctx, q, links)
	if err != nil {
		return 0, err
	}
	if err := deleteLinkRows(ctx, q, sql.NullInt64{}, someID(id)); err != nil {
		return 0, err
	}

	return id, insertPersonLinks(ctx, q, id, d.Links, linkIDs)
}

// writePersonRow inserts a person's row, or if id is not 0 updates that person's and deletes its child rows. It
// returns the person's ID.
func writePersonRow(
	ctx context.Context, q *queries.Queries, id int64, d domain.PersonDocument, revisionID int64,
) (int64, error) {
	if id == 0 {
		slug, err := newSlug(ctx, d.Name, domain.SlugEntityTypePerson, q.ListPersonSlugs)
		if err != nil {
			return 0, err
		}
		return insertPerson(ctx, q, entityRow{slug: slug, sortKey: d.Name, revisionID: revisionID}, d)
	}
	err := q.UpdatePerson(ctx, queries.UpdatePersonParams{Name: d.Name, SortName: d.Name,
		SortLetter: domain.SortLetter(d.Name), Kind: d.Kind,
		Status: d.Status, NotesMd: nullString(d.NotesMD),
		LicensingNotesMd: nullString(d.LicensingNotesMD),
		LicensingStatus:  d.LicensingStatus, IsStub: d.IsStub,
		CurrentRevisionID: someID(revisionID), ID: id})
	if err != nil {
		return 0, fmt.Errorf("writing persons: %w", err)
	}

	return id, deleteChildren(ctx, id, q.DeletePersonAliases, q.DeletePersonRoles, q.DeletePersonAffiliations)
}

// deleteChildren deletes the child rows of the entity id, one table per delete.
func deleteChildren(ctx context.Context, id int64, deletes ...func(context.Context, int64) error) error {
	for _, del := range deletes {
		if err := del(ctx, id); err != nil {
			return fmt.Errorf("deleting child rows: %w", err)
		}
	}

	return nil
}

// deleteLinkRows deletes the link attachments and owned performances of a piece or a person, whichever is not NULL.
func deleteLinkRows(ctx context.Context, q *queries.Queries, pieceID, personID sql.NullInt64) error {
	err := q.DeleteLinkAttachments(ctx, queries.DeleteLinkAttachmentsParams{PieceID: pieceID, PersonID: personID})
	if err != nil {
		return fmt.Errorf("deleting link attachments: %w", err)
	}
	err = q.DeleteOwnedPerformances(ctx,
		queries.DeleteOwnedPerformancesParams{OwnerPieceID: pieceID, OwnerPersonID: personID})
	if err != nil {
		return fmt.Errorf("deleting performances: %w", err)
	}

	return nil
}

// writeTerm writes a term and rebuilds the whole term_ancestors closure.
func writeTerm(
	ctx context.Context, q *queries.Queries, id int64, d domain.TermDocument, revisionID int64,
) (int64, error) {
	id, err := writeTermRow(ctx, q, id, d, revisionID)
	if err != nil {
		return 0, err
	}

	terms, err := q.ListTerms(ctx)
	if err != nil {
		return 0, fmt.Errorf("listing terms: %w", err)
	}
	parents := make(map[int64]*int64, len(terms))
	for _, t := range terms {
		parents[t.ID] = int64Ptr(t.ParentID)
	}
	ancestors, err := domain.TermClosure(parents)
	if err != nil {
		return 0, fmt.Errorf("terms: %w", err)
	}
	if err := q.DeleteTermAncestors(ctx); err != nil {
		return 0, fmt.Errorf("deleting term_ancestors: %w", err)
	}

	return id, insertTermAncestors(ctx, q, ancestors)
}

// writeTermRow inserts a term's row, or if id is not 0 updates that term's, and returns the term's ID.
func writeTermRow(
	ctx context.Context, q *queries.Queries, id int64, d domain.TermDocument, revisionID int64,
) (int64, error) {
	if id == 0 {
		slug, err := newSlug(ctx, d.Name, domain.SlugEntityTypeTerm, q.ListTermSlugs)
		if err != nil {
			return 0, err
		}
		return insertTerm(ctx, q, entityRow{slug: slug, revisionID: revisionID}, d)
	}
	err := q.UpdateTerm(ctx, queries.UpdateTermParams{Facet: d.Facet, Name: d.Name,
		DisplayName: d.DisplayName, ParentID: nullableID(d.ParentID),
		RelatedAffiliationID: nullableID(d.RelatedAffiliationID), DescriptionMd: nullString(d.DescriptionMD),
		Position: d.Position, CurrentRevisionID: someID(revisionID), ID: id})
	if err != nil {
		return 0, fmt.Errorf("writing terms: %w", err)
	}

	return id, nil
}

// upsertLinks inserts the links rows of a document's links, or updates the editor fields of those that exist, and
// returns their IDs by normalized URL.
func upsertLinks(ctx context.Context, q *queries.Queries, links []domain.DocLink) (map[string]int64, error) {
	ids := make(map[string]int64, len(links))
	for _, l := range links {
		normalized, err := domain.NormalizeURL(l.URL)
		if err != nil {
			return nil, fmt.Errorf("link %s: %w", l.URL, err)
		}
		ids[normalized], err = q.UpsertLink(ctx, queries.UpsertLinkParams{Url: l.URL, NormalizedUrl: normalized,
			Title: nullString(l.Title), Description: nullString(l.Description), Platform: nullString(l.Platform),
			PlaceType: l.PlaceType, CollectionID: nullableID(l.CollectionID),
			Locator: nullString(l.Locator)})
		if err != nil {
			return nil, fmt.Errorf("writing links: %w", err)
		}
	}

	return ids, nil
}
