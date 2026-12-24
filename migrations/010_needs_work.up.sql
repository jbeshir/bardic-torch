-- The public pieces and persons that need work, with a column per reason (domain.NeedsWorkReason). A restricted
-- piece needs work only for being a stub, only a community bard needs licensing, and a dead link counts only if it
-- is visible. Persons who prefer no page are left out.
CREATE SQL SECURITY INVOKER VIEW `needs_work` AS
SELECT c.*
FROM (
    SELECT
        'piece' AS `entity_type`,
        p.`id`,
        p.`slug`,
        p.`title`,
        p.`sort_title` AS `sort_key`,
        p.`is_stub` AS `stub`,
        p.`conservation_status` = 'unassessed' AS `unassessed`,
        p.`conservation_status` <> 'restricted' AND p.`licensing_status` = 'unknown' AS `missing_licensing`,
        p.`conservation_status` <> 'restricted' AND EXISTS (
            SELECT 1
            FROM `link_attachments` a
            JOIN `links` l ON l.`id` = a.`link_id`
            WHERE a.`piece_id` = p.`id` AND NOT l.`is_hidden` AND l.`liveness` = 'dead'
        ) AS `dead_links`
    FROM `pieces` p
    WHERE p.`current_revision_id` IS NOT NULL
    UNION ALL
    SELECT
        'person',
        pe.`id`,
        pe.`slug`,
        pe.`name`,
        pe.`sort_name`,
        pe.`is_stub`,
        FALSE,
        pe.`kind` = 'community_bard' AND pe.`licensing_status` = 'unknown',
        EXISTS (
            SELECT 1
            FROM `link_attachments` a
            JOIN `links` l ON l.`id` = a.`link_id`
            WHERE a.`person_id` = pe.`id` AND NOT l.`is_hidden` AND l.`liveness` = 'dead'
        )
    FROM `listed_persons` pe
) c
WHERE c.`stub` OR c.`unassessed` OR c.`missing_licensing` OR c.`dead_links`;
