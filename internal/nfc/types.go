package nfc

import (
	"fmt"
	"strings"
	"time"
)

// CardFamily groups 13.56 MHz ISO14443-A tag families supported by WS1850S.
type CardFamily string

const (
	FamilyUnknown       CardFamily = "Unknown"
	FamilyMifareClassic CardFamily = "Mifare Classic"
	FamilyUltralight    CardFamily = "NTAG/Ultralight"
	FamilyDESFire       CardFamily = "DESFire"
	FamilyEMV           CardFamily = "EMV"
	FamilyISODep        CardFamily = "ISO14443-4A"
	FamilyISO14443A     CardFamily = "ISO14443-3A"
)

// SectorKeyPair holds discovered Key A and Key B for a MIFARE Classic sector.
type SectorKeyPair struct {
	KeyA    [6]byte
	HasKeyA bool
	KeyB    [6]byte
	HasKeyB bool
}

// DESFireInfo holds decoded NXP MIFARE DESFire metadata.
type DESFireInfo struct {
	HWVendor    byte
	HWType      byte
	HWSubType   byte
	HWMajor     byte
	HWMinor     byte
	HWStorage   byte
	HWProtocol  byte
	SWVendor    byte
	SWType      byte
	SWSubType   byte
	SWMajor     byte
	SWMinor     byte
	SWStorage   byte
	SWProtocol  byte
	UID         [7]byte
	BatchNo     [5]byte
	ProdWeek    byte
	ProdYear    byte
	StorageStr  string
	ModelStr    string
	AIDs        [][3]byte
}

// EMVInfo holds passive public EMV contactless card metadata.
type EMVInfo struct {
	AID         []byte
	AppLabel    string
	PAN         string
	Expiry      string // YY/MM or YYYY-MM
	Cardholder  string
	CountryCode string
	Currency    string
	Records     []string
}

// MaskedPAN returns the PAN masked except first 4 and last 4 digits.
func (e EMVInfo) MaskedPAN() string {
	digits := strings.ReplaceAll(e.PAN, " ", "")
	if len(digits) <= 8 {
		return digits
	}
	return digits[:4] + " " + strings.Repeat("*", len(digits)-8) + " " + digits[len(digits)-4:]
}

// NDEFRecord is a single decoded NDEF record.
type NDEFRecord struct {
	TNF     byte
	Type    string
	ID      string
	Summary string
	Payload []byte
}

// NDEFMessage holds decoded TLV + NDEF records from a tag.
type NDEFMessage struct {
	RawLen  int
	Records []NDEFRecord
}

// CardDump represents a full or partial NFC tag read or loaded .nfc/.json file.
type CardDump struct {
	Path       string
	ReadAt     time.Time
	Family     CardFamily
	DeviceType string // Flipper .nfc Device type string
	Subtype    string // e.g. "1K", "4K", "Mini", "NTAG215", "DESFire EV1 4K"

	UID  []byte
	ATQA [2]byte
	SAK  byte
	ATS  []byte

	MagicType string // "", "Gen1A", "Gen2/CUID"
	PRNGType  string // "", "Static", "Weak", "Hardened"

	// MIFARE Classic
	MifareSize string // "Mini", "1K", "2K", "4K"
	Blocks     [][]byte
	SectorKeys []SectorKeyPair

	// Ultralight / NTAG
	PagesTotal   int
	PagesRead    int
	Pages        [][]byte
	ULVersion    [8]byte
	HasULVersion bool
	Signature    [32]byte
	HasSignature bool
	Counters     [3]uint32
	Tearing      [3]byte
	HasCounters  bool
	Password     [4]byte
	HasPassword  bool
	Pack         [2]byte

	// ISO-DEP / DESFire / EMV
	DESFire *DESFireInfo
	EMV     *EMVInfo

	// Parsed NDEF
	NDEF *NDEFMessage
}

// UIDHex returns uppercase colonless or spaced hex UID.
func (c CardDump) UIDHex(sep string) string {
	return FormatHex(c.UID, sep)
}

// FormatHex formats bytes as uppercase hex joined by sep.
func FormatHex(b []byte, sep string) string {
	if len(b) == 0 {
		return ""
	}
	parts := make([]string, len(b))
	for i, v := range b {
		parts[i] = fmt.Sprintf("%02X", v)
	}
	return strings.Join(parts, sep)
}

// TagSelectResult is returned by ISO14443-3A anticollision/selection.
type TagSelectResult struct {
	UID      []byte
	ATQA     [2]byte
	SAK      byte
	MultiTag bool
}

// UID4 returns the 4-byte NUID used by MIFARE Classic Crypto1 authentication
// (the single-size UID or the last 4 bytes of a 7/10-byte UID).
func (t TagSelectResult) UID4() [4]byte {
	var u [4]byte
	if len(t.UID) >= 4 {
		copy(u[:], t.UID[len(t.UID)-4:])
	}
	return u
}

// TagLogEntry records a tag seen during continuous UID polling.
type TagLogEntry struct {
	Time    time.Time
	UID     []byte
	ATQA    [2]byte
	SAK     byte
	Type    string
	Count   int
}

// ReadProgress reports incremental progress during dict/dump/poll operations.
type ReadProgress struct {
	Stage         string
	Done          int
	Total         int
	KeysFoundA    int
	KeysFoundB    int
	BlocksRead    int
	TotalBlocks   int
	NumSectors    int
	CurrentSector int
	CurrentKey    string
	LastHit       string
	SectorA       []bool
	SectorB       []bool
	Elapsed       time.Duration
	Message       string
	Dump          *CardDump
}
