// Package inoverify provides pure-Go Inochi2D INP verification, stream bundle
// checks, OBS scene collection generation, portable Windows setup validation,
// creator atlas compaction, rig retargeting, and OpenSeeFace calibration.
package inoverify

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/png"
	"io"
	"math"
	"os"
	"slices"
	"strings"

	"dezirobroso/internal/inochi"
)

const (
	inpMagic          = "TRNSRTS\x00"
	texSectionMagic   = "TEX_SECT"
	extSectionMagic   = "EXT_SECT"
	maxINPBytes       = 512 << 20
	maxINPPayload     = 64 << 20
	maxINPTextures    = 65536
	maxINPExtensions  = 65536
	NoTexture  uint32 = 0xFFFFFFFF

	TextureFormatPNG byte = 0
	TextureFormatTGA byte = 1
	TextureFormatBC7 byte = 2
)

// Texture holds one embedded INP texture blob and its format tag.
type Texture struct {
	Format byte
	Data   []byte
}

// ExtSection holds one named extension section from an INP EXT_SECT block.
type ExtSection struct {
	Name string
	Data []byte
}

// Document is a parsed Inochi2D puppet (.inp) retaining its raw JSON payload,
// embedded textures, and extension sections.
type Document struct {
	Payload     map[string]any
	Textures    []Texture
	ExtSections []ExtSection
	Raw         []byte
	SHA256      string
}

// Meta returns the document's meta object, or nil if absent.
func (d *Document) Meta() map[string]any {
	if d == nil || d.Payload == nil {
		return nil
	}
	m, _ := d.Payload["meta"].(map[string]any)
	return m
}

// Root returns the document's root node map, or nil if absent.
func (d *Document) Root() map[string]any {
	if d == nil || d.Payload == nil {
		return nil
	}
	r, _ := d.Payload["nodes"].(map[string]any)
	return r
}

// NodeEntry pairs a node's depth with its map representation during Walk.
type NodeEntry struct {
	Depth int
	Node  map[string]any
}

// Walk returns all nodes in depth-first pre-order.
func (d *Document) Walk() []NodeEntry {
	root := d.Root()
	if root == nil {
		return nil
	}
	var out []NodeEntry
	var visit func(n map[string]any, depth int)
	visit = func(n map[string]any, depth int) {
		out = append(out, NodeEntry{Depth: depth, Node: n})
		if children, ok := n["children"].([]any); ok {
			for _, child := range children {
				if m, ok := child.(map[string]any); ok {
					visit(m, depth+1)
				}
			}
		}
	}
	visit(root, 0)
	return out
}

