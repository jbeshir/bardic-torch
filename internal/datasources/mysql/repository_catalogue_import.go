package mysql

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jbeshir/bardic-torch/internal/datasources"
	"github.com/jbeshir/bardic-torch/internal/datasources/mysql/queries"
	"github.com/jbeshir/bardic-torch/internal/domain"
)

var _ datasources.CatalogueImporter = (*Repository)(nil)

// CatalogueTables are the tables an import writes, in the order it writes them: each table's rows before those of
// any table referring to it. An import needs every one of them empty.
var CatalogueTables = []string{
	"revisions", "revision_contributors",
	"terms", "term_ancestors",
	"collections", "events",
	"persons", "person_aliases", "person_roles", "person_affiliations",
	"pieces", "piece_aliases", "piece_terms", "piece_credits",
	"links", "link_attachments", "performances", "performance_performers",
}

// importLockName is the advisory lock (GET_LOCK) an import holds: one per database, as named locks are
// server-wide and a server may hold several catalogues. Lock names are at most 64 characters.
const importLockName = "LEFT(CONCAT('bardic-torch-import:', DATABASE()), 64)"

// lockWaitMillis is the execution time limit of the import's locking reads, overriding the session's
// (maxExecutionTimeMillis), which would stop a read waiting for a row lock that a running write holds. It is
// above InnoDB's default lock wait timeout (50 s), which bounds the wait instead.
const lockWaitMillis = 60000

// errImportLockFailed is returned when GET_LOCK fails (returns NULL) rather than finding the lock taken.
var errImportLockFailed = errors.New("the import lock could not be requested")

// ImportCatalogue writes imp into the empty catalogue in one transaction. It first takes the database's import
// lock (ErrImportInProgress if another import holds it), then, in the transaction, locks every catalogue table
// with a locking read of its first row (ErrCatalogueNotEmpty if one has a row), so that no other writer can
// insert into the tables until the import commits. It then inserts every row with the import's IDs, in the order
// of CatalogueTables, and commits. Any error rolls everything back.
func (r *Repository) ImportCatalogue(ctx context.Context, imp domain.CatalogueImport) error {
	conn, err := r.db.Conn(ctx)
	if err != nil {
		return fmt.Errorf("connecting for the catalogue import: %w", err)
	}
	defer func() { _ = conn.Close() }()

	var locked sql.NullInt64
	if err := conn.QueryRowContext(ctx, "SELECT GET_LOCK("+importLockName+", 0)").Scan(&locked); err != nil {
		return fmt.Errorf("taking the import lock: %w", err)
	}
	switch {
	case !locked.Valid:
		return errImportLockFailed
	case locked.Int64 != 1:
		return datasources.ErrImportInProgress
	}
	defer releaseImportLock(ctx, conn)

	return r.importInTransaction(ctx, conn, imp)
}

// releaseImportLock releases the import lock conn holds. If it cannot, the connection is discarded, which
// ends its session and so releases the lock.
func releaseImportLock(ctx context.Context, conn *sql.Conn) {
	if _, err := conn.ExecContext(context.WithoutCancel(ctx), "DO RELEASE_LOCK("+importLockName+")"); err != nil {
		_ = conn.Raw(func(any) error { return driver.ErrBadConn })
	}
}

