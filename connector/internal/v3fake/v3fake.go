// Package v3fake puts the server's own translation rules in front of a test
// fake written in the old dialect: the code under test calls `/api/v3` and
// reads English, the fake keeps its scripted payloads. A request the new
// contract would not understand (old path, old key, old value) fails the
// test. Only tests import it; it goes away with the old dialect.
//
// contract.json is generated from the server's declarations by generate.py.
package v3fake

import (
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"agora/connector/internal/api"
	"agora/connector/internal/pyjson"
)

//go:embed contract.json
var contractJSON []byte

type shape struct {
	O map[string]field `json:"o"`
	L *shape           `json:"l"`
	M *shape           `json:"m"`
	D string           `json:"d"`
	P []string         `json:"p"`
}

type field struct {
	New   string
	Shape *shape
}

func (f *field) UnmarshalJSON(b []byte) error {
	var pair []json.RawMessage
	if err := json.Unmarshal(b, &pair); err != nil {
		return err
	}
	if err := json.Unmarshal(pair[0], &f.New); err != nil {
		return err
	}
	return json.Unmarshal(pair[1], &f.Shape)
}

type rule struct {
	Method   string           `json:"method"`
	Old      string           `json:"old"`
	New      string           `json:"new"`
	Query    map[string]field `json:"query"`
	Request  *shape           `json:"request"`
	Response *shape           `json:"response"`
	Refusal  *shape           `json:"refusal"`
	pattern  *regexp.Regexp
	params   []string
}

var contract struct {
	Rules   []*rule                      `json:"rules"`
	Domains map[string]map[string]string `json:"domains"`
}

var paramRe = regexp.MustCompile(`\{(\w+)\}`)

func init() {
	if err := json.Unmarshal(contractJSON, &contract); err != nil {
		panic(err)
	}
	for _, r := range contract.Rules {
		expr := "^"
		last := 0
		for _, m := range paramRe.FindAllStringSubmatchIndex(r.New, -1) {
			expr += regexp.QuoteMeta(r.New[last:m[0]]) + "([^/]+)"
			r.params = append(r.params, r.New[m[2]:m[3]])
			last = m[1]
		}
		r.pattern = regexp.MustCompile(expr + regexp.QuoteMeta(r.New[last:]) + "$")
	}
	// Literal segments win over parameters.
	sort.SliceStable(contract.Rules, func(i, j int) bool {
		return len(contract.Rules[i].params) < len(contract.Rules[j].params)
	})
}

// Exchange is one call seen in both dialects.
type Exchange struct {
	// Path is the old path with its query; Body the old body.
	Path string
	Body any
	rule *rule
}

// Back translates a call made on the new contract into the old dialect. The
// error says what the new contract would not understand.
func Back(method, path string, body any) (*Exchange, error) {
	bare, query, hasQuery := strings.Cut(path, "?")
	if !strings.HasPrefix(bare, "/api/v3/") {
		return nil, fmt.Errorf("%s %s: not a path of the new contract", method, path)
	}
	for _, r := range contract.Rules {
		if r.Method != method {
			continue
		}
		m := r.pattern.FindStringSubmatch(bare)
		if m == nil {
			continue
		}
		old := r.Old
		for i, name := range r.params {
			old = strings.Replace(old, "{"+name+"}", m[i+1], 1)
		}
		if hasQuery {
			q, err := backQuery(r, query)
			if err != nil {
				return nil, fmt.Errorf("%s %s: %w", method, path, err)
			}
			old += "?" + q
		}
		var problems []string
		translated := back(r.Request, body, "", &problems)
		if len(problems) > 0 {
			return nil, fmt.Errorf("%s %s: %s", method, path, strings.Join(problems, "; "))
		}
		return &Exchange{Path: old, Body: translated, rule: r}, nil
	}
	return nil, fmt.Errorf("%s %s: no such route in the new contract", method, path)
}

// backQuery keeps the order and the spelling of what it does not rename.
func backQuery(r *rule, query string) (string, error) {
	var out []string
	for _, part := range strings.Split(query, "&") {
		k, v, _ := strings.Cut(part, "=")
		if f, ok := r.Query[k]; ok && f.New != k && !isNewParam(r, k) {
			return "", fmt.Errorf("old query parameter %q", k)
		}
		for old, f := range r.Query {
			if f.New != k {
				continue
			}
			k = old
			if f.Shape != nil && f.Shape.D != "" {
				value, err := url.QueryUnescape(v)
				if err != nil {
					return "", err
				}
				var problems []string
				v = url.QueryEscape(fmt.Sprint(back(f.Shape, value, k, &problems)))
				if len(problems) > 0 {
					return "", errors.New(problems[0])
				}
			}
			break
		}
		out = append(out, k+"="+v)
	}
	return strings.Join(out, "&"), nil
}

