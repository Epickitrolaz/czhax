package subghz

import (
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"
)

// nRF24L01+ SPI commands & registers.
const (
	nrfCmdRRegister    = 0x00
	nrfCmdWRegister    = 0x20
	nrfCmdRRXPayload   = 0x61
	nrfCmdWTXPayload   = 0xA0
	nrfCmdFlushTX      = 0xE1
	nrfCmdFlushRX      = 0xE2
	nrfCmdRRXPLWidth   = 0x60
	nrfCmdWTXNoACK     = 0xB0

	nrfRegConfig     = 0x00
	nrfRegEnAA       = 0x01
	nrfRegEnRXAddr   = 0x02
	nrfRegSetupAW    = 0x03
	nrfRegSetupRetr  = 0x04
	nrfRegRFCh       = 0x05
	nrfRegRFSetup    = 0x06
	nrfRegStatus     = 0x07
	nrfRegObserveTX  = 0x08
	nrfRegRPD        = 0x09
	nrfRegRXAddrP0   = 0x0A
	nrfRegTXAddr     = 0x10
	nrfRegRXPwP0     = 0x11
	nrfRegFIFOStatus = 0x17
	nrfRegFeature    = 0x1D
)

// NRF24Rate selects air data rate.
type NRF24Rate int

const (
	NRFRate1Mbps NRF24Rate = iota
	NRFRate2Mbps
	NRFRate250kbps
)

func (r NRF24Rate) String() string {
	switch r {
	case NRFRate2Mbps:
		return "2M"
	case NRFRate250kbps:
		return "250K"
	default:
		return "1M"
	}
}

func (r NRF24Rate) rfSetupBits() byte {
	switch r {
	case NRFRate2Mbps:
		return 0x08
	case NRFRate250kbps:
		return 0x20
	default:
		return 0x00
	}
}

// NRF24Power selects PA output power.
type NRF24Power int

const (
	NRFPowerMin NRF24Power = iota // -18 dBm
	NRFPowerLow                   // -12 dBm
	NRFPowerHigh                  // -6 dBm
	NRFPowerMax                   // 0 dBm
)

func (p NRF24Power) String() string {
	switch p {
	case NRFPowerLow:
		return "-12 dBm"
	case NRFPowerHigh:
		return "-6 dBm"
	case NRFPowerMax:
		return "0 dBm"
	default:
		return "-18 dBm"
	}
}

func (p NRF24Power) rfSetupBits() byte {
	return byte(p&0x3) << 1
}

// NRF24Config stores user-editable nRF24L01+ radio settings.
type NRF24Config struct {
	Channel    int
	Rate       NRF24Rate
	Power      NRF24Power
	AutoACK    bool
	AddrHex    string
	PayloadHex string
	PayloadLen int
}

// DefaultNRF24Config returns safe defaults (ch 75 = 2475 MHz, 1 Mbps, PA_MIN, no-ACK).
func DefaultNRF24Config() NRF24Config {
	return NRF24Config{
		Channel:    75,
		Rate:       NRFRate1Mbps,
		Power:      NRFPowerMin,
		AutoACK:    false,
		AddrHex:    "E7E7E7E7E7",
		PayloadHex: "A5A5A5A5A5A5A5A5",
		PayloadLen: 16,
	}
}

// NRF24Info summarizes identification and register snapshot.
type NRF24Info struct {
	Present    bool
	AddrP0     [5]byte
	Config     byte
	EnAA       byte
	RFCh       byte
	RFSetup    byte
	Status     byte
	FIFOStatus byte
}

// NRF24Packet holds one received nRF24 payload.
type NRF24Packet struct {
	Time    time.Time
	Channel int
	Payload []byte
}

// NRF24TXResult summarizes one transmit call.
type NRF24TXResult struct {
	FIFOPre   byte
	FIFOPost  byte
	Status    byte
	ObserveTX byte
	TXDone    bool
	MaxRT     bool
}

func nrfReadReg(bus Bus, reg byte) (byte, error) {
	rx, err := bus.Transfer(RadioNRF24, NRF24SPIHz, []byte{nrfCmdRRegister | (reg & 0x1F), 0x00})
	if err != nil {
		return 0, err
	}
	if len(rx) < 2 {
		return 0, errors.New("short nRF24 SPI response")
	}
	return rx[1], nil
}

