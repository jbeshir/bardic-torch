-- ============================================
-- Users
-- ============================================

-- name: GetUser :one
SELECT id, display_name, role, created_at, blocked_at
FROM users
WHERE id = ?;

-- name: InsertUserIfMissing :exec
INSERT INTO users (id, display_name, role, created_at)
VALUES (?, ?, 'contributor', ?)
ON DUPLICATE KEY UPDATE id = id;

-- name: PromoteToModerator :exec
INSERT INTO users (id, display_name, role, created_at)
VALUES (?, ?, 'moderator', ?)
ON DUPLICATE KEY UPDATE role = 'moderator', blocked_at = NULL;

-- name: UpdateDisplayName :execrows
UPDATE users
SET display_name = ?
WHERE id = ?;

-- name: BlockUser :execrows
UPDATE users
SET blocked_at = COALESCE(blocked_at, sqlc.arg(blocked_at))
WHERE id = sqlc.arg(id) AND role = 'contributor';

-- name: UnblockUser :execrows
UPDATE users
SET blocked_at = NULL
WHERE id = ? AND role = 'contributor';

-- ============================================
-- Catalogue: public reads
--
-- An entity is public when it has an approved revision (current_revision_id IS NOT NULL); a term also needs
-- every ancestor approved (the public_terms view). Persons who prefer no page are left out of the lists of persons
-- (the listed_persons view) but named, without a link, wherever else they are referenced. Hidden links are left out
-- of every read. What a link records is shown on
-- another entity's page only if the link has a public attachment (the public_link_attachments view).
-- ============================================

-- name: GetPublicPiece :one
SELECT p.id, p.slug, p.title, p.kind, p.conservation_status, p.is_stub, p.notes_md, p.version_notes_md,
    p.licensing_status, p.licensing_notes_md, COALESCE(r.reviewed_at, r.created_at) AS updated_at
FROM pieces p
JOIN revisions r ON r.id = p.current_revision_id
WHERE p.slug = ?;

-- name: ListPieceCreditNames :many
-- Named credits of public pieces to public persons, in credit order.
SELECT pc.slug AS piece_slug, p.slug AS person_slug, p.name AS person_name
FROM piece_credits c
JOIN pieces pc ON pc.id = c.piece_id
JOIN persons p ON p.id = c.person_id
WHERE pc.slug IN (sqlc.slice('slugs')) AND p.current_revision_id IS NOT NULL
ORDER BY pc.slug, c.position, c.id;

-- name: ListPieceAliases :many
SELECT text, kind
FROM piece_aliases
WHERE piece_id = ?
ORDER BY id;

-- name: ListPublicPieceTerms :many
SELECT t.slug, t.facet, t.display_name
FROM piece_terms pt
JOIN public_terms t ON t.id = pt.term_id
WHERE pt.piece_id = ?
ORDER BY t.facet, pt.position, t.id;

-- name: ListPublicPieceCredits :many
SELECT c.role, c.attribution, c.certainty,
    p.slug AS person_slug, p.name AS person_name, p.kind AS person_kind, p.is_stub AS person_is_stub,
    p.status AS person_status
FROM piece_credits c
LEFT JOIN persons p ON p.id = c.person_id AND p.current_revision_id IS NOT NULL
WHERE c.piece_id = ? AND (c.person_id IS NULL OR p.id IS NOT NULL)
ORDER BY c.position, c.id;

-- The attachments of the piece or the person that is not NULL.
-- name: ListPublicLinks :many
SELECT l.id, l.url, l.title, l.description, l.platform, l.place_type, c.id AS collection_id,
    c.name AS collection_name, l.locator, l.liveness, l.last_checked_at, l.archived_url, a.role
FROM link_attachments a
JOIN links l ON l.id = a.link_id
LEFT JOIN collections c ON c.id = l.collection_id AND c.current_revision_id IS NOT NULL
WHERE (a.piece_id = sqlc.narg(piece_id) OR a.person_id = sqlc.narg(person_id)) AND NOT l.is_hidden
ORDER BY a.position, l.id, a.id;

-- name: ListPublicPiecePerformances :many
SELECT perf.id, perf.link_id, perf.year, perf.uploader, perf.description_verbatim,
    e.slug AS event_slug, e.name AS event_name
FROM performances perf
JOIN links l ON l.id = perf.link_id
LEFT JOIN events e ON e.id = perf.event_id AND e.current_revision_id IS NOT NULL
WHERE perf.piece_id = ? AND NOT l.is_hidden
    AND EXISTS (SELECT 1 FROM link_attachments a WHERE a.link_id = perf.link_id AND a.piece_id = perf.piece_id)
ORDER BY perf.link_id, perf.id;

-- name: ListPublicPerformers :many
SELECT pp.performance_id, p.slug, p.name, p.kind, p.is_stub, p.status
FROM performance_performers pp
JOIN persons p ON p.id = pp.person_id
WHERE pp.performance_id IN (sqlc.slice('performance_ids')) AND p.current_revision_id IS NOT NULL
ORDER BY pp.performance_id, pp.position;

