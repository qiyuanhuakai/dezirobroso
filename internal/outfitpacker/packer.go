package outfitpacker

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"math"
	"regexp"
	"sort"
	"strings"
)

const (
	inpMagic   = "TRNSRTS\x00"
	texSection = "TEX_SECT"
)

// OutfitPart describes a single drawable part belonging to an outfit.
type OutfitPart struct {
	PartID          string
	Name            string
	OutfitName      string
	Role            string
	TextureSHA256   string
	TextureBytes    []byte
	VertexCount     int
	TriangleCount   int
	TextureBytesLen int
	ZSort           float64
	SharedHint      bool
}

// OutfitInput groups parts belonging to a named outfit.
type OutfitInput struct {
	Name  string
	Label string
	Parts []OutfitPart
}

// Options configures outfit deduplication, hierarchy packing, and switch channel emission.
type Options struct {
	SwitchParamName        string
	DeduplicateByHash      bool
	DeduplicateSharedRoles bool
	BuildAnatomyHierarchy  bool
	SharedRoles            []string
}

// DuplicatePair records a deduplicated part and the canonical part kept in its place.
type DuplicatePair struct {
	KeptPartID        string
	RemovedPartID     string
	OutfitName        string
	Reason            string
	TextureBytesSaved int
	VerticesSaved     int
}

// GroupSpec describes a Node or Composite group in the packed hierarchy.
type GroupSpec struct {
	ID         string
	Name       string
	Kind       string
	ParentID   string
	PartIDs    []string
	OutfitName string
}

// SwitchChannelSpec describes a single outfit visibility switch channel.
type SwitchChannelSpec struct {
	ParamName       string
	TargetID        string
	Values          []float32
	InterpolateMode string
}

// PackReport summarizes deduplication results, hierarchy groups, and switch channels.
type PackReport struct {
	OutfitCount           int
	InputPartCount        int
	OutputPartCount       int
	DeduplicatedParts     int
	SharedPartIDs         []string
	OutfitExclusiveCounts map[string]int
	DuplicateFindings     []DuplicatePair
	InputVertices         int
	OutputVertices        int
	VertexSavingsRatio    float64
	InputTextureBytes     int
	OutputTextureBytes    int
	TextureSavingsRatio   float64
	Groups                []GroupSpec
	SwitchParamName       string
	SwitchKeys            []float32
	SwitchChannels        []SwitchChannelSpec
}

var defaultSharedRoles = []string{
	"head", "face", "eye", "brow", "mouth", "nose", "ear", "neck",
	"hair", "rear_hair", "fringe", "crown", "hand", "ribbon", "pin", "pendant",
}

var knownOutfitPrefixRE = regexp.MustCompile(`^(?i)(petal|summer|spring|winter|autumn|casual|formal|dress|swim|idol|school|party|night|day|alt|outfit\d+|costume\d+|set\d+|var\d+)[_-]`)
var genericOutfitPrefixRE = regexp.MustCompile(`^(?i)([a-z][a-z0-9]*\d+|petal|summer|spring|winter|autumn|casual|formal|dress|swim|idol|school|party|night|day|alt)_(.+)$`)

// DefaultOptions returns the recommended default packing options.
func DefaultOptions() Options {
	roles := make([]string, len(defaultSharedRoles))
	copy(roles, defaultSharedRoles)
	return Options{
		SwitchParamName:        "Outfit::Select",
		DeduplicateByHash:      true,
		DeduplicateSharedRoles: true,
		BuildAnatomyHierarchy:  true,
		SharedRoles:            roles,
	}
}

// HashImageNRGBA computes a deterministic SHA-256 hex digest of an NRGBA image.
func HashImageNRGBA(img *image.NRGBA) string {
	if img == nil {
		return ""
	}
	w := img.Rect.Dx()
	h := img.Rect.Dy()
	hasher := sha256.New()
	var dim [8]byte
	binary.BigEndian.PutUint32(dim[0:4], uint32(w))
	binary.BigEndian.PutUint32(dim[4:8], uint32(h))
	hasher.Write(dim[:])
	rowBytes := w * 4
	for y := 0; y < h; y++ {
		off := y * img.Stride
		hasher.Write(img.Pix[off : off+rowBytes])
	}
	return hex.EncodeToString(hasher.Sum(nil))
}

