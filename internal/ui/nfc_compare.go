package ui

import (
	"fmt"
	"path/filepath"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/czhax/czhax/internal/nfc"
	"github.com/czhax/czhax/internal/theme"
)

const (
	nfcCmpModeData = iota
	nfcCmpModeKeys
	nfcCmpModeMeta
)

type nfcCompareSource struct {
	Label string
	Dump  nfc.CardDump
}

type nfcCompareDataLayout struct {
	prefixW    int
	sliceBytes int
	group      int // 0=compact, 1=per-byte spaces, 4=4-byte groups
	showASCII  bool
	sep        string
	colW       int
}

func (v NFCView) compareSources() []nfcCompareSource {
	out := make([]nfcCompareSource, 0, len(v.Files)+1)
	if v.LastDump != nil {
		out = append(out, nfcCompareSource{
			Label: "Last:" + v.LastDump.UIDHex(""),
			Dump:  *v.LastDump,
		})
	}
	for _, f := range v.Files {
		out = append(out, nfcCompareSource{
			Label: filepath.Base(f.Path),
			Dump:  f,
		})
	}
	return out
}

func (v *NFCView) openCompareSetup(fromTab NFCTab, savedIdx int) {
	v.ReloadSaved()
	sources := v.compareSources()
	v.CompareOpen = true
	v.CompareFromTab = fromTab
	v.CompareSetup = true
	v.CompareDetail = false
	v.CompareResult = nil
	v.CompareCursor = 0
	v.CompareByteOffset = 0

	if len(sources) == 0 {
		v.CompareLeftIdx = 0
		v.CompareRightIdx = 0
		v.CompareSetupCur = 0
		return
	}

	if savedIdx >= 0 && savedIdx < len(v.Files) {
		offset := 0
		if v.LastDump != nil {
			offset = 1
		}
		v.CompareLeftIdx = clampIndex(savedIdx+offset, len(sources))
		if v.LastDump != nil {
			v.CompareRightIdx = 0
		} else if len(sources) > 1 {
			v.CompareRightIdx = (v.CompareLeftIdx + 1) % len(sources)
		} else {
			v.CompareRightIdx = 0
		}
		v.CompareSetupCur = 1
		return
	}

	v.CompareLeftIdx = 0
	if len(sources) > 1 {
		v.CompareRightIdx = 1
	} else {
		v.CompareRightIdx = 0
	}
	v.CompareSetupCur = 0
}

func (v *NFCView) runCompare() bool {
	sources := v.compareSources()
	if len(sources) == 0 {
		return false
	}
	li := clampIndex(v.CompareLeftIdx, len(sources))
	ri := clampIndex(v.CompareRightIdx, len(sources))
	v.CompareLeftIdx = li
	v.CompareRightIdx = ri

	cmp := nfc.CompareDumps(sources[li].Label, sources[li].Dump, sources[ri].Label, sources[ri].Dump)
	v.CompareResult = &cmp
	v.CompareSetup = false
	v.CompareDetail = false
	v.CompareCursor = 0
	v.CompareByteOffset = 0

	modes := compareModesFor(cmp)
	v.CompareMode = modes[0]
	v.CompareDiffOnly = cmp.DiffTotal() > 0 || (len(cmp.Units) == 0 && cmp.MetaDiffCount > 0)
	return true
}

func compareModesFor(cmp nfc.DumpComparison) []int {
	modes := make([]int, 0, 3)
	if len(cmp.Units) > 0 {
		modes = append(modes, nfcCmpModeData)
	}
	if len(cmp.Keys) > 0 {
		modes = append(modes, nfcCmpModeKeys)
	}
	modes = append(modes, nfcCmpModeMeta)
	return modes
}

func (v NFCView) renderCompare(w, h int, pal theme.Palette, focused bool) []string {
	if v.CompareSetup || v.CompareResult == nil {
		return v.renderCompareSetup(w, h, pal, focused)
	}
	cmp := *v.CompareResult
	if v.CompareDetail && len(cmp.Units) > 0 {
		return v.renderCompareDetail(w, h, pal, focused, cmp)
	}
	switch v.CompareMode {
	case nfcCmpModeKeys:
		if len(cmp.Keys) > 0 {
			return v.renderCompareKeys(w, h, pal, focused, cmp)
		}
		return v.renderCompareMeta(w, h, pal, focused, cmp)
	case nfcCmpModeMeta:
		return v.renderCompareMeta(w, h, pal, focused, cmp)
	default:
		if len(cmp.Units) > 0 {
			return v.renderCompareData(w, h, pal, focused, cmp)
		}
		return v.renderCompareMeta(w, h, pal, focused, cmp)
	}
}

