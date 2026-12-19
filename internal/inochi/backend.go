package inochi

import (
	"bytes"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

// Backend identifies which native rendering sidecar executes a puppet.
type Backend string

const (
	// BackendInochi08 is the default, unmodified upstream Inochi2D v0.8.7 runtime.
	BackendInochi08 Backend = "inochi2d-0.8"
	// BackendNijilive is the on-demand nijigenerate/nijilive sidecar used ONLY
	// when a puppet contains features unsupported by stock Inochi2D v0.8.7.
	BackendNijilive Backend = "nijilive"
)

// RuntimeProfile classifies whether an INP model can run on stock Inochi2D 0.8.7
// (including Inochi Session 0.8) or requires nijilive extensions.
type RuntimeProfile string

const (
	RuntimeProfileStockInochi08 RuntimeProfile = "stock-inochi-0.8"
	RuntimeProfileNijiliveExt   RuntimeProfile = "nijilive-ext"
)

// CapabilityReport describes the required runtime profile and native backend
// derived from scanning an INP puppet's node tree and parameter bindings.
type CapabilityReport struct {
	Backend         Backend        `json:"required_backend"`
	RuntimeProfile  RuntimeProfile `json:"runtime_profile"`
	NijiliveReasons []string       `json:"nijilive_features,omitempty"`
}

var stockInochi08NodeTypes = map[string]bool{
	"Node":          true,
	"Puppet":        true,
	"Part":          true,
	"Mask":          true,
	"Composite":     true,
	"MeshGroup":     true,
	"SimplePhysics": true,
	"Camera":        true,
}

var nijiliveExtNodeTypes = map[string]bool{
	"PathDeformer":     true,
	"GridDeformer":     true,
	"DynamicComposite": true,
	"DepthBone":        true,
	"DepthRigRoot":     true,
}

// IsStockInochi08NodeType reports whether nodeType is part of the stock
// Inochi2D v0.8.7 node type allowlist.
func IsStockInochi08NodeType(nodeType string) bool {
	return stockInochi08NodeTypes[nodeType]
}

// IsNijiliveNodeType reports whether nodeType is a known nijilive-only node type.
func IsNijiliveNodeType(nodeType string) bool {
	return nijiliveExtNodeTypes[nodeType]
}

// ClassifyINP parses the JSON payload section of raw INP bytes and classifies
// its runtime profile and required backend.
func ClassifyINP(data []byte) (CapabilityReport, error) {
	end, err := sections(data)
	if err != nil {
		return CapabilityReport{}, err
	}
	return ClassifyJSON(data[12:end])
}

// ClassifyJSON decodes raw INP puppet JSON and classifies its runtime profile
// and required backend.
func ClassifyJSON(payload []byte) (CapabilityReport, error) {
	var doc map[string]any
	dec := json.NewDecoder(bytes.NewReader(payload))
	dec.UseNumber()
	if err := dec.Decode(&doc); err != nil {
		return CapabilityReport{}, err
	}
	return ClassifyPayload(doc), nil
}

// ClassifyPayload scans an already-decoded INP JSON payload object for
// nijilive-only node types and welding / param-link markers.
func ClassifyPayload(doc map[string]any) CapabilityReport {
	reasons := map[string]bool{}
	addReason := func(reason string) {
		if reason != "" {
			reasons[reason] = true
		}
	}

	if root, ok := doc["nodes"].(map[string]any); ok {
		var walk func(n map[string]any)
		walk = func(n map[string]any) {
			if n == nil {
				return
			}
			if nodeType, ok := n["type"].(string); ok && IsNijiliveNodeType(nodeType) {
				addReason(fmt.Sprintf("node type %s", nodeType))
			}
			inspectNijiliveFields(n, "node", addReason)
			if children, ok := n["children"].([]any); ok {
				for _, raw := range children {
					if child, ok := raw.(map[string]any); ok {
						walk(child)
					}
				}
			}
		}
		walk(root)
	}

	if params, ok := doc["param"].([]any); ok {
		for _, rawParam := range params {
			param, ok := rawParam.(map[string]any)
			if !ok {
				continue
			}
			inspectNijiliveFields(param, "param", addReason)
			if bindings, ok := param["bindings"].([]any); ok {
				for _, rawBinding := range bindings {
					binding, ok := rawBinding.(map[string]any)
					if !ok {
						continue
					}
					inspectNijiliveFields(binding, "binding", addReason)
					if pname, ok := binding["param_name"].(string); ok {
						if marker := canonicalNijiliveMarker(pname); marker != "" {
							addReason(fmt.Sprintf("binding %s", marker))
						}
					}
					if btype, ok := binding["type"].(string); ok {
						if marker := canonicalNijiliveMarker(btype); marker != "" {
							addReason(fmt.Sprintf("binding %s", marker))
						}
					}
				}
			}
		}
	}

	if len(reasons) == 0 {
		return CapabilityReport{
			Backend:        BackendInochi08,
			RuntimeProfile: RuntimeProfileStockInochi08,
		}
	}
	list := make([]string, 0, len(reasons))
	for r := range reasons {
		list = append(list, r)
	}
	sort.Strings(list)
	return CapabilityReport{
		Backend:         BackendNijilive,
		RuntimeProfile:  RuntimeProfileNijiliveExt,
		NijiliveReasons: list,
	}
}

func inspectNijiliveFields(obj map[string]any, scope string, addReason func(string)) {
	for k, v := range obj {
		marker := canonicalNijiliveMarker(k)
		if marker == "" {
			continue
		}
		if hasActiveMarkerValue(v) {
			addReason(fmt.Sprintf("%s field %s", scope, marker))
		}
	}
}

func canonicalNijiliveMarker(key string) string {
	switch strings.ToLower(strings.TrimSpace(key)) {
	case "welded":
		return "welded"
	case "weldedlinks", "welded_links", "welded-links":
		return "weldedLinks"
	case "weld":
		return "weld"
	case "param-link", "param_link", "paramlink", "param-links", "param_links", "paramlinks":
		return "param-link"
	default:
		return ""
	}
}

func hasActiveMarkerValue(v any) bool {
	switch x := v.(type) {
	case nil:
		return false
	case bool:
		return x
	case string:
		return strings.TrimSpace(x) != ""
	case []any:
		return len(x) > 0
	case map[string]any:
		return len(x) > 0
	case json.Number:
		s := strings.TrimSpace(x.String())
		return s != "" && s != "0" && s != "0.0"
	case float64:
		return x != 0
	case float32:
		return x != 0
	case int:
		return x != 0
	case int64:
		return x != 0
	case uint32:
		return x != 0
	case uint64:
		return x != 0
	default:
		return true
	}
}
