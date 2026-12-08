package subghz

// GDOEdge is one captured transition of the CC1101 GDO0 line.
type GDOEdge struct {
	TimeNS uint64
	Rising bool
}

// EdgesToRaw converts an edge stream into Flipper-style signed microsecond
// durations: positive = carrier on, negative = carrier off.
func EdgesToRaw(edges []GDOEdge) []int32 {
	if len(edges) < 2 {
		return nil
	}
	raw := make([]int32, 0, len(edges)-1)
	for i := 1; i < len(edges); i++ {
		dt := int64(edges[i].TimeNS) - int64(edges[i-1].TimeNS)
		if dt <= 0 {
			continue
		}
		us := int32((dt + 500) / 1000)
		if us <= 0 {
			us = 1
		}
		if !edges[i-1].Rising {
			us = -us
		}
		raw = append(raw, us)
	}
	return raw
}

// RawDurationUS returns the total absolute duration of a raw pulse list.
func RawDurationUS(raw []int32) int64 {
	var total int64
	for _, v := range raw {
		if v < 0 {
			total -= int64(v)
		} else {
			total += int64(v)
		}
	}
	return total
}

// TrimRaw trims leading/trailing silence so a captured burst stays compact.
func TrimRaw(raw []int32) []int32 {
	start, end := 0, len(raw)
	for start < end && raw[start] < 0 {
		start++
	}
	for end > start && raw[end-1] < 0 {
		end--
	}
	return raw[start:end]
}

// RawMinPulseUS returns the shortest positive pulse in a raw capture, used to
// pick the OOK replay bit period.
func RawMinPulseUS(raw []int32) int32 {
	best := int32(0)
	for _, v := range raw {
		if v <= 0 {
			continue
		}
		if best == 0 || v < best {
			best = v
		}
	}
	return best
}
