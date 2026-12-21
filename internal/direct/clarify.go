// Satisfies: S2.7.6. A yes/no clarification is data returned to one model
// request. It cannot confer a grant or run a Manager command.
package direct

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode"
)

type Clarification struct {
	Question string
	answer   chan bool
}

func (q *Clarification) Answer(yes bool) {
	select {
	case q.answer <- yes:
	default:
	}
}

func (c *conversation) clarify(ctx context.Context, question string) (string, error) {
	question = strings.TrimSpace(question)
	if question == "" || len(question) > 768 || strings.IndexFunc(question, func(r rune) bool { return !unicode.IsPrint(r) }) != -1 {
		return "", errors.New("expected one short plain-text question")
	}
	q := &Clarification{Question: question, answer: make(chan bool, 1)}
	c.report(Update{Clarify: q})
	timer := time.NewTimer(10 * time.Minute)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return "", ctx.Err()
	case <-timer.C:
		return "", errors.New("question timed out; no answer sent")
	case yes := <-q.answer:
		if err := ctx.Err(); err != nil {
			return "", err
		}
		if yes {
			return "Yes", nil
		}
		return "No", nil
	}
}