-- name: GetPublicPerson :one
SELECT p.id, p.slug, p.name, p.kind, p.status, p.is_stub, p.notes_md, p.licensing_status, p.licensing_notes_md,
    COALESCE(r.reviewed_at, r.created_at) AS updated_at
FROM persons p
JOIN revisions r ON r.id = p.current_revision_id
WHERE p.slug = ?;

-- name: ListPersonAliases :many
SELECT name, kind
FROM person_aliases
WHERE person_id = ?
ORDER BY id;

-- name: ListPersonRoles :many
SELECT role
FROM person_roles
WHERE person_id = ?
ORDER BY role;

-- name: ListPublicPersonAffiliations :many
SELECT t.slug, t.facet, t.display_name
FROM person_affiliations pa
JOIN public_terms t ON t.id = pa.term_id
WHERE pa.person_id = ?
ORDER BY t.position, t.display_name, t.id;

-- name: ListPublicPersonWorks :many
SELECT c.role, c.certainty, p.slug, p.title, p.kind, p.conservation_status, p.is_stub
FROM piece_credits c
JOIN pieces p ON p.id = c.piece_id
WHERE c.person_id = sqlc.arg(person_id) AND p.current_revision_id IS NOT NULL
ORDER BY p.sort_title, p.id, c.position, c.id
LIMIT ?;

-- name: CountPublicPersonWorks :one
SELECT COUNT(*)
FROM piece_credits c
JOIN pieces p ON p.id = c.piece_id
WHERE c.person_id = ? AND p.current_revision_id IS NOT NULL;

-- A person's performances are those recorded by links attached to them, and those they perform in on links with
-- a public attachment, as a performance only an unapproved entity's links record may name them. A
-- performance of a piece that is not public is left out entirely, as its description may name the piece.

-- name: ListPublicPersonPerformances :many
SELECT perf.year, perf.description_verbatim, l.url, l.title, l.platform,
    p.slug AS piece_slug, p.title AS piece_title, p.kind AS piece_kind,
    p.conservation_status AS piece_conservation_status, p.is_stub AS piece_is_stub,
    e.slug AS event_slug, e.name AS event_name
FROM performances perf
JOIN links l ON l.id = perf.link_id
LEFT JOIN pieces p ON p.id = perf.piece_id
LEFT JOIN events e ON e.id = perf.event_id AND e.current_revision_id IS NOT NULL
WHERE NOT l.is_hidden
    AND (perf.piece_id IS NULL OR p.current_revision_id IS NOT NULL)
    AND (
        (EXISTS (SELECT 1 FROM performance_performers pp
                WHERE pp.performance_id = perf.id AND pp.person_id = sqlc.arg(performer_id))
            AND EXISTS (SELECT 1 FROM public_link_attachments pa WHERE pa.link_id = perf.link_id))
        OR EXISTS (SELECT 1 FROM link_attachments a
            WHERE a.link_id = perf.link_id AND a.person_id = sqlc.arg(attached_person_id))
    )
ORDER BY perf.year IS NULL, perf.year DESC, perf.id
LIMIT ?;

-- name: CountPublicPersonPerformances :one
SELECT COUNT(*)
FROM performances perf
JOIN links l ON l.id = perf.link_id
LEFT JOIN pieces p ON p.id = perf.piece_id
WHERE NOT l.is_hidden
    AND (perf.piece_id IS NULL OR p.current_revision_id IS NOT NULL)
    AND (
        (EXISTS (SELECT 1 FROM performance_performers pp
                WHERE pp.performance_id = perf.id AND pp.person_id = sqlc.arg(performer_id))
            AND EXISTS (SELECT 1 FROM public_link_attachments pa WHERE pa.link_id = perf.link_id))
        OR EXISTS (SELECT 1 FROM link_attachments a
            WHERE a.link_id = perf.link_id AND a.person_id = sqlc.arg(attached_person_id))
    );

-- name: ListPublicTerms :many
SELECT t.id, t.slug, t.facet, t.name, t.display_name, parent.slug AS parent_slug
FROM public_terms t
LEFT JOIN terms parent ON parent.id = t.parent_id
WHERE (sqlc.narg(facet) IS NULL OR t.facet = sqlc.narg(facet))
ORDER BY t.facet, t.position, t.display_name, t.id;

-- name: GetPublicTerm :one
SELECT t.id, t.slug, t.facet, t.name, t.display_name, t.description_md,
    ra.slug AS related_slug, ra.facet AS related_facet, ra.display_name AS related_display_name,
    COALESCE(r.reviewed_at, r.created_at) AS updated_at
FROM public_terms t
JOIN revisions r ON r.id = t.current_revision_id
LEFT JOIN public_terms ra ON ra.id = t.related_affiliation_id
WHERE t.slug = ?;

-- A term's counts are of the distinct public pieces that are not stubs tagged with, and public persons who are not
-- stubs affiliated with, the term or any public descendant: both ends of the closure are checked, so a pending term
-- hides its subtree from its ancestors' counts too. A term with no row of a kind has a count of 0 of it. Its member
-- lists below leave out the same stubs, so the counts are their totals.