func (v NFCView) renderCompareSetup(w, h int, pal theme.Palette, focused bool) []string {
	lines := []string{
		PaneHeaderMarquee(DrillTitle("Compare Dumps", v.ASCII), RenderInfoBadge("A vs B", pal), w, pal, v.Marquee),
	}
	if h <= 1 {
		return v.Marquee.SplitLinesPadded(lines, w, h)
	}

	sources := v.compareSources()
	if len(sources) == 0 {
		lines = append(lines, styleMuted(pal).Render(" No NFC dumps available"))
		lines = append(lines, styleMuted(pal).Render(" Read a tag or save .nfc files"))
		return v.Marquee.SplitLinesPadded(lines, w, h)
	}

	srcA := sources[clampIndex(v.CompareLeftIdx, len(sources))]
	srcB := sources[clampIndex(v.CompareRightIdx, len(sources))]
	cur := clampIndex(v.CompareSetupCur, 3)

	acc := styleAccentPlain(pal)
	mut := styleMuted(pal)
	ok := styleSuccessBold(pal)

	preview := shortCompareFamily(srcA.Dump) + " vs " + shortCompareFamily(srcB.Dump)
	if len(sources) == 1 {
		preview = "Same file"
	}

	rows := []string{
		FormRow("File A", srcA.Label, 8, cur == 0, focused, v.ASCII, acc, w, pal),
		FormRow("File B", srcB.Label, 8, cur == 1, focused, v.ASCII, acc, w, pal),
		MenuRow("Compare", preview, cur == 2, focused, v.ASCII, ok, w, pal),
	}
	if len(sources) == 1 {
		rows = append(rows, mut.Render(" Tip: read/save 2nd dump for diff"))
	}

	visH := h - 1
	start, end := ScrollWindow(len(rows), min(cur, len(rows)-1), visH)
	lines = append(lines, rows[start:end]...)
	return v.Marquee.SplitLinesPadded(lines, w, h)
}

func shortCompareFamily(d nfc.CardDump) string {
	if d.Subtype != "" {
		return d.Subtype
	}
	if d.DeviceType != "" {
		return d.DeviceType
	}
	return string(d.Family)
}

func compareHeaderBadge(cmp nfc.DumpComparison, mode int, pal theme.Palette) string {
	switch mode {
	case nfcCmpModeKeys:
		if cmp.KeyDiffCount == 0 {
			return styleSuccessBold(pal).Render("SAME")
		}
		return styleWarningBold(pal).Render(fmt.Sprintf("%d kdiff", cmp.KeyDiffCount))
	case nfcCmpModeMeta:
		if cmp.MetaDiffCount == 0 {
			return styleSuccessBold(pal).Render("SAME")
		}
		return styleWarningBold(pal).Render(fmt.Sprintf("%d mdiff", cmp.MetaDiffCount))
	default:
		if cmp.DiffTotal() == 0 {
			return styleSuccessBold(pal).Render("SAME")
		}
		return styleWarningBold(pal).Render(fmt.Sprintf("%d diff", cmp.DiffTotal()))
	}
}

func compareDataLayoutFor(w, unitSize int, ascii bool) nfcCompareDataLayout {
	sep := " │ "
	tightSep := "│"
	if ascii {
		sep = " | "
		tightSep = "|"
	}
	if unitSize == 4 {
		// Ultralight/NTAG: prefix "▸000 " = 6 cols.
		if w >= 54 {
			return nfcCompareDataLayout{prefixW: 6, sliceBytes: 4, group: 1, showASCII: true, sep: sep, colW: 16}
		}
		if w >= 31 {
			return nfcCompareDataLayout{prefixW: 6, sliceBytes: 4, group: 1, sep: sep, colW: 11}
		}
		return nfcCompareDataLayout{prefixW: 6, sliceBytes: 4, group: 0, sep: tightSep, colW: 8}
	}

	// MIFARE Classic 16-byte blocks: prefix "▸00 " = 5 cols.
	switch {
	case w >= 78:
		return nfcCompareDataLayout{prefixW: 5, sliceBytes: 16, group: 4, sep: sep, colW: 35}
	case w >= 72:
		return nfcCompareDataLayout{prefixW: 5, sliceBytes: 16, group: 0, sep: sep, colW: 32}
	case w >= 42:
		return nfcCompareDataLayout{prefixW: 5, sliceBytes: 8, group: 4, sep: sep, colW: 17}
	case w >= 38:
		return nfcCompareDataLayout{prefixW: 5, sliceBytes: 8, group: 0, sep: tightSep, colW: 16}
	default:
		return nfcCompareDataLayout{prefixW: 5, sliceBytes: 4, group: 1, sep: sep, colW: 11}
	}
}

