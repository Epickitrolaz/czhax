package nfc

import (
	"encoding/binary"
	"fmt"
)

// AccessCondition holds decoded MIFARE Classic access bits (C1, C2, C3) for one block group.
type AccessCondition struct {
	C1, C2, C3 byte
	Summary    string
}

// SectorTrailerInfo holds parsed keys, access bits, and GPB of a MIFARE Classic trailer block.
type SectorTrailerInfo struct {
	KeyA        [6]byte
	KeyB        [6]byte
	AccessBytes [3]byte
	GPB         byte
	Valid       bool
	Blocks      [4]AccessCondition // [0..2]=data block groups, [3]=trailer
}

// ParseSectorTrailer decodes a 16-byte MIFARE Classic sector trailer block.
func ParseSectorTrailer(trailer []byte) SectorTrailerInfo {
	var info SectorTrailerInfo
	if len(trailer) < 16 {
		return info
	}
	copy(info.KeyA[:], trailer[0:6])
	copy(info.AccessBytes[:], trailer[6:9])
	info.GPB = trailer[9]
	copy(info.KeyB[:], trailer[10:16])

	b6, b7, b8 := trailer[6], trailer[7], trailer[8]
	// Verify inverted complement bits in MIFARE Classic access bytes.
	c1Inv := b6 & 0x0F
	c2Inv := (b6 >> 4) & 0x0F
	c3Inv := b7 & 0x0F
	c1 := (b7 >> 4) & 0x0F
	c2 := b8 & 0x0F
	c3 := (b8 >> 4) & 0x0F

	info.Valid = ((^c1)&0x0F == c1Inv) && ((^c2)&0x0F == c2Inv) && ((^c3)&0x0F == c3Inv)
	for i := 0; i < 4; i++ {
		ac := AccessCondition{
			C1: (c1 >> i) & 1,
			C2: (c2 >> i) & 1,
			C3: (c3 >> i) & 1,
		}
		if i < 3 {
			ac.Summary = dataAccessSummary(ac.C1, ac.C2, ac.C3)
		} else {
			ac.Summary = trailerAccessSummary(ac.C1, ac.C2, ac.C3)
		}
		info.Blocks[i] = ac
	}
	return info
}

// IsKeyBReadable returns true if trailer access bits allow reading Key B as data.
func (s SectorTrailerInfo) IsKeyBReadable() bool {
	if !s.Valid {
		return false
	}
	t := s.Blocks[3]
	code := (t.C1 << 2) | (t.C2 << 1) | t.C3
	// Per NXP MF1S50YYX Table 7: Key B is readable in states 000, 010, 001.
	return code == 0b000 || code == 0b010 || code == 0b001
}

func dataAccessSummary(c1, c2, c3 byte) string {
	switch (c1 << 2) | (c2 << 1) | c3 {
	case 0b000:
		return "R:AB W:AB I:AB D:AB (Transport)"
	case 0b010:
		return "R:AB W:-- I:-- D:-- (Read-only)"
	case 0b100:
		return "R:AB W:B  I:-- D:--"
	case 0b110:
		return "R:AB W:B  I:B  D:AB (Value)"
	case 0b001:
		return "R:AB W:-- I:-- D:AB (Value RO)"
	case 0b011:
		return "R:B  W:B  I:-- D:--"
	case 0b101:
		return "R:B  W:-- I:-- D:--"
	case 0b111:
		return "R:-- W:-- I:-- D:-- (Locked)"
	}
	return ""
}

func trailerAccessSummary(c1, c2, c3 byte) string {
	switch (c1 << 2) | (c2 << 1) | c3 {
	case 0b000:
		return "KA:W-A KB:R/W-A AC:R-A (KeyB readable)"
	case 0b010:
		return "KA:-- KB:R-A AC:R-A (KeyB readable)"
	case 0b100:
		return "KA:W-B KB:W-B AC:R-AB"
	case 0b110:
		return "KA:-- KB:-- AC:R-AB (Locked)"
	case 0b001:
		return "KA:W-A KB:R/W-A AC:R/W-A (Transport)"
	case 0b011:
		return "KA:W-B KB:W-B AC:R-AB W-B"
	case 0b101:
		return "KA:-- KB:-- AC:R-AB W-B"
	case 0b111:
		return "KA:-- KB:-- AC:R-AB (Locked)"
	}
	return ""
}

