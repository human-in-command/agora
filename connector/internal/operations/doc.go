// Unified document and file operations: `odea doc` and `odea file`.
package operations

import (
	"strconv"
	"strings"

	"agora/connector/internal/pyjson"
)

func isPositiveInt(v string) bool {
	if v == "" {
		return false
	}
	n, err := strconv.ParseInt(v, 10, 64)
	return err == nil && n >= 0
}

func stringArgs(a A) []string {
	var out []string
	for _, x := range pyjson.List(a.v("args")) {
		out = append(out, s(x))
	}
	return out
}

func parseDocTarget(raw string) (deckID, blockRef string, err error) {
	if i := strings.IndexByte(raw, '.'); i >= 0 {
		deckID, blockRef = raw[:i], raw[i+1:]
		if !isPositiveInt(deckID) || !isPositiveInt(blockRef) {
			return "", "", usage("invalid document target "+raw, "expected <n> or <n>.<block> (positive integers)")
		}
		return deckID, blockRef, nil
	}
	if !isPositiveInt(raw) {
		return "", "", usage("invalid document number "+raw, "expected <n> or <n>.<block>")
	}
	return raw, "", nil
}

func docActionName(raw string) string {
	switch raw {
	case "new", "nouveau":
		return "new"
	case "add", "ajouter":
		return "add"
	case "edit", "modifier":
		return "edit"
	case "reply", "repondre":
		return "reply"
	case "ready", "pret":
		return "ready"
	case "attach", "rattacher":
		return "attach"
	case "detach", "detacher":
		return "detach"
	case "archive", "archiver":
		return "archive"
	case "restore", "restaurer":
		return "restore"
	case "pin", "epingler":
		return "pin"
	case "unpin", "desepingler":
		return "unpin"
	default:
		return ""
	}
}

func (g *Operations) doc(a A, text *string) (Output, error) {
	target := a.s("target")
	rest := stringArgs(a)
	if isPositiveInt(target) {
		if len(rest) == 0 {
			return g.docList(target)
		}
		if len(rest) == 1 {
			return g.docRead(target, rest[0])
		}
		return Output{}, usage("too many arguments for reading a document", "odea doc <thread> [<n>[.<block>]]")
	}
	act := docActionName(target)
	if act == "" {
		return Output{}, usage("unknown doc action "+target, "odea doc <thread> [<n>[.<block>]] | odea doc new|add|edit|reply|ready|attach|detach|archive|restore|pin|unpin …")
	}
	switch act {
	case "new":
		return g.docNew(a, rest, text)
	case "add":
		return g.docAdd(a, rest, text)
	case "edit":
		return g.docEdit(a, rest, text)
	case "reply":
		return g.docReply(a, rest, text)
	case "ready":
		return g.docReady(a, rest)
	case "attach":
		return g.docAttach(a, rest)
	case "detach":
		return g.docDetach(a, rest)
	default:
		return g.docStateAction(act, rest)
	}
}

func docStateLabel(d *pyjson.Object) string {
	st := s(pyjson.Or(d.Get("state"), ""))
	if st == "" {
		return "ready"
	}
	return st
}

func docNatureLabel(d *pyjson.Object) string {
	if s(pyjson.Or(d.Get("nature"), "")) == "read" {
		return "to read"
	}
	return "to decide"
}

func docRoundLabel(d *pyjson.Object) string {
	r, ok := pyjson.Int(d.Get("round"))
	if !ok || r < 1 {
		r = 1
	}
	return "round " + strconv.FormatInt(r, 10)
}
