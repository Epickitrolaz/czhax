package subghz

import (
	"errors"
	"fmt"
	"math"
	"time"
)

// CC1101 register, status, and command strobe addresses.
const (
	ccRegIOCFG2   = 0x00
	ccRegFIFOTHR  = 0x03
	ccRegPKTLEN   = 0x06
	ccRegPKTCTRL1 = 0x07
	ccRegPKTCTRL0 = 0x08
	ccRegFSCTRL1  = 0x0B
	ccRegFREQ2    = 0x0D
	ccRegFREQ1    = 0x0E
	ccRegFREQ0    = 0x0F
	ccRegMDMCFG4  = 0x10
	ccRegMDMCFG3  = 0x11
	ccRegMDMCFG2  = 0x12
	ccRegDEVIATN  = 0x15
	ccRegMCSM0    = 0x18
	ccRegAGCCTRL2 = 0x1B
	ccRegAGCCTRL1 = 0x1C
	ccRegAGCCTRL0 = 0x1D
	ccRegFREND1   = 0x21
	ccRegFREND0   = 0x22
	ccRegTEST2    = 0x2C
	ccRegTEST1    = 0x2D
	ccRegTEST0    = 0x2E

	ccStrobeSRES  = 0x30
	ccStrobeSCAL  = 0x33
	ccStrobeSRX   = 0x34
	ccStrobeSTX   = 0x35
	ccStrobeSIDLE = 0x36
	ccStrobeSFRX  = 0x3A
	ccStrobeSFTX  = 0x3B

	ccStatPARTNUM   = 0x30
	ccStatVERSION   = 0x31
	ccStatRSSI      = 0x34
	ccStatMARCSTATE = 0x35
	ccStatTXBYTES   = 0x3A
	ccStatRXBYTES   = 0x3B

	ccPATABLE = 0x3E
	ccTXFIFO  = 0x7F
)

// CC1101Modulation selects the modulation format on the CC1101.
type CC1101Modulation int

const (
	CCModOOK CC1101Modulation = iota
	CCMod2FSK
	CCModGFSK
)

func (m CC1101Modulation) String() string {
	switch m {
	case CCMod2FSK:
		return "2-FSK"
	case CCModGFSK:
		return "GFSK"
	default:
		return "OOK/ASK"
	}
}

func (m CC1101Modulation) mdmcfg2Bits() byte {
	switch m {
	case CCMod2FSK:
		return 0x00
	case CCModGFSK:
		return 0x10
	default:
		return 0x30
	}
}

// CC1101PowerLevel names safe preset entries for PATABLE[0] at 433 MHz.
type CC1101PowerLevel struct {
	Label string
	Raw   byte
}

var CC1101PowerPresets = []CC1101PowerLevel{
	{Label: "-30 dBm", Raw: 0x03},
	{Label: "-20 dBm", Raw: 0x0E},
	{Label: "-10 dBm", Raw: 0x27},
	{Label: "0 dBm", Raw: 0x50},
	{Label: "+10 dBm", Raw: 0xC0},
}

// CC1101PresetFreqs lists common ISM frequencies.
var CC1101PresetFreqs = []float64{433.50, 433.92, 315.00, 868.35, 915.00}

// CC1101Band defines a sub-GHz sweep window.
type CC1101Band struct {
	Name     string
	StartMHz float64
	EndMHz   float64
	StepMHz  float64
}

var CC1101SweepBands = []CC1101Band{
	{Name: "433 ISM", StartMHz: 433.00, EndMHz: 434.80, StepMHz: 0.10},
	{Name: "868 EU", StartMHz: 868.00, EndMHz: 869.80, StepMHz: 0.10},
	{Name: "915 US", StartMHz: 902.00, EndMHz: 928.00, StepMHz: 1.00},
}

// CC1101Config stores user-editable CC1101 parameters.
type CC1101Config struct {
	FreqMHz    float64
	Mod        CC1101Modulation
	PowerIdx   int
	PayloadHex string
}

