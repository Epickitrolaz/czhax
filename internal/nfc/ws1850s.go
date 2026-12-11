package nfc

import (
	"errors"
	"fmt"
	"time"
)

// WS1850S / MFRC522 register addresses (SPI/I2C register map).
const (
	regCommand     byte = 0x01
	regComIEn      byte = 0x02
	regDivIEn      byte = 0x03
	regComIrq      byte = 0x04
	regDivIrq      byte = 0x05
	regError       byte = 0x06
	regStatus1     byte = 0x07
	regStatus2     byte = 0x08
	regFIFOData    byte = 0x09
	regFIFOLevel   byte = 0x0A
	regWaterLevel  byte = 0x0B
	regControl     byte = 0x0C
	regBitFraming  byte = 0x0D
	regColl        byte = 0x0E
	regMode        byte = 0x11
	regTxMode      byte = 0x12
	regRxMode      byte = 0x13
	regTxControl   byte = 0x14
	regTxASK       byte = 0x15
	regTxSel       byte = 0x16
	regRxSel       byte = 0x17
	regRxThreshold byte = 0x18
	regDemod       byte = 0x19
	regMfTx        byte = 0x1C
	regMfRx        byte = 0x1D
	regSerialSpeed byte = 0x1F
	regCRCResultH  byte = 0x21
	regCRCResultL  byte = 0x22
	regModWidth    byte = 0x24
	regRFCfg       byte = 0x26
	regGsN         byte = 0x27
	regCWGsP       byte = 0x28
	regModGsP      byte = 0x29
	regTMode       byte = 0x2A
	regTPrescaler  byte = 0x2B
	regTReloadH    byte = 0x2C
	regTReloadL    byte = 0x2D
	regVersion     byte = 0x37
)

// PCD commands (regCommand).
const (
	cmdIdle       byte = 0x00
	cmdCalcCRC    byte = 0x03
	cmdTransmit   byte = 0x04
	cmdReceive    byte = 0x08
	cmdTransceive byte = 0x0C
	cmdMFAuthent  byte = 0x0E
	cmdSoftReset  byte = 0x0F
)

// Sentinel errors returned by the PCD driver.
var (
	ErrNoTag      = errors.New("no tag in field")
	ErrTimeout    = errors.New("rf timeout")
	ErrCollision  = errors.New("rf collision")
	ErrCRC        = errors.New("crc mismatch")
	ErrProtocol   = errors.New("protocol/parity error")
	ErrAuthFailed = errors.New("authentication failed")
	ErrNACK       = errors.New("card NACK")
)

// PCD wraps a Bus to provide WS1850S / MFRC522 RF operations.
type PCD struct {
	bus            Bus
	rxGain         RxGainPreset
	lastTimerTicks int
	cryptoOn       bool
}

// NewPCD creates a PCD driver using the given Bus and default 43 dB RxGain.
func NewPCD(bus Bus) *PCD {
	return &PCD{
		bus:    bus,
		rxGain: RxGainPresets[2], // 43 dB
	}
}

// SetRxGainPreset selects a preset by index into RxGainPresets.
func (p *PCD) SetRxGainPreset(idx int) error {
	if idx < 0 || idx >= len(RxGainPresets) {
		idx = 2
	}
	p.rxGain = RxGainPresets[idx]
	if p.bus != nil {
		return p.bus.WriteReg(regRFCfg, p.rxGain.Reg)
	}
	return nil
}

type powerResetter interface {
	ResetPower() error
}

// Probe opens the bus (if needed), reads VersionReg, and returns ChipInfo.
func Probe(bus Bus, rxGainIdx int) (ChipInfo, error) {
	if rxGainIdx < 0 || rxGainIdx >= len(RxGainPresets) {
		rxGainIdx = 2
	}
	if err := bus.Open(); err != nil {
		return ChipInfo{}, err
	}
	defer bus.Close()

	ver, err := bus.ReadReg(regVersion)
	if (err != nil || ver == 0x00 || ver == 0xFF) && bus != nil {
		if rp, ok := bus.(powerResetter); ok && rp.ResetPower() == nil {
			if ver2, err2 := bus.ReadReg(regVersion); err2 == nil {
				ver, err = ver2, nil
			}
		}
	}
	if err != nil {
		return ChipInfo{}, err
	}
	if ver == 0x00 || ver == 0xFF {
		return ChipInfo{Version: ver, Name: ChipName(ver)}, fmt.Errorf("no NFC chip detected on I2C 0x%02X (VersionReg=0x%02X)", DefaultI2CAddr, ver)
	}
	p := NewPCD(bus)
	p.rxGain = RxGainPresets[rxGainIdx]
	if err := p.Init(); err != nil {
		return ChipInfo{}, err
	}
	return ChipInfo{
		Version: ver,
		Name:    ChipName(ver),
		I2CDev:  DefaultI2CDev,
		Addr:    DefaultI2CAddr,
		RxGain:  p.rxGain,
	}, nil
}

