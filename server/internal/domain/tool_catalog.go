package domain

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"strings"
)

// ToolCatalogEntry is what Odea knows about a coding tool before any machine has declared
// it: a name to show, whether it runs without paying or creating an account, how to install
// it per operating system, and its official documentation. The code reads these properties;
// it never branches on a tool name.
type ToolCatalogEntry struct {
	// Tool is the tool identifier, the same one the connector reports.
	Tool string `json:"tool"`
	// Name is the display name.
	Name string `json:"name"`
	// FreeNoAccount: usable at no cost and without creating an account.
	FreeNoAccount bool `json:"free_no_account"`
	// Install maps an operating system (linux, macos, windows) to the official install
	// line; an absent system has no line, only DocURL.
	Install map[string]string `json:"install"`
	// DocURL is the official documentation or repository page; empty when no source is
	// certain (the guide then points to the Machines screen).
	DocURL string `json:"doc_url"`
}

// ToolCatalog is the embedded list of known tools, in display order.
type ToolCatalog []ToolCatalogEntry

//go:embed tool_catalog.json
var toolCatalogJSON []byte

// DefaultToolCatalog parses the embedded catalog. A malformed embed is a build defect, so
// it panics at first use rather than serving a wrong guide.
func DefaultToolCatalog() ToolCatalog {
	cat, err := ParseToolCatalog(toolCatalogJSON)
	if err != nil {
		panic(err)
	}
	return cat
}

// ParseToolCatalog reads a catalog and rejects an entry without identifier, a duplicate
// identifier or an entry without name.
func ParseToolCatalog(raw []byte) (ToolCatalog, error) {
	var doc struct {
		Tools []ToolCatalogEntry `json:"tools"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, fmt.Errorf("tool catalog: %w", err)
	}
	seen := map[string]bool{}
	for _, e := range doc.Tools {
		id := strings.ToLower(strings.TrimSpace(e.Tool))
		if id == "" || strings.TrimSpace(e.Name) == "" {
			return nil, fmt.Errorf("tool catalog: entry %q needs a tool and a name", e.Tool)
		}
		if seen[id] {
			return nil, fmt.Errorf("tool catalog: duplicate tool %q", e.Tool)
		}
		seen[id] = true
	}
	return ToolCatalog(doc.Tools), nil
}

// Entry returns the entry of a tool, under its own name or its canonical one.
func (c ToolCatalog) Entry(tool string) (ToolCatalogEntry, bool) {
	for _, name := range []string{tool, NormalizeToolAlias(tool)} {
		key := strings.ToLower(strings.TrimSpace(name))
		for _, e := range c {
			if strings.ToLower(e.Tool) == key {
				return e, true
			}
		}
	}
	return ToolCatalogEntry{}, false
}
