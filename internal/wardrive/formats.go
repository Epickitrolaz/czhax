package wardrive

import (
	"bufio"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// writers owns the live export files. CSV and JSONL stream row by row; GPX and
// KML are rewritten from the observation store because they need a closed
// document.
type writers struct {
	mu      sync.Mutex
	base    string
	formats Formats
	files   []string

	csv      *os.File
	csvBuf   *bufio.Writer
	jsonl    *os.File
	jsonlBuf *bufio.Writer
}

func newWriters(base string, f Formats) (*writers, []string, error) {
	if !f.Any() {
		return nil, nil, fmt.Errorf("no output format selected")
	}
	w := &writers{base: base, formats: f}
	if f.CSV {
		path := base + ".csv"
		file, err := os.OpenFile(path, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o644)
		if err != nil {
			w.Close()
			return nil, nil, err
		}
		w.csv = file
		w.csvBuf = bufio.NewWriterSize(file, 8192)
		fmt.Fprintf(w.csvBuf, "WigleWifi-1.4,appRelease=CZHax,model=CardputerZero,release=linux,device=cpz,display=cardputerzero,board=cm0,brand=M5Stack,starred=*,subFile=*\n")
		fmt.Fprintf(w.csvBuf, "MAC,SSID,AuthMode,FirstSeen,Channel,RSSI,CurrentLatitude,CurrentLongitude,AltitudeMeters,AccuracyMeters,Type\n")
		_ = w.csvBuf.Flush()
		w.files = append(w.files, path)
	}
	if f.JSONL {
		path := base + ".jsonl"
		file, err := os.OpenFile(path, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o644)
		if err != nil {
			w.Close()
			return nil, nil, err
		}
		w.jsonl = file
		w.jsonlBuf = bufio.NewWriterSize(file, 8192)
		w.files = append(w.files, path)
	}
	return w, append([]string(nil), w.files...), nil
}

// row appends one observation to the streaming formats.
func (w *writers) row(o Observation) {
	if w == nil {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.csvBuf != nil && o.HasPos {
		// WiGLE has no notion of an unpositioned AP; those live in JSONL only.
		fmt.Fprintf(w.csvBuf, "%s,%s,%s,%s,%d,%d,%.6f,%.6f,%.0f,%.0f,WIFI\n",
			o.BSSID,
			csvField(o.SSID),
			csvField(o.Security),
			o.FirstSeen.Format("2006-01-02 15:04:05"),
			o.Channel,
			o.RSSI,
			o.Lat,
			o.Lon,
			o.AltM,
			accuracyMeters(o.RSSI),
		)
		_ = w.csvBuf.Flush()
	}
	if w.jsonlBuf != nil {
		payload, err := json.Marshal(o)
		if err == nil {
			_, _ = w.jsonlBuf.Write(payload)
			_ = w.jsonlBuf.WriteByte('\n')
			_ = w.jsonlBuf.Flush()
		}
	}
}

func accuracyMeters(rssi int) float64 {
	if rssi >= -50 {
		return 5
	}
	if rssi <= -95 {
		return 60
	}
	return float64(60 - (rssi+95)*55/45)
}

func csvField(v string) string {
	v = strings.TrimSpace(v)
	if v == "" {
		return ""
	}
	if strings.ContainsAny(v, ",\"\n") {
		return "\"" + strings.ReplaceAll(v, "\"", "\"\"") + "\""
	}
	return v
}

// writeMaps rewrites the GPX and KML documents from the observation store.
func (w *writers) writeMaps(obs []Observation) error {
	if w == nil {
		return nil
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	var firstErr error
	if w.formats.GPX {
		path := w.base + ".gpx"
		if err := os.WriteFile(path, []byte(gpxDocument(obs)), 0o644); err != nil && firstErr == nil {
			firstErr = err
		} else if err == nil && !containsPath(w.files, path) {
			w.files = append(w.files, path)
		}
	}
	if w.formats.KML {
		path := w.base + ".kml"
		if err := os.WriteFile(path, []byte(kmlDocument(obs)), 0o644); err != nil && firstErr == nil {
			firstErr = err
		} else if err == nil && !containsPath(w.files, path) {
			w.files = append(w.files, path)
		}
	}
	return firstErr
}

func containsPath(list []string, path string) bool {
	for _, p := range list {
		if p == path {
			return true
		}
	}
	return false
}

// Close flushes and closes the streaming exports.
func (w *writers) Close() error {
	if w == nil {
		return nil
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	var firstErr error
	if w.csvBuf != nil {
		if err := w.csvBuf.Flush(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	if w.csv != nil {
		if err := w.csv.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
		w.csv, w.csvBuf = nil, nil
	}
	if w.jsonlBuf != nil {
		if err := w.jsonlBuf.Flush(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	if w.jsonl != nil {
		if err := w.jsonl.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
		w.jsonl, w.jsonlBuf = nil, nil
	}
	return firstErr
}

// Files returns the export paths created so far.
func (w *writers) Files() []string {
	if w == nil {
		return nil
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]string(nil), w.files...)
}

func gpxDocument(obs []Observation) string {
	var b strings.Builder
	b.WriteString(xml.Header)
	b.WriteString(`<gpx version="1.1" creator="CZHax" xmlns="http://www.topografix.com/GPX/1/1">` + "\n")
	for _, o := range obs {
		if !o.HasPos {
			continue
		}
		name := o.SSID
		if name == "" {
			name = "<hidden>"
		}
		fmt.Fprintf(&b, ` <wpt lat="%.6f" lon="%.6f"><ele>%.1f</ele><time>%s</time><name>%s</name><desc>%s</desc></wpt>`+"\n",
			o.Lat, o.Lon, o.AltM, o.LastSeen.UTC().Format(time.RFC3339),
			xmlEscape(name), xmlEscape(waypointDesc(o)))
	}
	b.WriteString("</gpx>\n")
	return b.String()
}

func kmlDocument(obs []Observation) string {
	var b strings.Builder
	b.WriteString(xml.Header)
	b.WriteString(`<kml xmlns="http://www.opengis.net/kml/2.2"><Document><name>CZHax wardrive</name>` + "\n")
	for _, o := range obs {
		if !o.HasPos {
			continue
		}
		name := o.SSID
		if name == "" {
			name = "<hidden>"
		}
		fmt.Fprintf(&b, ` <Placemark><name>%s</name><description>%s</description><Point><coordinates>%.6f,%.6f,%.0f</coordinates></Point></Placemark>`+"\n",
			xmlEscape(name), xmlEscape(waypointDesc(o)), o.Lon, o.Lat, o.AltM)
	}
	b.WriteString("</Document></kml>\n")
	return b.String()
}

func waypointDesc(o Observation) string {
	return fmt.Sprintf("%s · %d dBm · ch %d · %s · %dx", o.BSSID, o.RSSI, o.Channel, o.Security, o.Sightings)
}

func xmlEscape(v string) string {
	var buf strings.Builder
	if err := xml.EscapeText(&buf, []byte(v)); err != nil {
		return v
	}
	return buf.String()
}

// BaseName returns the file name stem of a session prefix.
func BaseName(base string) string { return filepath.Base(base) }