func isNewParam(r *rule, name string) bool {
	for _, f := range r.Query {
		if f.New == name {
			return true
		}
	}
	return false
}

// Response translates a response of the old dialect into the new one.
func (e *Exchange) Response(v any) any { return forward(e.rule.Response, v) }

// Error translates an *api.Refusal of the old dialect; other errors pass.
func (e *Exchange) Error(err error) error {
	var r *api.Refusal
	if !errors.As(err, &r) {
		return err
	}
	body, _ := forward(e.rule.Refusal, r.Body).(map[string]any)
	if code, ok := body["error"].(string); ok {
		body["error"] = newValue("refusal_codes", code)
	}
	out := api.NewRefusal(r.Code, body)
	if _, ok := r.Body["error"]; !ok {
		out.ErrorName = r.ErrorName
		if r.ErrorName != "" {
			out.ErrorName = newValue("refusal_codes", r.ErrorName)
		}
	}
	py, _ := forward(e.rule.Refusal, r.PyBody).(*pyjson.Object)
	if py != nil && py.Has("error") {
		if code, ok := py.Get("error").(string); ok {
			py.Set("error", newValue("refusal_codes", code))
		}
	}
	if py != nil {
		out.PyBody = py
	}
	return out
}

func newValue(domain, old string) string {
	if v, ok := contract.Domains[domain][old]; ok {
		return v
	}
	return old
}

func forward(s *shape, v any) any {
	if s == nil || v == nil {
		return v
	}
	switch x := v.(type) {
	case *pyjson.Object:
		if x == nil {
			return x
		}
		out := pyjson.New()
		for _, k := range x.Keys() {
			switch {
			case s.O != nil:
				if f, ok := s.O[k]; ok {
					out.Set(f.New, forward(f.Shape, x.Get(k)))
				} else if !out.Has(k) {
					out.Set(k, x.Get(k))
				}
			case s.M != nil:
				out.Set(k, forward(s.M, x.Get(k)))
			default:
				out.Set(k, x.Get(k))
			}
		}
		return out
	case map[string]any:
		out := map[string]any{}
		for k, item := range x {
			switch {
			case s.O != nil:
				if f, ok := s.O[k]; ok {
					out[f.New] = forward(f.Shape, item)
				} else {
					out[k] = item
				}
			case s.M != nil:
				out[k] = forward(s.M, item)
			default:
				out[k] = item
			}
		}
		return out
	case []any:
		if s.L == nil {
			return x
		}
		out := make([]any, len(x))
		for i, item := range x {
			out[i] = forward(s.L, item)
		}
		return out
	case []map[string]any:
		out := make([]any, len(x))
		for i, item := range x {
			out[i] = forward(s.L, item)
		}
		return out
	case []*pyjson.Object:
		out := make([]any, len(x))
		for i, item := range x {
			out[i] = forward(s.L, item)
		}
		return out
	case string:
		if s.D != "" {
			return newValue(s.D, x)
		}
		if len(s.P) == 2 {
			return strings.Replace(x, s.P[0], s.P[1], 1)
		}
	}
	return v
}

