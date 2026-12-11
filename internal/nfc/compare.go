package nfc

import (
	"fmt"
	"strings"
)

// DiffKind classifies how a unit (block, page, or key) compares between two dumps.
type DiffKind int

const (
	DiffSame DiffKind = iota
	DiffModified
	DiffOnlyLeft
	DiffOnlyRight
	DiffBothUnknown
)

// MetaDiffRow compares a single metadata property between two NFC dumps.
type MetaDiffRow struct {
	Label string
	Left  string
	Right string
	Same  bool
}

// UnitDiff compares a single MIFARE Classic block or NTAG/Ultralight page.
type UnitDiff struct {
	Index     int
	Sector    int // >= 0 for MIFARE Classic, -1 otherwise
	Label     string
	IsTrailer bool
	Left      []byte
	Right     []byte
	Kind      DiffKind
	ByteDiff  []bool
	DiffBytes int
}

// KeyDiff compares Key A and Key B for a single MIFARE Classic sector.
type KeyDiff struct {
	Sector    int
	HasLeftA  bool
	HasRightA bool
	LeftA     [6]byte
	RightA    [6]byte
	KindA     DiffKind

	HasLeftB  bool
	HasRightB bool
	LeftB     [6]byte
	RightB    [6]byte
	KindB     DiffKind
}

// HasDiff reports whether either Key A or Key B differs for this sector.
func (k KeyDiff) HasDiff() bool {
	return isActualDiff(k.KindA) || isActualDiff(k.KindB)
}

func isActualDiff(kind DiffKind) bool {
	return kind == DiffModified || kind == DiffOnlyLeft || kind == DiffOnlyRight
}

// DumpComparison holds the full side-by-side comparison of two CardDumps.
type DumpComparison struct {
	LeftName       string
	RightName      string
	Left           CardDump
	Right          CardDump
	UnitLabel      string // "Block", "Page", or ""
	UnitSize       int    // 16 for Classic, 4 for Ultralight, 0 otherwise
	Meta           []MetaDiffRow
	Units          []UnitDiff
	Keys           []KeyDiff
	SameCount      int
	ModifiedCount  int
	OnlyLeftCount  int
	OnlyRightCount int
	UnknownCount   int
	MetaDiffCount  int
	KeyDiffCount   int
}

// DiffTotal returns the count of differing data units (modified + only-left + only-right).
func (c DumpComparison) DiffTotal() int {
	return c.ModifiedCount + c.OnlyLeftCount + c.OnlyRightCount
}

// FilteredUnits returns all units or only differing units when diffOnly is true.
func (c DumpComparison) FilteredUnits(diffOnly bool) []UnitDiff {
	if !diffOnly {
		return c.Units
	}
	out := make([]UnitDiff, 0, c.DiffTotal())
	for _, u := range c.Units {
		if isActualDiff(u.Kind) {
			out = append(out, u)
		}
	}
	return out
}

// FilteredKeys returns all sector keys or only differing sectors when diffOnly is true.
func (c DumpComparison) FilteredKeys(diffOnly bool) []KeyDiff {
	if !diffOnly {
		return c.Keys
	}
	out := make([]KeyDiff, 0, len(c.Keys))
	for _, k := range c.Keys {
		if k.HasDiff() {
			out = append(out, k)
		}
	}
	return out
}

// FilteredMeta returns all metadata rows or only differing rows when diffOnly is true.
func (c DumpComparison) FilteredMeta(diffOnly bool) []MetaDiffRow {
	if !diffOnly {
		return c.Meta
	}
	out := make([]MetaDiffRow, 0, c.MetaDiffCount)
	for _, m := range c.Meta {
		if !m.Same {
			out = append(out, m)
		}
	}
	return out
}

