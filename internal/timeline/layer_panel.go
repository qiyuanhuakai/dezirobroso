package timeline

import (
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"math"
	"os"
	"runtime"
	"strings"
	"sync"

	"golang.org/x/image/font"
	"golang.org/x/image/font/basicfont"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/font/sfnt"
	"golang.org/x/image/math/fixed"

	"dezirobroso/internal/pilot"
)

type panelFontSet struct {
	mu      sync.Mutex
	loaded  bool
	regular *sfnt.Font
	bold    *sfnt.Font
	faces   map[panelFaceKey]font.Face
}

type panelFaceKey struct {
	bold bool
	size int
}

var sharedPanelFonts panelFontSet

func loadSystemCJKFont(paths []string) *sfnt.Font {
	for _, p := range paths {
		data, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		if strings.HasSuffix(strings.ToLower(p), ".ttc") {
			if col, err := sfnt.ParseCollection(data); err == nil && col.NumFonts() > 0 {
				if f, err := col.Font(0); err == nil {
					return f
				}
			}
			continue
		}
		if f, err := sfnt.Parse(data); err == nil {
			return f
		}
	}
	return nil
}

func (fs *panelFontSet) ensureLoaded() {
	fs.mu.Lock()
	defer fs.mu.Unlock()
	if fs.loaded {
		return
	}
	fs.loaded = true
	fs.faces = make(map[panelFaceKey]font.Face)
	regPaths := []string{
		`C:\Windows\Fonts\msyh.ttc`,
		`C:\Windows\Fonts\NotoSansSC-Regular.ttf`,
		`C:\Windows\Fonts\simhei.ttf`,
		`/System/Library/Fonts/PingFang.ttc`,
		`/System/Library/Fonts/STHeiti Light.ttc`,
		`/usr/share/fonts/opentype/noto/NotoSansCJK-Regular.ttc`,
		`/usr/share/fonts/truetype/wqy/wqy-zenhei.ttc`,
	}
	boldPaths := []string{
		`C:\Windows\Fonts\msyhbd.ttc`,
		`C:\Windows\Fonts\NotoSansSC-Bold.ttf`,
		`C:\Windows\Fonts\msyh.ttc`,
		`/System/Library/Fonts/PingFang.ttc`,
		`/usr/share/fonts/opentype/noto/NotoSansCJK-Bold.ttc`,
	}
	switch runtime.GOOS {
	case "darwin":
		regPaths = []string{
			`/System/Library/Fonts/PingFang.ttc`,
			`/System/Library/Fonts/STHeiti Light.ttc`,
			`/Library/Fonts/Arial Unicode.ttf`,
		}
		boldPaths = regPaths
	}
	fs.regular = loadSystemCJKFont(regPaths)
	fs.bold = loadSystemCJKFont(boldPaths)
	if fs.bold == nil {
		fs.bold = fs.regular
	}
}

func (fs *panelFontSet) face(sizePx int, bold bool) font.Face {
	fs.ensureLoaded()
	fs.mu.Lock()
	defer fs.mu.Unlock()
	key := panelFaceKey{bold: bold, size: sizePx}
	if f, ok := fs.faces[key]; ok {
		return f
	}
	src := fs.regular
	if bold {
		src = fs.bold
	}
	if src == nil {
		return basicfont.Face7x13
	}
	face, err := opentype.NewFace(src, &opentype.FaceOptions{
		Size:    float64(sizePx),
		DPI:     72,
		Hinting: font.HintingFull,
	})
	if err != nil {
		return basicfont.Face7x13
	}
	fs.faces[key] = face
	return face
}

type panelPalette struct {
	bg          color.NRGBA
	divider     color.NRGBA
	cardBg      color.NRGBA
	cardBorder  color.NRGBA
	activeRowBg color.NRGBA
	activeTint  color.NRGBA
	doneDot     color.NRGBA
	swapDot     color.NRGBA
	pendingDot  color.NRGBA
	textStrong  color.NRGBA
	textNormal  color.NRGBA
	textMuted   color.NRGBA
	textFaint   color.NRGBA
	barTrack    color.NRGBA
	badgeBg     color.NRGBA
	badgeText   color.NRGBA
	thumb       color.NRGBA
}