func (r *Repository) importInTransaction(ctx context.Context, conn *sql.Conn, imp domain.CatalogueImport) error {
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("beginning the catalogue import: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if err := requireEmptyCatalogue(ctx, tx); err != nil {
		return err
	}
	if err := insertCatalogue(ctx, r.queries.WithTx(tx), imp); err != nil {
		return fmt.Errorf("importing catalogue: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("committing the catalogue import: %w", err)
	}

	return nil
}

// requireEmptyCatalogue returns ErrCatalogueNotEmpty, wrapped, if a catalogue table has a row. Each read locks
// the first row, or for an empty table the gap before the end of its index, until the transaction ends.
func requireEmptyCatalogue(ctx context.Context, tx *sql.Tx) error {
	for _, table := range CatalogueTables {
		var one int
		err := tx.QueryRowContext(ctx, fmt.Sprintf("SELECT /*+ MAX_EXECUTION_TIME(%d) */ 1 FROM %s LIMIT 1 FOR UPDATE",
			lockWaitMillis, table)).Scan(&one)
		switch {
		case errors.Is(err, sql.ErrNoRows):
		case err != nil:
			return fmt.Errorf("locking %s: %w", table, err)
		default:
			return fmt.Errorf("%w: %s has rows", datasources.ErrCatalogueNotEmpty, table)
		}
	}

	return nil
}

// insertCatalogue inserts an import's rows, table by table, so that every row follows those it refers to.
func insertCatalogue(ctx context.Context, q *queries.Queries, imp domain.CatalogueImport) error {
	if err := insertImportedRevisions(ctx, q, imp); err != nil {
		return err
	}
	if err := insertImportedTerms(ctx, q, imp); err != nil {
		return err
	}
	for _, c := range imp.Collections {
		row := entityRow{id: someID(c.ID), sortKey: c.SortName, revisionID: c.Revision.ID}
		if _, err := insertCollection(ctx, q, row, c.Doc); err != nil {
			return err
		}
	}
	for _, e := range imp.Events {
		row := entityRow{id: someID(e.ID), slug: e.Slug, revisionID: e.Revision.ID, legacy: e.Legacy}
		if _, err := insertEvent(ctx, q, row, e.Doc); err != nil {
			return err
		}
	}
	if err := insertImportedPersons(ctx, q, imp.Persons); err != nil {
		return err
	}
	if err := insertImportedPieces(ctx, q, imp.Pieces); err != nil {
		return err
	}

	return insertImportedLinks(ctx, q, imp)
}

func insertImportedPersons(ctx context.Context, q *queries.Queries, persons []domain.ImportedPerson) error {
	for _, p := range persons {
		row := entityRow{id: someID(p.ID), slug: p.Slug, sortKey: p.SortName, revisionID: p.Revision.ID,
			legacy: p.Legacy}
		if _, err := insertPerson(ctx, q, row, p.Doc); err != nil {
			return err
		}
	}
	for _, p := range persons {
		if err := insertPersonChildren(ctx, q, p.ID, p.Doc); err != nil {
			return err
		}
	}

	return nil
}

func insertImportedPieces(ctx context.Context, q *queries.Queries, pieces []domain.ImportedPiece) error {
	for _, p := range pieces {
		row := entityRow{id: someID(p.ID), slug: p.Slug, sortKey: p.SortTitle, revisionID: p.Revision.ID,
			legacy: p.Legacy, hadInlineLyrics: p.LegacyHadInlineLyrics}
		if _, err := insertPiece(ctx, q, row, p.Doc); err != nil {
			return err
		}
	}
	for _, p := range pieces {
		if err := insertPieceChildren(ctx, q, p.ID, p.Doc); err != nil {
			return err
		}
	}

	return nil
}

// importedEntityRevision is an imported entity's revision with what it is the revision of.
type importedEntityRevision struct {
	entityType domain.EntityType
	entityID   int64
	doc        any
	rev        domain.ImportedRevision
}

func importedRevisions(imp domain.CatalogueImport) []importedEntityRevision {
	var all []importedEntityRevision
	for _, t := range imp.Terms {
		all = append(all, importedEntityRevision{domain.EntityTypeTerm, t.ID, t.Doc, t.Revision})
	}
	for _, c := range imp.Collections {
		all = append(all, importedEntityRevision{domain.EntityTypeCollection, c.ID, c.Doc, c.Revision})
	}
	for _, e := range imp.Events {
		all = append(all, importedEntityRevision{domain.EntityTypeEvent, e.ID, e.Doc, e.Revision})
	}
	for _, p := range imp.Persons {
		all = append(all, importedEntityRevision{domain.EntityTypePerson, p.ID, p.Doc, p.Revision})
	}
	for _, p := range imp.Pieces {
		all = append(all, importedEntityRevision{domain.EntityTypePiece, p.ID, p.Doc, p.Revision})
	}

	return all
}

// insertImportedRevisions inserts the revisions of every imported entity, then their contributors.
func insertImportedRevisions(ctx context.Context, q *queries.Queries, imp domain.CatalogueImport) error {
	all := importedRevisions(imp)
	for _, r := range all {
		snapshot, err := json.Marshal(r.doc)
		if err != nil {
			return fmt.Errorf("encoding the snapshot of %s [%d]: %w", r.entityType, r.entityID, err)
		}
		err = q.InsertImportedRevision(ctx, queries.InsertImportedRevisionParams{ID: r.rev.ID,
			EntityType: r.entityType, EntityID: someID(r.entityID),
			SnapshotJson: snapshot, Summary: r.rev.Summary, CreatedAt: r.rev.CreatedAt})
		if err != nil {
			return fmt.Errorf("writing revisions: %w", err)
		}
	}
	for _, r := range all {
		for k, name := range r.rev.Contributors {
			pos, err := position(k)
			if err != nil {
				return err
			}
			err = q.InsertRevisionContributor(ctx, queries.InsertRevisionContributorParams{RevisionID: r.rev.ID,
				Position: pos, Name: name})
			if err != nil {
				return fmt.Errorf("writing revision_contributors: %w", err)
			}
		}
	}

	return nil
}

func insertImportedTerms(ctx context.Context, q *queries.Queries, imp domain.CatalogueImport) error {
	for _, t := range imp.Terms {
		row := entityRow{id: someID(t.ID), slug: t.Slug, revisionID: t.Revision.ID, legacy: t.Legacy}
		if _, err := insertTerm(ctx, q, row, t.Doc); err != nil {
			return err
		}
	}
	ancestors, err := imp.TermAncestors()
	if err != nil {
		return fmt.Errorf("terms: %w", err)
	}

	return insertTermAncestors(ctx, q, ancestors)
}

// insertImportedLinks inserts the links rows, then the documents' link attachments and performances.
func insertImportedLinks(ctx context.Context, q *queries.Queries, imp domain.CatalogueImport) error {
	linkIDs := make(map[string]int64, len(imp.Links))
	for _, row := range imp.Links {
		l := row.Link
		normalized, err := domain.NormalizeURL(l.URL)
		if err != nil {
			return fmt.Errorf("link [%d]: %w", row.ID, err)
		}
		linkIDs[normalized] = row.ID
		err = q.InsertImportedLink(ctx, queries.InsertImportedLinkParams{ID: row.ID, Url: l.URL,
			NormalizedUrl: normalized, Title: nullString(l.Title), Description: nullString(l.Description),
			Platform: nullString(l.Platform), PlaceType: l.PlaceType,
			CollectionID: nullableID(l.CollectionID), Locator: nullString(l.Locator), IsHidden: row.IsHidden})
		if err != nil {
			return fmt.Errorf("writing links: %w", err)
		}
	}
	for _, piece := range imp.Pieces {
		if err := insertPieceLinks(ctx, q, piece.ID, piece.Doc.Links, linkIDs); err != nil {
			return err
		}
	}
	for _, person := range imp.Persons {
		if err := insertPersonLinks(ctx, q, person.ID, person.Doc.Links, linkIDs); err != nil {
			return err
		}
	}

	return nil
}