// ParseINP decodes raw INP bytes into a Document.
func ParseINP(data []byte) (*Document, error) {
	if len(data) < 20 || len(data) > maxINPBytes {
		return nil, fmt.Errorf("invalid INP file size %d (expected 20..%d)", len(data), maxINPBytes)
	}
	if string(data[:8]) != inpMagic {
		return nil, errors.New("invalid Inochi2D signature: expected TRNSRTS\\0")
	}
	payloadLen := uint64(binary.BigEndian.Uint32(data[8:12]))
	if payloadLen > maxINPPayload || uint64(len(data)) < 12+payloadLen+12 {
		return nil, fmt.Errorf("invalid INP metadata length %d", payloadLen)
	}
	end := int(12 + payloadLen)
	if string(data[end:end+8]) != texSectionMagic {
		return nil, errors.New("invalid INP texture section signature: expected TEX_SECT")
	}
	var payload map[string]any
	dec := json.NewDecoder(bytes.NewReader(data[12:end]))
	dec.UseNumber()
	if err := dec.Decode(&payload); err != nil {
		return nil, fmt.Errorf("invalid INP JSON payload: %w", err)
	}
	if payload == nil {
		return nil, errors.New("INP JSON payload must be an object")
	}

	texCount := uint64(binary.BigEndian.Uint32(data[end+8 : end+12]))
	if texCount > maxINPTextures {
		return nil, fmt.Errorf("too many INP textures: %d", texCount)
	}
	pos := end + 12
	textures := make([]Texture, 0, texCount)
	for i := uint64(0); i < texCount; i++ {
		if len(data)-pos < 5 {
			return nil, fmt.Errorf("truncated texture header at index %d: %w", i, io.ErrUnexpectedEOF)
		}
		size := uint64(binary.BigEndian.Uint32(data[pos : pos+4]))
		format := data[pos+4]
		pos += 5
		if uint64(len(data)-pos) < size {
			return nil, fmt.Errorf("truncated texture data at index %d: %w", i, io.ErrUnexpectedEOF)
		}
		blob := make([]byte, size)
		copy(blob, data[pos:pos+int(size)])
		pos += int(size)
		textures = append(textures, Texture{Format: format, Data: blob})
	}

	var exts []ExtSection
	if pos < len(data) {
		if len(data)-pos < 12 || string(data[pos:pos+8]) != extSectionMagic {
			return nil, errors.New("invalid INP extension section signature: expected EXT_SECT")
		}
		extCount := uint64(binary.BigEndian.Uint32(data[pos+8 : pos+12]))
		if extCount > maxINPExtensions {
			return nil, fmt.Errorf("too many INP extensions: %d", extCount)
		}
		pos += 12
		seen := make(map[string]bool, extCount)
		exts = make([]ExtSection, 0, extCount)
		readBlock := func() ([]byte, error) {
			if len(data)-pos < 4 {
				return nil, io.ErrUnexpectedEOF
			}
			n := uint64(binary.BigEndian.Uint32(data[pos : pos+4]))
			pos += 4
			if uint64(len(data)-pos) < n {
				return nil, io.ErrUnexpectedEOF
			}
			b := data[pos : pos+int(n)]
			pos += int(n)
			return b, nil
		}
		for i := uint64(0); i < extCount; i++ {
			nameBytes, err := readBlock()
			if err != nil {
				return nil, fmt.Errorf("truncated extension name at index %d: %w", i, err)
			}
			valBytes, err := readBlock()
			if err != nil {
				return nil, fmt.Errorf("truncated extension data at index %d: %w", i, err)
			}
			name := string(nameBytes)
			if seen[name] {
				return nil, fmt.Errorf("duplicate INP extension %q", name)
			}
			seen[name] = true
			valCopy := make([]byte, len(valBytes))
			copy(valCopy, valBytes)
			exts = append(exts, ExtSection{Name: name, Data: valCopy})
		}
		if pos != len(data) {
			return nil, fmt.Errorf("unexpected %d trailing bytes after INP extensions", len(data)-pos)
		}
	}

	sum := sha256.Sum256(data)
	return &Document{
		Payload:     payload,
		Textures:    textures,
		ExtSections: exts,
		Raw:         slices.Clone(data),
		SHA256:      hex.EncodeToString(sum[:]),
	}, nil
}

