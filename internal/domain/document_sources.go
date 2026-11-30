package domain

import (
	"slices"
	"strings"
)

// licensing is what the licensing-source rule (R-12) reads from a document.
type licensing struct {
	status LicensingStatus
	notes  *string
	// sourced is whether a link has role licensing_source.
	sourced bool
}

// licensedDocument is a document with licensing fields: a piece or a person.
type licensedDocument interface {
	licensing() licensing
}

func (d PieceDocument) licensing() licensing {
	return licensing{d.LicensingStatus, d.LicensingNotesMD, slices.ContainsFunc(d.Links, func(l DocPieceLink) bool {
		return slices.Contains(l.Roles, LinkRoleLicensingSource)
	})}
}

func (d PersonDocument) licensing() licensing {
	return licensing{d.LicensingStatus, d.LicensingNotesMD, slices.ContainsFunc(d.Links, func(l DocPersonLink) bool {
		return slices.Contains(l.Roles, LinkRoleLicensingSource)
	})}
}

// ValidateSources returns the problems of a piece or person revision's licensing fields (R-12), compared with old,
// the current document (nil for a new entity, compared with no licensing information): changed licensing notes,
// or a licensing status changed to known, needs a link with role licensing_source.
// The importer does not run it.
func ValidateSources[D licensedDocument](old *D, doc D) []Problem {
	prev := licensing{status: LicensingStatusUnknown}
	if old != nil {
		prev = (*old).licensing()
	}
	cur := doc.licensing()
	var p problems
	p.check(cur.sourced || blank(cur.notes) || equalPointers(cur.notes, prev.notes),
		"licensing_notes_md", ProblemSourceRequired)
	p.check(cur.sourced || cur.status != LicensingStatusKnown || prev.status == LicensingStatusKnown,
		"licensing_status", ProblemSourceRequired)

	return p
}

// blank reports whether s is nil or only white space.
func blank(s *string) bool {
	return s == nil || strings.TrimSpace(*s) == ""
}

// equalPointers reports whether a and b are both nil or point to equal values.
func equalPointers[T comparable](a, b *T) bool {
	return a == nil && b == nil || a != nil && b != nil && *a == *b
}
