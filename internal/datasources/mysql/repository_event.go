package mysql

import (
	"context"
	"fmt"

	"github.com/jbeshir/bardic-torch/internal/datasources/mysql/queries"
	"github.com/jbeshir/bardic-torch/internal/domain"
)

// ListPublicEvents lists page of the public events, by name and ID, with how many there are in all.
func (r *Repository) ListPublicEvents(ctx context.Context, page domain.Page) (domain.EventList, error) {
	list := domain.EventList{Events: []domain.EventSummary{}}
	err := r.readOnly(ctx, func(q *queries.Queries) error {
		rows, err := q.ListPublicEvents(ctx, queries.ListPublicEventsParams{Limit: page.Limit, Offset: page.Offset})
		if err != nil {
			return fmt.Errorf("fetching events: %w", err)
		}
		for _, row := range rows {
			list.Events = append(list.Events, domain.EventSummary(row))
		}
		if list.Total, err = q.CountPublicEvents(ctx); err != nil {
			return fmt.Errorf("counting public events: %w", err)
		}
		return nil
	})
	if err != nil {
		return domain.EventList{}, fmt.Errorf("listing public events: %w", err)
	}

	return list, nil
}

// GetPublicEvent retrieves a public event by slug with the first of its performances, returning
// datasources.ErrNotFound if no public event has the slug.
func (r *Repository) GetPublicEvent(ctx context.Context, slug string) (domain.Event, error) {
	var event domain.Event
	err := r.readOnly(ctx, func(q *queries.Queries) error {
		var err error
		event, err = loadEvent(ctx, q, slug)
		return err
	})
	if err != nil {
		return domain.Event{}, fmt.Errorf("getting public event [%s]: %w", slug, err)
	}

	return event, nil
}

func loadEvent(ctx context.Context, q *queries.Queries, slug string) (domain.Event, error) {
	row, err := q.GetPublicEvent(ctx, slug)
	if err != nil {
		return domain.Event{}, lookupError("event", err)
	}

	event := domain.Event{
		EventSummary: domain.EventSummary{Slug: row.Slug, Name: row.Name},
		UpdatedAt:    row.UpdatedAt,
	}
	if event.Performances, err = loadEventPerformances(ctx, q, row.ID); err != nil {
		return domain.Event{}, err
	}
	if event.PerformancesTotal, err = q.CountPublicEventPerformances(ctx, someID(row.ID)); err != nil {
		return domain.Event{}, fmt.Errorf("fetching performance count: %w", err)
	}

	return event, nil
}

func loadEventPerformances(
	ctx context.Context, q *queries.Queries, eventID int64,
) ([]domain.EventPerformance, error) {
	rows, err := q.ListPublicEventPerformances(ctx, queries.ListPublicEventPerformancesParams{
		EventID: someID(eventID), Limit: domain.MaxNestedListItems})
	if err != nil {
		return nil, fmt.Errorf("fetching performances: %w", err)
	}
	ids := make([]int64, 0, len(rows))
	var slugs []string
	for _, row := range rows {
		ids = append(ids, row.ID)
		if row.PieceSlug.Valid {
			slugs = append(slugs, row.PieceSlug.String)
		}
	}
	creditNames, err := loadCreditNames(ctx, q, slugs)
	if err != nil {
		return nil, err
	}
	performers, err := loadPerformers(ctx, q, ids)
	if err != nil {
		return nil, err
	}

	return convertRows(rows, func(row queries.ListPublicEventPerformancesRow) (domain.EventPerformance, error) {
		piece, err := optionalPieceSummary(creditNames, row.PieceSlug, row.PieceTitle, row.PieceKind,
			row.PieceConservationStatus, row.PieceIsStub)
		return domain.EventPerformance{
			Link: domain.PerformanceLink{
				URL: row.Url, Title: stringPtr(row.Title), Platform: stringPtr(row.Platform),
			},
			Piece:               piece,
			Year:                int16Ptr(row.Year),
			Performers:          performers[row.ID],
			DescriptionVerbatim: row.DescriptionVerbatim,
		}, err
	})
}
