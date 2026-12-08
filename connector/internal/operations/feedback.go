package operations

import (
	"fmt"
	"strings"

	"agora/connector/internal/pyjson"
)

// feedback submits structured agent or operator feedback to POST /api/v3/feedback.
func (g *Operations) feedback(a A, text *string) (Output, error) {
	category := strings.TrimSpace(a.s("category"))
	if category == "" {
		return Output{}, usage(
			"feedback category is required",
			"pass --category <bug|friction|missing|ux|other>",
		)
	}
	title := strings.TrimSpace(a.s("title"))
	if title == "" {
		return Output{}, usage(
			"feedback title is empty",
			"pass --title \"<short summary>\"",
		)
	}

	body := pyjson.O(
		"category", category,
		"title", title,
	)
	if text != nil {
		if detail := strings.TrimSpace(*text); detail != "" {
			body.Set("detail", detail)
		}
	}
	if cmd := strings.TrimSpace(a.s("command")); cmd != "" {
		body.Set("command", cmd)
	}
	if a.v("thread") != nil {
		body.Set("thread_id", a.v("thread"))
	}

	r, raw, err := g.sending("POST", "/api/v3/feedback", body)
	if err != nil {
		return Output{}, err
	}
	id := s(r.Get("id"))
	cat := s(r.Get("category"))
	if cat == "" {
		cat = category
	}
	t := s(r.Get("title"))
	if t == "" {
		t = title
	}
	line := fmt.Sprintf("ok feedback #%s [%s] %q recorded", id, cat, t)
	return Output{Text: line, Raw: raw}, nil
}