func nrfReadBytes(bus Bus, reg byte, n int) ([]byte, error) {
	tx := make([]byte, 1+n)
	tx[0] = nrfCmdRRegister | (reg & 0x1F)
	rx, err := bus.Transfer(RadioNRF24, NRF24SPIHz, tx)
	if err != nil {
		return nil, err
	}
	if len(rx) < 1+n {
		return nil, errors.New("short nRF24 multi-byte response")
	}
	return rx[1:], nil
}

func nrfWriteReg(bus Bus, reg, val byte) error {
	_, err := bus.Transfer(RadioNRF24, NRF24SPIHz, []byte{nrfCmdWRegister | (reg & 0x1F), val})
	return err
}

func nrfWriteBytes(bus Bus, reg byte, data []byte) error {
	tx := make([]byte, 1+len(data))
	tx[0] = nrfCmdWRegister | (reg & 0x1F)
	copy(tx[1:], data)
	_, err := bus.Transfer(RadioNRF24, NRF24SPIHz, tx)
	return err
}

func nrfCmd(bus Bus, cmd byte) error {
	_, err := bus.Transfer(RadioNRF24, NRF24SPIHz, []byte{cmd})
	return err
}

// ParseHexBytes parses hex strings (spaces/colons allowed) into up to maxLen bytes.
func ParseHexBytes(s string, maxLen int) ([]byte, error) {
	clean := strings.NewReplacer(" ", "", ":", "", "-", "").Replace(strings.TrimSpace(s))
	if clean == "" {
		return nil, errors.New("empty hex")
	}
	if len(clean)%2 != 0 {
		clean = "0" + clean
	}
	b, err := hex.DecodeString(clean)
	if err != nil {
		return nil, err
	}
	if maxLen > 0 && len(b) > maxLen {
		b = b[:maxLen]
	}
	return b, nil
}

func parseAddr5(s string) [5]byte {
	var out = [5]byte{0xE7, 0xE7, 0xE7, 0xE7, 0xE7}
	b, err := ParseHexBytes(s, 5)
	if err != nil || len(b) != 5 {
		return out
	}
	copy(out[:], b)
	return out
}

// ProbeNRF24 verifies register responsiveness on the nRF24L01+ without transmitting.
func ProbeNRF24(bus Bus) (NRF24Info, error) {
	var info NRF24Info
	_ = bus.SetCE(false)

	addr, err := nrfReadBytes(bus, nrfRegRXAddrP0, 5)
	if err != nil {
		return info, err
	}
	copy(info.AddrP0[:], addr)

	// nRF24 has no ID register; verify CONFIG accepts PWR_UP toggle or matches sane state.
	origCfg, err := nrfReadReg(bus, nrfRegConfig)
	if err != nil {
		return info, err
	}
	enAA, err := nrfReadReg(bus, nrfRegEnAA)
	if err != nil {
		return info, err
	}
	rfCh, err := nrfReadReg(bus, nrfRegRFCh)
	if err != nil {
		return info, err
	}
	rfSetup, err := nrfReadReg(bus, nrfRegRFSetup)
	if err != nil {
		return info, err
	}
	st, err := nrfReadReg(bus, nrfRegStatus)
	if err != nil {
		return info, err
	}
	fifo, err := nrfReadReg(bus, nrfRegFIFOStatus)
	if err != nil {
		return info, err
	}

	// Probe write/readback on RF_CH with a safe non-TX toggle if all-zero or all-FF.
	allZero := origCfg == 0 && enAA == 0 && rfCh == 0 && st == 0
	allFF := origCfg == 0xFF && enAA == 0xFF && st == 0xFF
	if allZero || allFF {
		return info, fmt.Errorf("nRF24 bus returned 0x%02X/0x%02X (not present)", origCfg, st)
	}

	testCh := byte(75)
	if rfCh == 75 {
		testCh = 2
	}
	if err := nrfWriteReg(bus, nrfRegRFCh, testCh); err != nil {
		return info, err
	}
	rb, err := nrfReadReg(bus, nrfRegRFCh)
	_ = nrfWriteReg(bus, nrfRegRFCh, rfCh)
	if err != nil {
		return info, err
	}
	if rb != testCh {
		return info, fmt.Errorf("nRF24 write check failed (wrote 0x%02X, read 0x%02X)", testCh, rb)
	}

	info.Present = true
	info.Config = origCfg
	info.EnAA = enAA
	info.RFCh = rfCh
	info.RFSetup = rfSetup
	info.Status = st
	info.FIFOStatus = fifo
	return info, nil
}

