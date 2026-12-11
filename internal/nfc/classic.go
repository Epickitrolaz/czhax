package nfc

import (
	"context"
	"errors"
	"fmt"
	"time"
)

const (
	mfAuthKeyA byte = 0x60
	mfAuthKeyB byte = 0x61
	mfRead     byte = 0x30
	mfWrite    byte = 0xA0
	mfAck      byte = 0x0A
)

// ReadBlock reads a single 16-byte MIFARE Classic block after authentication.
func (p *PCD) ReadBlock(block byte) ([16]byte, error) {
	var out [16]byte
	rx, rxBits, err := p.TransceiveWithCRC([]byte{mfRead, block}, 25*time.Millisecond)
	if err != nil {
		return out, err
	}
	if len(rx) == 1 && rxBits == 4 && (rx[0]&0x0F) != mfAck {
		return out, ErrNACK
	}
	if len(rx) < 16 {
		return out, fmt.Errorf("short block read (%d bytes)", len(rx))
	}
	copy(out[:], rx[:16])
	return out, nil
}

// WriteBlock writes a single 16-byte MIFARE Classic block after authentication (or Gen1A unlock).
func (p *PCD) WriteBlock(block byte, data [16]byte) error {
	rx, rxBits, err := p.TransceiveWithCRC([]byte{mfWrite, block}, 25*time.Millisecond)
	if err != nil {
		return err
	}
	if len(rx) != 1 || rxBits != 4 || (rx[0]&0x0F) != mfAck {
		return ErrNACK
	}
	rx, rxBits, err = p.TransceiveWithCRC(data[:], 35*time.Millisecond)
	if err != nil {
		return err
	}
	if len(rx) != 1 || rxBits != 4 || (rx[0]&0x0F) != mfAck {
		return ErrNACK
	}
	return nil
}

// MagicGen1AUnlock performs the Chinese Magic Card Gen1A backdoor unlock (0x40 / 0x43).
func (p *PCD) MagicGen1AUnlock() error {
	_ = p.HaltA()
	_ = p.StopCrypto1()

	rx, rxBits, err := p.Transceive([]byte{0x40}, 7, 20*time.Millisecond)
	if err != nil || len(rx) != 1 || rxBits != 4 || (rx[0]&0x0F) != mfAck {
		return errors.New("not a Gen1A magic card")
	}
	rx, rxBits, err = p.Transceive([]byte{0x43}, 0, 20*time.Millisecond)
	if err != nil || len(rx) != 1 || rxBits != 4 || (rx[0]&0x0F) != mfAck {
		return errors.New("Gen1A 0x43 unlock failed")
	}
	return nil
}

// ProbePRNG samples raw AUTH_A nonces (nT) with Crypto1 disabled to detect static/weak PRNGs.
func (p *PCD) ProbePRNG(sel TagSelectResult) string {
	_ = p.StopCrypto1()
	nonces := make([]uint32, 0, 5)
	for i := 0; i < 5; i++ {
		if _, err := p.SelectTag(true); err != nil {
			break
		}
		_ = p.StopCrypto1()
		rx, _, err := p.TransceiveWithCRC([]byte{mfAuthKeyA, 0x00}, 20*time.Millisecond)
		if err != nil || len(rx) < 4 {
			continue
		}
		nt := uint32(rx[0])<<24 | uint32(rx[1])<<16 | uint32(rx[2])<<8 | uint32(rx[3])
		nonces = append(nonces, nt)
	}
	if len(nonces) < 2 {
		return ""
	}
	same := 0
	for i := 1; i < len(nonces); i++ {
		if nonces[i] == nonces[0] {
			same++
		}
	}
	if same == len(nonces)-1 {
		return "Static"
	}
	if same > 0 {
		return "Weak"
	}
	return "Hardened"
}