func (v NFCView) renderCompareData(w, h int, pal theme.Palette, focused bool, cmp nfc.DumpComparison) []string {
	title := "Cmp Data"
	if v.CompareDiffOnly {
		title = "Diff Data"
	}
	lines := []string{
		PaneHeaderMarquee(DrillTitle(title, v.ASCII), compareHeaderBadge(cmp, nfcCmpModeData, pal), w, pal, v.Marquee),
	}
	if h <= 1 {
		return v.Marquee.SplitLinesPadded(lines, w, h)
	}

	lay := compareDataLayoutFor(w, cmp.UnitSize, v.ASCII)
	off := clampCompareByteOffset(v.CompareByteOffset, cmp.UnitSize, lay.sliceBytes)

	if h >= 3 {
		pfx := "Pg   "
		if cmp.UnitSize == 16 {
			if lay.sliceBytes < 16 {
				pfx = fmt.Sprintf("+%X   ", off)
			} else {
				pfx = "Blk  "
			}
		}
		sub := styleMuted(pal).Render(FitLine(pfx, lay.prefixW)) +
			styleSecondary(pal).Render(FitLine(cmp.LeftName, lay.colW)) +
			styleBorder(pal).Render(lay.sep) +
			styleSecondary(pal).Render(FitLine(cmp.RightName, lay.colW))
		lines = append(lines, sub)
	}

	units := cmp.FilteredUnits(v.CompareDiffOnly)
	if len(units) == 0 {
		lines = append(lines, styleSuccess(pal).Render(" No differences in blocks/pages"))
		lines = append(lines, styleMuted(pal).Render(" f: show all  m: switch view"))
		return v.Marquee.SplitLinesPadded(lines, w, h)
	}

	cur := clampIndex(v.CompareCursor, len(units))
	visH := max(1, h-len(lines))
	start, end := ScrollWindow(len(units), cur, visH)
	for i := start; i < end; i++ {
		lines = append(lines, renderCompareUnitRow(units[i], off, lay, i == cur, focused, v.ASCII, w, pal))
	}
	return v.Marquee.SplitLinesPadded(lines, w, h)
}

func clampCompareByteOffset(off, unitSize, sliceBytes int) int {
	if sliceBytes <= 0 || sliceBytes >= unitSize {
		return 0
	}
	if off < 0 {
		return 0
	}
	if off >= unitSize {
		off = unitSize - sliceBytes
	}
	return (off / sliceBytes) * sliceBytes
}

func compareRowMarker(selected, hasDiff, ascii bool) string {
	if selected {
		return SelectionMarker(true, ascii)
	}
	if hasDiff {
		if ascii {
			return "! "
		}
		return "≠ "
	}
	return "  "
}

func renderCompareUnitRow(u nfc.UnitDiff, off int, lay nfcCompareDataLayout, selected, focused, ascii bool, w int, pal theme.Palette) string {
	hasDiff := u.Kind != nfc.DiffSame && u.Kind != nfc.DiffBothUnknown
	marker := compareRowMarker(selected, hasDiff, ascii)
	pfxPlain := FitLine(marker+u.Label, lay.prefixW)

	if selected {
		leftPlain := formatUnitSlicePlain(u.Left, off, lay)
		rightPlain := formatUnitSlicePlain(u.Right, off, lay)
		full := pfxPlain + leftPlain + lay.sep + rightPlain
		return SelectableRow(full, true, focused, w, pal)
	}

	pfxSty := styleMuted(pal)
	if hasDiff {
		pfxSty = styleWarningBold(pal)
	}
	leftSty := formatUnitSliceStyled(u.Left, u.Right, u.ByteDiff, off, lay, true, pal)
	rightSty := formatUnitSliceStyled(u.Right, u.Left, u.ByteDiff, off, lay, false, pal)
	return pfxSty.Render(pfxPlain) + leftSty + styleBorder(pal).Render(lay.sep) + rightSty
}

func formatUnitSlicePlain(data []byte, off int, lay nfcCompareDataLayout) string {
	var sb strings.Builder
	for i := 0; i < lay.sliceBytes; i++ {
		if i > 0 {
			if lay.group == 1 || (lay.group > 1 && i%lay.group == 0) {
				sb.WriteByte(' ')
			}
		}
		idx := off + i
		if idx < len(data) {
			fmt.Fprintf(&sb, "%02X", data[idx])
		} else {
			sb.WriteString("??")
		}
	}
	if lay.showASCII {
		sb.WriteByte(' ')
		if len(data) > 0 {
			end := min(len(data), off+lay.sliceBytes)
			if off < end {
				sb.WriteString(printableASCII(data[off:end]))
			}
		} else {
			sb.WriteString("....")
		}
	}
	return sb.String()
}

func formatUnitSliceStyled(data, other []byte, byteDiff []bool, off int, lay nfcCompareDataLayout, isLeft bool, pal theme.Palette) string {
	var sb strings.Builder
	txt := styleText(pal)
	mut := styleMuted(pal)
	diffSty := styleDangerBold(pal)
	if isLeft {
		diffSty = styleWarningBold(pal)
	}
	onlySty := styleSuccess(pal)

	for i := 0; i < lay.sliceBytes; i++ {
		if i > 0 {
			if lay.group == 1 || (lay.group > 1 && i%lay.group == 0) {
				sb.WriteByte(' ')
			}
		}
		idx := off + i
		if idx >= len(data) {
			if idx < len(other) {
				sb.WriteString(diffSty.Render("??"))
			} else {
				sb.WriteString(mut.Render("??"))
			}
			continue
		}
		hx := fmt.Sprintf("%02X", data[idx])
		switch {
		case idx >= len(other):
			sb.WriteString(onlySty.Render(hx))
		case idx < len(byteDiff) && byteDiff[idx]:
			sb.WriteString(diffSty.Render(hx))
		default:
			sb.WriteString(txt.Render(hx))
		}
	}
	if lay.showASCII {
		sb.WriteByte(' ')
		if len(data) > 0 {
			end := min(len(data), off+lay.sliceBytes)
			if off < end {
				sb.WriteString(mut.Render(printableASCII(data[off:end])))
			}
		} else {
			sb.WriteString(mut.Render("...."))
		}
	}
	return sb.String()
}