// ScanNRF24Channels sweeps [startCh, endCh] in RX mode and returns RPD hit percentage (0..100) per channel.
func ScanNRF24Channels(bus Bus, startCh, endCh, samplesPerCh int) ([]int, error) {
	if startCh < 0 {
		startCh = 0
	}
	if endCh > 125 {
		endCh = 125
	}
	if endCh < startCh {
		endCh = startCh
	}
	if samplesPerCh <= 0 {
		samplesPerCh = 24
	}

	if err := bus.Open(); err != nil {
		return nil, err
	}
	defer func() {
		_ = bus.SetCE(false)
		_ = nrfWriteReg(bus, nrfRegConfig, 0x08)
		_ = bus.Close()
	}()

	if _, err := ProbeNRF24(bus); err != nil {
		return nil, err
	}
	if err := nrfWriteReg(bus, nrfRegEnAA, 0x00); err != nil {
		return nil, err
	}
	if err := nrfWriteReg(bus, nrfRegRFSetup, 0x0F); err != nil {
		return nil, err
	}
	if err := nrfWriteReg(bus, nrfRegConfig, 0x0F); err != nil { // PWR_UP=1, PRIM_RX=1
		return nil, err
	}
	time.Sleep(3 * time.Millisecond)

	out := make([]int, 0, endCh-startCh+1)
	for ch := startCh; ch <= endCh; ch++ {
		if err := bus.SetCE(false); err != nil {
			return nil, err
		}
		if err := nrfWriteReg(bus, nrfRegRFCh, byte(ch)); err != nil {
			return nil, err
		}
		if err := bus.SetCE(true); err != nil {
			return nil, err
		}
		time.Sleep(250 * time.Microsecond)

		hits := 0
		for s := 0; s < samplesPerCh; s++ {
			rpd, err := nrfReadReg(bus, nrfRegRPD)
			if err != nil {
				return nil, err
			}
			if rpd&1 != 0 {
				hits++
			}
		}
		out = append(out, hits*100/samplesPerCh)
	}
	return out, nil
}

// StartNRF24RX configures the nRF24L01+ to listen on cfg.Channel/AddrHex and raises CE.
func StartNRF24RX(bus Bus, cfg NRF24Config) error {
	ch := clampNRFCh(cfg.Channel)
	plen := cfg.PayloadLen
	if plen < 1 || plen > 32 {
		plen = 16
	}
	addr := parseAddr5(cfg.AddrHex)

	if err := bus.SetCE(false); err != nil {
		return err
	}
	if err := nrfWriteReg(bus, nrfRegConfig, 0x08); err != nil {
		return err
	}
	time.Sleep(2 * time.Millisecond)
	_ = nrfCmd(bus, nrfCmdFlushRX)
	_ = nrfWriteReg(bus, nrfRegStatus, 0x70)
	enAA := byte(0x00)
	if cfg.AutoACK {
		enAA = 0x01
	}
	if err := nrfWriteReg(bus, nrfRegEnAA, enAA); err != nil {
		return err
	}
	if err := nrfWriteReg(bus, nrfRegEnRXAddr, 0x01); err != nil {
		return err
	}
	if err := nrfWriteReg(bus, nrfRegSetupAW, 0x03); err != nil {
		return err
	}
	if err := nrfWriteReg(bus, nrfRegRFCh, byte(ch)); err != nil {
		return err
	}
	if err := nrfWriteReg(bus, nrfRegRFSetup, cfg.Rate.rfSetupBits()|0x01); err != nil {
		return err
	}
	if err := nrfWriteBytes(bus, nrfRegRXAddrP0, addr[:]); err != nil {
		return err
	}
	if err := nrfWriteReg(bus, nrfRegRXPwP0, byte(plen)); err != nil {
		return err
	}
	if err := nrfWriteReg(bus, nrfRegConfig, 0x0F); err != nil { // PWR_UP=1, CRCO=1, PRIM_RX=1
		return err
	}
	time.Sleep(3 * time.Millisecond)
	return bus.SetCE(true)
}