func panelPaletteForTheme(theme string) panelPalette {
	if theme == "dark" {
		return panelPalette{
			bg:          color.NRGBA{R: 0x15, G: 0x19, B: 0x22, A: 255},
			divider:     color.NRGBA{R: 0x2c, G: 0x33, B: 0x45, A: 255},
			cardBg:      color.NRGBA{R: 0x1e, G: 0x24, B: 0x32, A: 255},
			cardBorder:  color.NRGBA{R: 0xe0, G: 0x72, B: 0x8e, A: 185},
			activeRowBg: color.NRGBA{R: 0x32, G: 0x22, B: 0x2b, A: 255},
			activeTint:  color.NRGBA{R: 0xf0, G: 0x7c, B: 0x98, A: 255},
			doneDot:     color.NRGBA{R: 0x5c, G: 0xa8, B: 0x94, A: 255},
			swapDot:     color.NRGBA{R: 0x78, G: 0x82, B: 0x98, A: 200},
			pendingDot:  color.NRGBA{R: 0x44, G: 0x4d, B: 0x61, A: 255},
			textStrong:  color.NRGBA{R: 0xf4, G: 0xf1, B: 0xeb, A: 255},
			textNormal:  color.NRGBA{R: 0xd0, G: 0xcc, B: 0xc4, A: 255},
			textMuted:   color.NRGBA{R: 0x8b, G: 0x92, B: 0xa3, A: 255},
			textFaint:   color.NRGBA{R: 0x5d, G: 0x65, B: 0x77, A: 255},
			barTrack:    color.NRGBA{R: 0x2b, G: 0x32, B: 0x44, A: 255},
			badgeBg:     color.NRGBA{R: 0x29, G: 0x30, B: 0x42, A: 255},
			badgeText:   color.NRGBA{R: 0xb9, G: 0xc0, B: 0xd4, A: 255},
			thumb:       color.NRGBA{R: 0xf0, G: 0x7c, B: 0x98, A: 95},
		}
	}
	return panelPalette{
		bg:          color.NRGBA{R: 0xf2, G: 0xec, B: 0xe0, A: 255},
		divider:     color.NRGBA{R: 0xd8, G: 0xce, B: 0xbc, A: 255},
		cardBg:      color.NRGBA{R: 0xff, G: 0xfd, B: 0xf9, A: 255},
		cardBorder:  color.NRGBA{R: 0xd4, G: 0x62, B: 0x7a, A: 180},
		activeRowBg: color.NRGBA{R: 0xfa, G: 0xe6, B: 0xea, A: 255},
		activeTint:  color.NRGBA{R: 0xd4, G: 0x62, B: 0x7a, A: 255},
		doneDot:     color.NRGBA{R: 0x4a, G: 0x7c, B: 0x6f, A: 255},
		swapDot:     color.NRGBA{R: 0x8e, G: 0x87, B: 0x7c, A: 210},
		pendingDot:  color.NRGBA{R: 0xc9, G: 0xc0, B: 0xb0, A: 255},
		textStrong:  color.NRGBA{R: 0x1e, G: 0x22, B: 0x2c, A: 255},
		textNormal:  color.NRGBA{R: 0x3a, G: 0x3e, B: 0x48, A: 255},
		textMuted:   color.NRGBA{R: 0x72, G: 0x70, B: 0x6b, A: 255},
		textFaint:   color.NRGBA{R: 0xa1, G: 0x9b, B: 0x90, A: 255},
		barTrack:    color.NRGBA{R: 0xdf, G: 0xd6, B: 0xc5, A: 255},
		badgeBg:     color.NRGBA{R: 0xe5, G: 0xdd, B: 0xce, A: 255},
		badgeText:   color.NRGBA{R: 0x4f, G: 0x4d, B: 0x48, A: 255},
		thumb:       color.NRGBA{R: 0x2d, G: 0x31, B: 0x3b, A: 64},
	}
}

type panelLayerRow struct {
	id          string
	name        string
	displayName string
	orderNum    int // 1..N (bottom-to-top paint index, or visual stack number)
	swatch      color.NRGBA
	badge       string
	alternate   bool
	variantName string
	blendBadge  string
}

type layerPanelCache struct {
	rows        []panelLayerRow // Top-to-bottom UI order (frontmost z-layer at index 0)
	rowByID     map[string]int
	defaultCnt  int
	variantCnt  int
	title       string
	layerStarts map[string]int64
	layerEnds   map[string]int64
	// Pre-rendered text runs for fast row compositing.
	textMu    sync.Mutex
	textCache map[panelTextKey]*image.Alpha
}

type panelTextKey struct {
	text string
	size int
	bold bool
}

const (
	panelLayerPending uint8 = iota
	panelLayerDoneSwapped
	panelLayerDoneVisible
	panelLayerActive
)

func (e *PlaybackEngine) ensureLayerPanelCache() *layerPanelCache {
	if e.panelCache != nil {
		return e.panelCache
	}
	rev := e.finalRev
	total := 0
	for _, l := range rev.Layers {
		if layerAllowedWithVariants(l, e.layerFilter, e.tl.IncludeVariants) && !rev.IsGroupHidden(l.Group) {
			total++
		}
	}
	rows := make([]panelLayerRow, 0, total)
	defaultCnt, variantCnt := 0, 0
	orderNum := total
	// Iterate reverse (topmost visual layer first, like Photoshop/CSP/Inochi Creator).
	for i := len(rev.Layers) - 1; i >= 0; i-- {
		l := rev.Layers[i]
		if !layerAllowedWithVariants(l, e.layerFilter, e.tl.IncludeVariants) || rev.IsGroupHidden(l.Group) {
			continue
		}
		if l.Alternate {
			variantCnt++
		} else {
			defaultCnt++
		}
		swatch := color.NRGBA{R: 0xb6, G: 0xa8, B: 0x9c, A: 255}
		blendBadge := ""
		for _, m := range l.Marks {
			if m.Color != "" {
				if rgb, err := parseHexRGB(m.Color); err == nil {
					swatch = color.NRGBA{R: rgb[0], G: rgb[1], B: rgb[2], A: 255}
				}
			}
			if blendBadge == "" && m.BlendMode != "" && m.BlendMode != pilot.BlendNormal {
				blendBadge = shortBlendBadge(m.BlendMode)
			}
		}
		badge := shortVariantBadge(l.VariantName, l.Group, l.Alternate)
		if blendBadge != "" && badge == "" {
			badge = blendBadge
		}
		rows = append(rows, panelLayerRow{
			id:          l.ID,
			name:        l.Name,
			displayName: l.Name,
			orderNum:    orderNum,
			swatch:      swatch,
			badge:       badge,
			alternate:   l.Alternate,
			variantName: l.VariantName,
			blendBadge:  blendBadge,
		})
		orderNum--
	}
	rowByID := make(map[string]int, len(rows))
	for idx, r := range rows {
		rowByID[r.id] = idx
	}
	layerStarts := make(map[string]int64, len(rows))
	layerEnds := make(map[string]int64, len(rows))
	for _, ev := range e.tl.Events {
		if ev.LayerID == "" {
			continue
		}
		if cur, ok := layerStarts[ev.LayerID]; !ok || ev.StartMS < cur {
			layerStarts[ev.LayerID] = ev.StartMS
		}
		if cur, ok := layerEnds[ev.LayerID]; !ok || ev.EndMS > cur {
			layerEnds[ev.LayerID] = ev.EndMS
		}
	}
	title := rev.Brief.Title
	if e.tl.LayerPanel != nil && strings.TrimSpace(e.tl.LayerPanel.Title) != "" {
		title = strings.TrimSpace(e.tl.LayerPanel.Title)
	}
	if title == "" {
		title = "Dezirobroso"
	}
	e.panelCache = &layerPanelCache{
		rows:        rows,
		rowByID:     rowByID,
		defaultCnt:  defaultCnt,
		variantCnt:  variantCnt,
		title:       title,
		layerStarts: layerStarts,
		layerEnds:   layerEnds,
		textCache:   make(map[panelTextKey]*image.Alpha),
	}
	return e.panelCache
}