func (v NFCView) renderCompareKeys(w, h int, pal theme.Palette, focused bool, cmp nfc.DumpComparison) []string {
	title := "Cmp Keys"
	if v.CompareDiffOnly {
		title = "Diff Keys"
	}
	lines := []string{
		PaneHeaderMarquee(DrillTitle(title, v.ASCII), compareHeaderBadge(cmp, nfcCmpModeKeys, pal), w, pal, v.Marquee),
	}
	if h <= 1 {
		return v.Marquee.SplitLinesPadded(lines, w, h)
	}

	keys := cmp.FilteredKeys(v.CompareDiffOnly)
	if len(keys) == 0 {
		lines = append(lines, styleSuccess(pal).Render(" No differences in sector keys"))
		lines = append(lines, styleMuted(pal).Render(" f: show all  m: switch view"))
		return v.Marquee.SplitLinesPadded(lines, w, h)
	}

	sep := " │ "
	if v.ASCII {
		sep = " | "
	}
	wide := w >= 68
	if !wide && w < 38 {
		sep = "│"
		if v.ASCII {
			sep = "|"
		}
	}

	type keyRow struct {
		label   string
		hasL    bool
		hasR    bool
		left    string
		right   string
		kind    nfc.DiffKind
		isWide  bool
		kd      nfc.KeyDiff
	}

	var rows []keyRow
	if wide {
		if h >= 3 {
			lines = append(lines, styleMuted(pal).Render("Sec  ")+
				styleSecondary(pal).Render(FitLine(cmp.LeftName, 29))+
				styleBorder(pal).Render(sep)+
				styleSecondary(pal).Render(FitLine(cmp.RightName, 29)))
		}
		for _, k := range keys {
			rows = append(rows, keyRow{
				label:  fmt.Sprintf("S%02d", k.Sector),
				isWide: true,
				kd:     k,
			})
		}
	} else {
		if h >= 3 {
			lines = append(lines, styleMuted(pal).Render("Key   ")+
				styleSecondary(pal).Render(FitLine(cmp.LeftName, 12))+
				styleBorder(pal).Render(sep)+
				styleSecondary(pal).Render(FitLine(cmp.RightName, 12)))
		}
		for _, k := range keys {
			rows = append(rows,
				keyRow{
					label: fmt.Sprintf("%02dA", k.Sector),
					hasL:  k.HasLeftA,
					hasR:  k.HasRightA,
					left:  keyOrMask(k.HasLeftA, k.LeftA),
					right: keyOrMask(k.HasRightA, k.RightA),
					kind:  k.KindA,
				},
				keyRow{
					label: fmt.Sprintf("%02dB", k.Sector),
					hasL:  k.HasLeftB,
					hasR:  k.HasRightB,
					left:  keyOrMask(k.HasLeftB, k.LeftB),
					right: keyOrMask(k.HasRightB, k.RightB),
					kind:  k.KindB,
				},
			)
		}
	}

	cur := clampIndex(v.CompareCursor, len(rows))
	visH := max(1, h-len(lines))
	start, end := ScrollWindow(len(rows), cur, visH)
	for i := start; i < end; i++ {
		r := rows[i]
		sel := i == cur
		if r.isWide {
			hasDiff := r.kd.HasDiff()
			pfx := FitLine(compareRowMarker(sel, hasDiff, v.ASCII)+r.label, 5)
			lA := "A:" + keyOrMask(r.kd.HasLeftA, r.kd.LeftA)
			lB := "B:" + keyOrMask(r.kd.HasLeftB, r.kd.LeftB)
			rA := "A:" + keyOrMask(r.kd.HasRightA, r.kd.RightA)
			rB := "B:" + keyOrMask(r.kd.HasRightB, r.kd.RightB)
			if sel {
				lines = append(lines, SelectableRow(pfx+lA+" "+lB+sep+rA+" "+rB, true, focused, w, pal))
				continue
			}
			pfxSty := styleMuted(pal)
			if hasDiff {
				pfxSty = styleWarningBold(pal)
			}
			lines = append(lines, pfxSty.Render(pfx)+
				renderStyledKey("A:", r.kd.HasLeftA, r.kd.LeftA, r.kd.KindA, true, pal)+" "+
				renderStyledKey("B:", r.kd.HasLeftB, r.kd.LeftB, r.kd.KindB, true, pal)+
				styleBorder(pal).Render(sep)+
				renderStyledKey("A:", r.kd.HasRightA, r.kd.RightA, r.kd.KindA, false, pal)+" "+
				renderStyledKey("B:", r.kd.HasRightB, r.kd.RightB, r.kd.KindB, false, pal))
			continue
		}

		hasDiff := r.kind == nfc.DiffModified || r.kind == nfc.DiffOnlyLeft || r.kind == nfc.DiffOnlyRight
		pfx := FitLine(compareRowMarker(sel, hasDiff, v.ASCII)+r.label, 6)
		if sel {
			lines = append(lines, SelectableRow(pfx+r.left+sep+r.right, true, focused, w, pal))
			continue
		}
		pfxSty := styleMuted(pal)
		if hasDiff {
			pfxSty = styleWarningBold(pal)
		}
		lines = append(lines, pfxSty.Render(pfx)+
			renderKeyHex(r.hasL, r.left, r.kind, true, pal)+
			styleBorder(pal).Render(sep)+
			renderKeyHex(r.hasR, r.right, r.kind, false, pal))
	}
	return v.Marquee.SplitLinesPadded(lines, w, h)
}