// ValueBlock holds a decoded MIFARE Classic 16-byte Value Block.
type ValueBlock struct {
	Value int32
	Addr  byte
}

// ParseValueBlock checks if a 16-byte block obeys MIFARE Classic Value Block format.
func ParseValueBlock(b []byte) (ValueBlock, bool) {
	if len(b) < 16 {
		return ValueBlock{}, false
	}
	v1 := int32(binary.LittleEndian.Uint32(b[0:4]))
	vInv := int32(binary.LittleEndian.Uint32(b[4:8]))
	v2 := int32(binary.LittleEndian.Uint32(b[8:12]))
	if v1 != v2 || v1 != ^vInv {
		return ValueBlock{}, false
	}
	a1, aInv, a2, aInv2 := b[12], b[13], b[14], b[15]
	if a1 != a2 || aInv != aInv2 || a1 != ^aInv {
		return ValueBlock{}, false
	}
	return ValueBlock{Value: v1, Addr: a1}, true
}

// ComputeBCC computes the ISO14443-A single-byte XOR checksum over 4 UID bytes.
func ComputeBCC(uid4 [4]byte) byte {
	return uid4[0] ^ uid4[1] ^ uid4[2] ^ uid4[3]
}

// BuildClassicBlock0 constructs a valid 16-byte Block 0 for a 4-byte UID magic card.
func BuildClassicBlock0(uid4 [4]byte, sak byte, atqa [2]byte) [16]byte {
	var blk [16]byte
	copy(blk[0:4], uid4[:])
	blk[4] = ComputeBCC(uid4)
	if sak == 0 {
		sak = 0x08
	}
	if atqa == [2]byte{0, 0} {
		atqa = [2]byte{0x04, 0x00}
	}
	blk[5] = sak
	blk[6] = atqa[0]
	blk[7] = atqa[1]
	// Standard NXP manufacturer bytes tail.
	copy(blk[8:16], []byte{0x62, 0x63, 0x64, 0x65, 0x66, 0x67, 0x68, 0x69})
	return blk
}

// FormatAccessBits builds the 3 access bytes (bytes 6..8) for standard transport or custom bits.
func DefaultTransportTrailer(keyA, keyB [6]byte) [16]byte {
	var blk [16]byte
	copy(blk[0:6], keyA[:])
	blk[6] = 0xFF
	blk[7] = 0x07
	blk[8] = 0x80
	blk[9] = 0x69
	copy(blk[10:16], keyB[:])
	return blk
}

// SectorBlocks returns (firstBlock, numBlocks) for MIFARE Classic sector s.
func SectorBlocks(sector int) (int, int) {
	if sector < 32 {
		return sector * 4, 4
	}
	return 128 + (sector-32)*16, 16
}

// SectorCount returns total sectors for a MIFARE Classic size ("Mini", "1K", "2K", "4K").
func SectorCount(size string) int {
	switch size {
	case "Mini":
		return 5
	case "2K":
		return 32
	case "4K":
		return 40
	default:
		return 16
	}
}

// TotalBlocks returns total 16-byte blocks for a MIFARE Classic size.
func TotalBlocks(size string) int {
	switch size {
	case "Mini":
		return 20
	case "2K":
		return 128
	case "4K":
		return 256
	default:
		return 64
	}
}

// BlockToSector maps a block number to its sector index.
func BlockToSector(block int) int {
	if block < 128 {
		return block / 4
	}
	return 32 + (block-128)/16
}

// IsSectorTrailer reports whether block is the last (trailer) block of its sector.
func IsSectorTrailer(block int) bool {
	if block < 128 {
		return block%4 == 3
	}
	return (block-128)%16 == 15
}

func fmtTrailerSummary(trailer []byte) string {
	info := ParseSectorTrailer(trailer)
	if !info.Valid {
		return "Invalid access bits"
	}
	return fmt.Sprintf("D0:%s | T:%s", info.Blocks[0].Summary, info.Blocks[3].Summary)
}