func shortBlendBadge(mode string) string {
	switch strings.ToLower(mode) {
	case "multiply":
		return "MUL"
	case "screen":
		return "SCR"
	case "overlay":
		return "OVL"
	case "add":
		return "ADD"
	case "soft-light":
		return "SFL"
	case "color-dodge":
		return "DDG"
	default:
		return ""
	}
}

func shortVariantBadge(variantName, group string, alt bool) string {
	switch {
	case strings.HasPrefix(variantName, "outfit:petal") || variantName == "combo:petal":
		return "花"
	case strings.HasPrefix(variantName, "outfit:summer") || variantName == "combo:summer":
		return "夏"
	case strings.HasPrefix(variantName, "prop:sword"):
		return "剑"
	case strings.HasPrefix(variantName, "prop:mic"):
		return "麦"
	case strings.HasPrefix(variantName, "prop:gamepad"):
		return "柄"
	case strings.HasPrefix(variantName, "gesture:"):
		return "手"
	case strings.HasPrefix(variantName, "expr:"):
		return "表"
	case strings.HasPrefix(variantName, "fx:"):
		return "FX"
	case strings.HasPrefix(variantName, "turn:"):
		return "转"
	case alt:
		return "差"
	case group == "outfit-spring":
		return "春"
	default:
		return ""
	}
}

type panelEval struct {
	states     []uint8
	prog       []float64
	passTags   []string
	activeIdx  []int
	doneCount  int
	primaryIdx int
	stageLabel string
	isExplode  bool
	isReveal   bool
	globalProg float64
}

func passTagForEvent(ev TimelineEvent, mark pilot.Mark, hasMark bool) string {
	switch ev.StageID {
	case "guides", "structure", "lineart":
		return "线稿"
	case "base_fills":
		return "底色"
	case "shadows", "textures":
		return "阴影"
	case "highlights":
		return "高光"
	case StageVariants:
		if hasMark {
			switch mark.Stage {
			case pilot.Lineart:
				return "线稿"
			case pilot.Base:
				return "底色"
			case pilot.Shade:
				bm := strings.ToLower(mark.BlendMode)
				if bm == "add" || bm == "screen" || bm == "color-dodge" {
					return "高光"
				}
				if mark.Color != "" && relativeLuminance(mark.Color) >= 0.85 && bm != "multiply" {
					return "高光"
				}
				return "阴影"
			}
		}
		mid := strings.ToLower(ev.MarkID)
		switch {
		case strings.HasSuffix(mid, "-line"):
			return "线稿"
		case strings.HasSuffix(mid, "-base"):
			return "底色"
		case strings.HasSuffix(mid, "-highlight"):
			return "高光"
		default:
			return "阴影"
		}
	default:
		return ""
	}
}