// ParseINPFile reads and parses an INP file from disk.
func ParseINPFile(path string) (*Document, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() < 20 || info.Size() > maxINPBytes {
		return nil, fmt.Errorf("invalid INP file size (max %d bytes)", maxINPBytes)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return ParseINP(data)
}

// EncodeINP serializes a Document back into INP binary format.
func EncodeINP(doc *Document) ([]byte, error) {
	payloadBytes, err := json.Marshal(doc.Payload)
	if err != nil {
		return nil, fmt.Errorf("encode INP JSON payload: %w", err)
	}
	var buf bytes.Buffer
	buf.WriteString(inpMagic)
	var u32 [4]byte
	binary.BigEndian.PutUint32(u32[:], uint32(len(payloadBytes)))
	buf.Write(u32[:])
	buf.Write(payloadBytes)
	buf.WriteString(texSectionMagic)
	binary.BigEndian.PutUint32(u32[:], uint32(len(doc.Textures)))
	buf.Write(u32[:])
	for _, tex := range doc.Textures {
		binary.BigEndian.PutUint32(u32[:], uint32(len(tex.Data)))
		buf.Write(u32[:])
		buf.WriteByte(tex.Format)
		buf.Write(tex.Data)
	}
	if len(doc.ExtSections) > 0 {
		buf.WriteString(extSectionMagic)
		binary.BigEndian.PutUint32(u32[:], uint32(len(doc.ExtSections)))
		buf.Write(u32[:])
		for _, ext := range doc.ExtSections {
			binary.BigEndian.PutUint32(u32[:], uint32(len(ext.Name)))
			buf.Write(u32[:])
			buf.WriteString(ext.Name)
			binary.BigEndian.PutUint32(u32[:], uint32(len(ext.Data)))
			buf.Write(u32[:])
			buf.Write(ext.Data)
		}
	}
	return buf.Bytes(), nil
}

// VerifyINP performs pure-Go structural verification of an INP file on disk,
// replacing the external inochi2d-toolkit inochi_verify call.
func VerifyINP(path string) (map[string]any, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	report, err := VerifyINPBytes(data)
	if err != nil {
		return nil, err
	}
	report["path"] = path
	return report, nil
}

// VerifyINPBytes performs pure-Go structural verification of raw INP bytes.
func VerifyINPBytes(data []byte) (map[string]any, error) {
	doc, err := ParseINP(data)
	if err != nil {
		return nil, err
	}
	// Reuse existing internal/inochi structural decoder as an additional check.
	if _, err := inochi.Decode(data); err != nil {
		return nil, fmt.Errorf("inochi decode failed: %w", err)
	}
	errs := []string{}
	warnings := []string{}
	roundTripFailures := []string{}

	// Round-trip check: read -> write -> read (matches inochi2d_toolkit.inochi_verify).
	if encoded, encErr := EncodeINP(doc); encErr != nil {
		roundTripFailures = append(roundTripFailures, fmt.Sprintf("encode failed during round-trip: %v", encErr))
	} else if rewritten, parseErr := ParseINP(encoded); parseErr != nil {
		roundTripFailures = append(roundTripFailures, fmt.Sprintf("re-parse failed during round-trip: %v", parseErr))
	} else {
		if !jsonEqualNormalized(rewritten.Payload, doc.Payload) {
			roundTripFailures = append(roundTripFailures, "JSON payload changed across round-trip")
		}
		if len(rewritten.Textures) != len(doc.Textures) {
			roundTripFailures = append(roundTripFailures, "texture count changed across round-trip")
		}
		for i := 0; i < min(len(doc.Textures), len(rewritten.Textures)); i++ {
			a, b := doc.Textures[i], rewritten.Textures[i]
			if a.Format != b.Format || !bytes.Equal(a.Data, b.Data) {
				roundTripFailures = append(roundTripFailures, fmt.Sprintf("texture #%d changed across round-trip", i))
			}
		}
		if len(rewritten.ExtSections) != len(doc.ExtSections) {
			roundTripFailures = append(roundTripFailures, "extension section count changed across round-trip")
		}
		for i := 0; i < min(len(doc.ExtSections), len(rewritten.ExtSections)); i++ {
			a, b := doc.ExtSections[i], rewritten.ExtSections[i]
			if a.Name != b.Name || !bytes.Equal(a.Data, b.Data) {
				roundTripFailures = append(roundTripFailures, fmt.Sprintf("extension section #%d changed across round-trip", i))
			}
		}
	}

	// Validate meta.
	meta := doc.Meta()
	name := ""
	version := ""
	if meta == nil {
		errs = append(errs, "missing meta object")
	} else {
		if s, ok := meta["name"].(string); ok {
			name = s
		}
		if s, ok := meta["version"].(string); ok {
			version = s
		}
		if thumb, exists := meta["thumbnailId"]; exists && thumb != nil {
			id, ok := asUint32(thumb)
			if !ok {
				errs = append(errs, "meta.thumbnailId must be a uint32")
			} else if id != NoTexture && int(id) >= len(doc.Textures) {
				errs = append(errs, fmt.Sprintf("meta.thumbnailId %d out of range (%d textures)", id, len(doc.Textures)))
			}
		}
	}

	// Validate textures.
	texSizes := make([][2]int, len(doc.Textures))
	for i, tex := range doc.Textures {
		if len(tex.Data) == 0 {
			errs = append(errs, fmt.Sprintf("texture %d is empty", i))
			continue
		}
		switch tex.Format {
		case TextureFormatPNG:
			cfg, fmtName, err := image.DecodeConfig(bytes.NewReader(tex.Data))
			if err != nil || fmtName != "png" {
				errs = append(errs, fmt.Sprintf("texture %d has invalid PNG data", i))
				continue
			}
			texSizes[i] = [2]int{cfg.Width, cfg.Height}
		case TextureFormatTGA:
			w, h, err := decodeTGAConfig(tex.Data)
			if err != nil {
				errs = append(errs, fmt.Sprintf("texture %d has invalid TGA data: %v", i, err))
				continue
			}
			texSizes[i] = [2]int{w, h}
		case TextureFormatBC7:
			// BC7 blobs do not carry a standard Go image decoder; check non-empty.
			if len(tex.Data) < 16 {
				errs = append(errs, fmt.Sprintf("texture %d BC7 blob is too short", i))
			}
		default:
			errs = append(errs, fmt.Sprintf("texture %d has unsupported format %d", i, tex.Format))
		}
	}

	// Validate node tree using split stock Inochi2D v0.8.7 vs nijilive-ext classification.
	capReport := inochi.ClassifyPayload(doc.Payload)
	nijiliveFeatures := []string{}
	if len(capReport.NijiliveReasons) > 0 {
		nijiliveFeatures = append(nijiliveFeatures, capReport.NijiliveReasons...)
	}
	root := doc.Root()
	nodeIDs := map[uint32]map[string]any{}
	partCount := 0
	if root == nil {
		errs = append(errs, "missing nodes root object")
	} else {
		entries := doc.Walk()
		for _, entry := range entries {
			node := entry.Node
			id, ok := asUint32(node["uuid"])
			if !ok {
				errs = append(errs, "node missing valid uint32 uuid")
				continue
			}
			if _, dup := nodeIDs[id]; dup {
				errs = append(errs, fmt.Sprintf("duplicate node uuid %d", id))
			}
			nodeIDs[id] = node
			nodeType, _ := node["type"].(string)
			if nodeType == "" {
				errs = append(errs, fmt.Sprintf("node %d missing type", id))
			} else if !inochi.IsStockInochi08NodeType(nodeType) && !inochi.IsNijiliveNodeType(nodeType) {
				warnings = append(warnings, fmt.Sprintf("node %d unknown node type %q", id, nodeType))
			}
			transformRaw, hasTransform := node["transform"]
			if !hasTransform || transformRaw == nil {
				warnings = append(warnings, fmt.Sprintf("node %d no transform", id))
			} else if _, ok := transformRaw.(map[string]any); !ok {
				errs = append(errs, fmt.Sprintf("node %d transform must be an object", id))
			}
			if meshRaw, hasMesh := node["mesh"]; hasMesh && meshRaw != nil {
				validateNodeMesh(meshRaw, id, &errs, &warnings)
			}
			if nodeType == "Part" {
				partCount++
				validatePartNode(node, id, len(doc.Textures), &errs)
			}
		}
		// Check mask source references after all node UUIDs are collected.
		for id, node := range nodeIDs {
			if masksRaw, ok := node["masks"].([]any); ok {
				for mi, mraw := range masksRaw {
					mask, ok := mraw.(map[string]any)
					if !ok {
						errs = append(errs, fmt.Sprintf("node %d mask %d must be an object", id, mi))
						continue
					}
					src, ok := asUint32(mask["source"])
					if !ok {
						errs = append(errs, fmt.Sprintf("node %d mask %d missing valid source uuid", id, mi))
					} else if _, exists := nodeIDs[src]; !exists {
						errs = append(errs, fmt.Sprintf("node %d mask %d references unknown source uuid %d", id, mi, src))
					}
				}
			}
		}
	}

	// Validate parameters.
	paramIDs := map[uint32]string{}
	bindingCount := 0
	if rawParams, exists := doc.Payload["param"]; exists && rawParams != nil {
		params, ok := rawParams.([]any)
		if !ok {
			errs = append(errs, "param must be an array")
		} else {
			for pi, praw := range params {
				param, ok := praw.(map[string]any)
				if !ok {
					errs = append(errs, fmt.Sprintf("param[%d] must be an object", pi))
					continue
				}
				pid, ok := asUint32(param["uuid"])
				if !ok {
					errs = append(errs, fmt.Sprintf("param[%d] missing valid uint32 uuid", pi))
					continue
				}
				pname, _ := param["name"].(string)
				if _, dup := paramIDs[pid]; dup {
					errs = append(errs, fmt.Sprintf("duplicate parameter uuid %d", pid))
				}
				paramIDs[pid] = pname

				// Validate points (if present must be array).
				if ptsRaw, exists := param["points"]; exists && ptsRaw != nil {
					if _, ok := ptsRaw.([]any); !ok {
						errs = append(errs, fmt.Sprintf("param %q points must be an array", pname))
					}
				}

				// Validate axis_points monotonicity.
				if axesRaw, ok := param["axis_points"].([]any); ok {
					for ai, araw := range axesRaw {
						axis, ok := asFloat64Slice(araw)
						if !ok || len(axis) == 0 {
							errs = append(errs, fmt.Sprintf("param %q axis_points[%d] must be a non-empty float array", pname, ai))
							continue
						}
						for k, v := range axis {
							if !isFinite(v) || v < -1e-6 || v > 1+1e-6 {
								errs = append(errs, fmt.Sprintf("param %q axis_points[%d][%d] out of [0,1]", pname, ai, k))
							}
							if k > 0 && v <= axis[k-1] {
								errs = append(errs, fmt.Sprintf("param %q axis_points[%d] not strictly increasing", pname, ai))
							}
						}
					}
				}

				if bRaw, ok := param["bindings"].([]any); ok {
					for bi, braw := range bRaw {
						bindingCount++
						binding, ok := braw.(map[string]any)
						if !ok {
							errs = append(errs, fmt.Sprintf("param %q binding[%d] must be an object", pname, bi))
							continue
						}
						if _, hasNode := binding["node"]; hasNode {
							nid, ok := asUint32(binding["node"])
							if !ok {
								errs = append(errs, fmt.Sprintf("param %q binding[%d] missing valid node uuid", pname, bi))
							} else if _, exists := nodeIDs[nid]; !exists {
								errs = append(errs, fmt.Sprintf("param %q binding[%d] references unknown node %d", pname, bi, nid))
							}
						} else if rawUUID, hasUUID := binding["uuid"]; hasUUID && rawUUID != nil {
							uid, ok := asUint32(rawUUID)
							if !ok {
								errs = append(errs, fmt.Sprintf("param %q binding[%d] missing valid node uuid", pname, bi))
							} else if _, exists := nodeIDs[uid]; !exists {
								warnings = append(warnings, fmt.Sprintf("param %q binding[%d] binds to uuid %d which is not in this puppet's node tree", pname, bi, uid))
							}
						} else {
							errs = append(errs, fmt.Sprintf("param %q binding[%d] missing valid node uuid", pname, bi))
						}
						if pName, ok := binding["param_name"].(string); !ok || pName == "" {
							errs = append(errs, fmt.Sprintf("param %q binding[%d] missing param_name", pname, bi))
						}
					}
				}
			}
		}
	}

	// Validate top-level physics (matches inochi2d_toolkit/puppet.py).
	if physRaw, exists := doc.Payload["physics"]; exists && physRaw != nil {
		phys, ok := physRaw.(map[string]any)
		if !ok {
			errs = append(errs, "physics must be an object")
		} else if ppm, hasPPM := phys["pixelsPerMeter"]; !hasPPM || ppm == nil {
			warnings = append(warnings, "physics: pixelsPerMeter missing or zero")
		} else if f, ok := asFloat64(ppm); !ok || f == 0 {
			warnings = append(warnings, "physics: pixelsPerMeter missing or zero")
		}
	}

	// Validate extensions.
	extNames := make([]string, 0, len(doc.ExtSections))
	for _, ext := range doc.ExtSections {
		extNames = append(extNames, ext.Name)
		if ext.Name == SessionBindings {
			var list []map[string]any
			if err := json.Unmarshal(ext.Data, &list); err != nil {
				errs = append(errs, fmt.Sprintf("extension %s is invalid JSON: %v", SessionBindings, err))
			} else {
				for bi, item := range list {
					pid, ok := asUint32(item["param"])
					if !ok {
						errs = append(errs, fmt.Sprintf("%s[%d] missing valid param uuid", SessionBindings, bi))
					} else if _, exists := paramIDs[pid]; !exists {
						warnings = append(warnings, fmt.Sprintf("%s[%d] references unknown param uuid %d", SessionBindings, bi, pid))
					}
				}
			}
		}
	}

	if capReport.RuntimeProfile == inochi.RuntimeProfileNijiliveExt {
		warnings = append(warnings, fmt.Sprintf("model requires nijilive-ext runtime (%s): incompatible with stock Inochi2D 0.8.7 / Inochi Session 0.8", strings.Join(nijiliveFeatures, ", ")))
	}

	valid := len(errs) == 0 && len(roundTripFailures) == 0
	return map[string]any{
		"ok":                  valid,
		"valid":               valid,
		"model_sha256":        doc.SHA256,
		"size_bytes":          len(data),
		"name":                name,
		"version":             version,
		"runtime_profile":     string(capReport.RuntimeProfile),
		"required_backend":    string(capReport.Backend),
		"nijilive_features":   nijiliveFeatures,
		"nodes":               len(nodeIDs),
		"node_count":          len(nodeIDs),
		"part_count":          partCount,
		"textures":            len(doc.Textures),
		"texture_count":       len(doc.Textures),
		"parameter_count":     len(paramIDs),
		"binding_count":       bindingCount,
		"extensions":          extNames,
		"round_trip_failures": roundTripFailures,
		"errors":              errs,
		"warnings":            warnings,
	}, nil
}

func validateNodeMesh(meshRaw any, id uint32, errs, warnings *[]string) {
	mesh, ok := meshRaw.(map[string]any)
	if !ok {
		*errs = append(*errs, fmt.Sprintf("node %d mesh must be an object", id))
		return
	}
	verts, ok := asFloat64Slice(mesh["verts"])
	if !ok || len(verts)%2 != 0 {
		*errs = append(*errs, fmt.Sprintf("node %d mesh.verts must have even length", id))
		return
	}
	for i, v := range verts {
		if !isFinite(v) {
			*errs = append(*errs, fmt.Sprintf("node %d mesh.verts[%d] is not finite", id, i))
			break
		}
	}
	vertCount := len(verts) / 2
	if uvsRaw, exists := mesh["uvs"]; exists && uvsRaw != nil {
		uvs, ok := asFloat64Slice(uvsRaw)
		if !ok || len(uvs) != len(verts) {
			*errs = append(*errs, fmt.Sprintf("node %d mesh.uvs length mismatch", id))
		} else {
			for i, v := range uvs {
				if !isFinite(v) {
					*errs = append(*errs, fmt.Sprintf("node %d mesh.uvs[%d] is not finite", id, i))
					break
				}
			}
		}
	}
	if idxRaw, exists := mesh["indices"]; !exists || idxRaw == nil {
		*warnings = append(*warnings, fmt.Sprintf("node %d mesh without 'indices'", id))
	} else {
		indices, ok := idxRaw.([]any)
		if !ok || len(indices)%3 != 0 {
			*errs = append(*errs, fmt.Sprintf("node %d mesh.indices length must be a multiple of 3", id))
		} else {
			for i, ir := range indices {
				idx, ok := asInt(ir)
				if !ok || idx < 0 || idx >= vertCount {
					*errs = append(*errs, fmt.Sprintf("node %d mesh.indices[%d] out of range", id, i))
					break
				}
			}
		}
	}
}

func validatePartNode(node map[string]any, id uint32, texCount int, errs *[]string) {
	texVal, hasTex := node["textures"]
	if !hasTex || texVal == nil {
		*errs = append(*errs, fmt.Sprintf("part %d without 'textures'", id))
	} else if texRaw, ok := texVal.([]any); !ok {
		*errs = append(*errs, fmt.Sprintf("part %d 'textures' must be an array of texture ids", id))
	} else {
		for ti, traw := range texRaw {
			idx, ok := asUint32(traw)
			if !ok {
				*errs = append(*errs, fmt.Sprintf("part %d texture[%d] invalid", id, ti))
				continue
			}
			if idx != NoTexture && int(idx) >= texCount {
				*errs = append(*errs, fmt.Sprintf("part %d texture[%d] index %d out of range (%d)", id, ti, idx, texCount))
			}
		}
	}
	if bm, exists := node["blend_mode"]; exists && bm != nil {
		if _, ok := bm.(string); !ok {
			*errs = append(*errs, fmt.Sprintf("part %d 'blend_mode' must be a string", id))
		}
	}
	if mm, exists := node["mask_mode"]; exists && mm != nil {
		if s, ok := mm.(string); !ok || (s != "Mask" && s != "Dodge") {
			*errs = append(*errs, fmt.Sprintf("part %d bad mask_mode %v (expected 'Mask' or 'Dodge')", id, mm))
		}
	}
	if mbVal, exists := node["masked_by"]; exists && mbVal != nil {
		if mbList, ok := mbVal.([]any); !ok {
			*errs = append(*errs, fmt.Sprintf("part %d 'masked_by' must be an array of uuids", id))
		} else {
			for i, entry := range mbList {
				if _, ok := asUint32(entry); !ok {
					*errs = append(*errs, fmt.Sprintf("part %d 'masked_by'[%d] must be a uuid", id, i))
				}
			}
		}
	}
	if _, ok := node["mesh"].(map[string]any); !ok {
		*errs = append(*errs, fmt.Sprintf("part %d missing mesh object", id))
	}
}

// --- numeric helpers shared across the package ---

func isFinite(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}

func asInt(v any) (int, bool) {
	switch x := v.(type) {
	case int:
		return x, true
	case int64:
		return int(x), true
	case int32:
		return int(x), true
	case uint32:
		return int(x), true
	case uint64:
		if x > math.MaxInt {
			return 0, false
		}
		return int(x), true
	case json.Number:
		i, err := x.Int64()
		if err != nil {
			return 0, false
		}
		return int(i), true
	case float64:
		if !isFinite(x) || x != math.Trunc(x) || x < math.MinInt || x > math.MaxInt {
			return 0, false
		}
		return int(x), true
	default:
		return 0, false
	}
}

func asUint32(v any) (uint32, bool) {
	switch x := v.(type) {
	case uint32:
		return x, true
	case int:
		if x < 0 || uint64(x) > math.MaxUint32 {
			return 0, false
		}
		return uint32(x), true
	case int64:
		if x < 0 || uint64(x) > math.MaxUint32 {
			return 0, false
		}
		return uint32(x), true
	case uint64:
		if x > math.MaxUint32 {
			return 0, false
		}
		return uint32(x), true
	case json.Number:
		u, err := x.Int64()
		if err != nil || u < 0 || u > math.MaxUint32 {
			return 0, false
		}
		return uint32(u), true
	case float64:
		if !isFinite(x) || x != math.Trunc(x) || x < 0 || x > math.MaxUint32 {
			return 0, false
		}
		return uint32(x), true
	default:
		return 0, false
	}
}

func asFloat64(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case float32:
		return float64(x), true
	case int:
		return float64(x), true
	case int64:
		return float64(x), true
	case uint32:
		return float64(x), true
	case uint64:
		return float64(x), true
	case json.Number:
		f, err := x.Float64()
		if err != nil {
			return 0, false
		}
		return f, true
	default:
		return 0, false
	}
}