// DefaultCC1101Config returns safe defaults (433.50 MHz, OOK, -30 dBm).
func DefaultCC1101Config() CC1101Config {
	return CC1101Config{
		FreqMHz:    433.50,
		Mod:        CCModOOK,
		PowerIdx:   0,
		PayloadHex: "A5A5A5A5A5A5A5A5",
	}
}

// CC1101Info summarizes identification and live register status.
type CC1101Info struct {
	Present   bool
	PartNum   byte
	Version   byte
	MARCState byte
	FreqMHz   float64
	PKTCTRL1  byte
	PKTCTRL0  byte
}

// CC1101SweepPoint holds one measured frequency RSSI sample.
type CC1101SweepPoint struct {
	FreqMHz float64
	RSSIdBm float64
}

// CC1101TXResult summarizes one CC1101 packet transmit attempt.
type CC1101TXResult struct {
	PreBytes  int
	PostBytes int
	MARCState byte
	FreqMHz   float64
	Power     string
}

// CC1101FreqWord converts MHz into the 24-bit FREQ2:FREQ1:FREQ0 register word (26 MHz XOSC).
func CC1101FreqWord(mhz float64) [3]byte {
	if mhz < 300 {
		mhz = 300
	}
	if mhz > 928 {
		mhz = 928
	}
	word := uint32(math.Round(mhz * 65536.0 / 26.0))
	return [3]byte{
		byte((word >> 16) & 0xFF),
		byte((word >> 8) & 0xFF),
		byte(word & 0xFF),
	}
}

// CC1101WordToMHz converts FREQ2:FREQ1:FREQ0 back to MHz.
func CC1101WordToMHz(f2, f1, f0 byte) float64 {
	word := uint32(f2)<<16 | uint32(f1)<<8 | uint32(f0)
	return float64(word) * 26.0 / 65536.0
}

// DecodeCC1101RSSI converts raw RSSI status register byte into dBm.
func DecodeCC1101RSSI(raw byte) float64 {
	// 0xFF is the classic floating-MISO / bus-collision value and decodes to
	// +53 dBm, which would otherwise defeat every capture threshold.
	if raw == 0xFF {
		return -120
	}
	s := float64(int8(raw))
	return s/2.0 - 74.0
}

// MARCStr returns a short human-readable CC1101 MARCSTATE name.
func MARCStr(st byte) string {
	switch st & 0x1F {
	case 0x00:
		return "SLEEP"
	case 0x01:
		return "IDLE"
	case 0x02:
		return "XOFF"
	case 0x0D:
		return "RX"
	case 0x0E:
		return "RX_END"
	case 0x13:
		return "TX"
	case 0x14:
		return "TX_END"
	case 0x16:
		return "TX_UF"
	default:
		return fmt.Sprintf("0x%02X", st&0x1F)
	}
}

func ccReadReg(bus Bus, addr byte, burst bool) (byte, error) {
	hdr := byte(0x80) | (addr & 0x3F)
	if burst {
		hdr = byte(0xC0) | (addr & 0x3F)
	}
	rx, err := bus.Transfer(RadioCC1101, CC1101SPIHz, []byte{hdr, 0x00})
	if err != nil {
		return 0, err
	}
	if len(rx) < 2 {
		return 0, errors.New("short CC1101 SPI response")
	}
	return rx[1], nil
}

func ccWriteReg(bus Bus, addr, val byte) error {
	_, err := bus.Transfer(RadioCC1101, CC1101SPIHz, []byte{addr & 0x3F, val})
	return err
}

func ccStrobe(bus Bus, strobe byte) error {
	_, err := bus.Transfer(RadioCC1101, CC1101SPIHz, []byte{strobe})
	return err
}

// ccWriteFreq writes FREQ2/FREQ1/FREQ0 as one burst. Three separate transfers
// dominate sweep time on the CM0 because every software-CS transfer is a pair
// of GPIO/SPI syscalls.
func ccWriteFreq(bus Bus, fw [3]byte) error {
	_, err := bus.Transfer(RadioCC1101, CC1101SPIHz, []byte{0x40 | ccRegFREQ2, fw[0], fw[1], fw[2]})
	return err
}

