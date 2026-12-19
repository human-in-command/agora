package operations

import (
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"odea/connector/internal/pyjson"
)

func (g *Operations) reposDescribe(target string, a A, text *string) (Output, error) {
	repo, _, err := g.resolveRepo(target)
	if err != nil {
		// Refuse before creating: an unknown field must not leave a
		// half-created project behind.
		body, err := sheetWriteBodyForDescribe(a, text, nil, target)
		if err != nil {
			return Output{}, err
		}
		createBody := pyjson.O("display_name", target)
		if v := a.s("remote"); v != "" {
			createBody.Set("remote", v)
		}
		if v := a.s("path"); v != "" {
			createBody.Set("path", v)
		}
		if v := a.s("role"); v != "" {
			createBody.Set("role", v)
		}
		if v := a.s("machine"); v != "" {
			createBody.Set("machine", v)
		}
		if st := normalizeStatusFlag(a.s("status")); st != "" {
			createBody.Set("status", st)
		}
		repo, _, err = g.sending("POST", "/api/v3/projects", createBody)
		if err != nil {
			return Output{}, err
		}
		return g.putSheet(repo, body)
	}
	body, err := sheetWriteBodyForDescribe(a, text, repo, "")
	if err != nil {
		return Output{}, err
	}
	return g.putSheet(repo, body)
}

// sheetWriteBodyForDescribe builds the sheet body of a describe, adding the
// remote, the display name and base_version 0 when they are not set.
func sheetWriteBodyForDescribe(a A, text *string, existing *pyjson.Object, displayName string) (*pyjson.Object, error) {
	body, err := buildSheetBody(a, text, existing)
	if err != nil {
		return nil, err
	}
	if v := strings.TrimSpace(a.s("remote")); v != "" {
		body.Set("remote", v)
	}
	if displayName != "" {
		body.Set("display_name", displayName)
	}
	if !body.Has("base_version") {
		body.Set("base_version", int64(0))
	}
	return body, nil
}

// putSheet writes a sheet and returns the standard success line.
func (g *Operations) putSheet(repo *pyjson.Object, body *pyjson.Object) (Output, error) {
	r, raw, err := g.sending("PUT", "/api/v3/projects/"+s(repo.Get("id"))+"/sheet", body)
	if err != nil {
		return Output{}, err
	}
	return Output{
		Text: fmt.Sprintf("ok project #%s %s · v%s", s(r.Get("id")), s(r.Get("display_name")), s(r.Get("current_version"))),
		Raw:  raw,
	}, nil
}

func (g *Operations) reposEdit(target string, a A, text *string) (Output, error) {
	repo, _, err := g.resolveRepo(target)
	if err != nil {
		return Output{}, err
	}
	body, err := buildSheetBody(a, text, repo)
	if err != nil {
		return Output{}, err
	}
	if v := strings.TrimSpace(a.s("name")); v != "" {
		body.Set("display_name", v)
	}
	r, raw, err := g.sending("PUT", "/api/v3/projects/"+s(repo.Get("id"))+"/sheet", body)
	if err != nil {
		return Output{}, err
	}
	return Output{
		Text: fmt.Sprintf("ok project #%s %s · v%s", s(r.Get("id")), s(r.Get("display_name")), s(r.Get("current_version"))),
		Raw:  raw,
	}, nil
}

func (g *Operations) reposCheck(target string, a A, text *string) (Output, error) {
	repo, _, err := g.resolveRepo(target)
	if err != nil {
		return Output{}, err
	}
	body, err := buildSheetBody(a, text, repo)
	if err != nil {
		return Output{}, err
	}
	r, raw, err := g.sending("POST", "/api/v3/projects/"+s(repo.Get("id"))+"/sheet/check", body)
	if err != nil {
		return Output{}, err
	}
	if pyjson.Truthy(r.Get("ok")) {
		return Output{Text: "ok pre-flight passed (0 issues)", Raw: raw}, nil
	}
	lines := []string{"pre-flight refused:"}
	for _, x := range iterable(r.Get("issues")) {
		it := pyjson.Obj(x)
		if it == nil {
			continue
		}
		lines = append(lines, "  - "+s(it.Get("field"))+": "+s(it.Get("message"))+" -> "+s(it.Get("suggestion")))
	}
	return Output{Text: attached(lines), Raw: raw}, nil
}

func (g *Operations) reposVerify(target string) (Output, error) {
	repo, _, err := g.resolveRepo(target)
	if err != nil {
		return Output{}, err
	}
	r, raw, err := g.sending("POST", "/api/v3/projects/"+s(repo.Get("id"))+"/verify", pyjson.New())
	if err != nil {
		return Output{}, err
	}
	return Output{
		Text: fmt.Sprintf("ok verified %s (v%s)", s(r.Get("display_name")), s(r.Get("current_version"))),
		Raw:  raw,
	}, nil
}

