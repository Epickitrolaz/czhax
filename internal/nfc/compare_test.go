package nfc

import "testing"

func TestCompareDumpsClassic(t *testing.T) {
	keyDefault := [6]byte{0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF}
	keyCustom := [6]byte{0xA0, 0xA1, 0xA2, 0xA3, 0xA4, 0xA5}

	makeClassic := func(uid byte) CardDump {
		d := CardDump{
			Family:     FamilyMifareClassic,
			DeviceType: "Mifare Classic",
			Subtype:    "1K",
			UID:        []byte{uid, 0x02, 0x03, 0x04},
			ATQA:       [2]byte{0x04, 0x00},
			SAK:        0x08,
			MifareSize: "1K",
			Blocks:     make([][]byte, 64),
			SectorKeys: make([]SectorKeyPair, 16),
		}
		for i := 0; i < 64; i++ {
			b := make([]byte, 16)
			b[0] = byte(i)
			d.Blocks[i] = b
		}
		for s := 0; s < 16; s++ {
			d.SectorKeys[s] = SectorKeyPair{HasKeyA: true, HasKeyB: true, KeyA: keyDefault, KeyB: keyDefault}
		}
		return d
	}

	left := makeClassic(0xDE)
	same := CompareDumps("a.nfc", left, "b.nfc", makeClassic(0xDE))
	if same.DiffTotal() != 0 || same.MetaDiffCount != 0 || same.KeyDiffCount != 0 {
		t.Fatalf("expected identical dumps to have 0 diffs, got data=%d meta=%d keys=%d",
			same.DiffTotal(), same.MetaDiffCount, same.KeyDiffCount)
	}
	if len(same.FilteredUnits(true)) != 0 || len(same.FilteredKeys(true)) != 0 {
		t.Fatal("expected filtered diffs to be empty for identical dumps")
	}

	right := makeClassic(0xCA)
	right.Blocks[4][3] = 0x99
	right.Blocks[4][15] = 0xAA
	right.Blocks[5] = nil // only on left
	left.Blocks[6] = nil  // only on right
	left.Blocks[7] = nil
	right.Blocks[7] = nil // both unknown
	right.SectorKeys[1].KeyB = keyCustom
	right.SectorKeys[2].HasKeyA = false

	cmp := CompareDumps("a.nfc", left, "b.nfc", right)
	if cmp.UnitLabel != "Block" || cmp.UnitSize != 16 {
		t.Fatalf("unexpected unit metadata: %q %d", cmp.UnitLabel, cmp.UnitSize)
	}
	if cmp.ModifiedCount != 1 || cmp.OnlyLeftCount != 1 || cmp.OnlyRightCount != 1 || cmp.UnknownCount != 1 {
		t.Fatalf("unexpected diff counts: mod=%d onlyL=%d onlyR=%d unk=%d",
			cmp.ModifiedCount, cmp.OnlyLeftCount, cmp.OnlyRightCount, cmp.UnknownCount)
	}
	if cmp.Units[4].Kind != DiffModified || cmp.Units[4].DiffBytes != 2 {
		t.Fatalf("expected block 4 DiffModified with 2 diff bytes, got %+v", cmp.Units[4])
	}
	if !cmp.Units[4].ByteDiff[3] || !cmp.Units[4].ByteDiff[15] || cmp.Units[4].ByteDiff[0] {
		t.Fatalf("unexpected byte diff mask on block 4: %+v", cmp.Units[4].ByteDiff)
	}
	if cmp.Units[5].Kind != DiffOnlyLeft || cmp.Units[6].Kind != DiffOnlyRight || cmp.Units[7].Kind != DiffBothUnknown {
		t.Fatalf("unexpected partial block kinds: b5=%v b6=%v b7=%v",
			cmp.Units[5].Kind, cmp.Units[6].Kind, cmp.Units[7].Kind)
	}
	if cmp.KeyDiffCount != 2 {
		t.Fatalf("expected 2 key diffs (S01 KeyB modified, S02 KeyA only-left), got %d", cmp.KeyDiffCount)
	}
	if len(cmp.FilteredUnits(true)) != 3 {
		t.Fatalf("expected 3 filtered data diffs, got %d", len(cmp.FilteredUnits(true)))
	}
	if len(cmp.FilteredKeys(true)) != 2 {
		t.Fatalf("expected 2 filtered key sectors, got %d", len(cmp.FilteredKeys(true)))
	}
	if cmp.MetaDiffCount == 0 || len(cmp.FilteredMeta(true)) != cmp.MetaDiffCount {
		t.Fatalf("expected metadata diffs for UID/Blocks/Keys, got %d", cmp.MetaDiffCount)
	}
}

func TestCompareDumpsUltralightAndMixed(t *testing.T) {
	ulA := CardDump{
		Family:     FamilyUltralight,
		DeviceType: "NTAG/Ultralight",
		Subtype:    "NTAG213",
		UID:        []byte{0x04, 0x01, 0x02, 0x03, 0x04, 0x05, 0x06},
		PagesTotal: 45,
		PagesRead:  5,
		Pages: [][]byte{
			{0x04, 0x01, 0x02, 0x03},
			{0x04, 0x05, 0x06, 0x00},
			{0x00, 0x00, 0x00, 0x00},
			{0xE1, 0x10, 0x12, 0x00},
			{0x03, 0x06, 0xD1, 0x01},
		},
	}
	ulB := CardDump{
		Family:     FamilyUltralight,
		DeviceType: "NTAG/Ultralight",
		Subtype:    "NTAG215",
		UID:        []byte{0x04, 0x01, 0x02, 0x03, 0x04, 0x05, 0x06},
		PagesTotal: 135,
		PagesRead:  6,
		Pages: [][]byte{
			{0x04, 0x01, 0x02, 0x03},
			{0x04, 0x05, 0x06, 0x00},
			{0x00, 0x00, 0x00, 0x00},
			{0xE1, 0x10, 0x3E, 0x00},
			{0x03, 0x06, 0xD1, 0x01},
			{0xAA, 0xBB, 0xCC, 0xDD},
		},
	}

	cmp := CompareDumps("ntag213.nfc", ulA, "ntag215.nfc", ulB)
	if cmp.UnitLabel != "Page" || cmp.UnitSize != 4 {
		t.Fatalf("expected Page/4, got %q/%d", cmp.UnitLabel, cmp.UnitSize)
	}
	if cmp.DiffTotal() != 2 || cmp.ModifiedCount != 1 || cmp.OnlyRightCount != 1 {
		t.Fatalf("unexpected page diff counts: mod=%d onlyR=%d total=%d",
			cmp.ModifiedCount, cmp.OnlyRightCount, cmp.DiffTotal())
	}

	classic := CardDump{
		Family:     FamilyMifareClassic,
		DeviceType: "Mifare Classic",
		Subtype:    "1K",
		UID:        []byte{0xDE, 0xAD, 0xBE, 0xEF},
	}
	mixed := CompareDumps("ntag.nfc", ulA, "classic.nfc", classic)
	if len(mixed.Units) != 0 || mixed.UnitSize != 0 {
		t.Fatalf("expected no block/page unit diff for mixed families, got %d units", len(mixed.Units))
	}
	if mixed.MetaDiffCount < 2 {
		t.Fatalf("expected metadata diffs for mixed families, got %d", mixed.MetaDiffCount)
	}
}
