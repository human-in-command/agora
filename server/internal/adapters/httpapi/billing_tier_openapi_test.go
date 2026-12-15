package httpapi

import (
	"os"
	"testing"

	yaml "go.yaml.in/yaml/v3"

	"agora/server/internal/domain"
)

// billingTierEnumsOf walks a YAML document and returns, for every `billing_tier` property
// declared with an enum, the set of its non-null scalar values.
func billingTierEnumsOf(doc *yaml.Node, out *[]map[string]bool) {
	if doc.Kind == yaml.DocumentNode || doc.Kind == yaml.SequenceNode {
		for _, child := range doc.Content {
			billingTierEnumsOf(child, out)
		}
		return
	}
	if doc.Kind != yaml.MappingNode {
		return
	}
	for i := 0; i+1 < len(doc.Content); i += 2 {
		key, value := doc.Content[i], doc.Content[i+1]
		if key.Value == "billing_tier" && value.Kind == yaml.MappingNode {
			for j := 0; j+1 < len(value.Content); j += 2 {
				if value.Content[j].Value != "enum" || value.Content[j+1].Kind != yaml.SequenceNode {
					continue
				}
				values := map[string]bool{}
				for _, item := range value.Content[j+1].Content {
					if item.Tag == "!!str" {
						values[item.Value] = true
					}
				}
				*out = append(*out, values)
			}
		}
		billingTierEnumsOf(value, out)
	}
}

// TestOpenAPIBillingTierEnumParity locks the OpenAPI contract to the canonical domain
// values: every `billing_tier` enum in openapi.v3.yaml carries exactly the three tiers of
// domain.AllBillingTiers (a `null` entry is allowed where the tier is nullable).
func TestOpenAPIBillingTierEnumParity(t *testing.T) {
	t.Parallel()
	raw, err := os.ReadFile("../../../api/openapi.v3.yaml")
	if err != nil {
		t.Fatalf("read openapi.v3.yaml: %v", err)
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("parse openapi.v3.yaml: %v", err)
	}
	var enums []map[string]bool
	billingTierEnumsOf(&doc, &enums)
	if len(enums) < 3 {
		t.Fatalf("expected at least 3 billing_tier enums in openapi.v3.yaml, got %d", len(enums))
	}
	want := map[string]bool{}
	for _, tier := range domain.AllBillingTiers() {
		want[string(tier)] = true
	}
	for i, got := range enums {
		if len(got) != len(want) {
			t.Fatalf("billing_tier enum #%d = %v, want exactly %v", i, got, want)
		}
		for v := range want {
			if !got[v] {
				t.Fatalf("billing_tier enum #%d = %v, missing %q", i, got, v)
			}
		}
	}
}