// ReadMifareClassic performs a full MIFARE Classic dictionary attack and block dump.
func ReadMifareClassic(ctx context.Context, bus Bus, rxGainIdx int, sel TagSelectResult, keys [][6]byte, progressCb func(ReadProgress)) (CardDump, error) {
	return ReadMifareClassicSeeded(ctx, bus, rxGainIdx, sel, keys, nil, progressCb)
}

// ReadMifareClassicSeeded runs a dictionary attack and block dump, optionally
// preserving already-cracked keys and blocks from seed when UID matches.
func ReadMifareClassicSeeded(ctx context.Context, bus Bus, rxGainIdx int, sel TagSelectResult, keys [][6]byte, seed *CardDump, progressCb func(ReadProgress)) (CardDump, error) {
	if err := bus.Open(); err != nil {
		return CardDump{}, err
	}
	defer bus.Close()

	p := NewPCD(bus)
	p.rxGain = RxGainPresets[clampGain(rxGainIdx)]
	if err := p.Init(); err != nil {
		return CardDump{}, err
	}
	return readMifareClassicOpen(ctx, p, sel, keys, seed, progressCb)
}

func readMifareClassicOpen(ctx context.Context, p *PCD, sel TagSelectResult, keys [][6]byte, seed *CardDump, progressCb func(ReadProgress)) (CardDump, error) {

	_, devType, subtype, size := IdentifyFromATQASAK(sel.ATQA, sel.SAK)
	if size == "" {
		size = "1K"
	}
	numSectors := SectorCount(size)
	totalBlocks := TotalBlocks(size)

	dump := CardDump{
		ReadAt:     time.Now(),
		Family:     FamilyMifareClassic,
		DeviceType: devType,
		Subtype:    subtype,
		UID:        append([]byte(nil), sel.UID...),
		ATQA:       sel.ATQA,
		SAK:        sel.SAK,
		MifareSize: size,
		Blocks:     make([][]byte, totalBlocks),
		SectorKeys: make([]SectorKeyPair, numSectors),
	}
	if seed != nil && FormatHex(seed.UID, "") == FormatHex(sel.UID, "") && len(seed.SectorKeys) == numSectors {
		copy(dump.SectorKeys, seed.SectorKeys)
		for i := 0; i < totalBlocks && i < len(seed.Blocks); i++ {
			if len(seed.Blocks[i]) == 16 {
				dump.Blocks[i] = append([]byte(nil), seed.Blocks[i]...)
			}
		}
		if seed.MagicType != "" {
			dump.MagicType = seed.MagicType
		}
		if seed.PRNGType != "" {
			dump.PRNGType = seed.PRNGType
		}
	}

	uid4 := sel.UID4()
	selFrames := BuildSelectFrames(sel.UID)
	needReselect := true
	consecutiveMisses := 0
	reselect := func() error {
		if len(selFrames) > 0 {
			if err := p.FastReselect(selFrames); err == nil {
				needReselect = false
				consecutiveMisses = 0
				return nil
			}
		}
		_ = p.StopCrypto1()
		_, err := p.SelectTag(true)
		if err == nil {
			needReselect = false
			consecutiveMisses = 0
		} else {
			consecutiveMisses++
		}
		return err
	}

	// Quick Gen1A check: if unlocked, read all sectors directly without dict.
	if p.MagicGen1AUnlock() == nil {
		dump.MagicType = "Gen1A"
		readCount := 0
		secA := make([]bool, numSectors)
		secB := make([]bool, numSectors)
		for b := 0; b < totalBlocks; b++ {
			if ctx.Err() != nil {
				return dump, ctx.Err()
			}
			if blk, err := p.ReadBlock(byte(b)); err == nil {
				dump.Blocks[b] = append([]byte(nil), blk[:]...)
				readCount++
				if IsSectorTrailer(b) {
					s := BlockToSector(b)
					copy(dump.SectorKeys[s].KeyA[:], blk[0:6])
					dump.SectorKeys[s].HasKeyA = true
					copy(dump.SectorKeys[s].KeyB[:], blk[10:16])
					dump.SectorKeys[s].HasKeyB = true
					secA[s], secB[s] = true, true
				}
			}
		}
		if progressCb != nil {
			progressCb(ReadProgress{
				Stage:       "Gen1A",
				Done:        numSectors,
				Total:       numSectors,
				KeysFoundA:  numSectors,
				KeysFoundB:  numSectors,
				BlocksRead:  readCount,
				TotalBlocks: totalBlocks,
				NumSectors:  numSectors,
				SectorA:     secA,
				SectorB:     secB,
				LastHit:     "Gen1A Backdoor Unlocked",
				Message:     "Gen1A magic card dumped",
			})
		}
		return dump, nil
	}

	started := time.Now()
	lastEmit := time.Time{}
	lastHit := ""

	emitProgress := func(ki int, curSec int, curKey [6]byte, stage string, force bool) {
		if progressCb == nil {
			return
		}
		if !force && !lastEmit.IsZero() && time.Since(lastEmit) < 120*time.Millisecond {
			return
		}
		lastEmit = time.Now()
		secA := make([]bool, numSectors)
		secB := make([]bool, numSectors)
		ka, kb, br := 0, 0, 0
		for s, sk := range dump.SectorKeys {
			if sk.HasKeyA {
				secA[s] = true
				ka++
			}
			if sk.HasKeyB {
				secB[s] = true
				kb++
			}
		}
		for _, d := range dump.Blocks {
			if d != nil {
				br++
			}
		}
		kHex := FormatHex(curKey[:], "")
		progressCb(ReadProgress{
			Stage:         stage,
			Done:          ki,
			Total:         len(keys),
			KeysFoundA:    ka,
			KeysFoundB:    kb,
			BlocksRead:    br,
			TotalBlocks:   totalBlocks,
			NumSectors:    numSectors,
			CurrentSector: curSec,
			CurrentKey:    kHex,
			LastHit:       lastHit,
			SectorA:       secA,
			SectorB:       secB,
			Elapsed:       time.Since(started),
			Message:       fmt.Sprintf("Key %d/%d (%s)", ki, len(keys), kHex),
		})
	}

	needReselect = true
	_ = reselect()

	// Helper to authenticate sector s with key/type and read any unread blocks in s.
	readSectorWith := func(s int, keyType byte, key [6]byte) bool {
		first, count := SectorBlocks(s)
		wasFresh := false
		if needReselect {
			if err := reselect(); err != nil {
				return false
			}
			wasFresh = true
		}
		if err := p.MFAuthent(keyType, byte(first), key, uid4); err != nil {
			needReselect = true
			// If previous auth left Crypto1 active and card rejected nested auth, retry once from clean WUPA+SELECT.
			if !wasFresh && reselect() == nil {
				if err2 := p.MFAuthent(keyType, byte(first), key, uid4); err2 == nil {
					goto authed
				}
				needReselect = true
			}
			return false
		}
	authed:
		needReselect = false
		if keyType == mfAuthKeyA {
			dump.SectorKeys[s].KeyA = key
			dump.SectorKeys[s].HasKeyA = true
			lastHit = fmt.Sprintf("S%02d A:%s", s, FormatHex(key[:], ""))
		} else {
			dump.SectorKeys[s].KeyB = key
			dump.SectorKeys[s].HasKeyB = true
			lastHit = fmt.Sprintf("S%02d B:%s", s, FormatHex(key[:], ""))
		}
		for i := 0; i < count; i++ {
			b := first + i
			if dump.Blocks[b] != nil && !IsSectorTrailer(b) {
				continue
			}
			blk, err := p.ReadBlock(byte(b))
			if err == nil {
				if IsSectorTrailer(b) {
					if dump.SectorKeys[s].HasKeyA {
						copy(blk[0:6], dump.SectorKeys[s].KeyA[:])
					}
					tr := ParseSectorTrailer(blk[:])
					if tr.IsKeyBReadable() && !dump.SectorKeys[s].HasKeyB {
						copy(dump.SectorKeys[s].KeyB[:], blk[10:16])
						dump.SectorKeys[s].HasKeyB = true
					} else if dump.SectorKeys[s].HasKeyB {
						copy(blk[10:16], dump.SectorKeys[s].KeyB[:])
					}
				}
				dump.Blocks[b] = append([]byte(nil), blk[:]...)
			}
		}
		return true
	}

	// Track keys already verified on at least one sector so new keys cascade immediately.
	testedCascade := make(map[[6]byte]struct{})
	cascadeKey := func(ki int, key [6]byte) {
		if _, done := testedCascade[key]; done {
			return
		}
		testedCascade[key] = struct{}{}
		for s := 0; s < numSectors; s++ {
			if ctx.Err() != nil {
				return
			}
			if !dump.SectorKeys[s].HasKeyA {
				if readSectorWith(s, mfAuthKeyA, key) {
					emitProgress(ki+1, s, key, "Dict", true)
				}
			}
			if !dump.SectorKeys[s].HasKeyB {
				if readSectorWith(s, mfAuthKeyB, key) {
					emitProgress(ki+1, s, key, "Dict", true)
				}
			}
		}
	}

	for ki, key := range keys {
		if ctx.Err() != nil {
			return dump, ctx.Err()
		}
		allDone := true
		for s := 0; s < numSectors; s++ {
			if !dump.SectorKeys[s].HasKeyA || !dump.SectorKeys[s].HasKeyB {
				allDone = false
				break
			}
		}
		if allDone {
			break
		}

		cascaded := false
		for s := 0; s < numSectors; s++ {
			if ctx.Err() != nil {
				return dump, ctx.Err()
			}
			if consecutiveMisses >= 3 {
				for _, sk := range dump.SectorKeys {
					if sk.HasKeyA || sk.HasKeyB {
						return dump, nil
					}
				}
				return dump, ErrNoTag
			}
			if !dump.SectorKeys[s].HasKeyA {
				emitProgress(ki+1, s, key, "Dict", false)
				if readSectorWith(s, mfAuthKeyA, key) {
					emitProgress(ki+1, s, key, "Dict", true)
					cascadeKey(ki, key)
					cascaded = true
					break
				}
			}
			if !dump.SectorKeys[s].HasKeyB {
				emitProgress(ki+1, s, key, "Dict", false)
				if readSectorWith(s, mfAuthKeyB, key) {
					emitProgress(ki+1, s, key, "Dict", true)
					cascadeKey(ki, key)
					cascaded = true
					break
				}
			}
		}
		if !cascaded {
			emitProgress(ki+1, 0, key, "Dict", ki == len(keys)-1)
		}
	}

	if len(keys) > 0 {
		emitProgress(len(keys), numSectors-1, keys[len(keys)-1], "Complete", true)
	}
	return dump, nil
}