func (e *PlaybackEngine) evalPanelStateAt(cache *layerPanelCache, timeMS int64, ev explodeEval) panelEval {
	n := len(cache.rows)
	pe := panelEval{
		states:     make([]uint8, n),
		prog:       make([]float64, n),
		passTags:   make([]string, n),
		primaryIdx: -1,
		isExplode:  ev.inExplode,
	}
	if n == 0 {
		return pe
	}
	if e.tl.TotalDurationMS > 0 {
		pe.globalProg = clampFloat(float64(timeMS)/float64(e.tl.TotalDurationMS), 0, 1)
	}

	if ev.inExplode {
		for i := range n {
			pe.states[i] = panelLayerDoneVisible
		}
		pe.doneCount = n
		pe.stageLabel = "2.5D 拆层解析"
		if len(e.explodeLayers) > 0 && ev.expand > 0.05 {
			fIdx := clampFloat(ev.wavePos, 0, 1) * float64(len(e.explodeLayers)-1)
			expIdx := min(len(e.explodeLayers)-1, max(0, int(math.Round(fIdx))))
			if rowIdx, ok := cache.rowByID[e.explodeLayers[expIdx].ID]; ok {
				pe.states[rowIdx] = panelLayerActive
				pe.prog[rowIdx] = 1.0
				pe.activeIdx = []int{rowIdx}
				pe.primaryIdx = rowIdx
			} else {
				// Coalesced explode sheets (sheet-XX): map wavePos smoothly across all N layers.
				rowIdx := min(n-1, max(0, int(math.Round((1.0-clampFloat(ev.wavePos, 0, 1))*float64(n-1)))))
				pe.states[rowIdx] = panelLayerActive
				pe.prog[rowIdx] = 1.0
				pe.activeIdx = []int{rowIdx}
				pe.primaryIdx = rowIdx
			}
		}
		if pe.primaryIdx < 0 {
			pe.primaryIdx = 0
		}
		return pe
	}

	activeSlot := e.activeVariantSlot(timeMS)
	if activeSlot != nil {
		if lbl := e.tl.VariantLabels[activeSlot.variantName]; lbl != "" {
			pe.stageLabel = lbl
		} else {
			pe.stageLabel = "差分切换 · " + activeSlot.variantName
		}
	} else {
		for _, st := range e.tl.Stages {
			if timeMS >= st.StartMS && timeMS < st.EndMS {
				pe.stageLabel = st.Label
				break
			}
		}
		if pe.stageLabel == "" {
			pe.stageLabel = "成图展示"
		}
	}

	// Mark completed vs active from per-layer event bounds (super fast for 400+ layers).
	activeSet := make(map[int]float64)
	activePass := make(map[int]string)
	for _, evItem := range e.tl.Events {
		if evItem.LayerID == "" || timeMS < evItem.StartMS || timeMS >= evItem.EndMS {
			continue
		}
		rowIdx, ok := cache.rowByID[evItem.LayerID]
		if !ok {
			continue
		}
		span := max(int64(1), evItem.EndMS-evItem.StartMS)
		p := clampFloat(float64(timeMS-evItem.StartMS)/float64(span), 0, 1)
		if prev, exists := activeSet[rowIdx]; !exists || p > prev {
			activeSet[rowIdx] = p
			revID := evItem.RevisionID
			if revID == "" {
				revID = e.finalRev.ID
			}
			im, hasMark := e.lookupMark(revID, evItem.MarkID)
			activePass[rowIdx] = passTagForEvent(evItem, im.mark, hasMark)
		}
	}

	for i, row := range cache.rows {
		if p, isAct := activeSet[i]; isAct {
			pe.states[i] = panelLayerActive
			pe.prog[i] = p
			pe.passTags[i] = activePass[i]
			pe.activeIdx = append(pe.activeIdx, i)
			pe.doneCount++
			continue
		}
		st, hasStart := cache.layerStarts[row.id]
		if !hasStart {
			pe.states[i] = panelLayerPending
			continue
		}
		if timeMS >= st {
			pe.doneCount++
			pe.prog[i] = 1.0
			if e.layerVisibleAtSlot(row.id, activeSlot) {
				pe.states[i] = panelLayerDoneVisible
			} else {
				pe.states[i] = panelLayerDoneSwapped
			}
		} else {
			pe.states[i] = panelLayerPending
		}
	}
	if len(pe.activeIdx) > 0 {
		// Pick the highest-progress / frontmost active row for spotlight.
		pe.primaryIdx = pe.activeIdx[0]
	} else {
		// Find the most recently completed layer so the viewport stays anchored calmly.
		var latestEnd int64 = -1
		for i, row := range cache.rows {
			if pe.states[i] == panelLayerPending {
				continue
			}
			if en := cache.layerEnds[row.id]; en <= timeMS && en > latestEnd {
				latestEnd = en
				pe.primaryIdx = i
			}
		}
		if pe.primaryIdx < 0 {
			pe.primaryIdx = n - 1
		}
	}
	if !ev.inExplode && len(pe.activeIdx) == 0 && pe.doneCount == n && (pe.stageLabel == "成图展示" || timeMS >= e.tl.PaintEndMS()-2000) {
		pe.isReveal = true
	}
	return pe
}

// smoothedScrollRow computes a deterministic damped scroll offset around timeMS.
func (e *PlaybackEngine) smoothedScrollRow(cache *layerPanelCache, timeMS int64, visRows int, ev explodeEval) float64 {
	n := len(cache.rows)
	if n <= visRows {
		return 0
	}
	maxScroll := float64(n - visRows)
	targetFor := func(t int64) float64 {
		if t < 0 {
			t = 0
		}
		var e2 explodeEval
		if t == timeMS {
			e2 = ev
		} else {
			e2 = e.evaluateExplode(t)
		}
		pe := e.evalPanelStateAt(cache, t, e2)
		if pe.primaryIdx < 0 {
			return 0
		}
		return clampFloat(float64(pe.primaryIdx)-float64(visRows)*0.40, 0, maxScroll)
	}
	// Weighted causal average over [timeMS-600ms, timeMS] -> smooth glide, 100% deterministic.
	offsets := [5]int64{0, -120, -260, -420, -600}
	weights := [5]float64{0.34, 0.26, 0.18, 0.13, 0.09}
	acc := 0.0
	for k := range offsets {
		acc += targetFor(timeMS+offsets[k]) * weights[k]
	}
	return clampFloat(acc, 0, maxScroll)
}