// back translates a request body, and records what is still in the old dialect.
func back(s *shape, v any, at string, problems *[]string) any {
	if s == nil || v == nil {
		return v
	}
	pair := func(k string) (string, *shape) {
		for old, f := range s.O {
			if f.New == k {
				return old, f.Shape
			}
		}
		if f, ok := s.O[k]; ok && f.New != k {
			*problems = append(*problems, fmt.Sprintf("old key %s%s (now %q)", at, k, f.New))
		}
		return k, nil
	}
	switch x := v.(type) {
	case *pyjson.Object:
		if x == nil {
			return x
		}
		out := pyjson.New()
		for _, k := range x.Keys() {
			switch {
			case s.O != nil:
				old, sub := pair(k)
				out.Set(old, back(sub, x.Get(k), at+k+".", problems))
			case s.M != nil:
				out.Set(k, back(s.M, x.Get(k), at+k+".", problems))
			default:
				out.Set(k, x.Get(k))
			}
		}
		return out
	case map[string]any:
		out := map[string]any{}
		for k, item := range x {
			switch {
			case s.O != nil:
				old, sub := pair(k)
				out[old] = back(sub, item, at+k+".", problems)
			case s.M != nil:
				out[k] = back(s.M, item, at+k+".", problems)
			default:
				out[k] = item
			}
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, item := range x {
			out[i] = back(s.L, item, at, problems)
		}
		return out
	case []map[string]any:
		out := make([]map[string]any, len(x))
		for i, item := range x {
			out[i], _ = back(s.L, item, at, problems).(map[string]any)
		}
		return out
	case []*pyjson.Object:
		out := make([]*pyjson.Object, len(x))
		for i, item := range x {
			out[i], _ = back(s.L, item, at, problems).(*pyjson.Object)
		}
		return out
	case []string:
		if s.L == nil {
			return x
		}
		out := make([]string, len(x))
		for i, item := range x {
			out[i] = fmt.Sprint(back(s.L, item, at, problems))
		}
		return out
	case string:
		if s.D == "" {
			return x
		}
		table := contract.Domains[s.D]
		news := make([]string, 0, len(table))
		for _, n := range table {
			news = append(news, n)
		}
		for old, n := range table {
			if n == x {
				return old
			}
		}
		if n, ok := table[x]; ok && n != x && !slices.Contains(news, x) {
			*problems = append(*problems, fmt.Sprintf("old value %s=%q (now %q)", strings.TrimSuffix(at, "."), x, n))
		}
		return x
	}
	return v
}

// fail reports a call the new contract rejects; a helper without a test at
// hand passes nil and the test panics.
func fail(t testing.TB, err error) error {
	if t == nil {
		panic("v3fake: " + err.Error())
	}
	t.Helper()
	t.Errorf("v3fake: %v", err)
	return err
}

// Fixture translates a response written in the old dialect, for a test that
// hands it straight to a formatting function: `route` is the new route that
// serves it, such as "GET /api/v3/pulse".
func Fixture(route string, v any) any {
	method, path, _ := strings.Cut(route, " ")
	e, err := Back(method, path, nil)
	if err != nil {
		panic("v3fake: " + err.Error())
	}
	return e.Response(v)
}

// Deposit wraps a fake of a binary POST `(path, bytes)`.
func Deposit(t testing.TB, fake func(path string, bytesList []byte) (any, error)) func(path string, bytesList []byte) (any, error) {
	return func(path string, bytesList []byte) (any, error) {
		e, err := Back("POST", path, nil)
		if err != nil {
			return nil, fail(t, err)
		}
		r, err := fake(e.Path, bytesList)
		return e.Response(r), e.Error(err)
	}
}

// Download wraps a fake of a binary GET `(path)`.
func Download(t testing.TB, fake func(path string) (*api.File, error)) func(path string) (*api.File, error) {
	return func(path string) (*api.File, error) {
		e, err := Back("GET", path, nil)
		if err != nil {
			return nil, fail(t, err)
		}
		f, err := fake(e.Path)
		return f, e.Error(err)
	}
}

// Call wraps a fake of the shape `(method, path, body)`.
func Call(t testing.TB, fake func(method, path string, body any) (any, error)) func(method, path string, body any) (any, error) {
	return func(method, path string, body any) (any, error) {
		e, err := Back(method, path, body)
		if err != nil {
			return nil, fail(t, err)
		}
		r, err := fake(method, e.Path, e.Body)
		return e.Response(r), e.Error(err)
	}
}

// SessionCall wraps a fake of the shape `(method, path, body, session)`.
func SessionCall(t testing.TB, fake func(method, path string, body any, session int64) (any, error)) func(method, path string, body any, session int64) (any, error) {
	return func(method, path string, body any, session int64) (any, error) {
		e, err := Back(method, path, body)
		if err != nil {
			return nil, fail(t, err)
		}
		r, err := fake(method, e.Path, e.Body, session)
		return e.Response(r), e.Error(err)
	}
}

// TimedCall wraps a fake of the shape `(method, path, body, timeout, session)`.
func TimedCall(t testing.TB, fake func(method, path string, body any, timeout time.Duration, session int64) (any, error)) func(method, path string, body any, timeout time.Duration, session int64) (any, error) {
	return func(method, path string, body any, timeout time.Duration, session int64) (any, error) {
		e, err := Back(method, path, body)
		if err != nil {
			return nil, fail(t, err)
		}
		r, err := fake(method, e.Path, e.Body, timeout, session)
		return e.Response(r), e.Error(err)
	}
}