-- name: ListPublicTermCounts :many
SELECT ta.ancestor_id AS term_id, 'piece' AS member, COUNT(DISTINCT pt.piece_id) AS n
FROM term_ancestors ta
JOIN public_terms d ON d.id = ta.descendant_id
JOIN piece_terms pt ON pt.term_id = ta.descendant_id
JOIN pieces p ON p.id = pt.piece_id
WHERE ta.ancestor_id IN (sqlc.slice('piece_term_ids')) AND p.current_revision_id IS NOT NULL AND NOT p.is_stub
GROUP BY ta.ancestor_id
UNION ALL
SELECT ta.ancestor_id, 'person', COUNT(DISTINCT pa.person_id)
FROM term_ancestors ta
JOIN public_terms d ON d.id = ta.descendant_id
JOIN person_affiliations pa ON pa.term_id = ta.descendant_id
JOIN listed_persons p ON p.id = pa.person_id
WHERE ta.ancestor_id IN (sqlc.slice('person_term_ids')) AND NOT p.is_stub
GROUP BY ta.ancestor_id;

-- A public term's ancestors are all public.

-- name: ListTermAncestors :many
SELECT anc.slug, anc.facet, anc.display_name
FROM term_ancestors ta
JOIN terms anc ON anc.id = ta.ancestor_id
WHERE ta.descendant_id = ? AND ta.depth > 0
ORDER BY ta.depth DESC;


-- name: ListPublicTermChildren :many
SELECT t.id, t.slug, t.facet, t.display_name
FROM public_terms t
WHERE t.parent_id = ?
ORDER BY t.position, t.display_name, t.id;

-- name: ListPublicTermPieces :many
SELECT p.slug, p.title, p.kind, p.conservation_status, p.is_stub
FROM pieces p
WHERE p.current_revision_id IS NOT NULL AND NOT p.is_stub
    AND EXISTS (
        SELECT 1
        FROM piece_terms pt
        JOIN term_ancestors ta ON ta.descendant_id = pt.term_id
        JOIN public_terms d ON d.id = ta.descendant_id
        WHERE pt.piece_id = p.id AND ta.ancestor_id = sqlc.arg(term_id)
    )
ORDER BY p.sort_title, p.id
LIMIT ? OFFSET ?;

-- name: ListPublicTermPersons :many
SELECT p.slug, p.name, p.kind, p.is_stub
FROM listed_persons p
WHERE NOT p.is_stub
    AND EXISTS (
        SELECT 1
        FROM person_affiliations pa
        JOIN term_ancestors ta ON ta.descendant_id = pa.term_id
        JOIN public_terms d ON d.id = ta.descendant_id
        WHERE pa.person_id = p.id AND ta.ancestor_id = sqlc.arg(term_id)
    )
ORDER BY p.sort_name, p.id
LIMIT ? OFFSET ?;

-- name: GetPublicCollection :one
SELECT c.id, c.name, c.kind, c.url, c.description_md,
    r.slug AS region_slug, r.facet AS region_facet, r.display_name AS region_display_name,
    COALESCE(rev.reviewed_at, rev.created_at) AS updated_at
FROM collections c
JOIN revisions rev ON rev.id = c.current_revision_id
LEFT JOIN public_terms r ON r.id = c.region_term_id
WHERE c.id = ? AND c.current_revision_id IS NOT NULL;

-- A collection's citations are its visible links, once per public piece or public person that each
-- is attached to, whatever roles it is attached with.

-- name: ListPublicCollectionCitations :many
SELECT DISTINCT l.id AS link_id, l.url, l.title, l.locator, a.piece_id, a.person_id,
    COALESCE(p.sort_title, pe.sort_name) AS sort_key,
    p.slug AS piece_slug, p.title AS piece_title, p.kind AS piece_kind,
    p.conservation_status AS piece_conservation_status, p.is_stub AS piece_is_stub,
    pe.slug AS person_slug, pe.name AS person_name, pe.kind AS person_kind, pe.is_stub AS person_is_stub,
    pe.status AS person_status
FROM links l
JOIN public_link_attachments a ON a.link_id = l.id
LEFT JOIN pieces p ON p.id = a.piece_id
LEFT JOIN persons pe ON pe.id = a.person_id
WHERE l.collection_id = ? AND NOT l.is_hidden
ORDER BY sort_key, l.id, a.piece_id, a.person_id
LIMIT ?;

-- name: CountPublicCollectionCitations :one
SELECT COUNT(*)
FROM (
    SELECT DISTINCT l.id, a.piece_id, a.person_id
    FROM links l
    JOIN public_link_attachments a ON a.link_id = l.id
    WHERE l.collection_id = ? AND NOT l.is_hidden
) cited;

-- name: ListLinkAttachmentRoles :many
SELECT link_id, piece_id, person_id, role
FROM link_attachments
WHERE link_id IN (sqlc.slice('link_ids'))
ORDER BY link_id, position, id;

-- name: ListPublicEvents :many
SELECT slug, name
FROM events
WHERE current_revision_id IS NOT NULL
ORDER BY name, id
LIMIT ? OFFSET ?;