// WriteMifareClassicDump writes a saved MIFARE Classic dump onto a target card.
// If writeBlock0 is true, attempts Gen1A unlock first, falling back to CUID Block 0 write.
func WriteMifareClassicDump(ctx context.Context, bus Bus, rxGainIdx int, dump CardDump, writeBlock0 bool, keys [][6]byte, progressCb func(ReadProgress)) (int, int, error) {
	if err := bus.Open(); err != nil {
		return 0, 0, err
	}
	defer bus.Close()

	p := NewPCD(bus)
	p.rxGain = RxGainPresets[clampGain(rxGainIdx)]
	if err := p.Init(); err != nil {
		return 0, 0, err
	}

	// Gen1A path: write all blocks directly without authentication.
	if writeBlock0 && p.MagicGen1AUnlock() == nil {
		written, failed := 0, 0
		for b, blk := range dump.Blocks {
			if ctx.Err() != nil {
				return written, failed, ctx.Err()
			}
			if len(blk) != 16 {
				continue
			}
			var data [16]byte
			copy(data[:], blk)
			if err := p.WriteBlock(byte(b), data); err != nil {
				failed++
			} else {
				written++
			}
			if progressCb != nil {
				progressCb(ReadProgress{Stage: "Write Gen1A", Done: b + 1, Total: len(dump.Blocks), BlocksRead: written})
			}
		}
		return written, failed, nil
	}

	sel, err := p.SelectTag(true)
	if err != nil {
		return 0, 0, err
	}
	uid4 := sel.UID4()
	numSectors := SectorCount(dump.MifareSize)
	defaultKey := [6]byte{0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF}

	// Build candidate key list: default FFFFFFFFFFFF + all provided keys.
	candidates := make([][6]byte, 0, 1+len(keys))
	candidates = append(candidates, defaultKey)
	candidates = append(candidates, keys...)

	written, failed := 0, 0
	for s := 0; s < numSectors; s++ {
		if ctx.Err() != nil {
			return written, failed, ctx.Err()
		}
		first, count := SectorBlocks(s)
		// Authenticate sector s on target card.
		authed := false
		tryKeys := make([][6]byte, 0, 4+len(candidates))
		if s < len(dump.SectorKeys) {
			if dump.SectorKeys[s].HasKeyB {
				tryKeys = append(tryKeys, dump.SectorKeys[s].KeyB)
			}
			if dump.SectorKeys[s].HasKeyA {
				tryKeys = append(tryKeys, dump.SectorKeys[s].KeyA)
			}
		}
		tryKeys = append(tryKeys, candidates...)

		for _, kt := range []byte{mfAuthKeyA, mfAuthKeyB} {
			if authed {
				break
			}
			for _, k := range tryKeys {
				_ = p.StopCrypto1()
				if _, err := p.SelectTag(true); err != nil {
					continue
				}
				if p.MFAuthent(kt, byte(first), k, uid4) == nil {
					authed = true
					break
				}
			}
		}
		if !authed {
			failed += count
			continue
		}

		for i := 0; i < count; i++ {
			b := first + i
			if b == 0 && !writeBlock0 {
				continue
			}
			if b >= len(dump.Blocks) || len(dump.Blocks[b]) != 16 {
				continue
			}
			var data [16]byte
			copy(data[:], dump.Blocks[b])
			if err := p.WriteBlock(byte(b), data); err != nil {
				failed++
			} else {
				written++
			}
		}
		if progressCb != nil {
			progressCb(ReadProgress{Stage: "Write", Done: s + 1, Total: numSectors, BlocksRead: written})
		}
	}
	return written, failed, nil
}