func (g *Operations) reposDispute(target string, a A, text *string) (Output, error) {
	reason := strings.TrimSpace(a.s("reason"))
	if reason == "" && text != nil {
		reason = strings.TrimSpace(*text)
	}
	if reason == "" {
		return Output{}, usage("--reason is required",
			"odea projects dispute <display_name|id> --reason <reason>")
	}
	repo, _, err := g.resolveRepo(target)
	if err != nil {
		return Output{}, err
	}
	r, raw, err := g.sending("POST", "/api/v3/projects/"+s(repo.Get("id"))+"/dispute", pyjson.O("reason", reason))
	if err != nil {
		return Output{}, err
	}
	return Output{
		Text: fmt.Sprintf("ok disputed #%s %s: %s", s(r.Get("id")), s(r.Get("display_name")), reason),
		Raw:  raw,
	}, nil
}

func (g *Operations) reposSame(target string) (Output, error) {
	parts := strings.Fields(target)
	if len(parts) != 2 {
		return Output{}, usage("two project names or ids are required",
			"odea projects same <first> <second>")
	}
	first, _, err := g.resolveRepo(parts[0])
	if err != nil {
		return Output{}, err
	}
	second, _, err := g.resolveRepo(parts[1])
	if err != nil {
		return Output{}, err
	}
	body := pyjson.O("first_repository_id", first.Get("id"), "second_repository_id", second.Get("id"))
	r, raw, err := g.sending("POST", "/api/v3/projects/same", body)
	if err != nil {
		return Output{}, err
	}
	kept := pyjson.Obj(r.Get("kept"))
	keptID, keptName := "", ""
	if kept != nil {
		keptID = s(kept.Get("id"))
		keptName = s(kept.Get("display_name"))
	}
	return Output{
		Text: fmt.Sprintf("ok merged #%s %s into #%s %s (reversible: odea projects unmerge %s)",
			s(r.Get("absorbed_id")), s(r.Get("absorbed_display_name")), keptID, keptName, s(r.Get("absorbed_id"))),
		Raw: raw,
	}, nil
}

func (g *Operations) reposUnmerge(target string) (Output, error) {
	id := strings.TrimSpace(target)
	if _, err := strconv.Atoi(id); err != nil {
		return Output{}, usage("unmerge requires the numeric id of the absorbed project",
			"odea projects unmerge <id>")
	}
	r, raw, err := g.sending("POST", "/api/v3/projects/"+id+"/unmerge", pyjson.New())
	if err != nil {
		return Output{}, err
	}
	restored := pyjson.Obj(r.Get("restored"))
	name := ""
	if restored != nil {
		name = s(restored.Get("display_name"))
	}
	return Output{
		Text: fmt.Sprintf("ok unmerged #%s %s", id, name),
		Raw:  raw,
	}, nil
}

func (g *Operations) reposPresence(target string, a A) (Output, error) {
	pathVal := strings.TrimSpace(a.s("path"))
	if pathVal == "" {
		return Output{}, usage("--path is required",
			"odea projects presence <display_name|id> --path <path> [--role <role>] [--machine <name>]")
	}
	repo, _, err := g.resolveRepo(target)
	if err != nil {
		return Output{}, err
	}
	machineName := strings.TrimSpace(a.s("machine"))
	if machineName == "" {
		if me, _, err := g.get("/api/v3/me"); err == nil && me != nil {
			machineName = s(me.Get("machine"))
		}
	}
	if machineName == "" {
		return Output{}, usage("--machine is required when current machine is unknown",
			"odea projects presence <name> --machine <machine> --path <path>")
	}
	body := pyjson.O("path", pathVal, "role", strings.TrimSpace(a.s("role")))
	_, raw, err := g.sending("PUT", "/api/v3/projects/"+s(repo.Get("id"))+"/presences/"+url.PathEscape(machineName), body)
	if err != nil {
		return Output{}, err
	}
	return Output{
		Text: fmt.Sprintf("ok presence %s on %s: %s", s(repo.Get("display_name")), machineName, pathVal),
		Raw:  raw,
	}, nil
}

func (g *Operations) whoHandles(a A, _ *string) (Output, error) {
	topic := strings.TrimSpace(a.s("topic"))
	if topic == "" {
		return Output{}, usage("topic is missing", "odea who-handles <topic>")
	}
	r, raw, err := g.get("/api/v3/projects/who-handles?topic=" + url.QueryEscape(topic))
	if err != nil {
		return Output{}, err
	}
	var lines []string
	for _, x := range iterable(pyjson.Or(r.Get("results"), []any{})) {
		hit := pyjson.Obj(x)
		if hit == nil {
			continue
		}
		line := "[" + optStr(hit.Get("match_kind")) + "] " + optStr(hit.Get("display_name"))
		line += formatMachinePresences(hit.Get("machines"), "online")
		if mission := OneLine(pyjson.Or(hit.Get("mission"), ""), 100); mission != "" {
			line += " — " + mission
		}
		lines = append(lines, line)
	}
	notice := optStr(r.Get("confidentiality_notice"))
	if len(lines) == 0 {
		t := "no matching project"
		if hint := optStr(r.Get("hint")); hint != "" {
			t = "no matching project (" + hint + ")"
		}
		return Output{Text: prependConfidentialityNotice(t, notice), Raw: raw}, nil
	}
	return Output{Text: prependConfidentialityNotice(attached(lines), notice), Raw: raw}, nil
}
