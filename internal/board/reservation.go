package board

import (
	"errors"
	"slices"
	"time"
)

// Reservations are exclusive only among identical labels, not ancestors or
// descendants. The registry lock covers this check and the write to disk.
// Satisfies: S1.7.3.
func (s *State) reserve(process string, in Input) (Mark, error) {
	if in.Watch != nil || in.Finding != nil || in.Trail != nil || (in.Reserve == nil) == (in.Release == nil) {
		return Mark{}, errors.New("invalid_mark")
	}
	label := in.Reserve
	if in.Release != nil {
		label = in.Release
	}
	scope := *label
	if !ValidScope(scope) {
		return Mark{}, errors.New("invalid_scope")
	}
	claim, ok := s.liveClaim(process)
	if !ok {
		return Mark{}, errors.New("claim_required")
	}
	if !covers(claim.Scope, scope) {
		return Mark{}, errors.New("invalid_scope")
	}
	if in.Release != nil {
		return s.unreserve(process, scope, time.Now().UTC())
	}
	for _, r := range s.Reservations {
		if r.ProcessID == process {
			if r.Scope == scope {
				return r, nil
			}
			return Mark{}, errors.New("reservation_limit")
		}
	}
	for _, r := range s.Reservations {
		if r.Scope == scope {
			return Mark{}, errors.New("scope_busy")
		}
	}
	claim.GoalID, claim.GoalRevision = "", 0
	claim.Kind, claim.Scope, claim.At = "reserved", scope, time.Now().UTC()
	s.Reservations = append(s.Reservations, claim)
	s.record(claim)
	return claim, nil
}

// Ending a Process releases its one reservation regardless of label.
func (s *State) unreserve(process, scope string, at time.Time) (Mark, error) {
	for i, r := range s.Reservations {
		if r.ProcessID == process && (scope == "" || scope == r.Scope) {
			s.Reservations = slices.Delete(s.Reservations, i, i+1)
			r.Kind, r.At = "unreserved", at
			s.record(r)
			return r, nil
		}
	}
	return Mark{}, errors.New("not_reserved")
}