// WipeMifareClassic resets all sectors on a Classic card to zeros + transport trailers.
func WipeMifareClassic(ctx context.Context, bus Bus, rxGainIdx int, keys [][6]byte) (int, int, error) {
	if err := bus.Open(); err != nil {
		return 0, 0, err
	}
	defer bus.Close()

	p := NewPCD(bus)
	p.rxGain = RxGainPresets[clampGain(rxGainIdx)]
	if err := p.Init(); err != nil {
		return 0, 0, err
	}

	sel, err := p.SelectTag(true)
	if err != nil {
		return 0, 0, err
	}
	_, _, _, size := IdentifyFromATQASAK(sel.ATQA, sel.SAK)
	if size == "" {
		size = "1K"
	}
	numSectors := SectorCount(size)
	uid4 := sel.UID4()
	defKey := [6]byte{0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF}
	defTrailer := DefaultTransportTrailer(defKey, defKey)
	var zeros [16]byte

	wiped, failed := 0, 0
	for s := 0; s < numSectors; s++ {
		if ctx.Err() != nil {
			return wiped, failed, ctx.Err()
		}
		first, count := SectorBlocks(s)
		authed := false
		for _, kt := range []byte{mfAuthKeyB, mfAuthKeyA} {
			if authed {
				break
			}
			for _, k := range keys {
				_ = p.StopCrypto1()
				if _, err := p.SelectTag(true); err != nil {
					continue
				}
				if p.MFAuthent(kt, byte(first), k, uid4) == nil {
					authed = true
					break
				}
			}
		}
		if !authed {
			failed += count
			continue
		}
		for i := 0; i < count; i++ {
			b := first + i
			if b == 0 {
				continue
			}
			data := zeros
			if i == count-1 {
				data = defTrailer
			}
			if err := p.WriteBlock(byte(b), data); err != nil {
				failed++
			} else {
				wiped++
			}
		}
	}
	return wiped, failed, nil
}