func (e *PlaybackEngine) overlayLayerPanel(dst *image.NRGBA, timeMS int64, stageW, outW, outH int, matte color.NRGBA, ev explodeEval) {
	cfg := e.tl.LayerPanel
	if !cfg.Active() || stageW >= outW || outH < 200 {
		return
	}
	matteHex := fmt.Sprintf("#%02x%02x%02x", matte.R, matte.G, matte.B)
	pal := panelPaletteForTheme(cfg.ResolvedTheme(matteHex))
	cache := e.ensureLayerPanelCache()
	pe := e.evalPanelStateAt(cache, timeMS, ev)

	panelX := stageW
	panelW := outW - stageW
	sc := clampFloat(float64(outH)/1080.0, 0.45, 2.0)
	padX := max(12, int(math.Round(22*sc)))

	// Fill panel background & crisp 1px left divider.
	fillRect(dst, image.Rect(panelX, 0, outW, outH), pal.bg)
	fillRect(dst, image.Rect(panelX, 0, panelX+max(1, int(math.Round(sc))), outH), pal.divider)

	// ---- Header ----
	y := max(12, int(math.Round(20*sc)))
	drawPanelText(dst, cache, "DEZIROBROSO · LAYER STACK", panelX+padX, y+int(11*sc), max(9, int(math.Round(10*sc))), false, pal.textMuted, panelW-padX*2)
	y += int(math.Round(20 * sc))
	drawPanelText(dst, cache, cache.title, panelX+padX, y+int(18*sc), max(12, int(math.Round(20*sc))), true, pal.textStrong, panelW-padX*2)
	y += int(math.Round(30 * sc))

	countStr := fmt.Sprintf("%d / %d 层", pe.doneCount, len(cache.rows))
	drawPanelText(dst, cache, countStr, panelX+padX, y+int(13*sc), max(10, int(math.Round(13*sc))), true, pal.activeTint, panelW/2-padX)

	stagePillW := measureTextWidth(pe.stageLabel, max(9, int(math.Round(11*sc))), false) + int(16*sc)
	stagePillW = min(stagePillW, panelW-padX*2-int(95*sc))
	stagePillX := outW - padX - stagePillW
	if stagePillW > 30 {
		pillRect := image.Rect(stagePillX, y+int(1*sc), stagePillX+stagePillW, y+int(21*sc))
		fillRoundRect(dst, pillRect, int(6*sc), pal.badgeBg)
		drawPanelText(dst, cache, pe.stageLabel, stagePillX+int(8*sc), y+int(15*sc), max(9, int(math.Round(11*sc))), false, pal.badgeText, stagePillW-int(12*sc))
	}
	y += int(math.Round(28 * sc))

	// Global progress bar.
	barH := max(3, int(math.Round(4*sc)))
	barRect := image.Rect(panelX+padX, y, outW-padX, y+barH)
	fillRoundRect(dst, barRect, barH/2, pal.barTrack)
	if pe.globalProg > 0 {
		fillW := max(barH, int(math.Round(float64(barRect.Dx())*pe.globalProg)))
		fillRoundRect(dst, image.Rect(barRect.Min.X, barRect.Min.Y, min(barRect.Max.X, barRect.Min.X+fillW), barRect.Max.Y), barH/2, pal.activeTint)
	}
	y += int(math.Round(16 * sc))

	// ---- Active Spotlight Card ----
	spotLabel := "正在绘制 · ACTIVE"
	if pe.isExplode {
		spotLabel = "拆层聚焦 · INSPECTING"
	} else if pe.isReveal {
		spotLabel = "绘制完成 · COMPLETE"
	}
	drawPanelText(dst, cache, spotLabel, panelX+padX, y+int(10*sc), max(8, int(math.Round(10*sc))), true, pal.textMuted, panelW-padX*2)
	y += int(math.Round(16 * sc))

	cardH := max(54, int(math.Round(96*sc)))
	cardRect := image.Rect(panelX+padX, y, outW-padX, y+cardH)
	fillRoundRect(dst, cardRect, max(6, int(10*sc)), pal.cardBg)
	strokeRoundRectBorder(dst, cardRect, max(6, int(10*sc)), max(1, int(math.Round(1.5*sc))), pal.cardBorder)

	if pe.isReveal {
		txtX := cardRect.Min.X + int(14*sc)
		maxTxtW := cardRect.Dx() - int(28*sc)
		sumLine := fmt.Sprintf("全模型 %d 层绘制完毕 · 准备 2.5D 拆层", len(cache.rows))
		drawPanelText(dst, cache, sumLine, txtX, cardRect.Min.Y+cardH/2+int(2*sc), max(10, int(math.Round(12*sc))), true, pal.textStrong, maxTxtW)
		pbY := cardRect.Max.Y - int(14*sc)
		pbRect := image.Rect(txtX, pbY, cardRect.Max.X-int(14*sc), pbY+max(2, int(3*sc)))
		fillRect(dst, pbRect, pal.activeTint)
	} else {
		spotIndices := pe.activeIdx
		if len(spotIndices) == 0 && pe.primaryIdx >= 0 && pe.primaryIdx < len(cache.rows) {
			spotIndices = []int{pe.primaryIdx}
		}
		maxSpot := min(3, len(spotIndices))
		slotH := (cardH - int(12*sc)) / max(1, maxSpot)
		if maxSpot == 1 {
			slotH = cardH - int(16*sc)
		}
		for k := range maxSpot {
			idx := spotIndices[k]
			row := cache.rows[idx]
			sy := cardRect.Min.Y + int(8*sc) + k*slotH
			swSize := max(10, int(math.Round(14*sc)))
			swRect := image.Rect(cardRect.Min.X+int(12*sc), sy+(slotH-swSize)/2-int(2*sc), cardRect.Min.X+int(12*sc)+swSize, sy+(slotH+swSize)/2-int(2*sc))
			fillRoundRect(dst, swRect, max(2, int(3*sc)), row.swatch)
			nameSize := max(10, int(math.Round(13*sc)))
			if maxSpot >= 3 {
				nameSize = max(9, int(math.Round(11*sc)))
			}
			txtX := swRect.Max.X + int(9*sc)
			badgeW := max(28, int(math.Round(42*sc)))
			passTag := pe.passTags[idx]
			passW := 0
			if passTag != "" {
				passW = max(32, int(math.Round(40*sc)))
			}
			rightReserve := int(12 * sc)
			if row.badge != "" {
				rightReserve += badgeW + int(6*sc)
			}
			if passTag != "" {
				rightReserve += passW + int(6*sc)
			}
			maxTxtW := cardRect.Max.X - txtX - rightReserve
			label := fmt.Sprintf("#%03d  %s", row.orderNum, row.displayName)
			drawPanelText(dst, cache, label, txtX, sy+slotH/2+int(2*sc), nameSize, true, pal.textStrong, maxTxtW)
			pillRight := cardRect.Max.X - int(10*sc)
			if row.badge != "" {
				bx := pillRight - badgeW
				bRect := image.Rect(bx, sy+slotH/2-int(9*sc), pillRight, sy+slotH/2+int(6*sc))
				fillRoundRect(dst, bRect, int(4*sc), pal.activeRowBg)
				drawPanelText(dst, cache, row.badge, bRect.Min.X+int(4*sc), bRect.Max.Y-int(3*sc), max(8, int(math.Round(10*sc))), true, pal.activeTint, bRect.Dx()-int(6*sc))
				pillRight = bx - int(5*sc)
			}
			if passTag != "" {
				px0 := pillRight - passW
				pRect := image.Rect(px0, sy+slotH/2-int(9*sc), pillRight, sy+slotH/2+int(6*sc))
				fillRoundRect(dst, pRect, int(4*sc), pal.badgeBg)
				drawPanelText(dst, cache, passTag, pRect.Min.X+int(6*sc), pRect.Max.Y-int(3*sc), max(8, int(math.Round(10*sc))), true, pal.badgeText, pRect.Dx()-int(8*sc))
			}
			// Mini progress bar inside spotlight card.
			pbY := sy + slotH - max(4, int(5*sc))
			pbRect := image.Rect(txtX, pbY, cardRect.Max.X-int(12*sc), pbY+max(2, int(3*sc)))
			fillRect(dst, pbRect, pal.barTrack)
			pw := int(math.Round(float64(pbRect.Dx()) * clampFloat(pe.prog[idx], 0, 1)))
			if pw > 0 {
				fillRect(dst, image.Rect(pbRect.Min.X, pbRect.Min.Y, pbRect.Min.X+pw, pbRect.Max.Y), pal.activeTint)
			}
		}
	}
	y = cardRect.Max.Y + int(math.Round(18*sc))

	// ---- Complete Virtualized Layer Stack ----
	listHdr := fmt.Sprintf("全部图层 · ALL %d LAYERS", len(cache.rows))
	drawPanelText(dst, cache, listHdr, panelX+padX, y+int(10*sc), max(8, int(math.Round(10*sc))), true, pal.textMuted, panelW-padX*2)
	y += int(math.Round(16 * sc))

	footerH := max(26, int(math.Round(36*sc)))
	listTop := y
	listBot := outH - footerH
	listH := listBot - listTop
	if listH < 40 {
		return
	}
	rowH := max(18, int(math.Round(26*sc)))
	visRows := max(1, listH/rowH)
	minimapW := max(6, int(math.Round(8*sc)))
	listRight := outW - padX - minimapW - int(8*sc)

	scrollF := e.smoothedScrollRow(cache, timeMS, visRows, ev)
	firstRow := max(0, int(math.Floor(scrollF)))
	fracOff := (scrollF - float64(firstRow)) * float64(rowH)

	for r := 0; r <= visRows; r++ {
		idx := firstRow + r
		if idx >= len(cache.rows) {
			break
		}
		ry := listTop + r*rowH - int(math.Round(fracOff))
		if ry+rowH <= listTop || ry >= listBot {
			continue
		}
		clipTop := max(listTop, ry)
		clipBot := min(listBot, ry+rowH)
		row := cache.rows[idx]
		st := pe.states[idx]

		if st == panelLayerActive {
			fillRoundRect(dst, image.Rect(panelX+padX-int(4*sc), clipTop+1, listRight, clipBot-1), int(4*sc), pal.activeRowBg)
		}
		// Only draw row glyphs/text when row center is inside list viewport.
		cy := ry + rowH/2
		if cy < listTop+4 || cy > listBot-4 {
			continue
		}

		// State dot + pigment swatch.
		dotR := max(2, int(math.Round(3.5*sc)))
		dotX := panelX + padX + dotR + int(1*sc)
		switch st {
		case panelLayerActive:
			fillCircle(dst, dotX, cy, dotR+1, pal.activeTint)
		case panelLayerDoneVisible:
			fillCircle(dst, dotX, cy, dotR, pal.doneDot)
		case panelLayerDoneSwapped:
			fillRect(dst, image.Rect(dotX-dotR, cy-dotR, dotX+dotR, cy+dotR), pal.swapDot)
		default:
			fillCircle(dst, dotX, cy, dotR, pal.pendingDot)
		}

		swS := max(7, int(math.Round(10*sc)))
		swX := dotX + dotR + int(7*sc)
		swCol := row.swatch
		if st == panelLayerPending {
			swCol.A = 100
		} else if st == panelLayerDoneSwapped {
			swCol.A = 150
		}
		fillRectBlend(dst, image.Rect(swX, cy-swS/2, swX+swS, cy+swS/2), swCol)

		// Row text color.
		var tCol color.NRGBA
		bold := false
		switch st {
		case panelLayerActive:
			tCol, bold = pal.textStrong, true
		case panelLayerDoneVisible:
			tCol = pal.textNormal
		case panelLayerDoneSwapped:
			tCol = pal.textMuted
		default:
			tCol = pal.textFaint
		}
		tx := swX + swS + int(8*sc)
		badgeSpace := 0
		if row.badge != "" {
			badgeSpace = int(34 * sc)
		}
		rowTxt := fmt.Sprintf("%03d  %s", row.orderNum, row.displayName)
		drawPanelText(dst, cache, rowTxt, tx, cy+int(4*sc), max(9, int(math.Round(11.5*sc))), bold, tCol, listRight-tx-badgeSpace)

		if row.badge != "" {
			bw := measureTextWidth(row.badge, max(8, int(math.Round(9.5*sc))), false) + int(10*sc)
			bx := listRight - bw - int(2*sc)
			bCol := pal.badgeBg
			btCol := pal.badgeText
			if st == panelLayerActive {
				bCol = pal.activeTint
				btCol = color.NRGBA{R: 255, G: 255, B: 255, A: 255}
			}
			fillRoundRect(dst, image.Rect(bx, cy-int(8*sc), bx+bw, cy+int(7*sc)), int(3*sc), bCol)
			drawPanelText(dst, cache, row.badge, bx+int(5*sc), cy+int(3*sc), max(8, int(math.Round(9.5*sc))), false, btCol, bw-int(6*sc))
		}

		// Subtle inline progress hairline for active row.
		if st == panelLayerActive {
			px0 := tx
			px1 := listRight - int(4*sc)
			pw := int(math.Round(float64(px1-px0) * clampFloat(pe.prog[idx], 0, 1)))
			if pw > 0 && clipBot-2 > listTop {
				fillRect(dst, image.Rect(px0, clipBot-2, px0+pw, clipBot-1), pal.activeTint)
			}
		}
	}

	// ---- Right-edge Minimap Scrollbar ----
	mmX0 := outW - padX - minimapW
	mmRect := image.Rect(mmX0, listTop, mmX0+minimapW, listBot)
	fillRoundRect(dst, mmRect, minimapW/2, pal.barTrack)
	n := len(cache.rows)
	if n > 0 {
		for i := range n {
			my := listTop + int(math.Round(float64(i)/float64(n)*float64(listH-1)))
			var col color.NRGBA
			switch pe.states[i] {
			case panelLayerActive:
				col = pal.activeTint
			case panelLayerDoneVisible:
				col = pal.doneDot
			case panelLayerDoneSwapped:
				col = pal.swapDot
			default:
				continue
			}
			fillRect(dst, image.Rect(mmX0+1, my, mmX0+minimapW-1, min(listBot, my+max(1, listH/n+1))), col)
		}
		if n > visRows {
			thTop := listTop + int(math.Round(scrollF/float64(n)*float64(listH)))
			thH := max(14, int(math.Round(float64(visRows)/float64(n)*float64(listH))))
			thBot := min(listBot, thTop+thH)
			fillRectBlend(dst, image.Rect(mmX0-1, thTop, mmX0+minimapW+1, thBot), pal.thumb)
		}
	}

	// ---- Footer ----
	fillRect(dst, image.Rect(panelX+padX, listBot+1, outW-padX, listBot+2), pal.divider)
	var foot string
	if cache.variantCnt > 0 {
		foot = fmt.Sprintf("共 %d 层 · 默认 %d · 换装/差分 %d", len(cache.rows), cache.defaultCnt, cache.variantCnt)
	} else {
		foot = fmt.Sprintf("共 %d 个图层", len(cache.rows))
	}
	drawPanelText(dst, cache, foot, panelX+padX, listBot+int(22*sc), max(9, int(math.Round(10.5*sc))), false, pal.textMuted, panelW-padX*2)
}