// Init soft-resets and configures the WS1850S/MFRC522 for ISO14443-A operation.
func (p *PCD) Init() error {
	if err := p.SoftReset(); err != nil {
		if rp, ok := p.bus.(powerResetter); ok && rp.ResetPower() == nil {
			if err2 := p.SoftReset(); err2 != nil {
				return err2
			}
		} else {
			return err
		}
	}
	if err := p.bus.WriteReg(regTxMode, 0x00); err != nil {
		return err
	}
	if err := p.bus.WriteReg(regRxMode, 0x00); err != nil {
		return err
	}
	if err := p.bus.WriteReg(regModWidth, 0x26); err != nil {
		return err
	}
	// Timer: TAuto=1, fTimer = 13.56 MHz / (2*TPrescaler+1) -> ~40 kHz with 0xA9 (25 us/tick).
	if err := p.bus.WriteReg(regTMode, 0x80); err != nil {
		return err
	}
	if err := p.bus.WriteReg(regTPrescaler, 0xA9); err != nil {
		return err
	}
	if err := p.bus.WriteReg(regTReloadH, 0x03); err != nil {
		return err
	}
	if err := p.bus.WriteReg(regTReloadL, 0xE8); err != nil {
		return err
	}
	// Force 100% ASK modulation for ISO14443-A.
	if err := p.bus.WriteReg(regTxASK, 0x40); err != nil {
		return err
	}
	// CRC preset 0x6363, TxWaitRF=1, PolMFin=1.
	if err := p.bus.WriteReg(regMode, 0x3D); err != nil {
		return err
	}
	if err := p.bus.WriteReg(regRFCfg, p.rxGain.Reg); err != nil {
		return err
	}
	return p.AntennaOn()
}

// SoftReset resets the chip and waits for power-down to clear.
func (p *PCD) SoftReset() error {
	p.lastTimerTicks = -1
	p.cryptoOn = false
	if err := p.bus.WriteReg(regCommand, cmdSoftReset); err != nil {
		return err
	}
	deadline := time.Now().Add(80 * time.Millisecond)
	for time.Now().Before(deadline) {
		v, err := p.bus.ReadReg(regCommand)
		if err != nil {
			return err
		}
		if v&0x10 == 0 {
			return nil
		}
		time.Sleep(2 * time.Millisecond)
	}
	return errors.New("soft reset timeout")
}

// AntennaOn enables TX1 and TX2 RF carrier drivers and waits for ISO14443-A t_POR.
func (p *PCD) AntennaOn() error {
	v, err := p.bus.ReadReg(regTxControl)
	if err != nil {
		return err
	}
	if v&0x03 != 0x03 {
		if err := p.bus.WriteReg(regTxControl, v|0x03); err != nil {
			return err
		}
		time.Sleep(6 * time.Millisecond)
	}
	return nil
}

// AntennaOff disables TX1 and TX2 RF carrier drivers.
func (p *PCD) AntennaOff() error {
	v, err := p.bus.ReadReg(regTxControl)
	if err != nil {
		return err
	}
	return p.bus.WriteReg(regTxControl, v&^byte(0x03))
}

// ResetField cycles the RF field off briefly then back on to force tag POR.
func (p *PCD) ResetField(offDur time.Duration) error {
	if offDur <= 0 {
		offDur = 6 * time.Millisecond
	}
	if err := p.AntennaOff(); err != nil {
		return err
	}
	time.Sleep(offDur)
	if err := p.AntennaOn(); err != nil {
		return err
	}
	time.Sleep(6 * time.Millisecond)
	return nil
}

// StopCrypto1 clears the MFCrypto1On bit in Status2Reg.
func (p *PCD) StopCrypto1() error {
	if !p.cryptoOn {
		return nil
	}
	p.cryptoOn = false
	return p.bus.WriteReg(regStatus2, 0x00)
}

func (p *PCD) setTimerTicks(ticks int) error {
	if ticks < 20 {
		ticks = 20
	}
	if ticks > 0xFFFF {
		ticks = 0xFFFF
	}
	if p.lastTimerTicks == ticks {
		return nil
	}
	if err := p.bus.WriteReg(regTReloadH, byte(ticks>>8)); err != nil {
		return err
	}
	if err := p.bus.WriteReg(regTReloadL, byte(ticks)); err != nil {
		return err
	}
	p.lastTimerTicks = ticks
	return nil
}

func (p *PCD) setTimerMS(ms int) error {
	if ms < 1 {
		ms = 1
	}
	// With TPrescaler=0xA9 (169), tick = (2*169+1)/13.56MHz ~= 25.0 us => 40 ticks/ms.
	return p.setTimerTicks(ms * 40)
}

