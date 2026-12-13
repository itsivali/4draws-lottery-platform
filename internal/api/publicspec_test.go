package api

import (
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"

	spec "github.com/itsivali/4draws-lottery-platform/api"
)

// The served contract leaves out the back office and the M-Pesa hooks, keeps every player and public operation of
// the full one, and refers to nothing it no longer defines.
func TestPublicSpec_LeavesOutTheBackOfficeAndTheHooks(t *testing.T) {
	var full, pub struct {
		Paths      map[string]map[string]any `yaml:"paths"`
		Tags       []struct{ Name string }   `yaml:"tags"`
		Components map[string]map[string]any `yaml:"components"`
	}
	if err := yaml.Unmarshal(spec.OpenAPI, &full); err != nil {
		t.Fatal(err)
	}
	if err := yaml.Unmarshal(publicSpec, &pub); err != nil {
		t.Fatalf("the public contract does not parse: %v", err)
	}
	text := string(publicSpec)
	for _, never := range []string{"/v1/staff", "/hooks/", "staffBearer", "stf_"} {
		if strings.Contains(text, never) {
			t.Errorf("the public contract mentions %q", never)
		}
	}
	for _, tag := range pub.Tags {
		if tag.Name == "back-office" {
			t.Error("the back-office section is still listed")
		}
	}
	// every operation that is neither private nor staff-only is still there, unchanged in method
	kept := 0
	for p, ops := range full.Paths {
		for m, op := range ops {
			if !httpMethods[m] {
				continue
			}
			staff := strings.Contains(fmtSecurity(op), "staffBearer")
			_, served := pub.Paths[p][m]
			switch {
			case privatePath(p) || staff:
				if served {
					t.Errorf("%s %s is private but published", m, p)
				}
			case !served:
				t.Errorf("%s %s is public but missing", m, p)
			default:
				kept++
			}
		}
	}
	if kept < 50 {
		t.Fatalf("only %d operations published", kept)
	}
	// no dangling references
	var doc yaml.Node
	if err := yaml.Unmarshal(publicSpec, &doc); err != nil {
		t.Fatal(err)
	}
	walkRefs(doc.Content[0], func(ref string) {
		if resolveRef(doc.Content[0], ref) == nil {
			t.Errorf("dangling $ref %s", ref)
		}
	})
	if _, ok := pub.Components["securitySchemes"]["bearer"]; !ok {
		t.Error("the player bearer scheme was dropped")
	}
	if len(publicSpec) >= len(spec.OpenAPI) {
		t.Errorf("public contract %d bytes, full %d", len(publicSpec), len(spec.OpenAPI))
	}
}

func fmtSecurity(op any) string {
	m, ok := op.(map[string]any)
	if !ok {
		return ""
	}
	sec, ok := m["security"].([]any)
	if !ok {
		return ""
	}
	var b strings.Builder
	for _, s := range sec {
		if mm, ok := s.(map[string]any); ok {
			for k := range mm {
				b.WriteString(k + " ")
			}
		}
	}
	return b.String()
}
