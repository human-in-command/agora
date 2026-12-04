package operations

import (
	"fmt"

	"agora/connector/internal/pyjson"
)

// secret entrusts an encrypted one-time secret for the human participant of a thread.
// The secret value is read strictly from standard input or --file and is never echoed.
func (g *Operations) secret(a A, text *string) (Output, error) {
	val := ""
	if text != nil {
		val = *text
	}
	if val == "" {
		return Output{}, usage(
			"secret value is empty",
			"pipe the secret on standard input or pass --file <path>",
		)
	}
	body := pyjson.O(
		"label", a.s("label"),
		"value", val,
		"for_human", true,
	)
	if a.v("ttl") != nil {
		body.Set("ttl_minutes", a.v("ttl"))
	} else {
		body.Set("ttl_minutes", int64(15))
	}
	r, raw, err := g.sending("POST", "/api/v3/threads/"+a.s("thread")+"/secrets", body)
	if err != nil {
		return Output{}, err
	}
	label := s(r.Get("label"))
	if label == "" {
		label = a.s("label")
	}
	ttl := s(r.Get("ttl_minutes"))
	if ttl == "" {
		ttl = "15"
	}
	line := fmt.Sprintf("ok secret #%s %q entrusted for human · thread %s · expires in %s min", s(r.Get("id")), label, a.s("thread"), ttl)
	return Output{Text: line, Raw: raw}, nil
}
