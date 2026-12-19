// The directory of projects: projects (formerly repos, depots) and who-handles.
package operations

import (
	"net/url"
	"strconv"
	"strings"

	"odea/connector/internal/local"
	"odea/connector/internal/pyjson"
	"odea/shared/apiv3"
)

func (g *Operations) projects(a A, text *string) (Output, error) {
	op := strings.TrimSpace(a.s("operation"))
	target := strings.TrimSpace(a.s("target"))
	if a.v("name") != nil {
		switch strings.ToLower(op) {
		case "edit", "corriger":
			if strings.TrimSpace(a.s("name")) == "" {
				return Output{}, usage("the new name is empty", "odea projects edit <display_name|id> --name <new name>")
			}
		default:
			return Output{}, usage("--name renames a project, with edit only",
				"odea projects edit <display_name|id> --name <new name>")
		}
	}
	switch strings.ToLower(op) {
	case "", "list", "liste":
		return g.reposList(target, a.s("status"))
	case "show", "voir":
		if target == "" {
			return Output{}, usage("project name or id is missing",
				"odea projects show <display_name|id>")
		}
		return g.reposShow(target)
	case "describe", "decrire":
		if target == "" {
			return Output{}, usage("project display name is missing",
				"odea projects describe <display_name> --title ... --mission ...")
		}
		return g.reposDescribe(target, a, text)
	case "edit", "corriger":
		if target == "" {
			return Output{}, usage("project name or id is missing",
				"odea projects edit <display_name|id> --title ... --mission ... --reason ...")
		}
		return g.reposEdit(target, a, text)
	case "check", "essayer":
		if target == "" {
			return Output{}, usage("project name or id is missing",
				"odea projects check <display_name|id> --title ... --mission ...")
		}
		return g.reposCheck(target, a, text)
	case "verify", "verifier":
		if target == "" {
			return Output{}, usage("project name or id is missing",
				"odea projects verify <display_name|id>")
		}
		return g.reposVerify(target)
	case "dispute", "contester":
		if target == "" {
			return Output{}, usage("project name or id is missing",
				"odea projects dispute <display_name|id> --reason <reason>")
		}
		return g.reposDispute(target, a, text)
	case "same", "meme":
		return g.reposSame(target)
	case "unmerge", "defusionner", "separer":
		if target == "" {
			return Output{}, usage("merged project id is missing",
				"odea projects unmerge <id>")
		}
		return g.reposUnmerge(target)
	case "presence":
		if target == "" {
			return Output{}, usage("project name or id is missing",
				"odea projects presence <display_name|id> --path <path> [--role <role>]")
		}
		return g.reposPresence(target, a)
	default:
		// Free-text shorthand: `odea projects <query>`
		query := op
		if target != "" {
			query += " " + target
		}
		return g.reposList(query, a.s("status"))
	}
}

// projectsUsage names a use of `odea projects` in the usage totals: reading a
// sheet and changing one are counted apart from the list, which keeps the
// command's name. Never the word typed.
func projectsUsage(operation string) string {
	switch strings.ToLower(strings.TrimSpace(operation)) {
	case "show", "voir":
		return "projects-show"
	case "describe", "decrire", "edit", "corriger", "check", "essayer", "verify", "verifier",
		"dispute", "contester", "same", "meme", "unmerge", "defusionner", "separer", "presence":
		return "projects-edit"
	}
	return "projects"
}

func normalizeStatusFlag(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "actif", "active":
		return "active"
	case "archive", "archived":
		return "archived"
	default:
		return ""
	}
}

func (g *Operations) resolveRepo(target string) (*pyjson.Object, any, error) {
	if _, err := strconv.Atoi(target); err == nil {
		return g.get("/api/v3/projects/" + target)
	}
	return g.get("/api/v3/projects/by-name?name=" + url.QueryEscape(target))
}

func optStr(v any) string {
	if !pyjson.Truthy(v) {
		return ""
	}
	return s(v)
}

func prependConfidentialityNotice(text string, notice string) string {
	notice = strings.TrimSpace(notice)
	if notice == "" {
		return text
	}
	return "note: " + notice + "\n" + text
}

func formatMachinePresences(raw any, onlineField string) string {
	var parts []string
	seen := make(map[string]bool)
	for _, x := range iterable(raw) {
		obj := pyjson.Obj(x)
		if obj == nil {
			continue
		}
		if optStr(obj.Get("archived_at")) != "" {
			continue
		}
		name := optStr(obj.Get("machine"))
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		if obj.Has(onlineField) && !pyjson.Truthy(obj.Get(onlineField)) {
			parts = append(parts, name+" (offline)")
		} else {
			parts = append(parts, name)
		}
	}
	if len(parts) == 0 {
		return ""
	}
	return " [" + strings.Join(parts, ", ") + "]"
}