func drawPanelText(dst *image.NRGBA, cache *layerPanelCache, text string, x, baselineY, sizePx int, bold bool, col color.NRGBA, maxW int) {
	if text == "" || maxW <= 6 {
		return
	}
	face := sharedPanelFonts.face(sizePx, bold)
	clipped := truncateToWidth(text, face, maxW)
	if clipped == "" {
		return
	}
	key := panelTextKey{text: clipped, size: sizePx, bold: bold}
	cache.textMu.Lock()
	alphaImg, ok := cache.textCache[key]
	if !ok {
		d := font.Drawer{Face: face}
		adv := d.MeasureString(clipped).Ceil()
		metrics := face.Metrics()
		asc := metrics.Ascent.Ceil()
		desc := metrics.Descent.Ceil()
		h := max(1, asc+desc+2)
		w := max(1, adv+2)
		alphaImg = image.NewAlpha(image.Rect(0, 0, w, h))
		d.Dst = alphaImg
		d.Src = image.Opaque
		d.Dot = fixed.P(0, asc)
		d.DrawString(clipped)
		if len(cache.textCache) < 4096 {
			cache.textCache[key] = alphaImg
		}
	}
	cache.textMu.Unlock()

	asc := face.Metrics().Ascent.Ceil()
	topY := baselineY - asc
	b := alphaImg.Bounds()
	dstRect := image.Rect(x, topY, x+b.Dx(), topY+b.Dy()).Intersect(dst.Bounds())
	if dstRect.Empty() {
		return
	}
	draw.DrawMask(dst, dstRect, image.NewUniform(col), image.Point{}, alphaImg, image.Pt(dstRect.Min.X-x, dstRect.Min.Y-topY), draw.Over)
}