func asFloat64Slice(v any) ([]float64, bool) {
	switch x := v.(type) {
	case []float64:
		return x, true
	case []int:
		out := make([]float64, len(x))
		for i, item := range x {
			out[i] = float64(item)
		}
		return out, true
	case []any:
		out := make([]float64, len(x))
		for i, item := range x {
			f, ok := asFloat64(item)
			if !ok {
				return nil, false
			}
			out[i] = f
		}
		return out, true
	default:
		return nil, false
	}
}

func asIntPair(v any) ([2]int, bool) {
	switch x := v.(type) {
	case [2]int:
		return x, true
	case []int:
		if len(x) != 2 {
			return [2]int{}, false
		}
		return [2]int{x[0], x[1]}, true
	case []any:
		if len(x) != 2 {
			return [2]int{}, false
		}
		a, okA := asInt(x[0])
		b, okB := asInt(x[1])
		if !okA || !okB {
			return [2]int{}, false
		}
		return [2]int{a, b}, true
	default:
		return [2]int{}, false
	}
}

func asIntQuad(v any) ([4]int, bool) {
	switch x := v.(type) {
	case [4]int:
		return x, true
	case []int:
		if len(x) != 4 {
			return [4]int{}, false
		}
		return [4]int{x[0], x[1], x[2], x[3]}, true
	case []any:
		if len(x) != 4 {
			return [4]int{}, false
		}
		var out [4]int
		for i := range 4 {
			n, ok := asInt(x[i])
			if !ok {
				return [4]int{}, false
			}
			out[i] = n
		}
		return out, true
	default:
		return [4]int{}, false
	}
}

