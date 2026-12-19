package httpapi

import (
	"os"
	"sort"
	"testing"

	yaml "go.yaml.in/yaml/v3"

	"odea/server/internal/domain"
)

// openAPIEnumsOf walks a YAML document and collects, for every property named key that
// declares an enum, the set of its string values (a `null` entry is ignored: it only marks
// the property nullable).
func openAPIEnumsOf(node *yaml.Node, key string, out *[]map[string]bool) {
	switch node.Kind {
	case yaml.DocumentNode, yaml.SequenceNode:
		for _, child := range node.Content {
			openAPIEnumsOf(child, key, out)
		}
	case yaml.MappingNode:
		for i := 0; i+1 < len(node.Content); i += 2 {
			k, v := node.Content[i], node.Content[i+1]
			if k.Value == key && v.Kind == yaml.MappingNode {
				collectEnum(v, out)
			}
			openAPIEnumsOf(v, key, out)
		}
	}
}

func collectEnum(prop *yaml.Node, out *[]map[string]bool) {
	for j := 0; j+1 < len(prop.Content); j += 2 {
		if prop.Content[j].Value != "enum" || prop.Content[j+1].Kind != yaml.SequenceNode {
			continue
		}
		values := map[string]bool{}
		for _, item := range prop.Content[j+1].Content {
			if item.Tag == "!!str" {
				values[item.Value] = true
			}
		}
		*out = append(*out, values)
	}
}

func valuesOf[T ~string](all []T) map[string]bool {
	out := make(map[string]bool, len(all))
	for _, v := range all {
		out[string(v)] = true
	}
	return out
}

func sortedKeys(m map[string]bool) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func sharedCount(a, b map[string]bool) int {
	n := 0
	for v := range a {
		if b[v] {
			n++
		}
	}
	return n
}

func fitsAny(got map[string]bool, lists []map[string]bool) bool {
	for _, l := range lists {
		if isSubset(got, l) {
			return true
		}
	}
	return false
}

func isSubset(sub, of map[string]bool) bool {
	for v := range sub {
		if !of[v] {
			return false
		}
	}
	return true
}

// untypedStateLists are the `state` lists of objects that have no named type in
// domain yet. Each one leaves this list when its type is added to the cases above.
var untypedStateLists = []map[string]bool{
	setOf("open", "allowed", "denied", "expired", "answered_elsewhere", "withdrawn"),
	setOf("exists", "free", "linked"),
	setOf("new", "modified", "filed", "open"),
	setOf("detected", "confirmed", "excluded", "absent"),
	setOf("yes", "no"),
	setOf("connected", "disconnected", "unknown", "degraded"),
	setOf("pending", "approved", "rejected", "delivered", "expired"),
	setOf("active", "expired", "revoked", "to_activate"),
	setOf("expected", "back", "silent"),
	setOf("ready", "unavailable"),
	setOf("open", "accepted", "rejected", "withdrawn"),
	setOf("active", "done", "stopped", "withdrawn"),
	setOf("active", "suspended", "manual_only"),
	setOf("alive_idle", "alive_busy"),
	setOf("pending", "received", "in_progress", "done"),
}

func setOf(values ...string) map[string]bool {
	out := make(map[string]bool, len(values))
	for _, v := range values {
		out[v] = true
	}
	return out
}

// enumParity binds one OpenAPI property name to the closed lists that may fill it.
// exact: every enum of the property carries exactly the single list. Otherwise the
// property name is shared by several lists (`state`), and each enum must fit inside
// at least one of them.
type enumParity struct {
	property string
	exact    bool
	lists    []map[string]bool
	minEnums int
	// closedUniverse: every enum of the property must fit inside one of the lists.
	closedUniverse bool
}

// TestOpenAPIEnumParity locks the OpenAPI contract to the closed lists of
// internal/domain: no enum of a named property carries a value outside the lists,
// and an exact property carries all of them. A gap between the code and the YAML
// is reported by this test, not fixed by it.
func TestOpenAPIEnumParity(t *testing.T) {
	t.Parallel()
	raw, err := os.ReadFile("../../../api/openapi.v3.yaml")
	if err != nil {
		t.Fatalf("read openapi.v3.yaml: %v", err)
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("parse openapi.v3.yaml: %v", err)
	}
	cases := []enumParity{
		{property: "billing_tier", exact: true, minEnums: 3, lists: []map[string]bool{valuesOf(domain.AllBillingTiers())}},
		{property: "wake_mode", exact: true, minEnums: 3, lists: []map[string]bool{valuesOf(domain.AllWakeModes())}},
		{property: "requester_kind", exact: true, minEnums: 3, lists: []map[string]bool{valuesOf(domain.AllRequesterKinds())}},
		{property: "thread_state", exact: true, minEnums: 1, lists: []map[string]bool{valuesOf(domain.AllThreadStates())}},
		{property: "trigger", minEnums: 1, lists: []map[string]bool{valuesOf(domain.AllHandoffTriggers())}},
		{property: "access", minEnums: 1, lists: []map[string]bool{valuesOf(domain.AllThreadAccesses())}},
		{property: "anchor_state", exact: true, minEnums: 2, lists: []map[string]bool{valuesOf(domain.AllRemarkAnchorStates())}},
		// `operation` also names the card operations of a message; only the block
		// lists (versions, and the edit/archive subset of proposals) are bound here.
		{property: "operation", minEnums: 2, lists: []map[string]bool{valuesOf(domain.AllBlockVersionOperations())}},
		{property: "state", minEnums: 10, closedUniverse: true, lists: append([]map[string]bool{
			valuesOf(domain.AllThreadStates()), valuesOf(domain.AllActionStates()),
			valuesOf(domain.AllHandoffStates()), valuesOf(domain.AllSessionStates()),
		}, untypedStateLists...)},
	}
	for _, c := range cases {
		var enums []map[string]bool
		openAPIEnumsOf(&doc, c.property, &enums)
		if len(enums) < c.minEnums {
			t.Fatalf("%s: expected at least %d enums in openapi.v3.yaml, got %d", c.property, c.minEnums, len(enums))
		}
		for i, got := range enums {
			if c.exact {
				if want := c.lists[0]; !isSubset(got, want) || !isSubset(want, got) {
					t.Errorf("%s enum #%d = %v, want exactly %v", c.property, i, sortedKeys(got), sortedKeys(want))
				}
				continue
			}
			// A shared property name (`state`) also carries lists owned by other
			// objects: an enum belongs to the list holding most of its values, and
			// must then fit entirely inside it.
			best, bestShared := c.lists[0], -1
			for _, list := range c.lists {
				if n := sharedCount(got, list); n > bestShared {
					best, bestShared = list, n
				}
			}
			if c.closedUniverse && !fitsAny(got, c.lists) {
				t.Errorf("%s enum #%d = %v fits none of the known lists: type it in domain or list it as untyped", c.property, i, sortedKeys(got))
				continue
			}
			if bestShared >= 2 && bestShared*2 > len(got) && !isSubset(got, best) {
				t.Errorf("%s enum #%d = %v mostly matches %v but carries values outside it", c.property, i, sortedKeys(got), sortedKeys(best))
			}
		}
	}
}