// ccWaitIdle polls MARCSTATE until the chip accepts a new frequency. Writing
// FREQ registers immediately after SIDLE is racy; without this wait the sweep
// can keep an old channel or drop into an invalid state.
func ccWaitIdle(bus Bus) bool {
	deadline := time.Now().Add(2 * time.Millisecond)
	for time.Now().Before(deadline) {
		marc, err := ccReadReg(bus, ccStatMARCSTATE, true)
		if err != nil {
			return false
		}
		if marc&0x1F == 0x01 { // IDLE
			return true
		}
		spinWait(20 * time.Microsecond)
	}
	return false
}

// ccWaitRX polls MARCSTATE until the PLL has calibrated and settled into RX.
func ccWaitRX(bus Bus) bool {
	deadline := time.Now().Add(5 * time.Millisecond)
	for time.Now().Before(deadline) {
		marc, err := ccReadReg(bus, ccStatMARCSTATE, true)
		if err != nil {
			return false
		}
		if marc&0x1F == 0x0D { // RX
			return true
		}
		spinWait(20 * time.Microsecond)
	}
	return false
}

func ccBusCollided(bus Bus) bool {
	if cb, ok := bus.(collisionBus); ok {
		return cb.ConsumeCollision()
	}
	return false
}

// ccVerifySweepHealth confirms the CC1101 was not corrupted by a shared-bus SPI
// collision (for example an overlapping display frame on spi0.0).
func ccVerifySweepHealth(bus Bus, expectedMDM4 byte, mod CC1101Modulation) bool {
	if _, ok := bus.(collisionBus); !ok {
		return true
	}
	if ccBusCollided(bus) {
		return false
	}
	ver, err := ccReadReg(bus, ccStatVERSION, true)
	if err != nil || ver != 0x14 {
		return false
	}
	marc, err := ccReadReg(bus, ccStatMARCSTATE, true)
	if err != nil || (marc&0x1F != 0x0D && marc&0x1F != 0x01) {
		return false
	}
	rxb, err := ccReadReg(bus, ccStatRXBYTES, true)
	if err != nil || rxb != 0 {
		return false
	}
	for _, want := range [][2]byte{
		{ccRegFIFOTHR, 0x47},
		{ccRegFSCTRL1, 0x06},
		{ccRegMDMCFG4, expectedMDM4},
		{ccRegMDMCFG3, 0x32},
		{ccRegMDMCFG2, mod.mdmcfg2Bits() | 0x02},
		{ccRegMCSM0, 0x18},
		{ccRegFREND1, 0xB6},
		{ccRegTEST2, 0x81},
		{ccRegTEST1, 0x35},
		{ccRegTEST0, 0x0B},
	} {
		got, err := ccReadReg(bus, want[0], false)
		if err != nil || got != want[1] {
			return false
		}
	}
	return !ccBusCollided(bus)
}

func ccResetSweepRadio(bus Bus, mdm4 byte, mod CC1101Modulation) error {
	_ = ccStrobe(bus, ccStrobeSIDLE)
	_ = ccStrobe(bus, ccStrobeSFRX)
	if err := ccStrobe(bus, ccStrobeSRES); err != nil {
		return err
	}
	time.Sleep(5 * time.Millisecond)
	if err := ccInitRadio(bus, mdm4, 0x32, mod.mdmcfg2Bits()|0x02); err != nil {
		return err
	}
	_ = ccBusCollided(bus)
	return nil
}