// CompareDumps computes a detailed metadata, key, and block/page diff between two dumps.
func CompareDumps(leftName string, left CardDump, rightName string, right CardDump) DumpComparison {
	cmp := DumpComparison{
		LeftName:  leftName,
		RightName: rightName,
		Left:      left,
		Right:     right,
	}

	cmp.Meta = buildMetaDiff(left, right)
	for _, m := range cmp.Meta {
		if !m.Same {
			cmp.MetaDiffCount++
		}
	}

	leftClassic := left.Family == FamilyMifareClassic || len(left.Blocks) > 0
	rightClassic := right.Family == FamilyMifareClassic || len(right.Blocks) > 0
	leftUL := left.Family == FamilyUltralight || len(left.Pages) > 0
	rightUL := right.Family == FamilyUltralight || len(right.Pages) > 0

	switch {
	case leftClassic && rightClassic:
		cmp.UnitLabel = "Block"
		cmp.UnitSize = 16
		n := max(len(left.Blocks), len(right.Blocks))
		cmp.Units = make([]UnitDiff, 0, n)
		for i := 0; i < n; i++ {
			var lb, rb []byte
			if i < len(left.Blocks) && len(left.Blocks[i]) > 0 {
				lb = left.Blocks[i]
			}
			if i < len(right.Blocks) && len(right.Blocks[i]) > 0 {
				rb = right.Blocks[i]
			}
			sec := BlockToSector(i)
			first, cnt := SectorBlocks(sec)
			u := compareByteUnit(i, sec, fmt.Sprintf("%02X", i), i == first+cnt-1, lb, rb)
			cmp.recordUnit(u)
		}
		cmp.Keys = compareSectorKeys(left.SectorKeys, right.SectorKeys)
		for _, k := range cmp.Keys {
			if isActualDiff(k.KindA) {
				cmp.KeyDiffCount++
			}
			if isActualDiff(k.KindB) {
				cmp.KeyDiffCount++
			}
		}

	case leftUL && rightUL:
		cmp.UnitLabel = "Page"
		cmp.UnitSize = 4
		n := max(len(left.Pages), len(right.Pages))
		cmp.Units = make([]UnitDiff, 0, n)
		for i := 0; i < n; i++ {
			var lp, rp []byte
			if i < len(left.Pages) && len(left.Pages[i]) > 0 {
				lp = left.Pages[i]
			}
			if i < len(right.Pages) && len(right.Pages[i]) > 0 {
				rp = right.Pages[i]
			}
			u := compareByteUnit(i, -1, fmt.Sprintf("%03d", i), false, lp, rp)
			cmp.recordUnit(u)
		}
	}

	return cmp
}

func (c *DumpComparison) recordUnit(u UnitDiff) {
	switch u.Kind {
	case DiffSame:
		c.SameCount++
	case DiffModified:
		c.ModifiedCount++
	case DiffOnlyLeft:
		c.OnlyLeftCount++
	case DiffOnlyRight:
		c.OnlyRightCount++
	case DiffBothUnknown:
		c.UnknownCount++
	}
	c.Units = append(c.Units, u)
}

func compareByteUnit(idx, sector int, label string, isTrailer bool, lb, rb []byte) UnitDiff {
	u := UnitDiff{
		Index:     idx,
		Sector:    sector,
		Label:     label,
		IsTrailer: isTrailer,
		Left:      lb,
		Right:     rb,
	}
	switch {
	case len(lb) == 0 && len(rb) == 0:
		u.Kind = DiffBothUnknown
		return u
	case len(lb) > 0 && len(rb) == 0:
		u.Kind = DiffOnlyLeft
		u.ByteDiff = make([]bool, len(lb))
		for i := range u.ByteDiff {
			u.ByteDiff[i] = true
		}
		u.DiffBytes = len(lb)
		return u
	case len(lb) == 0 && len(rb) > 0:
		u.Kind = DiffOnlyRight
		u.ByteDiff = make([]bool, len(rb))
		for i := range u.ByteDiff {
			u.ByteDiff[i] = true
		}
		u.DiffBytes = len(rb)
		return u
	}

	maxLen := max(len(lb), len(rb))
	u.ByteDiff = make([]bool, maxLen)
	for i := 0; i < maxLen; i++ {
		if i >= len(lb) || i >= len(rb) || lb[i] != rb[i] {
			u.ByteDiff[i] = true
			u.DiffBytes++
		}
	}
	if u.DiffBytes == 0 {
		u.Kind = DiffSame
	} else {
		u.Kind = DiffModified
	}
	return u
}

func compareSectorKeys(leftKeys, rightKeys []SectorKeyPair) []KeyDiff {
	n := max(len(leftKeys), len(rightKeys))
	out := make([]KeyDiff, 0, n)
	for s := 0; s < n; s++ {
		var lk, rk SectorKeyPair
		if s < len(leftKeys) {
			lk = leftKeys[s]
		}
		if s < len(rightKeys) {
			rk = rightKeys[s]
		}
		kd := KeyDiff{
			Sector:    s,
			HasLeftA:  lk.HasKeyA,
			HasRightA: rk.HasKeyA,
			LeftA:     lk.KeyA,
			RightA:    rk.KeyA,
			KindA:     classifyKeyPair(lk.HasKeyA, lk.KeyA, rk.HasKeyA, rk.KeyA),
			HasLeftB:  lk.HasKeyB,
			HasRightB: rk.HasKeyB,
			LeftB:     lk.KeyB,
			RightB:    rk.KeyB,
			KindB:     classifyKeyPair(lk.HasKeyB, lk.KeyB, rk.HasKeyB, rk.KeyB),
		}
		out = append(out, kd)
	}
	return out
}

func classifyKeyPair(hasL bool, keyL [6]byte, hasR bool, keyR [6]byte) DiffKind {
	switch {
	case !hasL && !hasR:
		return DiffBothUnknown
	case hasL && !hasR:
		return DiffOnlyLeft
	case !hasL && hasR:
		return DiffOnlyRight
	case keyL == keyR:
		return DiffSame
	default:
		return DiffModified
	}
}

