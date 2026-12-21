package board

import (
	"encoding/json"
	"errors"
	"strings"
	"unicode/utf8"
)

// ParseContribution checks the whole proposed tool call before any call in
// the same batch runs. The terminal has an explicit view, not a subscription.
// Do not let encoding/json fold duplicate or case-variant selectors together.
func ParseContribution(raw string) (Input, error) {
	invalid := errors.New("invalid_mark")
	if len(raw) > 4096 || !utf8.ValidString(raw) || !json.Valid([]byte(raw)) {
		return Input{}, invalid
	}
	d := json.NewDecoder(strings.NewReader(raw))
	if t, _ := d.Token(); t != json.Delim('{') {
		return Input{}, invalid
	}
	if !d.More() {
		return Input{}, nil
	}
	field, _ := d.Token()
	var text string
	var in Input
	switch field {
	case "goal", "answer", "invite":
		if t, _ := d.Token(); t != json.Delim('{') {
			return Input{}, invalid
		}
		details := map[string]string{}
		for d.More() {
			t, _ := d.Token()
			key, _ := t.(string)
			var value string
			if _, duplicate := details[key]; duplicate || d.Decode(&value) != nil || !validText(value) {
				return Input{}, invalid
			}
			details[key] = value
		}
		d.Token()
		if details["text"] == "" {
			return Input{}, invalid
		}
		if field == "invite" {
			if len(details) != 2 || details["actor"] == "" {
				return Input{}, invalid
			}
			in.Invite = &Invitation{Actor: details["actor"], Text: details["text"]}
		} else if field == "answer" {
			if len(details) != 2 || details["id"] == "" {
				return Input{}, invalid
			}
			in.Answer = &Answer{ID: details["id"], Text: details["text"]}
		} else {
			if len(details) > 2 || len(details) == 2 && details["parent"] == "" {
				return Input{}, invalid
			}
			in.Goal = &Proposal{Text: details["text"], Parent: details["parent"]}
		}
	default:
		if d.Decode(&text) != nil || !validText(text) {
			return Input{}, invalid
		}
		switch field {
		case "focus", "reserve", "release":
			if !ValidScope(text) {
				return Input{}, invalid
			}
			switch field {
			case "focus":
				in.Focus = &text
			case "reserve":
				in.Reserve = &text
			case "release":
				in.Release = &text
			}
		case "take":
			in.Take = &text
		case "drop":
			in.Drop = &text
		case "need":
			in.Need = &text
		case "resolve":
			in.Resolve = &text
		case "finding":
			in.Finding = &text
		case "trail":
			in.Trail = &text
		default:
			return Input{}, invalid
		}
	}
	if d.More() {
		return Input{}, invalid
	}
	return in, nil
}