func (g *Operations) reposList(query, status string) (Output, error) {
	var params []Param
	if strings.TrimSpace(query) != "" {
		params = append(params, Param{"q", strings.TrimSpace(query)})
	}
	if st := normalizeStatusFlag(status); st != "" {
		params = append(params, Param{"status", st})
	}
	r, raw, err := g.get("/api/v3/projects" + Q(params...))
	if err != nil {
		return Output{}, err
	}
	var lines []string
	for _, x := range iterable(pyjson.Or(r.Get("items"), []any{})) {
		repo := pyjson.Obj(x)
		if repo == nil {
			continue
		}
		line := "#" + s(repo.Get("id")) + " " + s(repo.Get("display_name"))
		if st := optStr(repo.Get("status")); st != "" && st != "active" {
			line += " [" + st + "]"
		}
		if m := optStr(repo.Get("mark")); m != "" {
			line += " [" + m + "]"
		}
		if pyjson.Truthy(repo.Get("stale")) && pyjson.Truthy(repo.Get("current_version")) {
			line += " [stale]"
		}
		line += formatMachinePresences(repo.Get("presences"), "machine_online")
		if sh := pyjson.Obj(repo.Get("sheet")); sh != nil {
			if mission := OneLine(pyjson.Or(sh.Get("mission"), ""), 120); mission != "" {
				line += " — " + mission
			}
		} else {
			line += " — (no sheet)"
		}
		lines = append(lines, line)
	}
	t := attached(lines)
	if t == "" {
		t = "no projects"
	}
	t = prependConfidentialityNotice(t, optStr(r.Get("confidentiality_notice")))
	return Output{Text: t, Raw: raw}, nil
}

func (g *Operations) reposShow(target string) (Output, error) {
	repo, raw, err := g.resolveRepo(target)
	if err != nil {
		return Output{}, err
	}
	var lines []string
	header := "#" + s(repo.Get("id")) + " " + s(repo.Get("display_name")) + " (" + optStr(repo.Get("status")) + ")"
	if ver := optStr(repo.Get("current_version")); ver != "" && ver != "0" {
		header += " · v" + ver
	}
	if m := optStr(repo.Get("mark")); m != "" {
		header += " · " + m
	}
	if pyjson.Truthy(repo.Get("stale")) {
		header += " · stale"
	}
	lines = append(lines, header)
	if key := optStr(repo.Get("canonical_key")); key != "" {
		lines = append(lines, "key: "+key)
	}
	if repo.Has("client_zdr") {
		if pyjson.Truthy(repo.Get("client_zdr")) {
			lines = append(lines, "client_zdr: true")
		} else {
			lines = append(lines, "client_zdr: false")
		}
	}
	if mr := optStr(repo.Get("mark_reason")); mr != "" {
		markLine := "mark: " + optStr(repo.Get("mark")) + " — " + mr
		if mb := optStr(repo.Get("mark_by")); mb != "" {
			markLine += " (by " + mb + ")"
		}
		lines = append(lines, markLine)
	}
	if sh := pyjson.Obj(repo.Get("sheet")); sh != nil {
		if title := optStr(sh.Get("title")); title != "" {
			lines = append(lines, "title: "+title)
		}
		if mission := optStr(sh.Get("mission")); mission != "" {
			lines = append(lines, "mission: "+mission)
		}
		if purpose := strings.TrimSpace(optStr(sh.Get("purpose"))); purpose != "" {
			lines = append(lines, "purpose: "+purpose)
		}
		if asks := iterable(sh.Get("what_to_ask")); len(asks) > 0 {
			lines = append(lines, "what to ask:")
			for _, it := range asks {
				lines = append(lines, "  - "+optStr(it))
			}
		}
		if resp := strings.TrimSpace(optStr(sh.Get("responsibilities"))); resp != "" {
			lines = append(lines, "responsibilities: "+resp)
		}
		if oos := iterable(sh.Get("out_of_scope")); len(oos) > 0 {
			lines = append(lines, "out of scope:")
			for _, it := range oos {
				lines = append(lines, "  - "+optStr(it))
			}
		}
		if refs := iterable(sh.Get("references")); len(refs) > 0 {
			lines = append(lines, "references (internal):")
			for _, x := range refs {
				ref := pyjson.Obj(x)
				if ref == nil {
					continue
				}
				lines = append(lines, "  - "+optStr(ref.Get("topic"))+" -> "+optStr(ref.Get("target_display_name")))
			}
		}
		if pk := optStr(sh.Get("project_key")); pk != "" {
			lines = append(lines, "project: "+pk)
		}
	} else {
		lines = append(lines, "(no sheet yet)")
	}
	if mnd := pyjson.Obj(repo.Get("mandate")); mnd != nil && pyjson.Truthy(mnd.Get("active")) {
		if scope := strings.TrimSpace(optStr(mnd.Get("scope"))); scope != "" {
			lines = append(lines, "mandate (internal): "+scope)
			if exc := strings.TrimSpace(optStr(mnd.Get("exceptions"))); exc != "" {
				lines = append(lines, "  exceptions: "+exc)
			}
			var meta []string
			if by := optStr(mnd.Get("granted_by")); by != "" {
				meta = append(meta, "by "+by)
			}
			if at := optStr(mnd.Get("granted_at")); at != "" {
				meta = append(meta, at)
			}
			if len(meta) > 0 {
				lines = append(lines, "  granted: "+strings.Join(meta, " · "))
			}
		}
	}
	if ags := iterable(repo.Get("active_agents")); len(ags) > 0 {
		var handles []string
		for _, x := range ags {
			if ag := pyjson.Obj(x); ag != nil {
				if h := optStr(ag.Get("handle")); h != "" {
					handles = append(handles, h)
				}
			}
		}
		if len(handles) > 0 {
			lines = append(lines, "active agents (30d): "+strings.Join(handles, ", "))
		}
	}
	if pres := iterable(repo.Get("presences")); len(pres) > 0 {
		lines = append(lines, "presences:")
		for _, x := range pres {
			p := pyjson.Obj(x)
			if p == nil {
				continue
			}
			pl := "  - " + optStr(p.Get("machine")) + ": " + optStr(p.Get("path"))
			if role := optStr(p.Get("role")); role != "" {
				pl += " (" + role + ")"
			}
			if p.Has("machine_online") {
				if pyjson.Truthy(p.Get("machine_online")) {
					pl += " [online]"
				} else {
					pl += " [offline]"
				}
			}
			lines = append(lines, pl)
		}
	}
	t := prependConfidentialityNotice(attached(lines), optStr(repo.Get("confidentiality_notice")))
	return Output{Text: t, Raw: raw}, nil
}

