package ldd

import "github.com/jachavarro2004/jhon-agent/engine/internal/safety/grant"

// AcceptedNotes are status's notes of the owner's acceptances on record for
// change (`jhon accept`, T350 R6) that the merge check applies, one each:
// what was accepted, when, why; none is read past an empty record.
func AcceptedNotes(root, change string) []string {
	if len(grant.AcceptedOf(root, change)) == 0 {
		return nil
	}
	_, _, _, applied := SliceChecks(root, change)
	var out []string
	for _, a := range append(applied, PrismAcceptances(root, change)...) {
		out = append(out, acceptedNote(change, a))
	}
	return out
}

func acceptedNote(change string, a grant.Acceptance) string {
	return a.Kind + " of " + change + " at " + short(a.Subject) + ": accepted with `jhon accept` on " + a.AcceptedAt[:min(10, len(a.AcceptedAt))] + ": " + a.Reason
}