// PollNRF24RX drains any queued RX FIFO frames and reports (packets, rpdBit, err).
func PollNRF24RX(bus Bus, cfg NRF24Config) ([]NRF24Packet, int, error) {
	rpd, err := nrfReadReg(bus, nrfRegRPD)
	if err != nil {
		return nil, 0, err
	}
	plen := cfg.PayloadLen
	if plen < 1 || plen > 32 {
		plen = 16
	}
	var pkts []NRF24Packet
	for i := 0; i < 3; i++ {
		fifo, err := nrfReadReg(bus, nrfRegFIFOStatus)
		if err != nil {
			return pkts, int(rpd & 1), err
		}
		if fifo&0x01 != 0 { // RX_EMPTY
			break
		}
		tx := make([]byte, 1+plen)
		tx[0] = nrfCmdRRXPayload
		rx, err := bus.Transfer(RadioNRF24, NRF24SPIHz, tx)
		if err != nil {
			return pkts, int(rpd & 1), err
		}
		pkts = append(pkts, NRF24Packet{
			Time:    time.Now(),
			Channel: clampNRFCh(cfg.Channel),
			Payload: rx[1:],
		})
	}
	_ = nrfWriteReg(bus, nrfRegStatus, 0x40) // clear RX_DR
	return pkts, int(rpd & 1), nil
}

// StopNRF24 drops CE, clears flags, and powers down the nRF24L01+.
func StopNRF24(bus Bus) {
	_ = bus.SetCE(false)
	_ = nrfWriteReg(bus, nrfRegStatus, 0x70)
	_ = nrfCmd(bus, nrfCmdFlushRX)
	_ = nrfCmd(bus, nrfCmdFlushTX)
	_ = nrfWriteReg(bus, nrfRegConfig, 0x08)
}

// SendNRF24Packet transmits one Enhanced ShockBurst frame with the given config.
func SendNRF24Packet(bus Bus, cfg NRF24Config, payload []byte) (NRF24TXResult, error) {
	var res NRF24TXResult
	if len(payload) == 0 {
		payload = []byte{0xA5, 0xA5, 0xA5, 0xA5, 0xA5, 0xA5, 0xA5, 0xA5}
	}
	if len(payload) > 32 {
		payload = payload[:32]
	}

	if err := bus.Open(); err != nil {
		return res, err
	}
	defer func() {
		StopNRF24(bus)
		_ = bus.Close()
	}()

	if _, err := ProbeNRF24(bus); err != nil {
		return res, err
	}

	ch := clampNRFCh(cfg.Channel)
	addr := parseAddr5(cfg.AddrHex)
	enAA := byte(0x00)
	retr := byte(0x00)
	if cfg.AutoACK {
		enAA = 0x3F
		retr = 0x03
	}

	_ = bus.SetCE(false)
	_ = nrfWriteReg(bus, nrfRegConfig, 0x08)
	time.Sleep(2 * time.Millisecond)
	_ = nrfCmd(bus, nrfCmdFlushTX)
	_ = nrfWriteReg(bus, nrfRegStatus, 0x70)
	_ = nrfWriteReg(bus, nrfRegEnAA, enAA)
	_ = nrfWriteReg(bus, nrfRegEnRXAddr, 0x3F)
	_ = nrfWriteReg(bus, nrfRegSetupAW, 0x03)
	_ = nrfWriteReg(bus, nrfRegSetupRetr, retr)
	_ = nrfWriteReg(bus, nrfRegRFCh, byte(ch))
	_ = nrfWriteReg(bus, nrfRegRFSetup, cfg.Rate.rfSetupBits()|cfg.Power.rfSetupBits())
	_ = nrfWriteBytes(bus, nrfRegTXAddr, addr[:])
	_ = nrfWriteBytes(bus, nrfRegRXAddrP0, addr[:])
	if err := nrfWriteReg(bus, nrfRegConfig, 0x0E); err != nil { // PWR_UP=1, CRCO=1, PRIM_RX=0
		return res, err
	}
	time.Sleep(5 * time.Millisecond)

	tx := make([]byte, 1+len(payload))
	tx[0] = nrfCmdWTXPayload
	copy(tx[1:], payload)
	if _, err := bus.Transfer(RadioNRF24, NRF24SPIHz, tx); err != nil {
		return res, err
	}

	res.FIFOPre, _ = nrfReadReg(bus, nrfRegFIFOStatus)
	if err := bus.SetCE(true); err != nil {
		return res, err
	}
	time.Sleep(5 * time.Millisecond)
	_ = bus.SetCE(false)
	time.Sleep(1 * time.Millisecond)

	res.Status, _ = nrfReadReg(bus, nrfRegStatus)
	res.FIFOPost, _ = nrfReadReg(bus, nrfRegFIFOStatus)
	res.ObserveTX, _ = nrfReadReg(bus, nrfRegObserveTX)
	res.TXDone = res.Status&0x20 != 0
	res.MaxRT = res.Status&0x10 != 0
	return res, nil
}

func clampNRFCh(ch int) int {
	if ch < 0 {
		return 0
	}
	if ch > 125 {
		return 125
	}
	return ch
}