func measureTextWidth(text string, sizePx int, bold bool) int {
	face := sharedPanelFonts.face(sizePx, bold)
	d := font.Drawer{Face: face}
	return d.MeasureString(text).Ceil()
}

func truncateToWidth(s string, face font.Face, maxW int) string {
	d := font.Drawer{Face: face}
	if d.MeasureString(s).Ceil() <= maxW {
		return s
	}
	runes := []rune(s)
	const ell = "…"
	for len(runes) > 1 {
		runes = runes[:len(runes)-1]
		cand := string(runes) + ell
		if d.MeasureString(cand).Ceil() <= maxW {
			return cand
		}
	}
	return ""
}

func fillRect(dst *image.NRGBA, r image.Rectangle, c color.NRGBA) {
	r = r.Intersect(dst.Bounds())
	if r.Empty() {
		return
	}
	for y := r.Min.Y; y < r.Max.Y; y++ {
		row := dst.Pix[y*dst.Stride : y*dst.Stride+dst.Bounds().Dx()*4]
		for x := r.Min.X; x < r.Max.X; x++ {
			o := x * 4
			row[o] = c.R
			row[o+1] = c.G
			row[o+2] = c.B
			row[o+3] = c.A
		}
	}
}

func fillRectBlend(dst *image.NRGBA, r image.Rectangle, c color.NRGBA) {
	if c.A == 255 {
		fillRect(dst, r, c)
		return
	}
	if c.A == 0 {
		return
	}
	r = r.Intersect(dst.Bounds())
	a := uint32(c.A)
	inv := 255 - a
	for y := r.Min.Y; y < r.Max.Y; y++ {
		row := dst.Pix[y*dst.Stride : y*dst.Stride+dst.Bounds().Dx()*4]
		for x := r.Min.X; x < r.Max.X; x++ {
			o := x * 4
			row[o] = uint8((uint32(c.R)*a + uint32(row[o])*inv + 127) / 255)
			row[o+1] = uint8((uint32(c.G)*a + uint32(row[o+1])*inv + 127) / 255)
			row[o+2] = uint8((uint32(c.B)*a + uint32(row[o+2])*inv + 127) / 255)
			row[o+3] = 255
		}
	}
}

