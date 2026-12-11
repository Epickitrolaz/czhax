package nfc

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"strings"
	"unicode/utf16"
)

var ndefURIPrefixes = []string{
	"",
	"http://www.",
	"https://www.",
	"http://",
	"https://",
	"tel:",
	"mailto:",
	"ftp://anonymous:anonymous@",
	"ftp://ftp.",
	"ftps://",
	"sftp://",
	"smb://",
	"nfs://",
	"ftp://",
	"dav://",
	"news:",
	"telnet://",
	"imap:",
	"rtsp://",
	"urn:",
	"pop:",
	"sip:",
	"sips:",
	"tftp:",
	"btspp://",
	"btl2cap://",
	"btgoep://",
	"tcpobex://",
	"irdaobex://",
	"file://",
	"urn:epc:id:",
	"urn:epc:tag:",
	"urn:epc:pat:",
	"urn:epc:raw:",
	"urn:epc:",
	"urn:nfc:",
}

// ParseType2NDEF extracts NDEF TLV (0x03) from Type 2 user memory (starting at page 4).
func ParseType2NDEF(userMem []byte) (NDEFMessage, bool) {
	i := 0
	for i < len(userMem) {
		tag := userMem[i]
		i++
		switch tag {
		case 0x00: // NULL TLV
			continue
		case 0xFE: // Terminator TLV
			return NDEFMessage{}, false
		case 0x03: // NDEF Message TLV
			if i >= len(userMem) {
				return NDEFMessage{}, false
			}
			l := int(userMem[i])
			i++
			if l == 0xFF {
				if i+2 > len(userMem) {
					return NDEFMessage{}, false
				}
				l = int(userMem[i])<<8 | int(userMem[i+1])
				i += 2
			}
			if l <= 0 || i+l > len(userMem) {
				if i < len(userMem) && l > 0 {
					l = len(userMem) - i
				} else {
					return NDEFMessage{}, false
				}
			}
			raw := userMem[i : i+l]
			recs := ParseNDEFRecords(raw)
			if len(recs) == 0 {
				return NDEFMessage{}, false
			}
			return NDEFMessage{RawLen: l, Records: recs}, true
		default:
			if i >= len(userMem) {
				return NDEFMessage{}, false
			}
			l := int(userMem[i])
			i++
			if l == 0xFF {
				if i+2 > len(userMem) {
					return NDEFMessage{}, false
				}
				l = int(userMem[i])<<8 | int(userMem[i+1])
				i += 2
			}
			i += l
		}
	}
	return NDEFMessage{}, false
}

// ParseNDEFRecords decodes a raw NDEF message byte slice into records.
func ParseNDEFRecords(raw []byte) []NDEFRecord {
	var out []NDEFRecord
	i := 0
	for i < len(raw) {
		hdr := raw[i]
		i++
		me := hdr&0x40 != 0
		sr := hdr&0x10 != 0
		il := hdr&0x08 != 0
		tnf := hdr & 0x07

		if i >= len(raw) {
			break
		}
		typeLen := int(raw[i])
		i++

		var payloadLen int
		if sr {
			if i >= len(raw) {
				break
			}
			payloadLen = int(raw[i])
			i++
		} else {
			if i+4 > len(raw) {
				break
			}
			payloadLen = int(binary.BigEndian.Uint32(raw[i : i+4]))
			i += 4
		}

		idLen := 0
		if il {
			if i >= len(raw) {
				break
			}
			idLen = int(raw[i])
			i++
		}

		if i+typeLen+idLen+payloadLen > len(raw) {
			break
		}
		recType := string(raw[i : i+typeLen])
		i += typeLen
		recID := string(raw[i : i+idLen])
		i += idLen
		payload := append([]byte(nil), raw[i:i+payloadLen]...)
		i += payloadLen

		out = append(out, NDEFRecord{
			TNF:     tnf,
			Type:    recType,
			ID:      recID,
			Summary: summarizeNDEFRecord(tnf, recType, payload),
			Payload: payload,
		})
		if me {
			break
		}
	}
	return out
}

