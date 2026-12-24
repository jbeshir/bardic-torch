package mysql

import (
	"context"
	"fmt"

	"github.com/jbeshir/bardic-torch/internal/datasources/mysql/queries"
	"github.com/jbeshir/bardic-torch/internal/domain"
)

// ListPublicNeedsWork lists one page of the public pieces and persons needing work, for reason or (if it is nil)
// any reason, pieces first, each by sort key and ID, with the total and the count for every reason. The
// needs_work view defines the reasons.
func (r *Repository) ListPublicNeedsWork(
	ctx context.Context, reason *domain.NeedsWorkReason, page domain.Page,
) (domain.NeedsWorkList, error) {
	params := queries.ListPublicNeedsWorkParams{Reason: "", Limit: page.Limit, Offset: page.Offset}
	if reason != nil {
		params.Reason = string(*reason)
	}

	var list domain.NeedsWorkList
	err := r.readOnly(ctx, func(c *catalogueReader) error {
		rows, err := c.q.ListPublicNeedsWork(ctx, params)
		if err != nil {
			return fmt.Errorf("fetching entries: %w", queryError(err))
		}
		counts, err := c.q.CountPublicNeedsWork(ctx)
		if err != nil {
			return fmt.Errorf("fetching counts: %w", queryError(err))
		}
		list = needsWorkList(rows, counts, reason)
		return nil
	})
	if err != nil {
		return domain.NeedsWorkList{}, fmt.Errorf("listing public needs-work entries: %w", err)
	}

	return list, nil
}

func needsWorkList(
	rows []queries.ListPublicNeedsWorkRow, counts queries.CountPublicNeedsWorkRow, reason *domain.NeedsWorkReason,
) domain.NeedsWorkList {
	list := domain.NeedsWorkList{
		Entries: make([]domain.NeedsWorkEntry, 0, len(rows)),
		Total:   counts.Total,
		Counts: []domain.NeedsWorkCount{
			{Reason: domain.NeedsWorkReasonStub, Count: counts.Stub},
			{Reason: domain.NeedsWorkReasonUnassessed, Count: counts.Unassessed},
			{Reason: domain.NeedsWorkReasonMissingLicensing, Count: counts.MissingLicensing},
			{Reason: domain.NeedsWorkReasonDeadLinks, Count: counts.DeadLinks},
		},
	}
	for _, count := range list.Counts {
		if reason != nil && *reason == count.Reason {
			list.Total = count.Count
		}
	}
	for _, row := range rows {
		list.Entries = append(list.Entries, domain.NeedsWorkEntry{
			EntityType: domain.EntityType(row.EntityType), Slug: row.Slug, Title: row.Title, Reasons: needsWorkReasons(row),
		})
	}

	return list
}

func needsWorkReasons(row queries.ListPublicNeedsWorkRow) []domain.NeedsWorkReason {
	var reasons []domain.NeedsWorkReason
	if row.Stub {
		reasons = append(reasons, domain.NeedsWorkReasonStub)
	}
	if row.Unassessed {
		reasons = append(reasons, domain.NeedsWorkReasonUnassessed)
	}
	if row.MissingLicensing.Bool {
		reasons = append(reasons, domain.NeedsWorkReasonMissingLicensing)
	}
	if row.DeadLinks.Bool {
		reasons = append(reasons, domain.NeedsWorkReasonDeadLinks)
	}

	return reasons
}