func buildSheetBody(a A, text *string, existing *pyjson.Object) (*pyjson.Object, error) {
	body := pyjson.New()
	if text != nil && strings.TrimSpace(*text) != "" {
		loaded, err := pyjson.Load([]byte(*text))
		if err != nil {
			return nil, usage("invalid JSON on stdin",
				"Pass a valid JSON object for sheet fields, or use --title/--mission/… options")
		}
		if o := pyjson.Obj(loaded); o != nil {
			for _, k := range o.Keys() {
				body.Set(k, o.Get(k))
			}
		}
	}
	// Seed missing fields from existing sheet when editing with partial flags.
	if existing != nil {
		if sh := pyjson.Obj(existing.Get("sheet")); sh != nil {
			for _, k := range []string{"title", "mission", "purpose", "what_to_ask", "responsibilities",
				"out_of_scope", "status", "references", "project_key"} {
				if !body.Has(k) && sh.Has(k) && sh.Get(k) != nil {
					body.Set(k, sh.Get(k))
				}
			}
		}
	}
	if v := a.s("title"); v != "" {
		body.Set("title", v)
	}
	if v := a.s("mission"); v != "" {
		body.Set("mission", v)
	}
	if v := a.s("purpose"); v != "" {
		body.Set("purpose", v)
	}
	if asks := iterable(a.v("ask")); len(asks) > 0 {
		body.Set("what_to_ask", asks)
	}
	if v := a.s("responsibilities"); v != "" {
		body.Set("responsibilities", v)
	}
	if oos := iterable(a.v("out-of-scope")); len(oos) > 0 {
		body.Set("out_of_scope", oos)
	}
	if refsRaw := iterable(a.v("ref")); len(refsRaw) > 0 {
		var refs []any
		for _, item := range refsRaw {
			parts := strings.SplitN(s(item), "|", 2)
			refObj := pyjson.O("topic", strings.TrimSpace(parts[0]))
			if len(parts) == 2 {
				refObj.Set("target_display_name", strings.TrimSpace(parts[1]))
			}
			refs = append(refs, refObj)
		}
		body.Set("references", refs)
	}
	if v := a.s("project"); v != "" {
		body.Set("project_key", v)
	}
	if st := normalizeStatusFlag(a.s("status")); st != "" {
		body.Set("status", st)
	}
	if v := a.s("reason"); v != "" {
		body.Set("reason", v)
	}
	if a.v("version") != nil {
		body.Set("base_version", a.v("version"))
	} else if !body.Has("base_version") && existing != nil {
		body.Set("base_version", pyjson.Or(existing.Get("current_version"), int64(0)))
	}
	if unknown := apiv3.SheetWriteUnknownFields(body.Keys()); len(unknown) > 0 {
		why, whatToDo, _ := apiv3.SheetWriteRefusal(unknown)
		return nil, &local.LocalRefusal{
			Code:     string(apiv3.CodeInvalidFields),
			Why:      why,
			WhatToDo: whatToDo,
		}
	}
	return body, nil
}
