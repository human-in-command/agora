package operations

import (
	"agora/connector/internal/pyjson"
)

// -- file command (`odea file` / `agora fichier`) --

func (g *Operations) fileCmd(a A, _ *string) (Output, error) {
	target := a.s("target")
	rest := stringArgs(a)
	if isPositiveInt(target) {
		if len(rest) != 1 || !isPositiveInt(rest[0]) {
			return Output{}, usage("file download requires <thread> <n>", "odea file <thread> <n> [--to <path>]")
		}
		dlArgs := A{
			"thread": target,
			"n":      rest[0],
			"to":     a.v("to"),
			TempKey:  a.v(TempKey),
		}
		return g.attachment(dlArgs, nil)
	}
	act := ""
	switch target {
	case "archive", "archiver":
		act = "archive"
	case "restore", "restaurer":
		act = "restore"
	default:
		return Output{}, usage("unknown file action "+target, "odea file <thread> <n> [--to <path>] | odea file archive|restore <thread> <n>")
	}
	if len(rest) != 2 || !isPositiveInt(rest[0]) || !isPositiveInt(rest[1]) {
		return Output{}, usage("file "+act+" requires <thread> <n>", "odea file "+act+" <thread> <n>")
	}
	r, raw, err := g.sending("POST", "/api/v3/threads/"+rest[0]+"/attachments/"+rest[1]+"/"+act, nil)
	if err != nil {
		return Output{}, err
	}
	done := "archived"
	if act == "restore" {
		done = "restored"
	}
	if pyjson.Truthy(r.Get("already")) {
		return Output{Text: "already " + done, Raw: raw}, nil
	}
	return Output{Text: "file \"" + OneLine(r.Get("name"), 100) + "\" " + done, Raw: raw}, nil
}