-- name: CountPublicEvents :one
SELECT COUNT(*)
FROM events
WHERE current_revision_id IS NOT NULL;

-- name: GetPublicEvent :one
SELECT e.id, e.slug, e.name, COALESCE(r.reviewed_at, r.created_at) AS updated_at
FROM events e
JOIN revisions r ON r.id = e.current_revision_id
WHERE e.slug = ?;

-- An event's performances are on visible links attached to a public piece or a public person, as
-- a performance only an unapproved entity's links record may name them. A performance of a piece
-- that is not public is left out entirely, as on a person's page.

-- name: ListPublicEventPerformances :many
SELECT perf.id, perf.year, perf.description_verbatim, l.url, l.title, l.platform,
    p.slug AS piece_slug, p.title AS piece_title, p.kind AS piece_kind,
    p.conservation_status AS piece_conservation_status, p.is_stub AS piece_is_stub
FROM performances perf
JOIN links l ON l.id = perf.link_id
LEFT JOIN pieces p ON p.id = perf.piece_id
WHERE perf.event_id = sqlc.arg(event_id) AND NOT l.is_hidden
    AND (perf.piece_id IS NULL OR p.current_revision_id IS NOT NULL)
    AND EXISTS (SELECT 1 FROM public_link_attachments a WHERE a.link_id = perf.link_id)
ORDER BY perf.year IS NULL, perf.year DESC, perf.id
LIMIT ?;

-- name: CountPublicEventPerformances :one
SELECT COUNT(*)
FROM performances perf
JOIN links l ON l.id = perf.link_id
LEFT JOIN pieces p ON p.id = perf.piece_id
WHERE perf.event_id = ? AND NOT l.is_hidden
    AND (perf.piece_id IS NULL OR p.current_revision_id IS NOT NULL)
    AND EXISTS (SELECT 1 FROM public_link_attachments a WHERE a.link_id = perf.link_id);

-- name: ListPublicTermsBySlug :many
SELECT t.id, t.slug, t.facet
FROM public_terms t
WHERE t.slug IN (sqlc.slice('slugs'))
    AND IF(sqlc.arg(affiliations), t.facet = 'affiliation', t.facet <> 'affiliation')
ORDER BY t.facet, t.id;

-- name: ListPublicCollections :many
SELECT id, name, kind, url
FROM collections
WHERE current_revision_id IS NOT NULL
    AND (sqlc.arg(any_kind) OR kind IN (sqlc.slice('kinds')))
    AND (sqlc.arg(any_letter) OR sort_letter = sqlc.arg(letter))
ORDER BY sort_name, id
LIMIT ? OFFSET ?;

-- name: CountPublicCollectionsByLetter :many
SELECT sort_letter, COUNT(*) AS count
FROM collections
WHERE current_revision_id IS NOT NULL AND (sqlc.arg(any_kind) OR kind IN (sqlc.slice('kinds')))
GROUP BY sort_letter
ORDER BY sort_letter;

-- An empty reason lists the entries needing work for any reason.

-- name: ListPublicNeedsWork :many
SELECT entity_type, slug, title, stub, unassessed, missing_licensing, dead_links
FROM needs_work
WHERE CASE sqlc.arg(reason)
    WHEN '' THEN TRUE
    WHEN 'stub' THEN stub
    WHEN 'unassessed' THEN unassessed
    WHEN 'missing_licensing' THEN missing_licensing
    WHEN 'dead_links' THEN dead_links
    ELSE FALSE
END
ORDER BY entity_type = 'person', sort_key, id
LIMIT ? OFFSET ?;

-- name: CountPublicNeedsWork :one
SELECT
    COUNT(*) AS total,
    CAST(COALESCE(SUM(stub), 0) AS SIGNED) AS stub,
    CAST(COALESCE(SUM(unassessed), 0) AS SIGNED) AS unassessed,
    CAST(COALESCE(SUM(missing_licensing), 0) AS SIGNED) AS missing_licensing,
    CAST(COALESCE(SUM(dead_links), 0) AS SIGNED) AS dead_links
FROM needs_work;

-- ============================================
-- Catalogue: public history and revisions
--
-- Only approved revisions of public entities are public. Authors are shown by display name only.
-- ============================================

-- name: GetPublicPieceID :one
SELECT id FROM pieces WHERE slug = ? AND current_revision_id IS NOT NULL;

-- name: GetPublicPersonID :one
SELECT id FROM persons WHERE slug = ? AND current_revision_id IS NOT NULL;

-- name: GetPublicTermID :one
SELECT t.id
FROM public_terms t
WHERE t.slug = ?;

-- name: GetPublicEventID :one
SELECT id FROM events WHERE slug = ? AND current_revision_id IS NOT NULL;

-- name: GetPublicCollectionID :one
SELECT id FROM collections WHERE id = ? AND current_revision_id IS NOT NULL;

-- name: ListApprovedRevisions :many
SELECT r.id, r.source, r.summary, r.created_at, u.display_name AS author_display_name
FROM revisions r
LEFT JOIN users u ON u.id = r.author_user_id
WHERE r.entity_type = ? AND r.entity_id = ? AND r.status = 'approved'
ORDER BY r.created_at DESC, r.id DESC
LIMIT ? OFFSET ?;