// SetMagicUID writes a new 4-byte UID (with computed BCC0) to a Gen1A or Gen2/CUID card.
func SetMagicUID(bus Bus, rxGainIdx int, newUID [4]byte, keys [][6]byte) (string, error) {
	if err := bus.Open(); err != nil {
		return "", err
	}
	defer bus.Close()

	p := NewPCD(bus)
	p.rxGain = RxGainPresets[clampGain(rxGainIdx)]
	if err := p.Init(); err != nil {
		return "", err
	}

	// Try Gen1A first.
	if p.MagicGen1AUnlock() == nil {
		var sak byte = 0x08
		atqa := [2]byte{0x04, 0x00}
		if cur, err := p.ReadBlock(0); err == nil {
			sak = cur[5]
			atqa = [2]byte{cur[6], cur[7]}
		}
		blk0 := BuildClassicBlock0(newUID, sak, atqa)
		if err := p.WriteBlock(0, blk0); err != nil {
			return "Gen1A", err
		}
		return "Gen1A", nil
	}

	// Fall back to Gen2 / CUID (standard Crypto1 auth on sector 0, then write block 0).
	sel, err := p.SelectTag(true)
	if err != nil {
		return "", err
	}
	uid4 := sel.UID4()
	authed := false
	for _, kt := range []byte{mfAuthKeyA, mfAuthKeyB} {
		if authed {
			break
		}
		for _, k := range keys {
			_ = p.StopCrypto1()
			if _, err := p.SelectTag(true); err != nil {
				continue
			}
			if p.MFAuthent(kt, 0, k, uid4) == nil {
				authed = true
				break
			}
		}
	}
	if !authed {
		return "", errors.New("not Gen1A and sector 0 auth failed")
	}
	blk0 := BuildClassicBlock0(newUID, sel.SAK, sel.ATQA)
	if cur, err := p.ReadBlock(0); err == nil {
		copy(cur[0:4], newUID[:])
		cur[4] = ComputeBCC(newUID)
		blk0 = cur
	}
	if err := p.WriteBlock(0, blk0); err != nil {
		return "Gen2/CUID", fmt.Errorf("Block 0 write rejected (non-magic card?): %w", err)
	}
	return "Gen2/CUID", nil
}

// ProbeMagicAndPRNG checks Gen1A backdoor support and PRNG nonce behavior on the active card.
func ProbeMagicAndPRNG(bus Bus, rxGainIdx int) (uid []byte, magic string, prng string, err error) {
	if err := bus.Open(); err != nil {
		return nil, "", "", err
	}
	defer bus.Close()

	p := NewPCD(bus)
	p.rxGain = RxGainPresets[clampGain(rxGainIdx)]
	if err := p.Init(); err != nil {
		return nil, "", "", err
	}

	sel, err := p.SelectTag(true)
	if err != nil {
		return nil, "", "", err
	}
	uid = sel.UID

	if p.MagicGen1AUnlock() == nil {
		magic = "Gen1A"
	} else {
		magic = "Standard / Gen2"
	}
	prng = p.ProbePRNG(sel)
	return uid, magic, prng, nil
}

func clampGain(idx int) int {
	if idx < 0 || idx >= len(RxGainPresets) {
		return 2
	}
	return idx
}
