package machine

// The folder browser on Windows (`agora/host.fs.browse`): ListDir on
// Windows paths, the disk injected (WindowsDisk) — compiled everywhere,
// and tested on Linux. windows.go plugs it into the real disk.
//
// Same guarantees as on Linux, with the paths, roots and pruning of
// discovery: only under the allowed roots; drive letters, without case, `\`
// like `/`; UNC and `\\?\` refused (WindowsPath), like the server.
// Stricter than Linux about links: a reparse point (symbolic link, junction,
// mount point) is never followed — neither listed, nor crossed.

import (
	"sort"
	"strings"

	"agora/connector/internal/contract"
)

// WindowsBrowsablePath: the on-disk spelling of `chemin`, and the
// allowed root that contains it, if it is a folder that can be browsed. The
// path is walked down again from its root, component by component, in what
// the disk lists (`Read`): each component must appear there under this name
// (without case), be a folder, not a reparse point, nor excluded. A name
// Windows would accept without it being listed — 8.3 short name
// (`APPDAT~1`), trailing dot or space (`AppData.`), stream (`a:b`) — is
// therefore refused: it would get around the pruning.
func WindowsBrowsablePath(path string, r *contract.Rules, profile string, d WindowsDisk) (string, string, bool) {
	c := WindowsPath(path)
	if c == "" {
		return "", "", false
	}
	raw, ok := UnderWindowsRoot(c, r.Roots)
	root := WindowsPath(raw)
	if !ok || root == "" {
		return "", "", false
	}
	sep := func(r rune) bool { return r == '\\' }
	current := root
	for _, part := range strings.FieldsFunc(c, sep)[len(strings.FieldsFunc(root, sep)):] {
		readList, err := d.Read(current)
		if err != nil {
			return "", "", false
		}
		e, ok := namedEntry(readList, part)
		if !ok || !e.Folder || e.Reparse {
			return "", "", false
		}
		current = joinWindows(current, e.Name)
		if IsExcludedWindows(current, r, r.Hidden, profile) {
			return "", "", false
		}
	}
	return current, root, true
}

// WindowsAllowedPath: AllowedPath on Windows — the folder where a session
// starts (spawn, successor) or that Cursor trust judges. The browser's rule
// (WindowsBrowsablePath): walked down again from its root in what the
// disk lists, without a reparse point (junction, symbolic link, mount point,
// cloud folder), without an 8.3 short name, trailing dot or space, or
// stream. Before, the path went through filepath.EvalSymlinks, which no
// longer resolves junctions since Go 1.23: `C:\Sources\x\j`, a junction to a
// folder outside the roots, was allowed, and the session started in the
// target. Returns the on-disk spelling (case of the listed names).
// `isDir`: the root itself exists.
func WindowsAllowedPath(path string, r *contract.Rules, profile string, d WindowsDisk,
	isDir func(string) bool) (string, bool) {
	if r == nil {
		return "", false
	}
	c, root, ok := WindowsBrowsablePath(path, r, profile, d)
	if !ok || (c == root && !isDir(c)) {
		return "", false
	}
	return c, true
}

// namedEntry: the entry of this name, exact first (a folder where case
// matters can have two), otherwise without case.
func namedEntry(readList []WindowsEntry, name string) (WindowsEntry, bool) {
	for _, e := range readList {
		if e.Name == name {
			return e, true
		}
	}
	for _, e := range readList {
		if strings.EqualFold(e.Name, name) {
			return e, true
		}
	}
	return WindowsEntry{}, false
}

// browsedRepository: does `chemin` have a `.git` folder (GitNature "depot")?
func browsedRepository(path string, d WindowsDisk) bool {
	if d.Stat == nil {
		return false
	}
	e, err := d.Stat(joinWindows(path, ".git"))
	return err == nil && e.Folder && !e.Reparse
}

// ListWindowsDir follows ListDir: the subfolders of `chemin`
// (empty: the roots), never outside the roots, without reparse points or
// pruned folders. Error: *contract.Refusal. Same shape of response; `approuve`
// is the judge the connector has already aligned on the server
// (BrowserApproved).
func ListWindowsDir(path string, r *contract.Rules, profile string, d WindowsDisk,
	approved func(string) bool) (*contract.Tree, error) {
	var entries []contract.DirEntry
	var current, parent string
	if path == "" {
		for _, x := range r.Roots {
			if c := WindowsPath(x); c != "" {
				entries = append(entries, contract.DirEntry{Name: c, Path: c, Repository: browsedRepository(c, d)})
			}
		}
	} else {
		if WindowsPath(path) == "" {
			return nil, contract.NewRefusal("%q is not a Windows drive-letter path "+
				"(UNC, relative or `..` path refused)", path)
		}
		c, root, ok := WindowsBrowsablePath(path, r, profile, d)
		if !ok {
			return nil, contract.NewRefusal("%q is not an allowed folder (outside roots %s, excluded, "+
				"symlink/junction, or missing)", path, strings.Join(r.Roots, ", "))
		}
		current = c
		if c != root {
			parent = windowsDir(c)
		}
		readList, err := d.Read(c)
		if err != nil {
			return nil, contract.NewRefusal("%q unreadable (%s)", c, errorName(err))
		}
		for _, e := range readList {
			if !e.Folder || e.Reparse {
				continue
			}
			p := joinWindows(c, e.Name)
			if IsExcludedWindows(p, r, r.Hidden, profile) {
				continue
			}
			entries = append(entries, contract.DirEntry{Name: e.Name, Path: p, Repository: browsedRepository(p, d)})
		}
		sort.SliceStable(entries, func(i, j int) bool {
			return strings.ToLower(entries[i].Name) < strings.ToLower(entries[j].Name)
		})
	}
	truncated := len(entries) > MaxEntries
	if truncated {
		entries = entries[:MaxEntries]
	}
	if approved != nil {
		for i := range entries {
			entries[i].ToApprove, entries[i].WithToApprove = !approved(entries[i].Path), true
		}
	}
	if entries == nil {
		entries = []contract.DirEntry{}
	}
	out := &contract.Tree{Path: current, Parent: parent, Entries: entries, Truncate: truncated,
		Repository: current != "" && browsedRepository(current, d)}
	if approved != nil && current != "" {
		out.ToApprove, out.WithToApprove = !approved(current), true
	}
	return out, nil
}