func asFloatQuad(v any) ([4]float64, bool) {
	switch x := v.(type) {
	case [4]float64:
		return x, true
	case [4]int:
		return [4]float64{float64(x[0]), float64(x[1]), float64(x[2]), float64(x[3])}, true
	case []float64:
		if len(x) != 4 {
			return [4]float64{}, false
		}
		return [4]float64{x[0], x[1], x[2], x[3]}, true
	case []int:
		if len(x) != 4 {
			return [4]float64{}, false
		}
		return [4]float64{float64(x[0]), float64(x[1]), float64(x[2]), float64(x[3])}, true
	case []any:
		if len(x) != 4 {
			return [4]float64{}, false
		}
		var out [4]float64
		for i := range 4 {
			f, ok := asFloat64(x[i])
			if !ok {
				return [4]float64{}, false
			}
			out[i] = f
		}
		return out, true
	default:
		return [4]float64{}, false
	}
}

func isClose(a, b, relTol, absTol float64) bool {
	return math.Abs(a-b) <= max(relTol*max(math.Abs(a), math.Abs(b)), absTol)
}

func cloneAny(v any) any {
	switch x := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, val := range x {
			out[k] = cloneAny(val)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, val := range x {
			out[i] = cloneAny(val)
		}
		return out
	default:
		return x
	}
}