-- name: CountApprovedRevisions :one
SELECT COUNT(*)
FROM revisions
WHERE entity_type = ? AND entity_id = ? AND status = 'approved';

-- name: ListRevisionContributors :many
SELECT revision_id, name
FROM revision_contributors
WHERE revision_id IN (sqlc.slice('revision_ids'))
ORDER BY revision_id, position;

-- name: GetRevision :one
SELECT r.id, r.entity_type, r.entity_id, r.base_revision_id, r.author_user_id, r.source, r.status, r.summary,
    r.review_note, r.reviewed_at, r.created_at, r.snapshot_json, u.display_name AS author_display_name
FROM revisions r
LEFT JOIN users u ON u.id = r.author_user_id
WHERE r.id = ?;

-- name: GetCurrentRevisionID :one
SELECT x.current_revision_id FROM pieces x WHERE sqlc.arg(entity_type) = 'piece' AND x.id = sqlc.arg(id)
UNION ALL SELECT x.current_revision_id FROM persons x WHERE sqlc.arg(entity_type) = 'person' AND x.id = sqlc.arg(id)
UNION ALL SELECT x.current_revision_id FROM terms x WHERE sqlc.arg(entity_type) = 'term' AND x.id = sqlc.arg(id)
UNION ALL SELECT x.current_revision_id FROM collections x WHERE sqlc.arg(entity_type) = 'collection' AND x.id = sqlc.arg(id)
UNION ALL SELECT x.current_revision_id FROM events x WHERE sqlc.arg(entity_type) = 'event' AND x.id = sqlc.arg(id);

-- A revision's base is shown only if it is an approved revision of the same entity.

-- name: GetApprovedBaseRevision :one
SELECT b.id, b.snapshot_json
FROM revisions r
JOIN revisions b ON b.id = r.base_revision_id
WHERE r.id = ? AND b.status = 'approved' AND b.entity_type = r.entity_type AND b.entity_id = r.entity_id;

-- The current state of the entities and links snapshot documents reference, which their views are redacted by.

-- name: ListPublicPiecesByID :many
SELECT id, slug, title, kind, conservation_status, is_stub
FROM pieces
WHERE id IN (sqlc.slice('ids')) AND current_revision_id IS NOT NULL;

-- name: ListPublicPersonsByID :many
SELECT id, slug, name, kind, status, is_stub
FROM persons
WHERE id IN (sqlc.slice('ids')) AND current_revision_id IS NOT NULL;

-- name: ListPublicTermsByID :many
SELECT t.id, t.slug, t.facet, t.display_name
FROM public_terms t
WHERE t.id IN (sqlc.slice('ids'));

-- name: ListPublicCollectionsByID :many
SELECT id, name, kind, url
FROM collections
WHERE id IN (sqlc.slice('ids')) AND current_revision_id IS NOT NULL;

-- name: ListPublicEventsByID :many
SELECT id, slug, name
FROM events
WHERE id IN (sqlc.slice('ids')) AND current_revision_id IS NOT NULL;

-- The hidden links among a snapshot's, found by normalized URL as approval upserts them. Every link's normalized_url
-- is domain.NormalizeURL(url) (DEPLOY.md, "The normalized URL invariant"); the caller queries with normalized
-- (ASCII) URLs only.

-- name: ListHiddenNormalizedURLs :many
SELECT normalized_url
FROM links
WHERE is_hidden AND normalized_url IN (sqlc.slice('normalized_urls'));