func summarizeNDEFRecord(tnf byte, recType string, payload []byte) string {
	switch tnf {
	case 0x01: // NFC Forum Well-Known Type
		switch recType {
		case "U":
			if len(payload) == 0 {
				return "URI: (empty)"
			}
			code := int(payload[0])
			prefix := ""
			if code < len(ndefURIPrefixes) {
				prefix = ndefURIPrefixes[code]
			}
			return prefix + string(payload[1:])
		case "T":
			if len(payload) == 0 {
				return "Text: (empty)"
			}
			status := payload[0]
			langLen := int(status & 0x3F)
			if 1+langLen > len(payload) {
				return string(payload)
			}
			lang := string(payload[1 : 1+langLen])
			txtBytes := payload[1+langLen:]
			var txt string
			if status&0x80 != 0 && len(txtBytes)%2 == 0 {
				u16 := make([]uint16, len(txtBytes)/2)
				for j := range u16 {
					u16[j] = binary.BigEndian.Uint16(txtBytes[j*2 : j*2+2])
				}
				txt = string(utf16.Decode(u16))
			} else {
				txt = string(txtBytes)
			}
			if lang != "" {
				return fmt.Sprintf("[%s] %s", lang, txt)
			}
			return txt
		case "Sp":
			sub := ParseNDEFRecords(payload)
			parts := make([]string, 0, len(sub))
			for _, s := range sub {
				parts = append(parts, s.Summary)
			}
			if len(parts) > 0 {
				return "SmartPoster: " + strings.Join(parts, " | ")
			}
			return fmt.Sprintf("SmartPoster (%dB)", len(payload))
		}
	case 0x02: // Media Type (MIME)
		if strings.EqualFold(recType, "application/vnd.wfa.wsc") {
			if summary := parseWSCWiFi(payload); summary != "" {
				return summary
			}
		}
		if strings.HasPrefix(recType, "text/") {
			return fmt.Sprintf("%s: %s", recType, strings.TrimSpace(string(payload)))
		}
		return fmt.Sprintf("%s (%dB)", recType, len(payload))
	case 0x04: // External Type
		if recType == "android.com:pkg" {
			return "Android App: " + string(payload)
		}
		return fmt.Sprintf("%s: %s", recType, strings.TrimSpace(string(payload)))
	}
	return fmt.Sprintf("TNF=%d %s (%dB)", tnf, recType, len(payload))
}

func parseWSCWiFi(b []byte) string {
	var ssid, key string
	walkWSC := func(buf []byte, fn func(tag uint16, val []byte)) {
		i := 0
		for i+4 <= len(buf) {
			t := binary.BigEndian.Uint16(buf[i : i+2])
			l := int(binary.BigEndian.Uint16(buf[i+2 : i+4]))
			i += 4
			if i+l > len(buf) {
				break
			}
			fn(t, buf[i:i+l])
			i += l
		}
	}
	walkWSC(b, func(tag uint16, val []byte) {
		switch tag {
		case 0x100E: // Credential container
			walkWSC(val, func(ct uint16, cv []byte) {
				switch ct {
				case 0x1045:
					ssid = string(cv)
				case 0x1027:
					key = string(cv)
				}
			})
		case 0x1045:
			ssid = string(val)
		case 0x1027:
			key = string(val)
		}
	})
	if ssid == "" && key == "" {
		return ""
	}
	if key != "" {
		return fmt.Sprintf("WiFi: %s / %s", ssid, key)
	}
	return fmt.Sprintf("WiFi: %s (Open)", ssid)
}

