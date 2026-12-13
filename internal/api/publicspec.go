package api

import (
	"bytes"
	"fmt"
	"strings"

	"go.yaml.in/yaml/v3"

	spec "github.com/itsivali/4draws-lottery-platform/api"
)

// The API advertises only what players, the apps and the public use. GET /openapi.yaml and the home page's explorer
// come from publicSpec: api/openapi.yaml without the back office's operations (anything under /v1/staff and anything
// that takes a staff token), without Safaricom's M-Pesa hooks (/hooks/…, which only Daraja calls), without the staff
// security scheme, and without the schemas, parameters and responses that only those operations used. The full
// contract stays in the repository, where the router is tested against it.
//
// This is not what keeps those routes safe (each one refuses anyone without a staff session or the hooks' secret
// path); it only stops the API from handing out a map of its back office.

// publicSpec is the public contract as YAML.
var publicSpec = mustPublicSpec(spec.OpenAPI)

// privatePath reports whether a path is left out of the public contract whatever its operations say.
func privatePath(p string) bool {
	return strings.HasPrefix(p, "/hooks/") || p == "/v1/staff" || strings.HasPrefix(p, "/v1/staff/")
}

var httpMethods = map[string]bool{"get": true, "put": true, "post": true, "delete": true, "options": true, "head": true, "patch": true, "trace": true}

func mustPublicSpec(full []byte) []byte {
	b, err := publicContractOf(full)
	if err != nil {
		panic("public contract: " + err.Error()) // the tests build it from the real contract
	}
	return b
}

// publicContractOf returns the public part of the contract full (see publicSpec).
func publicContractOf(full []byte) ([]byte, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(full, &doc); err != nil {
		return nil, err
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode {
		return nil, fmt.Errorf("not a YAML mapping")
	}
	root := doc.Content[0]

	// 1. the operations: drop private paths, then staff-only operations of the others, then paths left empty
	usedTags := map[string]bool{}
	if paths := mapGet(root, "paths"); paths != nil {
		mapFilter(paths, func(p string, item *yaml.Node) bool {
			if privatePath(p) || item.Kind != yaml.MappingNode {
				return false
			}
			mapFilter(item, func(k string, op *yaml.Node) bool { return !httpMethods[k] || !staffOnly(op) })
			ops := 0
			for i := 0; i+1 < len(item.Content); i += 2 {
				if httpMethods[item.Content[i].Value] {
					ops++
					if tags := mapGet(item.Content[i+1], "tags"); tags != nil {
						for _, t := range tags.Content {
							usedTags[t.Value] = true
						}
					}
				}
			}
			return ops > 0
		})
	}

	// 2. the sections: only those that still have an operation
	if tags := mapGet(root, "tags"); tags != nil && tags.Kind == yaml.SequenceNode {
		kept := tags.Content[:0]
		for _, t := range tags.Content {
			if name := mapGet(t, "name"); name != nil && usedTags[name.Value] {
				kept = append(kept, t)
			}
		}
		tags.Content = kept
	}

	// 3. the components: no staff scheme, and only what the remaining document still refers to
	if comps := mapGet(root, "components"); comps != nil {
		if schemes := mapGet(comps, "securitySchemes"); schemes != nil {
			mapFilter(schemes, func(name string, _ *yaml.Node) bool { return name != "staffBearer" })
		}
		reach := map[string]bool{}
		var queue []string
		visit := func(n *yaml.Node) {
			walkRefs(n, func(ref string) {
				if !reach[ref] {
					reach[ref] = true
					queue = append(queue, ref)
				}
			})
		}
		for i := 0; i+1 < len(root.Content); i += 2 {
			if root.Content[i].Value != "components" {
				visit(root.Content[i+1])
			}
		}
		for len(queue) > 0 {
			ref := queue[0]
			queue = queue[1:]
			if n := resolveRef(root, ref); n != nil {
				visit(n)
			}
		}
		mapFilter(comps, func(kind string, group *yaml.Node) bool {
			if kind == "securitySchemes" || group.Kind != yaml.MappingNode {
				return true
			}
			mapFilter(group, func(name string, _ *yaml.Node) bool { return reach["#/components/"+kind+"/"+name] })
			return len(group.Content) > 0
		})
	}

	var out bytes.Buffer
	enc := yaml.NewEncoder(&out)
	enc.SetIndent(2)
	if err := enc.Encode(&doc); err != nil {
		return nil, err
	}
	if err := enc.Close(); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// staffOnly reports whether an operation takes a staff token (and nothing else).
func staffOnly(op *yaml.Node) bool {
	sec := mapGet(op, "security")
	if sec == nil || sec.Kind != yaml.SequenceNode || len(sec.Content) == 0 {
		return false
	}
	for _, req := range sec.Content {
		if mapGet(req, "staffBearer") == nil {
			return false
		}
	}
	return true
}

// mapGet returns the value of key in mapping n, or nil.
func mapGet(n *yaml.Node, key string) *yaml.Node {
	if n == nil || n.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		if n.Content[i].Value == key {
			return n.Content[i+1]
		}
	}
	return nil
}

// mapFilter keeps the entries of mapping n for which keep is true, in order.
func mapFilter(n *yaml.Node, keep func(key string, val *yaml.Node) bool) {
	kept := n.Content[:0]
	for i := 0; i+1 < len(n.Content); i += 2 {
		if keep(n.Content[i].Value, n.Content[i+1]) {
			kept = append(kept, n.Content[i], n.Content[i+1])
		}
	}
	n.Content = kept
}

// walkRefs calls f with every local $ref under n.
func walkRefs(n *yaml.Node, f func(string)) {
	if n == nil {
		return
	}
	if n.Kind == yaml.MappingNode {
		for i := 0; i+1 < len(n.Content); i += 2 {
			if n.Content[i].Value == "$ref" && strings.HasPrefix(n.Content[i+1].Value, "#/") {
				f(n.Content[i+1].Value)
			}
		}
	}
	if n.Kind == yaml.AliasNode {
		walkRefs(n.Alias, f)
		return
	}
	for _, c := range n.Content {
		walkRefs(c, f)
	}
}

// resolveRef returns the node a local JSON pointer ("#/components/schemas/X") names, or nil.
func resolveRef(root *yaml.Node, ref string) *yaml.Node {
	n := root
	for _, seg := range strings.Split(strings.TrimPrefix(ref, "#/"), "/") {
		seg = strings.ReplaceAll(strings.ReplaceAll(seg, "~1", "/"), "~0", "~")
		if n = mapGet(n, seg); n == nil {
			return nil
		}
	}
	return n
}