func fillRoundRect(dst *image.NRGBA, r image.Rectangle, radius int, c color.NRGBA) {
	r = r.Intersect(dst.Bounds())
	if r.Empty() {
		return
	}
	if radius <= 1 {
		fillRectBlend(dst, r, c)
		return
	}
	rad := float64(min(radius, min(r.Dx(), r.Dy())/2))
	a := float64(c.A) / 255.0
	for y := r.Min.Y; y < r.Max.Y; y++ {
		fy := float64(y) + 0.5
		row := dst.Pix[y*dst.Stride : y*dst.Stride+dst.Bounds().Dx()*4]
		for x := r.Min.X; x < r.Max.X; x++ {
			fx := float64(x) + 0.5
			dx := 0.0
			if fx < float64(r.Min.X)+rad {
				dx = float64(r.Min.X) + rad - fx
			} else if fx > float64(r.Max.X)-rad {
				dx = fx - (float64(r.Max.X) - rad)
			}
			dy := 0.0
			if fy < float64(r.Min.Y)+rad {
				dy = float64(r.Min.Y) + rad - fy
			} else if fy > float64(r.Max.Y)-rad {
				dy = fy - (float64(r.Max.Y) - rad)
			}
			if dx > 0 && dy > 0 {
				dist := math.Hypot(dx, dy) - rad
				if dist >= 0.5 {
					continue
				}
				cov := clampFloat(0.5-dist, 0, 1) * a
				if cov <= 0 {
					continue
				}
				o := x * 4
				inv := 1 - cov
				row[o] = uint8(float64(c.R)*cov + float64(row[o])*inv + 0.5)
				row[o+1] = uint8(float64(c.G)*cov + float64(row[o+1])*inv + 0.5)
				row[o+2] = uint8(float64(c.B)*cov + float64(row[o+2])*inv + 0.5)
				row[o+3] = 255
				continue
			}
			o := x * 4
			if c.A == 255 {
				row[o] = c.R
				row[o+1] = c.G
				row[o+2] = c.B
				row[o+3] = 255
			} else {
				inv := 1 - a
				row[o] = uint8(float64(c.R)*a + float64(row[o])*inv + 0.5)
				row[o+1] = uint8(float64(c.G)*a + float64(row[o+1])*inv + 0.5)
				row[o+2] = uint8(float64(c.B)*a + float64(row[o+2])*inv + 0.5)
				row[o+3] = 255
			}
		}
	}
}

func strokeRoundRectBorder(dst *image.NRGBA, r image.Rectangle, radius, thickness int, c color.NRGBA) {
	if r.Empty() || thickness <= 0 {
		return
	}
	fillRoundRect(dst, image.Rect(r.Min.X, r.Min.Y, r.Max.X, r.Min.Y+thickness), radius, c)
	fillRoundRect(dst, image.Rect(r.Min.X, r.Max.Y-thickness, r.Max.X, r.Max.Y), radius, c)
	fillRectBlend(dst, image.Rect(r.Min.X, r.Min.Y+thickness, r.Min.X+thickness, r.Max.Y-thickness), c)
	fillRectBlend(dst, image.Rect(r.Max.X-thickness, r.Min.Y+thickness, r.Max.X, r.Max.Y-thickness), c)
}

func fillCircle(dst *image.NRGBA, cx, cy, r int, c color.NRGBA) {
	rad := float64(r)
	bounds := image.Rect(cx-r-1, cy-r-1, cx+r+2, cy+r+2).Intersect(dst.Bounds())
	a := float64(c.A) / 255.0
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		dy := float64(y) + 0.5 - float64(cy)
		row := dst.Pix[y*dst.Stride : y*dst.Stride+dst.Bounds().Dx()*4]
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			dx := float64(x) + 0.5 - float64(cx)
			dist := math.Hypot(dx, dy) - rad
			if dist >= 0.5 {
				continue
			}
			cov := clampFloat(0.5-dist, 0, 1) * a
			o := x * 4
			inv := 1 - cov
			row[o] = uint8(float64(c.R)*cov + float64(row[o])*inv + 0.5)
			row[o+1] = uint8(float64(c.G)*cov + float64(row[o+1])*inv + 0.5)
			row[o+2] = uint8(float64(c.B)*cov + float64(row[o+2])*inv + 0.5)
			row[o+3] = 255
		}
	}
}