-- ============================================
-- Catalogue writes: the import and approval
--
-- The importer writes a whole catalogue into an empty database in one transaction, with the IDs the import
-- assigned, every row of a table before the rows of tables referring to it. Approval writes one document. Both
-- use the entity inserts (an approval's id is NULL, for a new auto-increment ID) and the child inserts. Each entity
-- row carries its approved revision as its current revision directly. A links row's normalized_url is
-- domain.NormalizeURL(url) (DEPLOY.md, "The normalized URL invariant"), and its liveness is the column default.
-- ============================================

-- name: InsertImportedRevision :exec
INSERT INTO revisions (id, entity_type, entity_id, source, status, snapshot_json, summary, created_at)
VALUES (?, ?, ?, 'import', 'approved', ?, ?, ?);

-- name: InsertRevisionContributor :exec
INSERT INTO revision_contributors (revision_id, position, name)
VALUES (?, ?, ?);

-- name: InsertTerm :execlastid
INSERT INTO terms (id, facet, name, display_name, slug, parent_id, related_affiliation_id, description_md, position,
    current_revision_id, legacy_wiki_pageid, legacy_title)
VALUES (sqlc.narg(id), ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: InsertTermAncestor :exec
INSERT INTO term_ancestors (ancestor_id, descendant_id, depth)
VALUES (?, ?, ?);

-- name: InsertCollection :execlastid
INSERT INTO collections (id, name, sort_name, sort_letter, url, kind, description_md, region_term_id,
    current_revision_id)
VALUES (sqlc.narg(id), ?, ?, ?, ?, ?, ?, ?, ?);

-- name: InsertEvent :execlastid
INSERT INTO events (id, slug, name, current_revision_id, legacy_wiki_pageid, legacy_title)
VALUES (sqlc.narg(id), ?, ?, ?, ?, ?);

-- name: InsertPerson :execlastid
INSERT INTO persons (id, slug, name, sort_name, sort_letter, kind, status, notes_md, licensing_notes_md,
    licensing_status, is_stub, current_revision_id, legacy_wiki_pageid, legacy_title)
VALUES (sqlc.narg(id), ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: InsertPersonAlias :exec
INSERT INTO person_aliases (person_id, name, kind)
VALUES (?, ?, ?);

-- name: InsertPersonRole :exec
INSERT INTO person_roles (person_id, role)
VALUES (?, ?);

-- name: InsertPersonAffiliation :exec
INSERT INTO person_affiliations (person_id, term_id)
VALUES (?, ?);

-- name: InsertPiece :execlastid
INSERT INTO pieces (id, slug, title, sort_title, sort_letter, kind, conservation_status, is_stub, notes_md,
    version_notes_md, licensing_notes_md, licensing_status, legacy_had_inline_lyrics, current_revision_id,
    legacy_wiki_pageid, legacy_title)
VALUES (sqlc.narg(id), ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: InsertPieceAlias :exec
INSERT INTO piece_aliases (piece_id, text, kind)
VALUES (?, ?, ?);

-- name: InsertPieceTerm :exec
INSERT INTO piece_terms (piece_id, term_id, position)
VALUES (?, ?, ?);

-- name: InsertPieceCredit :exec
INSERT INTO piece_credits (piece_id, person_id, role, attribution, certainty, position)
VALUES (?, ?, ?, ?, ?, ?);

-- name: InsertImportedLink :exec
INSERT INTO links (id, url, normalized_url, title, description, platform, place_type, collection_id, locator,
    is_hidden)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: InsertLinkAttachment :exec
INSERT INTO link_attachments (link_id, piece_id, person_id, role, position)
VALUES (?, ?, ?, ?, ?);

-- name: InsertPerformance :execlastid
INSERT INTO performances (link_id, piece_id, event_id, year, uploader, description_verbatim, owner_piece_id,
    owner_person_id)
VALUES (?, ?, ?, ?, ?, ?, ?, ?);

-- name: InsertPerformancePerformer :exec
INSERT INTO performance_performers (performance_id, person_id, position)
VALUES (?, ?, ?);

-- Approval of an edit rewrites the entity row and replaces its child rows, the attachments of its links and the
-- performances it owns. Links are shared: one is inserted, or its editor fields updated, by normalized URL, and its
-- hidden, liveness, check and archive state is never written.

-- name: UpdatePiece :exec
UPDATE pieces
SET title = ?, sort_title = ?, sort_letter = ?, kind = ?, conservation_status = ?, is_stub = ?, notes_md = ?,
    version_notes_md = ?, licensing_notes_md = ?, licensing_status = ?, current_revision_id = ?
WHERE id = ?;

-- name: UpdatePerson :exec
UPDATE persons
SET name = ?, sort_name = ?, sort_letter = ?, kind = ?, status = ?, notes_md = ?, licensing_notes_md = ?,
    licensing_status = ?, is_stub = ?, current_revision_id = ?
WHERE id = ?;

-- name: UpdateTerm :exec
UPDATE terms
SET facet = ?, name = ?, display_name = ?, parent_id = ?, related_affiliation_id = ?, description_md = ?,
    position = ?, current_revision_id = ?
WHERE id = ?;

-- name: UpdateCollection :exec
UPDATE collections
SET name = ?, sort_name = ?, sort_letter = ?, url = ?, kind = ?, description_md = ?, region_term_id = ?,
    current_revision_id = ?
WHERE id = ?;

-- name: UpdateEvent :exec
UPDATE events
SET name = ?, current_revision_id = ?
WHERE id = ?;

-- name: DeletePieceAliases :exec
DELETE FROM piece_aliases WHERE piece_id = ?;

-- name: DeletePieceTerms :exec
DELETE FROM piece_terms WHERE piece_id = ?;

-- name: DeletePieceCredits :exec
DELETE FROM piece_credits WHERE piece_id = ?;

-- name: DeletePersonAliases :exec
DELETE FROM person_aliases WHERE person_id = ?;

-- name: DeletePersonRoles :exec
DELETE FROM person_roles WHERE person_id = ?;

-- name: DeletePersonAffiliations :exec
DELETE FROM person_affiliations WHERE person_id = ?;

-- name: DeleteTermAncestors :exec
DELETE FROM term_ancestors;

-- name: DeleteLinkAttachments :exec
DELETE FROM link_attachments WHERE piece_id <=> sqlc.narg(piece_id) AND person_id <=> sqlc.narg(person_id);

-- name: DeleteOwnedPerformances :exec
DELETE FROM performances
WHERE owner_piece_id <=> sqlc.narg(owner_piece_id) AND owner_person_id <=> sqlc.narg(owner_person_id);

-- LAST_INSERT_ID(id) makes an existing row's ID the statement's insert ID.

-- name: UpsertLink :execlastid
INSERT INTO links (url, normalized_url, title, description, platform, place_type, collection_id, locator)
VALUES (?, ?, ?, ?, ?, ?, ?, ?)
ON DUPLICATE KEY UPDATE id = LAST_INSERT_ID(id), url = VALUES(url), title = VALUES(title),
    description = VALUES(description), platform = VALUES(platform), place_type = VALUES(place_type),
    collection_id = VALUES(collection_id), locator = VALUES(locator);

-- The taken slugs of each type, for a new entity's slug.

-- name: ListPieceSlugs :many
SELECT slug FROM pieces;

-- name: ListPersonSlugs :many
SELECT slug FROM persons;

-- name: ListTermSlugs :many
SELECT slug FROM terms;

-- name: ListEventSlugs :many
SELECT slug FROM events;

-- ============================================
-- Revisions: submission and moderation
--
-- Each change is one transaction that locks the revision it changes, or the author's user row for a submission,
-- with FOR UPDATE.
-- ============================================

-- name: LockUser :one
SELECT id FROM users WHERE id = ? FOR UPDATE;

-- name: LockRevision :one
SELECT id, status, author_user_id FROM revisions WHERE id = ? FOR UPDATE;

-- name: GetApprovedRevisionEntity :one
SELECT entity_id FROM revisions WHERE id = ? AND entity_type = ? AND status = 'approved';

-- name: WithdrawPendingRevisionsOfEntity :exec
UPDATE revisions
SET status = 'withdrawn'
WHERE author_user_id = ? AND entity_type = ? AND entity_id = ? AND status = 'pending';

-- name: InsertRevision :execlastid
INSERT INTO revisions (entity_type, entity_id, base_revision_id, author_user_id, source, status, snapshot_json,
    summary, created_at)
VALUES (?, ?, ?, ?, 'user', 'pending', ?, ?, ?);

-- name: UpdateRevisionStatus :exec
UPDATE revisions
SET status = ?, reviewer_user_id = ?, reviewed_at = ?, review_note = ?
WHERE id = ?;

-- name: SetRevisionEntity :exec
UPDATE revisions SET entity_id = ? WHERE id = ?;

-- name: SetRevisionSnapshot :exec
UPDATE revisions SET snapshot_json = ? WHERE id = ?;

-- name: GetOwnPendingRevision :one
SELECT id, base_revision_id, snapshot_json
FROM revisions
WHERE entity_type = ? AND entity_id = ? AND author_user_id = ? AND status = 'pending'
ORDER BY id DESC
LIMIT 1;

-- A listed revision's entity: its slug ('' for a collection), name and current revision; for a new entity's
-- revision, '' and NULL.

-- name: ListAuthorRevisions :many
SELECT r.id, r.entity_type, r.entity_id, r.base_revision_id, r.status, r.summary, r.created_at, r.review_note,
    r.reviewed_at,
    COALESCE(p.slug, pe.slug, t.slug, e.slug, '') AS entity_slug,
    COALESCE(p.title, pe.name, t.display_name, c.name, e.name, '') AS entity_name,
    COALESCE(p.current_revision_id, pe.current_revision_id, t.current_revision_id, c.current_revision_id,
        e.current_revision_id) AS current_revision_id
FROM revisions r
LEFT JOIN pieces p ON r.entity_type = 'piece' AND p.id = r.entity_id
LEFT JOIN persons pe ON r.entity_type = 'person' AND pe.id = r.entity_id
LEFT JOIN terms t ON r.entity_type = 'term' AND t.id = r.entity_id
LEFT JOIN collections c ON r.entity_type = 'collection' AND c.id = r.entity_id
LEFT JOIN events e ON r.entity_type = 'event' AND e.id = r.entity_id
WHERE r.author_user_id = sqlc.arg(author_user_id)
    AND (sqlc.narg(status) IS NULL OR r.status = sqlc.narg(status))
ORDER BY r.created_at DESC, r.id DESC
LIMIT ? OFFSET ?;

-- name: CountAuthorRevisions :one
SELECT COUNT(*)
FROM revisions
WHERE author_user_id = sqlc.arg(author_user_id) AND (sqlc.narg(status) IS NULL OR status = sqlc.narg(status));

-- name: ListPendingRevisions :many
SELECT r.id, r.entity_type, r.entity_id, r.base_revision_id, r.author_user_id, r.summary, r.created_at,
    u.display_name AS author_display_name,
    COALESCE(p.slug, pe.slug, t.slug, e.slug, '') AS entity_slug,
    COALESCE(p.title, pe.name, t.display_name, c.name, e.name, '') AS entity_name,
    COALESCE(p.current_revision_id, pe.current_revision_id, t.current_revision_id, c.current_revision_id,
        e.current_revision_id) AS current_revision_id
FROM revisions r
JOIN users u ON u.id = r.author_user_id
LEFT JOIN pieces p ON r.entity_type = 'piece' AND p.id = r.entity_id
LEFT JOIN persons pe ON r.entity_type = 'person' AND pe.id = r.entity_id
LEFT JOIN terms t ON r.entity_type = 'term' AND t.id = r.entity_id
LEFT JOIN collections c ON r.entity_type = 'collection' AND c.id = r.entity_id
LEFT JOIN events e ON r.entity_type = 'event' AND e.id = r.entity_id
WHERE r.status = 'pending'
ORDER BY r.created_at, r.id
LIMIT ? OFFSET ?;

-- name: CountPendingRevisions :one
SELECT COUNT(*) FROM revisions WHERE status = 'pending';

-- ============================================
-- Revisions: what an editor document references
-- ============================================

-- name: ListPublicPieceIDsBySlug :many
SELECT id, slug FROM pieces WHERE slug IN (sqlc.slice('slugs')) AND current_revision_id IS NOT NULL;

-- name: ListPublicPersonIDsBySlug :many
SELECT id, slug FROM persons WHERE slug IN (sqlc.slice('slugs')) AND current_revision_id IS NOT NULL;

-- name: ListPublicTermIDsBySlug :many
SELECT t.id, t.slug FROM public_terms t WHERE t.slug IN (sqlc.slice('slugs'));

-- name: ListPublicEventIDsBySlug :many
SELECT id, slug FROM events WHERE slug IN (sqlc.slice('slugs')) AND current_revision_id IS NOT NULL;

-- name: ListTerms :many
SELECT CAST(id AS SIGNED) AS id, facet, parent_id, name FROM terms;

-- name: ListCollectionIDs :many
SELECT CAST(id AS SIGNED) AS id FROM collections;

-- The current documents of the public entities of a type, for duplicate checks.

-- name: ListCurrentDocuments :many
SELECT r.entity_id, r.snapshot_json
FROM revisions r
WHERE r.entity_type = ? AND r.id IN (
    SELECT current_revision_id FROM pieces
    UNION ALL SELECT current_revision_id FROM persons
    UNION ALL SELECT current_revision_id FROM terms
    UNION ALL SELECT current_revision_id FROM collections
    UNION ALL SELECT current_revision_id FROM events
);


-- Links never checked come first, then the longest unchecked.

-- name: ListLinksDueForCheck :many
SELECT id, url, liveness, liveness_failures
FROM links
WHERE is_hidden = FALSE AND (last_checked_at IS NULL OR last_checked_at < sqlc.arg(checked_before))
ORDER BY last_checked_at IS NOT NULL, last_checked_at, id;


-- name: UpdateLinkCheck :exec
UPDATE links
SET liveness = sqlc.arg(liveness), liveness_failures = sqlc.arg(liveness_failures),
    last_checked_at = sqlc.arg(checked_at)
WHERE id = sqlc.arg(id);


-- Links with no archived copy whose archive was never looked up, or not since the cutoff: dead links first.

-- name: ListLinksDueForArchive :many
SELECT id, url
FROM links
WHERE is_hidden = FALSE AND archived_url IS NULL
    AND (archive_checked_at IS NULL OR archive_checked_at < sqlc.arg(checked_before))
ORDER BY liveness <> 'dead', archive_checked_at IS NOT NULL, archive_checked_at, id;


-- A NULL archived_url records a lookup that found nothing.

-- name: UpdateLinkArchive :exec
UPDATE links
SET archived_url = COALESCE(sqlc.narg(archived_url), archived_url), archive_checked_at = sqlc.arg(checked_at)
WHERE id = sqlc.arg(id);

-- ============================================
-- Link takedown and contact requests
-- ============================================

-- name: SetLinkHidden :execrows
UPDATE links SET is_hidden = ? WHERE id = ?;

-- name: GetModerationLink :one
SELECT id, url, title, liveness, is_hidden FROM links WHERE normalized_url = ?;

-- name: ListModerationLinkAttachments :many
SELECT a.role, pc.slug AS piece_slug, pc.title AS piece_title, ps.slug AS person_slug, ps.name AS person_name
FROM link_attachments a
LEFT JOIN pieces pc ON pc.id = a.piece_id
LEFT JOIN persons ps ON ps.id = a.person_id
WHERE a.link_id = ?
ORDER BY a.piece_id IS NULL, a.piece_id, a.person_id, a.position, a.id;

-- name: InsertContactRequest :execresult
INSERT INTO contact_requests (kind, name, email, message, url, created_at)
VALUES (?, ?, ?, ?, ?, ?);

-- name: ListContactRequests :many
SELECT id, kind, name, email, message, url, status, created_at, resolved_by_user_id, resolved_at, resolution_note
FROM contact_requests
WHERE status = ?
ORDER BY created_at, id
LIMIT ? OFFSET ?;

-- name: CountContactRequests :one
SELECT COUNT(*) FROM contact_requests WHERE status = ?;

-- name: GetContactRequestStatus :one
SELECT status FROM contact_requests WHERE id = ?;

-- name: CloseContactRequest :exec
UPDATE contact_requests
SET status = ?, resolved_by_user_id = ?, resolved_at = ?, resolution_note = ?
WHERE id = ?;