func sha256Hex(b []byte) string {
	if len(b) == 0 {
		return ""
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func normalizeBaseName(name, outfitName string) string {
	s := strings.TrimSpace(name)
	if outfitName != "" {
		lo := strings.ToLower(s)
		pre := strings.ToLower(strings.TrimSpace(outfitName))
		if strings.HasPrefix(lo, pre+"_") || strings.HasPrefix(lo, pre+"-") {
			s = s[len(pre)+1:]
		}
	}
	s = knownOutfitPrefixRE.ReplaceAllString(s, "")
	s = strings.ToLower(s)
	s = strings.ReplaceAll(s, "_", "-")
	s = strings.ReplaceAll(s, " ", "-")
	s = strings.Trim(s, "-")
	return s
}

func inferRole(part OutfitPart, canonicalName string) string {
	if r := strings.ToLower(strings.TrimSpace(part.Role)); r != "" {
		return r
	}
	n := canonicalName
	switch {
	case strings.Contains(n, "rear-hair") || strings.Contains(n, "rearhair") ||
		strings.Contains(n, "back-hair") || strings.Contains(n, "rear-left") || strings.Contains(n, "rear-right"):
		return "rear_hair"
	case strings.Contains(n, "fringe") || strings.Contains(n, "bang"):
		return "fringe"
	case strings.Contains(n, "crown") || strings.Contains(n, "ahoge"):
		return "crown"
	case strings.Contains(n, "pin") || strings.Contains(n, "hairpin") || strings.Contains(n, "clip"):
		return "pin"
	case strings.Contains(n, "ribbon") || strings.Contains(n, "bow"):
		return "ribbon"
	case strings.Contains(n, "pendant") || strings.Contains(n, "necklace") || strings.Contains(n, "choker") || strings.Contains(n, "amulet"):
		return "pendant"
	case strings.Contains(n, "hair") || strings.Contains(n, "braid") || strings.Contains(n, "ponytail") || strings.Contains(n, "twin"):
		return "hair"
	case strings.Contains(n, "brow"):
		return "brow"
	case strings.Contains(n, "eye") || strings.Contains(n, "iris") || strings.Contains(n, "pupil") || strings.Contains(n, "lash") || strings.Contains(n, "sclera"):
		return "eye"
	case strings.Contains(n, "mouth") || strings.Contains(n, "lip") || strings.Contains(n, "tongue") || strings.Contains(n, "teeth"):
		return "mouth"
	case strings.Contains(n, "nose"):
		return "nose"
	case strings.Contains(n, "ear"):
		return "ear"
	case strings.Contains(n, "face") || strings.Contains(n, "cheek") || strings.Contains(n, "blush"):
		return "face"
	case strings.Contains(n, "neck") || strings.Contains(n, "throat"):
		return "neck"
	case strings.Contains(n, "head"):
		return "head"
	case strings.Contains(n, "hand") || strings.Contains(n, "finger") || strings.Contains(n, "palm") || strings.Contains(n, "wrist"):
		return "hand"
	default:
		return ""
	}
}

func anatomyGroupForRole(role string) string {
	switch role {
	case "eye", "brow":
		return "EyesGroup"
	case "mouth":
		return "MouthGroup"
	case "face", "nose", "ear":
		return "FaceGroup"
	case "hair", "rear_hair", "fringe", "crown", "pin", "ribbon":
		return "HairGroup"
	case "neck":
		return "Neck"
	case "head":
		return "Head"
	default:
		return "Chest"
	}
}

func ratioSaved(input, output int) float64 {
	if input <= 0 {
		return 0
	}
	r := float64(input-output) / float64(input)
	if r < 0 {
		return 0
	}
	return math.Round(r*10000) / 10000
}

// AnalyzeAndPackOutfits deduplicates shared parts across outfits, builds an anatomy hierarchy
// plus per-outfit Composite groups, and emits Nearest-mode switch channels.
func AnalyzeAndPackOutfits(outfits []OutfitInput, opts Options) (*PackReport, error) {
	if len(outfits) == 0 {
		return nil, errors.New("outfitpacker: no outfits provided")
	}

	switchParam := strings.TrimSpace(opts.SwitchParamName)
	if switchParam == "" {
		switchParam = "Outfit::Select"
	}
	roles := opts.SharedRoles
	if roles == nil {
		roles = defaultSharedRoles
	}
	sharedRoleSet := make(map[string]bool, len(roles))
	for _, r := range roles {
		r = strings.ToLower(strings.TrimSpace(r))
		if r != "" {
			sharedRoleSet[r] = true
		}
	}

	type keptInfo struct {
		part      OutfitPart
		role      string
		canonical string
		texBytes  int
		outfitIdx int
		isShared  bool
	}

	report := &PackReport{
		OutfitCount:           len(outfits),
		OutfitExclusiveCounts: make(map[string]int, len(outfits)),
		SwitchParamName:       switchParam,
		SwitchKeys:            make([]float32, len(outfits)),
	}

	keptByID := make(map[string]*keptInfo)
	keptOrder := make([]*keptInfo, 0)
	keptByHash := make(map[string]*keptInfo)
	keptByRoleName := make(map[string]*keptInfo)

	for i := range outfits {
		report.SwitchKeys[i] = float32(i)
		oName := strings.TrimSpace(outfits[i].Name)
		if oName == "" {
			oName = fmt.Sprintf("Outfit%d", i)
		}
		report.OutfitExclusiveCounts[oName] = 0

		for _, p := range outfits[i].Parts {
			if p.OutfitName == "" {
				p.OutfitName = oName
			}
			if p.PartID == "" {
				p.PartID = fmt.Sprintf("%s:%s", oName, p.Name)
			}
			if p.TextureSHA256 == "" && len(p.TextureBytes) > 0 {
				p.TextureSHA256 = sha256Hex(p.TextureBytes)
			}
			texLen := p.TextureBytesLen
			if texLen == 0 {
				texLen = len(p.TextureBytes)
			}
			canonical := normalizeBaseName(p.Name, oName)
			role := inferRole(p, canonical)

			report.InputPartCount++
			report.InputVertices += p.VertexCount
			report.InputTextureBytes += texLen

			var matched *keptInfo
			reason := ""

			if opts.DeduplicateByHash && p.TextureSHA256 != "" {
				if prev, ok := keptByHash[p.TextureSHA256]; ok && prev.part.OutfitName != p.OutfitName {
					matched = prev
					reason = "sha256_match"
				}
			}
			if matched == nil && opts.DeduplicateSharedRoles && canonical != "" {
				if sharedRoleSet[role] || p.SharedHint {
					key := role + ":" + canonical
					if prev, ok := keptByRoleName[key]; ok && prev.part.OutfitName != p.OutfitName {
						matched = prev
						reason = "shared_role_name"
					}
				}
			}

			if matched != nil {
				matched.isShared = true
				report.DeduplicatedParts++
				report.DuplicateFindings = append(report.DuplicateFindings, DuplicatePair{
					KeptPartID:        matched.part.PartID,
					RemovedPartID:     p.PartID,
					OutfitName:        p.OutfitName,
					Reason:            reason,
					TextureBytesSaved: texLen,
					VerticesSaved:     p.VertexCount,
				})
				continue
			}

			info := &keptInfo{
				part:      p,
				role:      role,
				canonical: canonical,
				texBytes:  texLen,
				outfitIdx: i,
				isShared:  p.SharedHint,
			}
			keptByID[p.PartID] = info
			keptOrder = append(keptOrder, info)
			if p.TextureSHA256 != "" {
				if _, exists := keptByHash[p.TextureSHA256]; !exists {
					keptByHash[p.TextureSHA256] = info
				}
			}
			if canonical != "" && (sharedRoleSet[role] || p.SharedHint) {
				key := role + ":" + canonical
				if _, exists := keptByRoleName[key]; !exists {
					keptByRoleName[key] = info
				}
			}
		}
	}

	report.OutputPartCount = len(keptOrder)
	for _, info := range keptOrder {
		report.OutputVertices += info.part.VertexCount
		report.OutputTextureBytes += info.texBytes
		if info.isShared {
			report.SharedPartIDs = append(report.SharedPartIDs, info.part.PartID)
		} else {
			report.OutfitExclusiveCounts[info.part.OutfitName]++
		}
	}
	report.VertexSavingsRatio = ratioSaved(report.InputVertices, report.OutputVertices)
	report.TextureSavingsRatio = ratioSaved(report.InputTextureBytes, report.OutputTextureBytes)

	// Build groups.
	if opts.BuildAnatomyHierarchy {
		groupDefs := []struct {
			id, name, kind, parent string
		}{
			{"FrontRig", "FrontRig", "Node", ""},
			{"TorsoRoot", "TorsoRoot", "Node", "FrontRig"},
			{"Chest", "Chest", "Node", "TorsoRoot"},
			{"Neck", "Neck", "Node", "Chest"},
			{"Head", "Head", "Node", "Neck"},
			{"FaceGroup", "FaceGroup", "Composite", "Head"},
			{"EyesGroup", "EyesGroup", "Composite", "Head"},
			{"MouthGroup", "MouthGroup", "Composite", "Head"},
			{"HairGroup", "HairGroup", "Composite", "Head"},
		}
		groupIdx := make(map[string]int, len(groupDefs))
		for idx, g := range groupDefs {
			groupIdx[g.id] = idx
			report.Groups = append(report.Groups, GroupSpec{
				ID:       g.id,
				Name:     g.name,
				Kind:     g.kind,
				ParentID: g.parent,
			})
		}
		for _, info := range keptOrder {
			if info.isShared {
				gid := anatomyGroupForRole(info.role)
				idx := groupIdx[gid]
				report.Groups[idx].PartIDs = append(report.Groups[idx].PartIDs, info.part.PartID)
			}
		}
	}

	// Build per-outfit Composite groups and Nearest-mode switch channels.
	for i, o := range outfits {
		oName := strings.TrimSpace(o.Name)
		if oName == "" {
			oName = fmt.Sprintf("Outfit%d", i)
		}
		gid := "Outfit_" + oName
		parentID := ""
		if opts.BuildAnatomyHierarchy {
			parentID = "TorsoRoot"
		}
		g := GroupSpec{
			ID:         gid,
			Name:       gid,
			Kind:       "Composite",
			ParentID:   parentID,
			OutfitName: oName,
		}
		for _, info := range keptOrder {
			if !info.isShared && info.outfitIdx == i {
				g.PartIDs = append(g.PartIDs, info.part.PartID)
			}
		}
		report.Groups = append(report.Groups, g)

		vals := make([]float32, len(outfits))
		vals[i] = 1.0
		report.SwitchChannels = append(report.SwitchChannels, SwitchChannelSpec{
			ParamName:       switchParam,
			TargetID:        gid,
			Values:          vals,
			InterpolateMode: "Nearest",
		})
	}

	return report, nil
}

type inpNode struct {
	UUID     uint64    `json:"uuid"`
	Name     string    `json:"name"`
	Type     string    `json:"type"`
	ZSort    float64   `json:"zsort"`
	Textures []int     `json:"textures"`
	Mesh     *inpMesh  `json:"mesh"`
	Children []inpNode `json:"children"`
}

type inpMesh struct {
	Verts   []float64 `json:"verts"`
	Indices []int     `json:"indices"`
}

type inpPuppet struct {
	Nodes *inpNode `json:"nodes"`
}

type texMeta struct {
	sha256  string
	byteLen int
}

func splitOutfitPrefix(name string) (outfit, base string) {
	m := genericOutfitPrefixRE.FindStringSubmatch(strings.TrimSpace(name))
	if len(m) == 3 {
		return m[1], m[2]
	}
	return "Base", name
}

// AnalyzeCombinedINPBytes parses a binary Inochi2D .inp payload using stdlib only,
// clusters parts into outfits by prefix, attaches texture hashes from TEX_SECT if present,
// and runs AnalyzeAndPackOutfits.
func AnalyzeCombinedINPBytes(data []byte, opts Options) (*PackReport, error) {
	if len(data) < len(inpMagic)+4 {
		return nil, errors.New("outfitpacker: inp data too short")
	}
	if string(data[:len(inpMagic)]) != inpMagic {
		return nil, errors.New("outfitpacker: invalid inp magic header")
	}
	offset := len(inpMagic)
	jsonLen := int(binary.BigEndian.Uint32(data[offset : offset+4]))
	offset += 4
	if jsonLen < 0 || offset+jsonLen > len(data) {
		return nil, errors.New("outfitpacker: invalid inp json length")
	}
	jsonBytes := data[offset : offset+jsonLen]
	offset += jsonLen

	var puppet inpPuppet
	if err := json.Unmarshal(jsonBytes, &puppet); err != nil {
		return nil, fmt.Errorf("outfitpacker: parse inp json: %w", err)
	}
	if puppet.Nodes == nil {
		return nil, errors.New("outfitpacker: inp json missing nodes root")
	}

	var textures []texMeta
	if offset+len(texSection)+4 <= len(data) && string(data[offset:offset+len(texSection)]) == texSection {
		offset += len(texSection)
		texCount := int(binary.BigEndian.Uint32(data[offset : offset+4]))
		offset += 4
		textures = make([]texMeta, 0, texCount)
		for i := 0; i < texCount; i++ {
			if offset+5 > len(data) {
				break
			}
			tLen := int(binary.BigEndian.Uint32(data[offset : offset+4]))
			offset += 4
			// Skip encoding byte.
			offset++
			if tLen < 0 || offset+tLen > len(data) {
				break
			}
			raw := data[offset : offset+tLen]
			offset += tLen
			textures = append(textures, texMeta{
				sha256:  sha256Hex(raw),
				byteLen: len(raw),
			})
		}
	}

	outfitMap := make(map[string]*OutfitInput)
	var walk func(n *inpNode)
	walk = func(n *inpNode) {
		if n == nil {
			return
		}
		if strings.EqualFold(n.Type, "Part") || len(n.Textures) > 0 || (n.Mesh != nil && len(n.Mesh.Verts) > 0) {
			outfitName, _ := splitOutfitPrefix(n.Name)
			oi, ok := outfitMap[outfitName]
			if !ok {
				oi = &OutfitInput{Name: outfitName, Label: outfitName}
				outfitMap[outfitName] = oi
			}
			partID := n.Name
			if n.UUID != 0 {
				partID = fmt.Sprintf("%d:%s", n.UUID, n.Name)
			}
			p := OutfitPart{
				PartID:     partID,
				Name:       n.Name,
				OutfitName: outfitName,
				ZSort:      n.ZSort,
			}
			if n.Mesh != nil {
				p.VertexCount = len(n.Mesh.Verts) / 2
				p.TriangleCount = len(n.Mesh.Indices) / 3
			}
			if len(n.Textures) > 0 {
				idx := n.Textures[0]
				if idx >= 0 && idx < len(textures) {
					p.TextureSHA256 = textures[idx].sha256
					p.TextureBytesLen = textures[idx].byteLen
				}
			}
			oi.Parts = append(oi.Parts, p)
		}
		for i := range n.Children {
			walk(&n.Children[i])
		}
	}
	walk(puppet.Nodes)

	if len(outfitMap) == 0 {
		return nil, errors.New("outfitpacker: no part nodes found in inp")
	}

	var names []string
	for k := range outfitMap {
		names = append(names, k)
	}
	sort.Slice(names, func(i, j int) bool {
		if names[i] == "Base" {
			return true
		}
		if names[j] == "Base" {
			return false
		}
		return strings.ToLower(names[i]) < strings.ToLower(names[j])
	})

	outfits := make([]OutfitInput, 0, len(names))
	for _, name := range names {
		outfits = append(outfits, *outfitMap[name])
	}

	return AnalyzeAndPackOutfits(outfits, opts)
}