// WrapType2TLV wraps a raw NDEF message into a Type 2 Tag TLV payload (03 len msg FE).
func WrapType2TLV(ndefMsg []byte) []byte {
	var out bytes.Buffer
	out.WriteByte(0x03)
	if len(ndefMsg) < 0xFF {
		out.WriteByte(byte(len(ndefMsg)))
	} else {
		out.WriteByte(0xFF)
		out.WriteByte(byte(len(ndefMsg) >> 8))
		out.WriteByte(byte(len(ndefMsg)))
	}
	out.Write(ndefMsg)
	out.WriteByte(0xFE)
	return out.Bytes()
}

func buildNDEFRecord(tnf byte, recType string, payload []byte) []byte {
	sr := len(payload) <= 255
	hdr := byte(0x80|0x40) | (tnf & 0x07) // MB=1, ME=1
	if sr {
		hdr |= 0x10
	}
	var out bytes.Buffer
	out.WriteByte(hdr)
	out.WriteByte(byte(len(recType)))
	if sr {
		out.WriteByte(byte(len(payload)))
	} else {
		var l [4]byte
		binary.BigEndian.PutUint32(l[:], uint32(len(payload)))
		out.Write(l[:])
	}
	out.WriteString(recType)
	out.Write(payload)
	return out.Bytes()
}

// BuildNDEFURI encodes a URI into a Type-2 TLV payload ready to write at page 4.
func BuildNDEFURI(uri string) []byte {
	uri = strings.TrimSpace(uri)
	bestIdx := 0
	bestLen := 0
	for i := 1; i < len(ndefURIPrefixes); i++ {
		p := ndefURIPrefixes[i]
		if strings.HasPrefix(uri, p) && len(p) > bestLen {
			bestIdx = i
			bestLen = len(p)
		}
	}
	payload := append([]byte{byte(bestIdx)}, []byte(uri[bestLen:])...)
	return WrapType2TLV(buildNDEFRecord(0x01, "U", payload))
}

// BuildNDEFText encodes a UTF-8 Text NDEF record into a Type-2 TLV payload.
func BuildNDEFText(lang, text string) []byte {
	if lang == "" {
		lang = "en"
	}
	if len(lang) > 63 {
		lang = lang[:63]
	}
	payload := make([]byte, 0, 1+len(lang)+len(text))
	payload = append(payload, byte(len(lang)))
	payload = append(payload, []byte(lang)...)
	payload = append(payload, []byte(text)...)
	return WrapType2TLV(buildNDEFRecord(0x01, "T", payload))
}

// BuildNDEFWiFi encodes a WiFi Simple Config NDEF credential into a Type-2 TLV payload.
func BuildNDEFWiFi(ssid, key string) []byte {
	var cred bytes.Buffer
	writeTLV := func(buf *bytes.Buffer, tag uint16, val []byte) {
		var hdr [4]byte
		binary.BigEndian.PutUint16(hdr[0:2], tag)
		binary.BigEndian.PutUint16(hdr[2:4], uint16(len(val)))
		buf.Write(hdr[:])
		buf.Write(val)
	}
	writeTLV(&cred, 0x1026, []byte{0x01})                 // Network Index
	writeTLV(&cred, 0x1045, []byte(ssid))                 // SSID
	if key == "" {
		writeTLV(&cred, 0x1003, []byte{0x00, 0x01})       // Auth: Open
		writeTLV(&cred, 0x100F, []byte{0x00, 0x01})       // Enc: None
	} else {
		writeTLV(&cred, 0x1003, []byte{0x00, 0x20})       // Auth: WPA2-Personal
		writeTLV(&cred, 0x100F, []byte{0x00, 0x08})       // Enc: AES
		writeTLV(&cred, 0x1027, []byte(key))              // Network Key
	}
	writeTLV(&cred, 0x1020, []byte{0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF}) // MAC

	var wsc bytes.Buffer
	writeTLV(&wsc, 0x100E, cred.Bytes())
	return WrapType2TLV(buildNDEFRecord(0x02, "application/vnd.wfa.wsc", wsc.Bytes()))
}
