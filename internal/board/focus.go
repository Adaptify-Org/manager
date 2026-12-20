package board

import "errors"

// Focus returns a snapshot restricted to scope and its descendants by path
// segment. The dot scope matches everything. An invalid scope, including the
// empty string, returns the zero View and an invalid_scope error.
// The receiver is not modified and the result shares no slice storage with it.
// Satisfies: S1.7.3.
func (v View) Focus(scope string) (View, error) {
	if !ValidScope(scope) {
		return View{}, errors.New("invalid_scope")
	}
	var needs []Mark
	if len(v.Needs) > 0 {
		needs = focusMarks(v.Needs, scope)
	}
	var goals []Goal
	for _, g := range v.Goals {
		if covers(scope, g.Scope) {
			if g.Holder != nil {
				h := *g.Holder
				g.Holder = &h
			} else {
				for _, claim := range v.Claims {
					if claim.GoalID == g.GoalID {
						h := claim
						g.Holder = &h
						break
					}
				}
			}
			g.Evidence = append([]Mark(nil), g.Evidence...)
			g.Prior = append([]Mark(nil), g.Prior...)
			g.Journal = append([]Mark(nil), g.Journal...)
			goals = append(goals, g)
		}
	}
	return View{
		Goals:        goals,
		Needs:        needs,
		Claims:       focusMarks(v.Claims, scope),
		Reservations: focusMarks(v.Reservations, scope),
		Notes:        focusMarks(v.Notes, scope),
		Watching:     v.Watching,
		OwnScope:     v.OwnScope,
	}, nil
}

// focusMarks copies the marks whose scope lies at or under scope, in order.
// The result is always non-nil so it serializes as [] rather than null.
func focusMarks(marks []Mark, scope string) []Mark {
	out := []Mark{}
	if scope == "." {
		return append(out, marks...)
	}
	for _, m := range marks {
		if covers(scope, m.Scope) {
			out = append(out, m)
		}
	}
	return out
}
