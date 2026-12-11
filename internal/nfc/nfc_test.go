package nfc

import (
	"context"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type mockBus struct {
	regs    [64]byte
	txFIFO  []byte
	rxQueue [][]byte
	rxBits  []byte
	onCmd   func(cmd byte, tx []byte) ([]byte, byte, byte) // returns rx, rxBits, errReg
	opened  bool
}

func newMockBus(ver byte) *mockBus {
	b := &mockBus{}
	b.regs[regVersion] = ver
	return b
}

func (m *mockBus) Open() error  { m.opened = true; return nil }
func (m *mockBus) Close() error { m.opened = false; return nil }

func (m *mockBus) ReadReg(reg byte) (byte, error) {
	if reg == regFIFOLevel {
		if len(m.rxQueue) > 0 {
			return byte(len(m.rxQueue[0])), nil
		}
		return 0, nil
	}
	if reg == regControl {
		if len(m.rxBits) > 0 {
			return m.rxBits[0] & 0x07, nil
		}
		return 0, nil
	}
	return m.regs[reg&0x3F], nil
}

func (m *mockBus) WriteReg(reg, val byte) error {
	r := reg & 0x3F
	if r == regFIFOLevel && val&0x80 != 0 {
		m.txFIFO = nil
		m.rxQueue = nil
		m.rxBits = nil
		return nil
	}
	m.regs[r] = val
	if r == regCommand {
		if val == cmdSoftReset {
			m.regs[regCommand] = 0x00
			m.regs[regStatus2] = 0x00
		} else if val == cmdMFAuthent && m.onCmd != nil {
			rx, bits, errReg := m.onCmd(val, append([]byte(nil), m.txFIFO...))
			m.regs[regError] = errReg
			m.regs[regComIrq] = 0x10 // IdleIRq
			if errReg == 0 && len(rx) > 0 && rx[0] == 1 {
				m.regs[regStatus2] |= 0x08
			} else {
				m.regs[regStatus2] &^= 0x08
			}
			_ = bits
		}
	}
	if r == regBitFraming && val&0x80 != 0 && m.regs[regCommand] == cmdTransceive && m.onCmd != nil {
		rx, bits, errReg := m.onCmd(cmdTransceive, append([]byte(nil), m.txFIFO...))
		m.regs[regError] = errReg
		if errReg == 0 && len(rx) == 0 {
			m.regs[regComIrq] = 0x01 // TimerIRq
		} else {
			m.regs[regComIrq] = 0x30 // RxIRq | IdleIRq
			m.rxQueue = append(m.rxQueue, rx)
			m.rxBits = append(m.rxBits, bits)
		}
	}
	return nil
}

func (m *mockBus) WriteFIFO(data []byte) error {
	m.txFIFO = append(m.txFIFO, data...)
	return nil
}

func (m *mockBus) ReadFIFO(n int) ([]byte, error) {
	if len(m.rxQueue) == 0 {
		return nil, nil
	}
	top := m.rxQueue[0]
	m.rxQueue = m.rxQueue[1:]
	if len(m.rxBits) > 0 {
		m.rxBits = m.rxBits[1:]
	}
	if n < len(top) {
		return top[:n], nil
	}
	return top, nil
}

func TestProbeWS1850S(t *testing.T) {
	b := newMockBus(0x15)
	info, err := Probe(b, 2)
	if err != nil {
		t.Fatalf("Probe failed: %v", err)
	}
	if info.Version != 0x15 || info.Name != "WS1850S (RFID2)" {
		t.Fatalf("unexpected ChipInfo: %+v", info)
	}
	if info.RxGain.DB != 43 {
		t.Fatalf("expected 43 dB default gain, got %+v", info.RxGain)
	}

	if _, err := Probe(newMockBus(0x00), 0); err == nil {
		t.Fatal("expected error for VersionReg=0x00")
	}

	// Verify transceiveFast rejects RF protocol errors and empty FIFOs.
	eb := newMockBus(0x15)
	eb.onCmd = func(cmd byte, tx []byte) ([]byte, byte, byte) {
		return []byte{0x04, 0x00}, 0, 0x08 // CollErr
	}
	p := NewPCD(eb)
	_ = p.Init()
	if err := p.FastReselect(BuildSelectFrames([]byte{0x12, 0x34, 0x56, 0x78})); !errors.Is(err, ErrProtocol) {
		t.Fatalf("expected ErrProtocol from FastReselect on CollErr, got %v", err)
	}
}

type resettableMockBus struct {
	*mockBus
	wedged bool
	resets int
}

func (r *resettableMockBus) ReadReg(reg byte) (byte, error) {
	if r.wedged {
		return 0, errors.New("remote I/O error")
	}
	return r.mockBus.ReadReg(reg)
}

func (r *resettableMockBus) WriteReg(reg, val byte) error {
	if r.wedged {
		return errors.New("input/output error")
	}
	return r.mockBus.WriteReg(reg, val)
}

func (r *resettableMockBus) ResetPower() error {
	r.resets++
	r.wedged = false
	return nil
}

func TestPowerResetRecovery(t *testing.T) {
	rb := &resettableMockBus{mockBus: newMockBus(0x15), wedged: true}
	info, err := Probe(rb, 2)
	if err != nil {
		t.Fatalf("Probe should recover after ResetPower: %v", err)
	}
	if info.Version != 0x15 || rb.resets != 1 {
		t.Fatalf("expected 1 reset and version 0x15, got resets=%d info=%+v", rb.resets, info)
	}

	rb.wedged = true
	rb.resets = 0
	p := NewPCD(rb)
	if err := p.Init(); err != nil {
		t.Fatalf("Init should recover after ResetPower: %v", err)
	}
	if rb.resets != 1 {
		t.Fatalf("expected 1 reset in Init, got %d", rb.resets)
	}
}

func TestCRCAAndBlock0(t *testing.T) {
	// ISO14443-A REQA / HLTA known CRC: HLTA [0x50, 0x00] -> CRC [0x57, 0xCD]
	crc := CRCA([]byte{0x50, 0x00})
	if crc != [2]byte{0x57, 0xCD} {
		t.Fatalf("HLTA CRC = %02X %02X, want 57 CD", crc[0], crc[1])
	}
	frame := AppendCRCA([]byte{0x50, 0x00})
	if !CheckCRCA(frame) {
		t.Fatal("CheckCRCA failed on valid frame")
	}

	uid := [4]byte{0xDE, 0xAD, 0xBE, 0xEF}
	blk0 := BuildClassicBlock0(uid, 0x08, [2]byte{0x04, 0x00})
	if blk0[4] != (0xDE ^ 0xAD ^ 0xBE ^ 0xEF) {
		t.Fatalf("unexpected BCC0: 0x%02X", blk0[4])
	}
}

func TestSelect7ByteUIDAndReadUltralight(t *testing.T) {
	uid7 := []byte{0x04, 0x11, 0x22, 0x33, 0x44, 0x55, 0x66}
	pages := make([][]byte, 135)
	for i := range pages {
		pages[i] = []byte{0x00, 0x00, 0x00, 0x00}
	}
	copy(pages[0], []byte{0x04, 0x11, 0x22, 0x04 ^ 0x11 ^ 0x22 ^ 0x88})
	copy(pages[3], []byte{0xE1, 0x10, 0x3E, 0x00})
	tlv := BuildNDEFURI("https://cardputer.dev/nfc")
	for i := 0; i < len(tlv); i++ {
		pg := 4 + i/4
		pages[pg][i%4] = tlv[i]
	}

	b := newMockBus(0x15)
	b.onCmd = func(cmd byte, tx []byte) ([]byte, byte, byte) {
		if len(tx) == 1 && (tx[0] == piccREQA || tx[0] == piccWUPA) {
			return []byte{0x44, 0x00}, 0, 0
		}
		if len(tx) == 2 && tx[0] == piccCL1 && tx[1] == 0x20 {
			bcc := piccCT ^ uid7[0] ^ uid7[1] ^ uid7[2]
			return []byte{piccCT, uid7[0], uid7[1], uid7[2], bcc}, 0, 0
		}
		if len(tx) >= 7 && tx[0] == piccCL1 && tx[1] == 0x70 {
			return AppendCRCA([]byte{0x04}), 0, 0 // cascade bit set
		}
		if len(tx) == 2 && tx[0] == piccCL2 && tx[1] == 0x20 {
			bcc := uid7[3] ^ uid7[4] ^ uid7[5] ^ uid7[6]
			return []byte{uid7[3], uid7[4], uid7[5], uid7[6], bcc}, 0, 0
		}
		if len(tx) >= 7 && tx[0] == piccCL2 && tx[1] == 0x70 {
			return AppendCRCA([]byte{0x00}), 0, 0 // SAK 0x00 -> Ultralight/NTAG
		}
		if len(tx) >= 3 && tx[0] == ulCmdGetVersion {
			return AppendCRCA([]byte{0x00, 0x04, 0x04, 0x02, 0x01, 0x00, 0x11, 0x03}), 0, 0 // NTAG215
		}
		if len(tx) >= 4 && tx[0] == ulCmdReadSig {
			return AppendCRCA(make([]byte, 32)), 0, 0
		}
		if len(tx) >= 4 && (tx[0] == ulCmdReadCnt || tx[0] == ulCmdCheckTearing) {
			return []byte{0x00}, 4, 0 // NACK
		}
		if len(tx) >= 4 && tx[0] == ulCmdRead {
			pg := int(tx[1])
			var chunk []byte
			for k := 0; k < 4; k++ {
				if pg+k < len(pages) {
					chunk = append(chunk, pages[pg+k]...)
				} else {
					chunk = append(chunk, 0, 0, 0, 0)
				}
			}
			return AppendCRCA(chunk), 0, 0
		}
		return nil, 0, 0
	}

	dump, err := ReadTag(context.Background(), b, 2, nil, nil, nil)
	if err != nil {
		t.Fatalf("ReadTag failed: %v", err)
	}
	if dump.Subtype != "NTAG215" || dump.PagesTotal != 135 || dump.PagesRead != 135 {
		t.Fatalf("unexpected NTAG215 dump metadata: subtype=%q total=%d read=%d", dump.Subtype, dump.PagesTotal, dump.PagesRead)
	}
	if FormatHex(dump.UID, "") != "04112233445566" {
		t.Fatalf("UID = %s", FormatHex(dump.UID, ""))
	}
	if dump.NDEF == nil || len(dump.NDEF.Records) != 1 || dump.NDEF.Records[0].Summary != "https://cardputer.dev/nfc" {
		t.Fatalf("NDEF mismatch: %+v", dump.NDEF)
	}
}

func TestMifareClassicDictAndFileRoundtrip(t *testing.T) {
	keyA := [6]byte{0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF}
	keyB := [6]byte{0xA0, 0xA1, 0xA2, 0xA3, 0xA4, 0xA5}
	uid4 := [4]byte{0x12, 0x34, 0x56, 0x78}
	trailer := DefaultTransportTrailer(keyA, keyB)

	b := newMockBus(0x15)
	b.onCmd = func(cmd byte, tx []byte) ([]byte, byte, byte) {
		if cmd == cmdMFAuthent {
			if len(tx) == 12 && tx[0] == mfAuthKeyA && string(tx[2:8]) == string(keyA[:]) {
				return []byte{1}, 0, 0
			}
			if len(tx) == 12 && tx[0] == mfAuthKeyB && string(tx[2:8]) == string(keyB[:]) {
				return []byte{1}, 0, 0
			}
			return []byte{0}, 0, 0
		}
		if len(tx) == 1 && (tx[0] == piccREQA || tx[0] == piccWUPA) {
			return []byte{0x04, 0x00}, 0, 0
		}
		if len(tx) == 2 && tx[0] == piccCL1 && tx[1] == 0x20 {
			return []byte{uid4[0], uid4[1], uid4[2], uid4[3], ComputeBCC(uid4)}, 0, 0
		}
		if len(tx) >= 7 && tx[0] == piccCL1 && tx[1] == 0x70 {
			return AppendCRCA([]byte{0x08}), 0, 0
		}
		if len(tx) >= 4 && tx[0] == mfRead {
			blk := int(tx[1])
			if IsSectorTrailer(blk) {
				tr := trailer
				// Real MIFARE Classic cards zero out KeyA on read.
				for i := 0; i < 6; i++ {
					tr[i] = 0x00
				}
				return AppendCRCA(tr[:]), 0, 0
			}
			data := make([]byte, 16)
			data[0] = byte(blk)
			return AppendCRCA(data), 0, 0
		}
		if len(tx) == 1 && tx[0] == 0x40 {
			return nil, 0, 0 // Not Gen1A
		}
		return nil, 0, 0
	}

	sel := TagSelectResult{UID: uid4[:], ATQA: [2]byte{0x04, 0x00}, SAK: 0x08}
	keys := [][6]byte{keyA, keyB}
	dump, err := ReadMifareClassic(context.Background(), b, 2, sel, keys, nil)
	if err != nil {
		t.Fatalf("ReadMifareClassic failed: %v", err)
	}
	if len(dump.Blocks) != 64 || len(dump.SectorKeys) != 16 {
		t.Fatalf("unexpected 1K blocks=%d sectors=%d", len(dump.Blocks), len(dump.SectorKeys))
	}
	if !dump.SectorKeys[0].HasKeyA || !dump.SectorKeys[0].HasKeyB {
		t.Fatalf("sector 0 keys missing: %+v", dump.SectorKeys[0])
	}

	// Flipper .nfc v4 roundtrip
	dir := t.TempDir()
	nfcPath := filepath.Join(dir, "test.nfc")
	if err := SaveNFCFile(nfcPath, dump); err != nil {
		t.Fatalf("SaveNFCFile: %v", err)
	}
	rawTxt, err := os.ReadFile(nfcPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(rawTxt), "Filetype: Flipper NFC device") || !strings.Contains(string(rawTxt), "Mifare Classic type: 1K") {
		t.Fatalf("unexpected .nfc header:\n%s", string(rawTxt))
	}
	loaded, err := LoadNFCFile(nfcPath)
	if err != nil {
		t.Fatalf("LoadNFCFile: %v", err)
	}
	if loaded.UIDHex("") != "12345678" || len(loaded.Blocks) != 64 || loaded.SectorKeys[15].KeyA != keyA {
		t.Fatalf("loaded .nfc mismatch: uid=%s blocks=%d", loaded.UIDHex(""), len(loaded.Blocks))
	}

	// Chameleon Ultra JSON roundtrip
	jsonPath := filepath.Join(dir, "test.json")
	if err := ExportChameleonJSON(jsonPath, dump); err != nil {
		t.Fatalf("ExportChameleonJSON: %v", err)
	}
	cjLoaded, err := LoadNFCFile(jsonPath)
	if err != nil {
		t.Fatalf("LoadChameleonJSON: %v", err)
	}
	if cjLoaded.UIDHex("") != "12345678" || len(cjLoaded.Blocks) != 64 {
		t.Fatalf("Chameleon JSON mismatch: %+v", cjLoaded)
	}

	// Seeded rescan preserves already-cracked sectors and fills remaining ones.
	partial := CardDump{
		UID:        uid4[:],
		MifareSize: "1K",
		Blocks:     make([][]byte, 64),
		SectorKeys: make([]SectorKeyPair, 16),
	}
	partial.SectorKeys[0] = SectorKeyPair{KeyA: keyA, HasKeyA: true, KeyB: keyB, HasKeyB: true}
	seeded, err := ReadMifareClassicSeeded(context.Background(), b, 2, sel, [][6]byte{keyA, keyB}, &partial, nil)
	if err != nil {
		t.Fatalf("ReadMifareClassicSeeded: %v", err)
	}
	if !seeded.SectorKeys[0].HasKeyA || !seeded.SectorKeys[15].HasKeyA {
		t.Fatalf("expected all sectors recovered in seeded scan")
	}
}

func TestAccessBitsValueBlockAndNDEF(t *testing.T) {
	tr := DefaultTransportTrailer([6]byte{0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF}, [6]byte{0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF})
	info := ParseSectorTrailer(tr[:])
	if !info.Valid || !info.IsKeyBReadable() {
		t.Fatalf("expected valid transport trailer with readable KeyB, got %+v", info)
	}

	var vb [16]byte
	val := uint32(1250)
	binary.LittleEndian.PutUint32(vb[0:4], val)
	binary.LittleEndian.PutUint32(vb[4:8], ^val)
	binary.LittleEndian.PutUint32(vb[8:12], val)
	vb[12], vb[13], vb[14], vb[15] = 0x05, ^byte(0x05), 0x05, ^byte(0x05)
	parsed, ok := ParseValueBlock(vb[:])
	if !ok || parsed.Value != 1250 || parsed.Addr != 0x05 {
		t.Fatalf("ParseValueBlock failed: ok=%v parsed=%+v", ok, parsed)
	}

	// NDEF Text + WiFi roundtrip
	txtTLV := BuildNDEFText("en", "Cardputer Zero")
	msg, ok := ParseType2NDEF(txtTLV)
	if !ok || len(msg.Records) != 1 || msg.Records[0].Summary != "[en] Cardputer Zero" {
		t.Fatalf("Text NDEF mismatch: ok=%v msg=%+v", ok, msg)
	}
	wifiTLV := BuildNDEFWiFi("LabAP", "hunter2")
	wmsg, ok := ParseType2NDEF(wifiTLV)
	if !ok || len(wmsg.Records) != 1 || wmsg.Records[0].Summary != "WiFi: LabAP / hunter2" {
		t.Fatalf("WiFi NDEF mismatch: ok=%v msg=%+v", ok, wmsg)
	}
}

func TestEMVTLVAndDictLoader(t *testing.T) {
	// BER-TLV with PAN (5A), Expiry (5F24), Cardholder (5F20) inside template 70
	rec := []byte{
		0x70, 0x1B,
		0x5A, 0x08, 0x41, 0x11, 0x11, 0x11, 0x11, 0x11, 0x11, 0x11,
		0x5F, 0x24, 0x03, 0x28, 0x12, 0x31,
		0x5F, 0x20, 0x08, 'C', 'A', 'R', 'D', 'H', 'O', 'L', 'D',
	}
	emv := ParseEMVResponse(rec)
	if emv.PAN != "4111111111111111" || emv.Expiry != "12/28" || emv.Cardholder != "CARDHOLD" {
		t.Fatalf("EMV parse mismatch: %+v", emv)
	}
	if emv.MaskedPAN() != "4111 ******** 1111" {
		t.Fatalf("MaskedPAN = %q", emv.MaskedPAN())
	}

	dictDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dictDir, "custom.dic"), []byte("# comment\nCAFEBABE1234\nFFFFFFFFFFFF\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	keys, stats := LoadClassicDictionary(dictDir)
	if stats.UserFiles != 1 || stats.UserKeys != 1 || stats.AllUserKeys != 2 || stats.TotalKeys != len(keys) {
		t.Fatalf("unexpected dict stats: %+v", stats)
	}
	// Custom user keys should be prioritized first in the merged dictionary.
	if FormatHex(keys[0][:], "") != "CAFEBABE1234" {
		t.Fatalf("expected user key CAFEBABE1234 first, got %s", FormatHex(keys[0][:], ""))
	}

	// Custom key list create/append/remove/export/delete lifecycle
	customPath, err := CreateKeyListFile(dictDir, "office")
	if err != nil {
		t.Fatalf("CreateKeyListFile: %v", err)
	}
	k1, _ := ParseKey6("123456123456")
	if added, err := AppendKeyToList(customPath, k1); err != nil || !added {
		t.Fatalf("AppendKeyToList: added=%v err=%v", added, err)
	}
	if added, err := AppendKeyToList(customPath, k1); err != nil || added {
		t.Fatalf("AppendKeyToList duplicate should return false, got added=%v err=%v", added, err)
	}
	lists, lstats := ListKeyLists(dictDir)
	if lstats.UserFiles != 2 || len(lists) < 5 {
		t.Fatalf("expected >=5 key lists with 2 user files, got %d (%+v)", len(lists), lstats)
	}
	if err := RemoveKeyFromList(customPath, 0); err != nil {
		t.Fatalf("RemoveKeyFromList: %v", err)
	}
	if got := LoadKeyFile(customPath); len(got) != 0 {
		t.Fatalf("expected 0 keys after remove, got %d", len(got))
	}
	if err := DeleteKeyList(customPath); err != nil {
		t.Fatalf("DeleteKeyList: %v", err)
	}
}

func TestLiveHardwareProbe(t *testing.T) {
	if os.Getenv("CZHAX_LIVE_NFC") != "1" {
		t.Skip("set CZHAX_LIVE_NFC=1 to run against live Cardputer Zero RFID2 hardware")
	}
	bus := NewLinuxBus()
	// Cold ReadTag test first (without pre-opening or probing).
	lists, _ := ListKeyLists("/home/pi/czhax/nfc/dictionaries")
	keys := lists[0].Keys
	for _, kl := range lists {
		if kl.Name == "miejska.dic" {
			keys = kl.Keys
			break
		}
	}
	tCold := time.Now()
	dumpCold, errCold := ReadTag(context.Background(), bus, 2, keys, EmbeddedNTAGPasswords(), nil, 0)
	kaCold, kbCold := 0, 0
	for _, sk := range dumpCold.SectorKeys {
		if sk.HasKeyA {
			kaCold++
		}
		if sk.HasKeyB {
			kbCold++
		}
	}
	t.Logf("COLD ReadTag (%d keys) took %v err=%v uid=%s A=%d/%d B=%d/%d", len(keys), time.Since(tCold).Round(time.Millisecond), errCold, dumpCold.UIDHex(""), kaCold, len(dumpCold.SectorKeys), kbCold, len(dumpCold.SectorKeys))

	info, err := Probe(bus, 2)
	if err != nil {
		t.Fatalf("live Probe failed: %v", err)
	}
	t.Logf("Probed chip: %+v", info)
	if err := bus.Open(); err != nil {
		t.Fatalf("live Open failed: %v", err)
	}
	defer bus.Close()
	p := NewPCD(bus)
	if err := p.Init(); err != nil {
		t.Fatalf("live Init failed: %v", err)
	}
	_, err = p.RequestA(true)
	t.Logf("live WUPA result: %v", err)
	_ = bus.Close()
	if err == nil {
		lists, _ := ListKeyLists("/home/pi/czhax/nfc/dictionaries")
		keys := lists[0].Keys
		for _, kl := range lists {
			if kl.Name == "miejska.dic" {
				keys = kl.Keys
				break
			}
		}
		t0 := time.Now()
		p2 := NewPCD(bus)
		_ = bus.Open()
		_ = p2.Init()
		sel, serr := p2.SelectTag(true)
		_ = bus.Close()
		if serr == nil {
			dump, rerr := ReadMifareClassic(context.Background(), bus, 2, sel, keys, nil)
			t.Logf("live ReadMifareClassic (%d keys) took %v err=%v uid=%s sub=%s blocks=%d", len(keys), time.Since(t0).Round(time.Millisecond), rerr, dump.UIDHex(""), dump.Subtype, len(dump.Blocks))
			ka, kb, rdBlks := 0, 0, 0
			for _, sk := range dump.SectorKeys {
				if sk.HasKeyA {
					ka++
				}
				if sk.HasKeyB {
					kb++
				}
			}
			for _, blk := range dump.Blocks {
				if len(blk) == 16 {
					rdBlks++
				}
			}
			t.Logf("live recovered keys: A=%d/%d B=%d/%d readBlocks=%d", ka, len(dump.SectorKeys), kb, len(dump.SectorKeys), rdBlks)
		}
		t1 := time.Now()
		dump2, rerr2 := ReadTag(context.Background(), bus, 2, keys, EmbeddedNTAGPasswords(), nil, 0)
		ka2, kb2 := 0, 0
		for _, sk := range dump2.SectorKeys {
			if sk.HasKeyA {
				ka2++
			}
			if sk.HasKeyB {
				kb2++
			}
		}
		t.Logf("live ReadTag (%d keys) took %v err=%v uid=%s A=%d/%d B=%d/%d", len(keys), time.Since(t1).Round(time.Millisecond), rerr2, dump2.UIDHex(""), ka2, len(dump2.SectorKeys), kb2, len(dump2.SectorKeys))
	}
}
