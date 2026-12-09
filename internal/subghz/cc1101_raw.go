package subghz

import (
	"errors"
	"fmt"
	"math"
	"time"
)

// CC1101 register additions used by the asynchronous-serial capture path.
const (
	ccRegIOCFG0  = 0x02
	ccRegMDMCFG1 = 0x13
	ccRegMDMCFG0 = 0x14
)

// IOCFG0 values: serial data output in RX, and serial data input in TX.
const (
	ccIOCFG0SerialOut = 0x0D
)

// StartCC1101AsyncRX tunes the CC1101 and puts it in asynchronous serial RX so
// the demodulated bit stream appears on GDO0 for edge timing.
func StartCC1101AsyncRX(bus Bus, cfg CC1101Config) error {
	if err := ccStrobe(bus, ccStrobeSRES); err != nil {
		return err
	}
	time.Sleep(10 * time.Millisecond)

	if err := ccWriteFreq(bus, CC1101FreqWord(cfg.FreqMHz)); err != nil {
		return err
	}
	mdm4, mdm3 := byte(0x67), byte(0x32) // 270 kHz OOK RX filter, ~3.8 kBaud
	if cfg.Mod != CCModOOK {
		mdm4 = 0x87 // 203 kHz 2-FSK/GFSK RX filter
	}
	if err := ccInitRadio(bus, mdm4, mdm3, cfg.Mod.mdmcfg2Bits()); err != nil {
		return err
	}
	regs := [][2]byte{
		{ccRegMDMCFG1, 0x00},
		{ccRegMDMCFG0, 0x00},
		{ccRegPKTCTRL0, 0x30}, // asynchronous serial mode
		{ccRegPKTCTRL1, 0x00},
		{ccRegIOCFG0, ccIOCFG0SerialOut},
	}
	if cfg.Mod == CCModOOK {
		// Flipper Ook270Async AGC target: suppresses noise-floor chatter on GDO0.
		regs = append(regs,
			[2]byte{ccRegAGCCTRL2, 0x07},
			[2]byte{ccRegAGCCTRL1, 0x00},
			[2]byte{ccRegAGCCTRL0, 0x91},
		)
	} else {
		regs = append(regs,
			[2]byte{ccRegDEVIATN, 0x37}, // ~23.8 kHz deviation
			[2]byte{ccRegAGCCTRL2, 0x43},
			[2]byte{ccRegAGCCTRL1, 0x40},
			[2]byte{ccRegAGCCTRL0, 0x91},
		)
	}
	for _, kv := range regs {
		if err := ccWriteReg(bus, kv[0], kv[1]); err != nil {
			return err
		}
	}
	if err := ccStrobe(bus, ccStrobeSFRX); err != nil {
		return err
	}
	if err := ccStrobe(bus, ccStrobeSRX); err != nil {
		return err
	}
	ccWaitRX(bus)
	time.Sleep(10 * time.Millisecond)
	return nil
}

// ReadCC1101RSSI reads one RSSI sample from an active RX session.
func ReadCC1101RSSI(bus Bus) (float64, byte, error) {
	raw, err := ccReadReg(bus, ccStatRSSI, true)
	if err != nil {
		return 0, 0, err
	}
	return DecodeCC1101RSSI(raw), raw, nil
}

// RecoverCC1101AsyncRX verifies the CC1101 is still in calibrated async RX
// (catching any shared-bus spi0 display collision) and re-initializes if needed.
func RecoverCC1101AsyncRX(bus Bus, cfg CC1101Config) error {
	if ccBusCollided(bus) {
		return StartCC1101AsyncRX(bus, cfg)
	}
	marc, err := ccReadReg(bus, ccStatMARCSTATE, true)
	if err != nil || marc&0x1F != 0x0D {
		return StartCC1101AsyncRX(bus, cfg)
	}
	mcsm0, err := ccReadReg(bus, ccRegMCSM0, false)
	if err != nil || mcsm0 != 0x18 {
		return StartCC1101AsyncRX(bus, cfg)
	}
	return nil
}

// CC1101DataRateRegs converts a bit rate into MDMCFG4 (low nibble) and
// MDMCFG3 values, returning the closest achievable rate.
func CC1101DataRateRegs(bps float64) (byte, byte, float64) {
	const xtal = 26_000_000.0
	if bps < 600 {
		bps = 600
	}
	if bps > 500_000 {
		bps = 500_000
	}
	bestErr := math.MaxFloat64
	bestE, bestM := 0, 0
	bestRate := bps
	for e := 0; e < 16; e++ {
		scale := math.Pow(2, float64(e))
		m := math.Round((bps*math.Pow(2, 28))/(xtal*scale) - 256)
		if m < 0 || m > 255 {
			continue
		}
		actual := (256 + m) * scale * xtal / math.Pow(2, 28)
		err := math.Abs(actual - bps)
		if err < bestErr {
			bestErr = err
			bestE = e
			bestM = int(m)
			bestRate = actual
		}
	}
	return byte(bestE), byte(bestM), bestRate
}