func keyOrMask(has bool, key [6]byte) string {
	if !has {
		return "????????????"
	}
	return nfc.FormatHex(key[:], "")
}

func renderStyledKey(pfx string, has bool, key [6]byte, kind nfc.DiffKind, isLeft bool, pal theme.Palette) string {
	return styleSecondary(pal).Render(pfx) + renderKeyHex(has, keyOrMask(has, key), kind, isLeft, pal)
}

func renderKeyHex(has bool, hexStr string, kind nfc.DiffKind, isLeft bool, pal theme.Palette) string {
	if !has {
		if kind == nfc.DiffOnlyLeft || kind == nfc.DiffOnlyRight {
			return styleDanger(pal).Render(hexStr)
		}
		return styleMuted(pal).Render(hexStr)
	}
	switch kind {
	case nfc.DiffModified:
		if isLeft {
			return styleWarningBold(pal).Render(hexStr)
		}
		return styleDangerBold(pal).Render(hexStr)
	case nfc.DiffOnlyLeft:
		if isLeft {
			return styleSuccess(pal).Render(hexStr)
		}
		return styleDanger(pal).Render(hexStr)
	case nfc.DiffOnlyRight:
		if !isLeft {
			return styleSuccess(pal).Render(hexStr)
		}
		return styleDanger(pal).Render(hexStr)
	default:
		return styleText(pal).Render(hexStr)
	}
}

func (v NFCView) renderCompareMeta(w, h int, pal theme.Palette, focused bool, cmp nfc.DumpComparison) []string {
	title := "Cmp Meta"
	if v.CompareDiffOnly {
		title = "Diff Meta"
	}
	lines := []string{
		PaneHeaderMarquee(DrillTitle(title, v.ASCII), compareHeaderBadge(cmp, nfcCmpModeMeta, pal), w, pal, v.Marquee),
	}
	if h <= 1 {
		return v.Marquee.SplitLinesPadded(lines, w, h)
	}

	sep := " │ "
	if v.ASCII {
		sep = " | "
	}
	lblW := 7 // 2 marker + 4 label + 1 space
	colW := max(6, (w-lblW-len(sep))/2)

	if h >= 3 {
		sub := styleMuted(pal).Render(FitLine("Field", lblW)) +
			styleSecondary(pal).Render(FitLine(cmp.LeftName, colW)) +
			styleBorder(pal).Render(sep) +
			styleSecondary(pal).Render(FitLine(cmp.RightName, colW))
		lines = append(lines, sub)
	}

	rows := cmp.FilteredMeta(v.CompareDiffOnly)
	if len(rows) == 0 {
		lines = append(lines, styleSuccess(pal).Render(" Metadata identical"))
		lines = append(lines, styleMuted(pal).Render(" f: show all  m: switch view"))
		return v.Marquee.SplitLinesPadded(lines, w, h)
	}

	cur := clampIndex(v.CompareCursor, len(rows))
	visH := max(1, h-len(lines))
	start, end := ScrollWindow(len(rows), cur, visH)
	for i := start; i < end; i++ {
		r := rows[i]
		sel := i == cur
		pfx := FitLine(compareRowMarker(sel, !r.Same, v.ASCII)+r.Label, lblW)
		lv := FitLine(Truncate(r.Left, colW), colW)
		rv := FitLine(Truncate(r.Right, colW), colW)
		if sel {
			lines = append(lines, SelectableRow(pfx+lv+sep+rv, true, focused, w, pal))
			continue
		}
		if r.Same {
			lines = append(lines, styleSecondary(pal).Render(pfx)+styleText(pal).Render(lv)+styleBorder(pal).Render(sep)+styleText(pal).Render(rv))
		} else {
			lines = append(lines, styleWarningBold(pal).Render(pfx)+styleWarningBold(pal).Render(lv)+styleBorder(pal).Render(sep)+styleDangerBold(pal).Render(rv))
		}
	}
	return v.Marquee.SplitLinesPadded(lines, w, h)
}