// ccInitRadio applies common TI SmartRF RX/TX analog and autocalibration
// defaults after SRES. Without MCSM0.FS_AUTOCAL=1, FREQ writes never lock the
// VCO after reset and RX/TX stay off-frequency at the noise floor.
func ccInitRadio(bus Bus, mdmcfg4, mdmcfg3, mdmcfg2 byte) error {
	for _, kv := range [][2]byte{
		{ccRegFIFOTHR, 0x47}, // ADC_RETENTION=1 for <=325 kHz RX BW stability
		{ccRegFSCTRL1, 0x06}, // ~152 kHz IF
		{ccRegMDMCFG4, mdmcfg4},
		{ccRegMDMCFG3, mdmcfg3},
		{ccRegMDMCFG2, mdmcfg2},
		{ccRegMCSM0, 0x18},  // FS_AUTOCAL=01: calibrate on every IDLE->RX/TX
		{ccRegFREND1, 0xB6}, // SmartRF RX front-end current (>101 kHz BW)
		{ccRegTEST2, 0x81},
		{ccRegTEST1, 0x35},
		{ccRegTEST0, 0x0B},
	} {
		if err := ccWriteReg(bus, kv[0], kv[1]); err != nil {
			return err
		}
	}
	return nil
}

// ccSweepMDMCFG4 chooses a channel filter bandwidth that matches stepMHz while
// keeping DRATE_E=7 so the AGC/RSSI block updates within ~800 us.
func ccSweepMDMCFG4(stepMHz float64) byte {
	switch {
	case stepMHz >= 0.35:
		return 0x37 // ~464 kHz BW for wide 0.5 MHz sweeps
	case stepMHz >= 0.10:
		return 0x67 // ~270 kHz BW for 0.1 MHz ISM sweeps
	default:
		return 0xA7 // ~135 kHz BW for fine 0.02 MHz centre sweeps
	}
}

// ProbeCC1101 identifies the CC1101 and reads key configuration/status registers.
func ProbeCC1101(bus Bus) (CC1101Info, error) {
	var info CC1101Info
	part, err := ccReadReg(bus, ccStatPARTNUM, true)
	if err != nil {
		return info, err
	}
	ver, err := ccReadReg(bus, ccStatVERSION, true)
	if err != nil {
		return info, err
	}
	marc, err := ccReadReg(bus, ccStatMARCSTATE, true)
	if err != nil {
		return info, err
	}
	f2, err := ccReadReg(bus, ccRegFREQ2, false)
	if err != nil {
		return info, err
	}
	f1, err := ccReadReg(bus, ccRegFREQ1, false)
	if err != nil {
		return info, err
	}
	f0, err := ccReadReg(bus, ccRegFREQ0, false)
	if err != nil {
		return info, err
	}
	p1, err := ccReadReg(bus, ccRegPKTCTRL1, false)
	if err != nil {
		return info, err
	}
	p0, err := ccReadReg(bus, ccRegPKTCTRL0, false)
	if err != nil {
		return info, err
	}
	info = CC1101Info{
		Present:   ver == 0x14 && part == 0x00,
		PartNum:   part,
		Version:   ver,
		MARCState: marc & 0x1F,
		FreqMHz:   CC1101WordToMHz(f2, f1, f0),
		PKTCTRL1:  p1,
		PKTCTRL0:  p0,
	}
	if !info.Present {
		return info, fmt.Errorf("unexpected CC1101 ID PARTNUM=0x%02X VERSION=0x%02X", part, ver)
	}
	return info, nil
}

// StartCC1101RX resets and tunes the CC1101 into RX mode.
func StartCC1101RX(bus Bus, cfg CC1101Config) error {
	if err := ccStrobe(bus, ccStrobeSRES); err != nil {
		return err
	}
	time.Sleep(10 * time.Millisecond)

	if err := ccWriteFreq(bus, CC1101FreqWord(cfg.FreqMHz)); err != nil {
		return err
	}
	if err := ccInitRadio(bus, 0x67, 0x32, cfg.Mod.mdmcfg2Bits()|0x02); err != nil {
		return err
	}
	if err := ccStrobe(bus, ccStrobeSRX); err != nil {
		return err
	}
	ccWaitRX(bus)
	time.Sleep(10 * time.Millisecond)
	return nil
}

