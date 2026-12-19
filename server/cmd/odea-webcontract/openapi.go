package main

import (
	"errors"
	"fmt"
	"os"
	"strings"

	"odea/server/internal/webcontract"
)

// frozenFile reads a list of one entry per line; blank lines and # comments are ignored.
func frozenFile(path string) ([]string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	var out []string
	for _, line := range strings.Split(string(data), "\n") {
		if line = strings.TrimSpace(line); line != "" && !strings.HasPrefix(line, "#") {
			out = append(out, line)
		}
	}
	return out, nil
}

// diffLists is what changed between a frozen list and the list the code gives now.
func diffLists(frozen, now []string) (added, gone []string) {
	have, known := map[string]bool{}, map[string]bool{}
	for _, line := range now {
		have[line] = true
	}
	for _, line := range frozen {
		known[line] = true
		if !have[line] {
			gone = append(gone, line)
		}
	}
	for _, line := range now {
		if !known[line] {
			added = append(added, line)
		}
	}
	return added, gone
}

// frozenMessages words the result of diffLists: an entry that is not frozen is
// a new difference, a frozen entry that no longer exists must be removed, so a
// frozen file only ever shrinks.
func frozenMessages(name, path string, added, gone []string) []string {
	var msg []string
	if len(added) > 0 {
		msg = append(msg, fmt.Sprintf("%s: %d new, fix the code or openapi.v3.yaml:\n  %s", name, len(added), strings.Join(added, "\n  ")))
	}
	if len(gone) > 0 {
		msg = append(msg, fmt.Sprintf("%s: %d fixed, delete these lines from %s:\n  %s", name, len(gone), path, strings.Join(gone, "\n  ")))
	}
	return msg
}

// checkFrozen compares a list computed from the code with its frozen file.
func checkFrozen(name, path string, now []string) error {
	frozen, err := frozenFile(path)
	if err != nil {
		return err
	}
	added, gone := diffLists(frozen, now)
	if msg := frozenMessages(name, path, added, gone); len(msg) > 0 {
		return errors.New(strings.Join(msg, "\n"))
	}
	return nil
}

// runOpenAPI compares the hand-written OpenAPI file with the Go routes and
// response types. With report it prints the two lists instead of checking them.
func runOpenAPI(pkgDir, specPath, differencesDir, untypablePath string, report bool) error {
	pkg, err := webcontract.Load(pkgDir)
	if err != nil {
		return err
	}
	data, err := os.ReadFile(specPath)
	if err != nil {
		return fmt.Errorf("read %s: %w", specPath, err)
	}
	spec, err := webcontract.ReadSpec(data)
	if err != nil {
		return err
	}
	got, err := webcontract.Compare(pkg, "/api/v3", spec)
	if err != nil {
		return err
	}
	if report {
		for _, name := range sortedKeys(groupByDomain(got.Differences)) {
			fmt.Printf("# %s\n%s\n\n", domainFile(differencesDir, name), strings.Join(groupByDomain(got.Differences)[name], "\n"))
		}
		fmt.Printf("# %s\n%s\n", untypablePath, strings.Join(got.Untypable, "\n"))
		return nil
	}
	return joinErrors(
		checkDomains(differencesDir, got.Differences),
		checkFrozen("routes the program cannot type", untypablePath, got.Untypable),
	)
}

func joinErrors(errs ...error) error {
	var msgs []string
	for _, err := range errs {
		if err != nil {
			msgs = append(msgs, err.Error())
		}
	}
	if len(msgs) == 0 {
		return nil
	}
	return fmt.Errorf("%s", strings.Join(msgs, "\n"))
}