// Transceive sends raw bytes (with txLastBits valid in final byte, 0=all 8 bits)
// and returns received bytes plus rxLastBits (valid bits in final byte, 0=all 8).
func (p *PCD) Transceive(send []byte, txLastBits byte, timeout time.Duration) ([]byte, byte, error) {
	if timeout <= 0 {
		timeout = 30 * time.Millisecond
	}
	if len(send) > 64 {
		return nil, 0, fmt.Errorf("tx frame too large (%d > 64 FIFO)", len(send))
	}
	ticks := int(timeout.Microseconds() / 25)
	if ticks < 40 {
		ticks = 40
	}
	if err := p.setTimerTicks(ticks); err != nil {
		return nil, 0, err
	}
	if err := p.bus.WriteReg(regCommand, cmdIdle); err != nil {
		return nil, 0, err
	}
	if err := p.bus.WriteReg(regComIrq, 0x7F); err != nil {
		return nil, 0, err
	}
	if err := p.bus.WriteReg(regFIFOLevel, 0x80); err != nil {
		return nil, 0, err
	}
	if err := p.bus.WriteFIFO(send); err != nil {
		return nil, 0, err
	}
	if err := p.bus.WriteReg(regBitFraming, txLastBits&0x07); err != nil {
		return nil, 0, err
	}
	if err := p.bus.WriteReg(regCommand, cmdTransceive); err != nil {
		return nil, 0, err
	}
	if err := p.bus.WriteReg(regBitFraming, 0x80|(txLastBits&0x07)); err != nil {
		return nil, 0, err
	}

	deadline := time.Now().Add(timeout + 60*time.Millisecond)
	var irq byte
	for {
		v, err := p.bus.ReadReg(regComIrq)
		if err != nil {
			return nil, 0, err
		}
		irq = v
		if irq&0x30 != 0 { // RxIRq (0x20) or IdleIRq (0x10)
			break
		}
		if irq&0x01 != 0 { // TimerIRq
			_ = p.bus.WriteReg(regBitFraming, txLastBits&0x07)
			return nil, 0, ErrTimeout
		}
		if time.Now().After(deadline) {
			_ = p.bus.WriteReg(regCommand, cmdIdle)
			_ = p.bus.WriteReg(regBitFraming, txLastBits&0x07)
			return nil, 0, ErrTimeout
		}
	}
	_ = p.bus.WriteReg(regBitFraming, txLastBits&0x07)

	errReg, err := p.bus.ReadReg(regError)
	if err != nil {
		return nil, 0, err
	}
	if errReg&0x13 != 0 { // BufferOvfl | ParityErr | ProtocolErr
		return nil, 0, fmt.Errorf("%w (ErrorReg=0x%02X)", ErrProtocol, errReg)
	}

	fifoLen, err := p.bus.ReadReg(regFIFOLevel)
	if err != nil {
		return nil, 0, err
	}
	ctrl, err := p.bus.ReadReg(regControl)
	if err != nil {
		return nil, 0, err
	}
	rxLastBits := ctrl & 0x07

	var rx []byte
	if fifoLen > 0 {
		rx, err = p.bus.ReadFIFO(int(fifoLen))
		if err != nil {
			return nil, 0, err
		}
	}

	if errReg&0x08 != 0 { // CollErr
		return rx, rxLastBits, ErrCollision
	}
	return rx, rxLastBits, nil
}

// TransceiveWithCRC appends ISO14443-A CRC-16 to send, transceives, and validates/strips
// CRC on responses >= 3 bytes (4-bit ACK/NACK frames are returned verbatim with rxLastBits=4).
func (p *PCD) TransceiveWithCRC(send []byte, timeout time.Duration) ([]byte, byte, error) {
	frame := AppendCRCA(send)
	rx, rxLastBits, err := p.Transceive(frame, 0, timeout)
	if err != nil {
		return rx, rxLastBits, err
	}
	if len(rx) == 1 && rxLastBits == 4 {
		return rx, rxLastBits, nil
	}
	if len(rx) < 3 {
		return rx, rxLastBits, nil
	}
	if !CheckCRCA(rx) {
		return nil, rxLastBits, ErrCRC
	}
	return rx[:len(rx)-2], 0, nil
}