// SampleCC1101RSSI reads n RSSI samples from an active CC1101 RX session and returns (avg, max).
func SampleCC1101RSSI(bus Bus, n int) (float64, float64, byte, error) {
	if n <= 0 {
		n = 4
	}
	sum := 0.0
	peak := -200.0
	for i := 0; i < n; i++ {
		raw, err := ccReadReg(bus, ccStatRSSI, true)
		if err != nil {
			return 0, 0, 0, err
		}
		dbm := DecodeCC1101RSSI(raw)
		sum += dbm
		if dbm > peak {
			peak = dbm
		}
		time.Sleep(3 * time.Millisecond)
	}
	marc, err := ccReadReg(bus, ccStatMARCSTATE, true)
	if err != nil {
		return sum / float64(n), peak, 0, err
	}
	return sum / float64(n), peak, marc & 0x1F, nil
}

// StopCC1101 returns the CC1101 to IDLE/defaults.
func StopCC1101(bus Bus) {
	_ = ccStrobe(bus, ccStrobeSIDLE)
	_ = ccStrobe(bus, ccStrobeSRES)
}

// SweepCC1101 steps across a named band and measures RSSI per frequency.
func SweepCC1101(bus Bus, band CC1101Band, mod CC1101Modulation) ([]CC1101SweepPoint, error) {
	return SweepCC1101Range(bus, band.StartMHz, band.EndMHz, band.StepMHz, mod)
}

// SweepCC1101Range steps across an arbitrary [startMHz, endMHz] window and
// measures one RSSI sample per frequency after the PLL settles.
func SweepCC1101Range(bus Bus, startMHz, endMHz, stepMHz float64, mod CC1101Modulation) ([]CC1101SweepPoint, error) {
	return SweepCC1101RangeDetailed(bus, startMHz, endMHz, stepMHz, mod, 100*time.Microsecond, 1)
}

// SweepCC1101RangeDetailed is the tunable sweep used by the spectrum view and
// bench measurements. RSSI is averaged over samples with settle between reads;
// a single 100 us sample is fast but noisy, four samples at 250 us are stable.
func SweepCC1101RangeDetailed(bus Bus, startMHz, endMHz, stepMHz float64, mod CC1101Modulation, settle time.Duration, samples int) ([]CC1101SweepPoint, error) {
	if samples < 1 {
		samples = 1
	}
	if err := bus.Open(); err != nil {
		return nil, err
	}
	defer func() {
		StopCC1101(bus)
		_ = bus.Close()
	}()

	if _, err := ProbeCC1101(bus); err != nil {
		return nil, err
	}
	if startMHz < 300 {
		startMHz = 300
	}
	if endMHz > 928 {
		endMHz = 928
	}
	if endMHz < startMHz {
		endMHz = startMHz
	}
	step := stepMHz
	if step <= 0 {
		step = 0.10
	}
	mdm4 := ccSweepMDMCFG4(step)
	if err := ccResetSweepRadio(bus, mdm4, mod); err != nil {
		return nil, err
	}
	pts := make([]CC1101SweepPoint, 0)
	for attempt := 0; attempt < 3; attempt++ {
		pts = pts[:0]
		ok := true
		for f := startMHz; f <= endMHz+step*0.25; f += step {
			freq := f
			if freq > endMHz {
				freq = endMHz
			}
			if err := ccStrobe(bus, ccStrobeSIDLE); err != nil {
				return nil, err
			}
			ccWaitIdle(bus)
			if err := ccWriteFreq(bus, CC1101FreqWord(freq)); err != nil {
				return nil, err
			}
			if err := ccStrobe(bus, ccStrobeSRX); err != nil {
				return nil, err
			}
			if !ccWaitRX(bus) {
				ok = false
				break
			}
			spinWait(ccSweepInitialSettle)
			sum := 0.0
			for sample := 0; sample < samples; sample++ {
				spinWait(settle)
				raw, err := ccReadReg(bus, ccStatRSSI, true)
				if err != nil {
					return nil, err
				}
				sum += DecodeCC1101RSSI(raw)
			}
			pts = append(pts, CC1101SweepPoint{
				FreqMHz: freq,
				RSSIdBm: sum / float64(samples),
			})
			if freq >= endMHz {
				break
			}
		}
		if ok && ccVerifySweepHealth(bus, mdm4, mod) {
			return pts, nil
		}
		if err := ccResetSweepRadio(bus, mdm4, mod); err != nil {
			return nil, err
		}
	}
	return pts, nil
}