// EncodeRawBits quantises a raw signed pulse list into OOK bits at tickUS.
func EncodeRawBits(raw []int32, tickUS int32) []bool {
	if tickUS <= 0 {
		tickUS = 100
	}
	var bits []bool
	for _, v := range raw {
		if v == 0 {
			continue
		}
		level := v > 0
		n := int(math.Round(math.Abs(float64(v)) / float64(tickUS)))
		if n < 1 {
			n = 1
		}
		if n > 4096 {
			n = 4096
		}
		for i := 0; i < n; i++ {
			bits = append(bits, level)
		}
	}
	return bits
}

func packBits(bits []bool) []byte {
	out := make([]byte, 0, (len(bits)+7)/8)
	for i := 0; i < len(bits); i += 8 {
		var b byte
		for j := 0; j < 8; j++ {
			b <<= 1
			if i+j < len(bits) && bits[i+j] {
				b |= 1
			}
		}
		out = append(out, b)
	}
	return out
}

// SendCC1101Raw replays a raw OOK capture through the CC1101 FIFO. Without a
// host-driven GDO0 TX line this is the only portable replay path: the pulse
// list is quantised onto a fixed bit clock and sent as a raw OOK packet.
func SendCC1101Raw(bus Bus, cfg CC1101Config, raw []int32) (CC1101TXResult, error) {
	var res CC1101TXResult
	raw = TrimRaw(raw)
	if len(raw) == 0 {
		return res, errors.New("nothing to replay")
	}
	tick := RawMinPulseUS(raw)
	if tick < 20 {
		tick = 20
	}
	if tick > 1000 {
		tick = 1000
	}
	// Chain durations onto a multiple of the tick so the stream stays dense.
	bits := EncodeRawBits(raw, tick)
	if len(bits) == 0 {
		return res, errors.New("raw capture is empty")
	}
	data := packBits(bits)
	if len(data) == 0 {
		return res, errors.New("raw capture did not encode")
	}

	pwrIdx := cfg.PowerIdx
	if pwrIdx < 0 || pwrIdx >= len(CC1101PowerPresets) {
		pwrIdx = 0
	}
	pwr := CC1101PowerPresets[pwrIdx]
	res.FreqMHz = cfg.FreqMHz
	res.Power = pwr.Label

	if err := OpenBusRetry(bus, 15, 100*time.Millisecond); err != nil {
		return res, err
	}
	defer func() {
		StopCC1101(bus)
		_ = bus.Close()
	}()
	if _, err := ProbeCC1101(bus); err != nil {
		return res, err
	}
	if err := ccStrobe(bus, ccStrobeSRES); err != nil {
		return res, err
	}
	time.Sleep(5 * time.Millisecond)

	drE, drM, _ := CC1101DataRateRegs(1_000_000 / float64(tick))
	fw := CC1101FreqWord(cfg.FreqMHz)
	for _, kv := range [][2]byte{
		{ccRegFIFOTHR, 0x47},
		{ccRegFSCTRL1, 0x06},
		{ccRegFREQ2, fw[0]},
		{ccRegFREQ1, fw[1]},
		{ccRegFREQ0, fw[2]},
		{ccRegMDMCFG4, 0x30 | drE},
		{ccRegMDMCFG3, drM},
		{ccRegMDMCFG2, cfg.Mod.mdmcfg2Bits() | 0x02}, // 16/16 sync, required for FIFO TX
		{ccRegMDMCFG1, 0x00},
		{ccRegMDMCFG0, 0x00},
		{ccRegPKTCTRL0, 0x04}, // fixed length + CRC
		{ccRegMCSM0, 0x18},    // FS_AUTOCAL=01: calibrate on IDLE->TX
		{ccRegTEST2, 0x81},
		{ccRegTEST1, 0x35},
		{ccRegTEST0, 0x0B},
	} {
		if err := ccWriteReg(bus, kv[0], kv[1]); err != nil {
			return res, err
		}
	}
	if err := ccWriteTXPower(bus, cfg.Mod, pwr.Raw); err != nil {
		return res, err
	}

	const chunk = 32
	for off := 0; off < len(data); off += chunk {
		end := off + chunk
		if end > len(data) {
			end = len(data)
		}
		part := data[off:end]
		if err := ccWriteReg(bus, ccRegPKTLEN, byte(len(part))); err != nil {
			return res, err
		}
		if err := ccStrobe(bus, ccStrobeSFTX); err != nil {
			return res, err
		}
		txBuf := make([]byte, 1+len(part))
		txBuf[0] = ccTXFIFO
		copy(txBuf[1:], part)
		if _, err := bus.Transfer(RadioCC1101, CC1101SPIHz, txBuf); err != nil {
			return res, err
		}
		pre, err := ccReadReg(bus, ccStatTXBYTES, true)
		if err != nil {
			return res, err
		}
		res.PreBytes += int(pre & 0x7F)
		if err := ccStrobe(bus, ccStrobeSTX); err != nil {
			return res, err
		}
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			marc, err := ccReadReg(bus, ccStatMARCSTATE, true)
			if err != nil {
				return res, err
			}
			res.MARCState = marc & 0x1F
			if res.MARCState == 0x01 || res.MARCState == 0x14 || res.MARCState == 0x00 {
				break
			}
			time.Sleep(500 * time.Microsecond)
		}
	}
	post, err := ccReadReg(bus, ccStatTXBYTES, true)
	if err != nil {
		return res, err
	}
	res.PostBytes = int(post & 0x7F)
	res.Power = fmt.Sprintf("%s @ %dus", pwr.Label, tick)
	return res, nil
}