// MFAuthent runs hardware Crypto1 authentication for block (cmd 0x60=KeyA, 0x61=KeyB).
func (p *PCD) MFAuthent(cmd, block byte, key [6]byte, uid4 [4]byte) error {
	// 3.0 ms hardware timeout (120 ticks * 25 us) gives safe margin for slower
	// MIFARE Classic cards/clones while avoiding 35 ms per wrong key.
	if err := p.setTimerTicks(120); err != nil {
		return err
	}
	if err := p.bus.WriteReg(regCommand, cmdIdle); err != nil {
		return err
	}
	if err := p.bus.WriteReg(regComIrq, 0x7F); err != nil {
		return err
	}
	if err := p.bus.WriteReg(regFIFOLevel, 0x80); err != nil {
		return err
	}
	buf := make([]byte, 12)
	buf[0] = cmd
	buf[1] = block
	copy(buf[2:8], key[:])
	copy(buf[8:12], uid4[:])
	if err := p.bus.WriteFIFO(buf); err != nil {
		return err
	}
	if err := p.bus.WriteReg(regCommand, cmdMFAuthent); err != nil {
		return err
	}

	deadline := time.Now().Add(40 * time.Millisecond)
	for {
		irq, err := p.bus.ReadReg(regComIrq)
		if err != nil {
			return err
		}
		if irq&0x10 != 0 { // IdleIRq
			break
		}
		if irq&0x01 != 0 { // TimerIRq
			return ErrAuthFailed
		}
		if time.Now().After(deadline) {
			_ = p.bus.WriteReg(regCommand, cmdIdle)
			return ErrAuthFailed
		}
	}

	st2, err := p.bus.ReadReg(regStatus2)
	if err != nil {
		return err
	}
	if st2&0x08 == 0 {
		return ErrAuthFailed
	}
	p.cryptoOn = true
	return nil
}

// transceiveFast sends a short RF command where only completion (RxIRq|IdleIRq)
// is needed, avoiding extra ErrorReg/FIFOLevel/ControlReg/FIFO reads.
func (p *PCD) transceiveFast(send []byte, txLastBits byte, ticks int) error {
	if err := p.setTimerTicks(ticks); err != nil {
		return err
	}
	if err := p.bus.WriteReg(regCommand, cmdIdle); err != nil {
		return err
	}
	if err := p.bus.WriteReg(regComIrq, 0x7F); err != nil {
		return err
	}
	if err := p.bus.WriteReg(regFIFOLevel, 0x80); err != nil {
		return err
	}
	if err := p.bus.WriteFIFO(send); err != nil {
		return err
	}
	if err := p.bus.WriteReg(regBitFraming, txLastBits&0x07); err != nil {
		return err
	}
	if err := p.bus.WriteReg(regCommand, cmdTransceive); err != nil {
		return err
	}
	if err := p.bus.WriteReg(regBitFraming, 0x80|(txLastBits&0x07)); err != nil {
		return err
	}
	deadline := time.Now().Add(35 * time.Millisecond)
	for {
		irq, err := p.bus.ReadReg(regComIrq)
		if err != nil {
			return err
		}
		if irq&0x30 != 0 { // RxIRq (0x20) or IdleIRq (0x10)
			_ = p.bus.WriteReg(regBitFraming, txLastBits&0x07)
			if irq&0x20 == 0 {
				return ErrNoTag
			}
			errReg, err := p.bus.ReadReg(regError)
			if err != nil {
				return err
			}
			if errReg&0x1B != 0 { // BufferOvfl | CollErr | ParityErr | ProtocolErr
				return ErrProtocol
			}
			fifoLen, err := p.bus.ReadReg(regFIFOLevel)
			if err != nil {
				return err
			}
			if fifoLen == 0 {
				return ErrNoTag
			}
			return nil
		}
		if irq&0x01 != 0 {
			_ = p.bus.WriteReg(regBitFraming, txLastBits&0x07)
			return ErrTimeout
		}
		if time.Now().After(deadline) {
			_ = p.bus.WriteReg(regCommand, cmdIdle)
			_ = p.bus.WriteReg(regBitFraming, txLastBits&0x07)
			return ErrTimeout
		}
	}
}

// CRCA computes the ISO/IEC 14443-3 Type A 16-bit CRC (little-endian [crcL, crcH]).
func CRCA(data []byte) [2]byte {
	crc := uint16(0x6363)
	for _, b := range data {
		b ^= byte(crc & 0xFF)
		b ^= b << 4
		bb := uint16(b)
		crc = (crc >> 8) ^ (bb << 8) ^ (bb << 3) ^ (bb >> 4)
	}
	return [2]byte{byte(crc & 0xFF), byte(crc >> 8)}
}

// AppendCRCA returns a copy of data with its 2-byte ISO14443-A CRC appended.
func AppendCRCA(data []byte) []byte {
	c := CRCA(data)
	out := make([]byte, len(data)+2)
	copy(out, data)
	out[len(data)] = c[0]
	out[len(data)+1] = c[1]
	return out
}

// CheckCRCA verifies that the trailing 2 bytes of frame match CRCA of the payload.
func CheckCRCA(frame []byte) bool {
	if len(frame) < 3 {
		return false
	}
	want := CRCA(frame[:len(frame)-2])
	return frame[len(frame)-2] == want[0] && frame[len(frame)-1] == want[1]
}