// ccWriteTXPower configures FREND0 and PATABLE for the chosen modulation and
// power byte. OOK/ASK must use PA_POWER=1 (FREND0=0x11) with PATABLE[0]=0x00
// (carrier off for '0') and PATABLE[1]=pwrRaw (carrier on for '1').
func ccWriteTXPower(bus Bus, mod CC1101Modulation, pwrRaw byte) error {
	if mod == CCModOOK {
		if err := ccWriteReg(bus, ccRegFREND0, 0x11); err != nil {
			return err
		}
		_, err := bus.Transfer(RadioCC1101, CC1101SPIHz, []byte{ccPATABLE | 0x40, 0x00, pwrRaw})
		return err
	}
	if err := ccWriteReg(bus, ccRegFREND0, 0x10); err != nil {
		return err
	}
	_, err := bus.Transfer(RadioCC1101, CC1101SPIHz, []byte{ccPATABLE, pwrRaw})
	return err
}

// SendCC1101TestPacket transmits one packet via the CC1101 TX FIFO.
func SendCC1101TestPacket(bus Bus, cfg CC1101Config, payload []byte) (CC1101TXResult, error) {
	var res CC1101TXResult
	if len(payload) == 0 {
		payload = []byte{0xA5, 0xA5, 0xA5, 0xA5, 0xA5, 0xA5, 0xA5, 0xA5}
	}
	if len(payload) > 60 {
		payload = payload[:60]
	}

	pwrIdx := cfg.PowerIdx
	if pwrIdx < 0 || pwrIdx >= len(CC1101PowerPresets) {
		pwrIdx = 0
	}
	pwr := CC1101PowerPresets[pwrIdx]
	res.FreqMHz = cfg.FreqMHz
	res.Power = pwr.Label

	if err := bus.Open(); err != nil {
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

	fw := CC1101FreqWord(cfg.FreqMHz)
	for _, kv := range [][2]byte{
		{ccRegFIFOTHR, 0x47},
		{ccRegFSCTRL1, 0x06},
		{ccRegFREQ2, fw[0]},
		{ccRegFREQ1, fw[1]},
		{ccRegFREQ0, fw[2]},
		{ccRegPKTLEN, byte(len(payload))},
		{ccRegPKTCTRL0, 0x04}, // fixed length + CRC
		{ccRegMDMCFG2, cfg.Mod.mdmcfg2Bits() | 0x02},
		{ccRegMCSM0, 0x18}, // FS_AUTOCAL=01: calibrate on IDLE->TX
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

	txBuf := make([]byte, 1+len(payload))
	txBuf[0] = ccTXFIFO
	copy(txBuf[1:], payload)
	if _, err := bus.Transfer(RadioCC1101, CC1101SPIHz, txBuf); err != nil {
		return res, err
	}

	pre, err := ccReadReg(bus, ccStatTXBYTES, true)
	if err != nil {
		return res, err
	}
	res.PreBytes = int(pre & 0x7F)

	if err := ccStrobe(bus, ccStrobeSTX); err != nil {
		return res, err
	}
	time.Sleep(35 * time.Millisecond)

	marc, err := ccReadReg(bus, ccStatMARCSTATE, true)
	if err != nil {
		return res, err
	}
	post, err := ccReadReg(bus, ccStatTXBYTES, true)
	if err != nil {
		return res, err
	}
	res.MARCState = marc & 0x1F
	res.PostBytes = int(post & 0x7F)
	_ = ccStrobe(bus, ccStrobeSFTX)
	return res, nil
}