func (v NFCView) renderCompareDetail(w, h int, pal theme.Palette, focused bool, cmp nfc.DumpComparison) []string {
	idx := clampIndex(v.CompareDetailUnit, len(cmp.Units))
	u := cmp.Units[idx]

	title := fmt.Sprintf("%s %s", cmp.UnitLabel, u.Label)
	if u.Sector >= 0 {
		title = fmt.Sprintf("Blk %s (S%02d)", u.Label, u.Sector)
	}
	lines := []string{
		PaneHeaderMarquee(DrillTitle(title, v.ASCII), unitDiffBadge(u, pal), w, pal, v.Marquee),
	}
	if h <= 1 {
		return v.Marquee.SplitLinesPadded(lines, w, h)
	}

	var rows []string
	if cmp.UnitSize == 16 && w < 38 {
		rows = append(rows,
			PaneRowStyled("A0", renderDetailHexSlice(u.Left, u.Right, u.ByteDiff, 0, 8, false, true, pal), 3, w, pal),
			PaneRowStyled("A8", renderDetailHexSlice(u.Left, u.Right, u.ByteDiff, 8, 8, false, true, pal), 3, w, pal),
			PaneRowStyled("B0", renderDetailHexSlice(u.Right, u.Left, u.ByteDiff, 0, 8, false, false, pal), 3, w, pal),
			PaneRowStyled("B8", renderDetailHexSlice(u.Right, u.Left, u.ByteDiff, 8, 8, false, false, pal), 3, w, pal),
			PaneRowStyled("X0", renderDetailXORSlice(u.Left, u.Right, 0, 8, false, pal), 3, w, pal),
			PaneRowStyled("X8", renderDetailXORSlice(u.Left, u.Right, 8, 8, false, pal), 3, w, pal),
		)
	} else {
		unitBytes := max(len(u.Left), len(u.Right))
		if unitBytes == 0 {
			unitBytes = cmp.UnitSize
		}
		spaced := unitBytes <= 4
		rows = append(rows,
			PaneRowStyled("A", renderDetailHexSlice(u.Left, u.Right, u.ByteDiff, 0, unitBytes, spaced, true, pal), 3, w, pal),
			PaneRowStyled("B", renderDetailHexSlice(u.Right, u.Left, u.ByteDiff, 0, unitBytes, spaced, false, pal), 3, w, pal),
			PaneRowStyled("XOR", renderDetailXORSlice(u.Left, u.Right, 0, unitBytes, spaced, pal), 3, w, pal),
		)
	}

	if cmp.UnitSize == 16 && w < 42 {
		rows = append(rows,
			PaneRow("TA", detailASCIIOrMissing(u.Left), 3, w, pal),
			PaneRow("TB", detailASCIIOrMissing(u.Right), 3, w, pal),
		)
	} else {
		rows = append(rows,
			PaneRow("Txt", detailASCIIOrMissing(u.Left)+" | "+detailASCIIOrMissing(u.Right), 3, w, pal),
		)
	}
	if u.IsTrailer {
		rows = append(rows, PaneRow("Tr", detailTrailerSummary(u.Left)+" vs "+detailTrailerSummary(u.Right), 3, w, pal))
	} else if vbL, okL := nfc.ParseValueBlock(u.Left); okL {
		valR := "non-val"
		if vbR, okR := nfc.ParseValueBlock(u.Right); okR {
			valR = fmt.Sprintf("%d", vbR.Value)
		}
		rows = append(rows, PaneRow("Val", fmt.Sprintf("%d vs %s", vbL.Value, valR), 3, w, pal))
	} else if vbR, okR := nfc.ParseValueBlock(u.Right); okR {
		rows = append(rows, PaneRow("Val", fmt.Sprintf("non-val vs %d", vbR.Value), 3, w, pal))
	}

	visH := h - 1
	scr := clampIndex(v.CompareCursor, max(1, len(rows)-visH+1))
	for i := scr; i < len(rows) && len(lines) < h; i++ {
		lines = append(lines, rows[i])
	}
	_ = focused
	return v.Marquee.SplitLinesPadded(lines, w, h)
}

func unitDiffBadge(u nfc.UnitDiff, pal theme.Palette) string {
	switch u.Kind {
	case nfc.DiffSame:
		return styleSuccessBold(pal).Render("SAME")
	case nfc.DiffModified:
		return styleDangerBold(pal).Render(fmt.Sprintf("%dB!", u.DiffBytes))
	case nfc.DiffOnlyLeft:
		return styleWarningBold(pal).Render("A ONLY")
	case nfc.DiffOnlyRight:
		return styleWarningBold(pal).Render("B ONLY")
	default:
		return styleMuted(pal).Render("EMPTY")
	}
}

func renderDetailHexSlice(data, other []byte, byteDiff []bool, off, count int, spaced, isLeft bool, pal theme.Palette) string {
	var sb strings.Builder
	txt := styleText(pal)
	mut := styleMuted(pal)
	diffSty := styleDangerBold(pal)
	if isLeft {
		diffSty = styleWarningBold(pal)
	}
	onlySty := styleSuccess(pal)

	for i := 0; i < count; i++ {
		if spaced && i > 0 {
			sb.WriteByte(' ')
		}
		idx := off + i
		if idx >= len(data) {
			if idx < len(other) {
				sb.WriteString(diffSty.Render("??"))
			} else {
				sb.WriteString(mut.Render("??"))
			}
			continue
		}
		hx := fmt.Sprintf("%02X", data[idx])
		switch {
		case idx >= len(other):
			sb.WriteString(onlySty.Render(hx))
		case idx < len(byteDiff) && byteDiff[idx]:
			sb.WriteString(diffSty.Render(hx))
		default:
			sb.WriteString(txt.Render(hx))
		}
	}
	return sb.String()
}

