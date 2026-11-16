package domain

import "fmt"

// The Scan methods below implement sql.Scanner for the vocabularies stored in ENUM columns, and for Letter. They
// return ErrUnknownEnumValue for a value this release does not know, one a newer release wrote before a rollback: the
// read fails rather than serve a value outside the API's contract.

// scanEnum sets e to the column value src.
func scanEnum[E Enum](e *E, src any) error {
	var value E
	switch src := src.(type) {
	case []byte:
		value = E(src)
	case string:
		value = E(src)
	default:
		return fmt.Errorf("cannot scan %T as %T", src, value)
	}
	if !value.Valid() {
		return fmt.Errorf("%w [%s] of %T", ErrUnknownEnumValue, string(value), value)
	}
	*e = value

	return nil
}

// Scan implements sql.Scanner.
func (e *EntityType) Scan(src any) error { return scanEnum(e, src) }

// Scan implements sql.Scanner.
func (r *RevisionSource) Scan(src any) error { return scanEnum(r, src) }

// Scan implements sql.Scanner.
func (r *RevisionStatus) Scan(src any) error { return scanEnum(r, src) }

// Scan implements sql.Scanner.
func (f *Facet) Scan(src any) error { return scanEnum(f, src) }

// Scan implements sql.Scanner.
func (c *CollectionKind) Scan(src any) error { return scanEnum(c, src) }

// Scan implements sql.Scanner.
func (p *PersonKind) Scan(src any) error { return scanEnum(p, src) }

// Scan implements sql.Scanner.
func (p *PersonStatus) Scan(src any) error { return scanEnum(p, src) }

// Scan implements sql.Scanner.
func (l *LicensingStatus) Scan(src any) error { return scanEnum(l, src) }

// Scan implements sql.Scanner.
func (p *PersonAliasKind) Scan(src any) error { return scanEnum(p, src) }

// Scan implements sql.Scanner.
func (p *PersonRole) Scan(src any) error { return scanEnum(p, src) }

// Scan implements sql.Scanner.
func (p *PieceKind) Scan(src any) error { return scanEnum(p, src) }

// Scan implements sql.Scanner.
func (c *ConservationStatus) Scan(src any) error { return scanEnum(c, src) }

// Scan implements sql.Scanner.
func (p *PieceAliasKind) Scan(src any) error { return scanEnum(p, src) }

// Scan implements sql.Scanner.
func (c *CreditRole) Scan(src any) error { return scanEnum(c, src) }

// Scan implements sql.Scanner.
func (a *Attribution) Scan(src any) error { return scanEnum(a, src) }

// Scan implements sql.Scanner.
func (c *Certainty) Scan(src any) error { return scanEnum(c, src) }

// Scan implements sql.Scanner.
func (l *LinkPlaceType) Scan(src any) error { return scanEnum(l, src) }

// Scan implements sql.Scanner.
func (l *Liveness) Scan(src any) error { return scanEnum(l, src) }

// Scan implements sql.Scanner.
func (l *LinkRole) Scan(src any) error { return scanEnum(l, src) }

// Scan implements sql.Scanner.
func (c *ContactKind) Scan(src any) error { return scanEnum(c, src) }

// Scan implements sql.Scanner.
func (r *ReportStatus) Scan(src any) error { return scanEnum(r, src) }

// Scan implements sql.Scanner.
func (l *Letter) Scan(src any) error { return scanEnum(l, src) }
