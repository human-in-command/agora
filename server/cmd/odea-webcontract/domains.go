package main

import (
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
)

const apiRoot = "/api/v3/"

// domainOf is the domain a difference belongs to: the first path segment after
// /api/v3, ignoring a leading ui (the screens' mirror of the same resource).
// Every difference line names its route, so the file it is frozen in is not a choice.
func domainOf(line string) string {
	at := strings.Index(line, apiRoot)
	if at < 0 {
		return "other"
	}
	path, _, _ := strings.Cut(line[at+len(apiRoot):], " ")
	segments := strings.Split(path, "/")
	if len(segments) > 1 && segments[0] == "ui" {
		segments = segments[1:]
	}
	if segments[0] == "" || strings.ContainsAny(segments[0], "{}$") {
		return "other"
	}
	return segments[0]
}

func groupByDomain(lines []string) map[string][]string {
	out := map[string][]string{}
	for _, line := range lines {
		d := domainOf(line)
		out[d] = append(out[d], line)
	}
	return out
}

func sortedKeys(m map[string][]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func domainFile(dir, domain string) string { return filepath.Join(dir, domain+".txt") }

// checkDomains compares the differences of the code with the frozen files of
// dir, one per domain. A frozen line must sit in the file of its own domain.
func checkDomains(dir string, now []string) error {
	files, err := filepath.Glob(filepath.Join(dir, "*.txt"))
	if err != nil {
		return err
	}
	if len(files) == 0 {
		return fmt.Errorf("no frozen file in %s", dir)
	}
	current := groupByDomain(now)
	var msgs []string
	seen := map[string]bool{}
	for _, path := range files {
		domain := strings.TrimSuffix(filepath.Base(path), ".txt")
		seen[domain] = true
		frozen, err := frozenFile(path)
		if err != nil {
			return err
		}
		var misplaced []string
		for _, line := range frozen {
			if domainOf(line) != domain {
				misplaced = append(misplaced, line)
			}
		}
		if len(misplaced) > 0 {
			msgs = append(msgs, fmt.Sprintf("%s: %d lines belong to another domain file (%s):\n  %s", path, len(misplaced), domainFile(dir, domainOf(misplaced[0])), strings.Join(misplaced, "\n  ")))
			continue
		}
		added, gone := diffLists(frozen, current[domain])
		msgs = append(msgs, frozenMessages("OpenAPI differences of "+domain, path, added, gone)...)
	}
	for _, domain := range sortedKeys(current) {
		if !seen[domain] {
			msgs = append(msgs, frozenMessages("OpenAPI differences of "+domain, domainFile(dir, domain), current[domain], nil)...)
		}
	}
	if len(msgs) > 0 {
		return errors.New(strings.Join(msgs, "\n"))
	}
	return nil
}