func renderDetailXORSlice(left, right []byte, off, count int, spaced bool, pal theme.Palette) string {
	var sb strings.Builder
	mut := styleMuted(pal)
	diffSty := styleDangerBold(pal)
	for i := 0; i < count; i++ {
		if spaced && i > 0 {
			sb.WriteByte(' ')
		}
		idx := off + i
		if idx >= len(left) && idx >= len(right) {
			sb.WriteString(mut.Render(".."))
			continue
		}
		if idx >= len(left) || idx >= len(right) {
			sb.WriteString(diffSty.Render("^^"))
			continue
		}
		x := left[idx] ^ right[idx]
		if x == 0 {
			sb.WriteString(mut.Render("00"))
		} else {
			sb.WriteString(diffSty.Render(fmt.Sprintf("%02X", x)))
		}
	}
	return sb.String()
}

func detailASCIIOrMissing(b []byte) string {
	if len(b) == 0 {
		return "(missing)"
	}
	return printableASCII(b)
}

func detailTrailerSummary(b []byte) string {
	if len(b) != 16 {
		return "??"
	}
	tr := nfc.ParseSectorTrailer(b)
	if !tr.Valid {
		return "invalid"
	}
	return strings.Fields(tr.Blocks[0].Summary)[0]
}

func (m AppModel) handleNFCCompareKey(k string) (tea.Model, tea.Cmd) {
	if m.NFC.CompareSetup || m.NFC.CompareResult == nil {
		sources := m.NFC.compareSources()
		if len(sources) == 0 {
			if k == "r" {
				m.NFC.ReloadSaved()
				return m, m.setStatus("Refreshed NFC files")
			}
			return m, nil
		}
		const setupRows = 3
		cur := clampIndex(m.NFC.CompareSetupCur, setupRows)
		switch {
		case m.isUp(k):
			m.NFC.CompareSetupCur = (cur - 1 + setupRows) % setupRows
		case m.isDown(k):
			m.NFC.CompareSetupCur = (cur + 1) % setupRows
		case m.isLeft(k):
			switch cur {
			case 0:
				m.NFC.CompareLeftIdx = (m.NFC.CompareLeftIdx - 1 + len(sources)) % len(sources)
			case 1:
				m.NFC.CompareRightIdx = (m.NFC.CompareRightIdx - 1 + len(sources)) % len(sources)
			}
		case m.isRight(k):
			switch cur {
			case 0:
				m.NFC.CompareLeftIdx = (m.NFC.CompareLeftIdx + 1) % len(sources)
			case 1:
				m.NFC.CompareRightIdx = (m.NFC.CompareRightIdx + 1) % len(sources)
			}
		case k == "r":
			m.NFC.ReloadSaved()
			return m, m.setStatus("Refreshed NFC files")
		case k == " ":
			if m.NFC.runCompare() {
				return m, m.setStatus("Compared " + m.NFC.CompareResult.LeftName + " vs " + m.NFC.CompareResult.RightName)
			}
		case k == "enter":
			switch cur {
			case 0:
				m.NFC.CompareLeftIdx = (m.NFC.CompareLeftIdx + 1) % len(sources)
			case 1:
				m.NFC.CompareRightIdx = (m.NFC.CompareRightIdx + 1) % len(sources)
			case 2:
				if m.NFC.runCompare() {
					return m, m.setStatus("Compared " + m.NFC.CompareResult.LeftName + " vs " + m.NFC.CompareResult.RightName)
				}
			}
		}
		return m, nil
	}

	cmp := *m.NFC.CompareResult
	if m.NFC.CompareDetail && len(cmp.Units) > 0 {
		switch {
		case m.isUp(k) && m.NFC.CompareCursor > 0:
			m.NFC.CompareCursor--
		case m.isDown(k):
			m.NFC.CompareCursor++
		case m.isLeft(k):
			m.NFC.CompareDetailUnit = (m.NFC.CompareDetailUnit - 1 + len(cmp.Units)) % len(cmp.Units)
			m.NFC.CompareCursor = 0
		case m.isRight(k):
			m.NFC.CompareDetailUnit = (m.NFC.CompareDetailUnit + 1) % len(cmp.Units)
			m.NFC.CompareCursor = 0
		}
		return m, nil
	}

	rowCount := m.compareActiveRowCount(cmp)
	switch {
	case m.isUp(k):
		if rowCount > 0 {
			m.NFC.CompareCursor = (m.NFC.CompareCursor - 1 + rowCount) % rowCount
		}
	case m.isDown(k):
		if rowCount > 0 {
			m.NFC.CompareCursor = (m.NFC.CompareCursor + 1) % rowCount
		}
	case m.isLeft(k):
		if m.NFC.CompareMode == nfcCmpModeData && cmp.UnitSize > 0 {
			_, mainW, _ := m.dimensions()
			lay := compareDataLayoutFor(mainW, cmp.UnitSize, m.NFC.ASCII)
			if lay.sliceBytes < cmp.UnitSize {
				steps := cmp.UnitSize / lay.sliceBytes
				curStep := clampCompareByteOffset(m.NFC.CompareByteOffset, cmp.UnitSize, lay.sliceBytes) / lay.sliceBytes
				curStep = (curStep - 1 + steps) % steps
				m.NFC.CompareByteOffset = curStep * lay.sliceBytes
			}
		}
	case m.isRight(k):
		if m.NFC.CompareMode == nfcCmpModeData && cmp.UnitSize > 0 {
			_, mainW, _ := m.dimensions()
			lay := compareDataLayoutFor(mainW, cmp.UnitSize, m.NFC.ASCII)
			if lay.sliceBytes < cmp.UnitSize {
				steps := cmp.UnitSize / lay.sliceBytes
				curStep := clampCompareByteOffset(m.NFC.CompareByteOffset, cmp.UnitSize, lay.sliceBytes) / lay.sliceBytes
				curStep = (curStep + 1) % steps
				m.NFC.CompareByteOffset = curStep * lay.sliceBytes
			}
		}
	case k == "m":
		modes := compareModesFor(cmp)
		nextIdx := 0
		for i, md := range modes {
			if md == m.NFC.CompareMode {
				nextIdx = (i + 1) % len(modes)
				break
			}
		}
		m.NFC.CompareMode = modes[nextIdx]
		m.NFC.CompareCursor = 0
	case k == "f":
		m.NFC.CompareDiffOnly = !m.NFC.CompareDiffOnly
		m.NFC.CompareCursor = 0
	case k == "u":
		prevMode, prevDiff, prevOff, prevCur := m.NFC.CompareMode, m.NFC.CompareDiffOnly, m.NFC.CompareByteOffset, m.NFC.CompareCursor
		m.NFC.CompareLeftIdx, m.NFC.CompareRightIdx = m.NFC.CompareRightIdx, m.NFC.CompareLeftIdx
		if m.NFC.runCompare() {
			m.NFC.CompareMode = prevMode
			m.NFC.CompareDiffOnly = prevDiff
			m.NFC.CompareByteOffset = prevOff
			m.NFC.CompareCursor = prevCur
		}
		return m, m.setStatus("Swapped A <-> B")
	case k == "r":
		prevMode, prevDiff, prevOff, prevCur := m.NFC.CompareMode, m.NFC.CompareDiffOnly, m.NFC.CompareByteOffset, m.NFC.CompareCursor
		m.NFC.ReloadSaved()
		if m.NFC.runCompare() {
			m.NFC.CompareMode = prevMode
			m.NFC.CompareDiffOnly = prevDiff
			m.NFC.CompareByteOffset = prevOff
			m.NFC.CompareCursor = prevCur
		}
		return m, m.setStatus("Refreshed comparison")
	case k == "enter":
		if m.NFC.CompareMode == nfcCmpModeData {
			units := cmp.FilteredUnits(m.NFC.CompareDiffOnly)
			if len(units) > 0 {
				sel := units[clampIndex(m.NFC.CompareCursor, len(units))]
				m.NFC.CompareDetail = true
				m.NFC.CompareDetailUnit = sel.Index
				m.NFC.CompareCursor = 0
			}
		}
	}
	return m, nil
}