func buildMetaDiff(left, right CardDump) []MetaDiffRow {
	rows := make([]MetaDiffRow, 0, 12)
	add := func(label, lv, rv string) {
		rows = append(rows, MetaDiffRow{
			Label: label,
			Left:  lv,
			Right: rv,
			Same:  lv == rv,
		})
	}
	addOpt := func(label, lv, rv string) {
		if lv == "" && rv == "" {
			return
		}
		if lv == "" {
			lv = "-"
		}
		if rv == "" {
			rv = "-"
		}
		add(label, lv, rv)
	}

	add("Type", dumpTypeSummary(left), dumpTypeSummary(right))
	add("UID", nonEmptyOrDash(left.UIDHex("")), nonEmptyOrDash(right.UIDHex("")))
	add("RF", fmt.Sprintf("%02X%02X/%02X", left.ATQA[0], left.ATQA[1], left.SAK),
		fmt.Sprintf("%02X%02X/%02X", right.ATQA[0], right.ATQA[1], right.SAK))

	addOpt("ATS", FormatHex(left.ATS, ""), FormatHex(right.ATS, ""))
	addOpt("Magic", left.MagicType, right.MagicType)
	addOpt("PRNG", left.PRNGType, right.PRNGType)

	if len(left.SectorKeys) > 0 || len(right.SectorKeys) > 0 {
		add("Keys", classicKeysSummary(left), classicKeysSummary(right))
	}
	if len(left.Blocks) > 0 || len(right.Blocks) > 0 {
		add("Blks", classicBlocksSummary(left), classicBlocksSummary(right))
	}
	if len(left.Pages) > 0 || len(right.Pages) > 0 {
		add("Pgs", fmt.Sprintf("%d/%d", left.PagesRead, left.PagesTotal),
			fmt.Sprintf("%d/%d", right.PagesRead, right.PagesTotal))
	}
	if left.HasPassword || right.HasPassword {
		lp, rp := "-", "-"
		if left.HasPassword {
			lp = FormatHex(left.Password[:], "")
		}
		if right.HasPassword {
			rp = FormatHex(right.Password[:], "")
		}
		add("PWD", lp, rp)
	}
	if left.HasCounters || right.HasCounters {
		lc, rc := "-", "-"
		if left.HasCounters {
			lc = fmt.Sprintf("%d/%d/%d", left.Counters[0], left.Counters[1], left.Counters[2])
		}
		if right.HasCounters {
			rc = fmt.Sprintf("%d/%d/%d", right.Counters[0], right.Counters[1], right.Counters[2])
		}
		add("Cnt", lc, rc)
	}
	addOpt("NDEF", ndefSummary(left.NDEF), ndefSummary(right.NDEF))
	addOpt("EMV", emvSummary(left.EMV), emvSummary(right.EMV))
	addOpt("DESF", desfireSummary(left.DESFire), desfireSummary(right.DESFire))

	return rows
}

func dumpTypeSummary(d CardDump) string {
	typ := strings.TrimSpace(d.DeviceType)
	if typ == "" {
		typ = string(d.Family)
	}
	if d.Subtype != "" && d.Subtype != typ {
		if typ == "" {
			return d.Subtype
		}
		return typ + " " + d.Subtype
	}
	return nonEmptyOrDash(typ)
}

func nonEmptyOrDash(s string) string {
	if strings.TrimSpace(s) == "" {
		return "-"
	}
	return s
}

func classicKeysSummary(d CardDump) string {
	if len(d.SectorKeys) == 0 {
		return "-"
	}
	ka, kb := 0, 0
	for _, sk := range d.SectorKeys {
		if sk.HasKeyA {
			ka++
		}
		if sk.HasKeyB {
			kb++
		}
	}
	return fmt.Sprintf("A%d/%d B%d/%d", ka, len(d.SectorKeys), kb, len(d.SectorKeys))
}

func classicBlocksSummary(d CardDump) string {
	if len(d.Blocks) == 0 {
		return "-"
	}
	read := 0
	for _, b := range d.Blocks {
		if len(b) == 16 {
			read++
		}
	}
	return fmt.Sprintf("%d/%d", read, len(d.Blocks))
}

func ndefSummary(m *NDEFMessage) string {
	if m == nil || len(m.Records) == 0 {
		return ""
	}
	if len(m.Records) == 1 {
		return m.Records[0].Summary
	}
	return fmt.Sprintf("(%d) %s", len(m.Records), m.Records[0].Summary)
}

func emvSummary(e *EMVInfo) string {
	if e == nil {
		return ""
	}
	parts := make([]string, 0, 2)
	if e.AppLabel != "" {
		parts = append(parts, e.AppLabel)
	}
	if e.PAN != "" {
		parts = append(parts, e.MaskedPAN())
	}
	return strings.Join(parts, " ")
}

func desfireSummary(d *DESFireInfo) string {
	if d == nil {
		return ""
	}
	return fmt.Sprintf("%s (%d AIDs)", nonEmptyOrDash(d.ModelStr), len(d.AIDs))
}