func (m AppModel) compareActiveRowCount(cmp nfc.DumpComparison) int {
	_, mainW, _ := m.dimensions()
	switch m.NFC.CompareMode {
	case nfcCmpModeKeys:
		keys := cmp.FilteredKeys(m.NFC.CompareDiffOnly)
		if mainW >= 68 {
			return len(keys)
		}
		return len(keys) * 2
	case nfcCmpModeMeta:
		return len(cmp.FilteredMeta(m.NFC.CompareDiffOnly))
	default:
		return len(cmp.FilteredUnits(m.NFC.CompareDiffOnly))
	}
}

func (m AppModel) nfcCompareHints() []Hint {
	if m.NFC.CompareSetup || m.NFC.CompareResult == nil {
		return []Hint{{Key: "↑↓", Desc: "sel"}, {Key: "←→", Desc: "pick"}, {Key: "Space", Desc: "cmp"}, {Key: "Esc", Desc: "back"}}
	}
	if m.NFC.CompareDetail {
		return []Hint{{Key: "↑↓", Desc: "scr"}, {Key: "←→", Desc: "item"}, {Key: "Esc", Desc: "back"}}
	}
	cmp := *m.NFC.CompareResult
	if m.NFC.CompareMode == nfcCmpModeData && cmp.UnitSize > 0 {
		_, mainW, _ := m.dimensions()
		lay := compareDataLayoutFor(mainW, cmp.UnitSize, m.NFC.ASCII)
		if lay.sliceBytes < cmp.UnitSize {
			return []Hint{{Key: "←→", Desc: "off"}, {Key: "m", Desc: "mode"}, {Key: "f", Desc: "diff"}, {Key: "Ent", Desc: "det"}, {Key: "Esc", Desc: "back"}}
		}
		return []Hint{{Key: "↑↓", Desc: "sel"}, {Key: "m", Desc: "mode"}, {Key: "f", Desc: "diff"}, {Key: "Ent", Desc: "det"}, {Key: "Esc", Desc: "back"}}
	}
	return []Hint{{Key: "↑↓", Desc: "sel"}, {Key: "m", Desc: "mode"}, {Key: "f", Desc: "diff"}, {Key: "u", Desc: "swap"}, {Key: "Esc", Desc: "back"}}
}
