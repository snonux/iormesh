package stacks

// pythonLine is the source line of the instruction at byte pos of a code
// object of Python 3.minor: PyCode_Addr2Line over co_lnotab (3.9),
// co_linetable (3.10) or the location table (3.11 and later). 0 means the
// instruction has no line, or the table's part for it was not received.
func pythonLine(minor int, table []byte, first, pos int32) int32 {
	if pos < 0 {
		return first // a frame that has not begun
	}
	switch {
	case minor <= 9:
		return lnotabLine(table, first, pos)
	case minor == 10:
		return linetableLine(table, first, pos)
	}
	return locationLine(table, first, pos)
}

// lnotabLine: pairs of an address step and a signed line step.
func lnotabLine(table []byte, first, pos int32) int32 {
	line, addr := first, int32(0)
	for i := 0; i+1 < len(table); i += 2 {
		addr += int32(table[i])
		if addr > pos {
			break
		}
		line += int32(int8(table[i+1]))
	}
	return line
}

// linetableLine: pairs of a range's length and the signed step to its line,
// -128 for a range without one.
func linetableLine(table []byte, first, pos int32) int32 {
	line, end := first, int32(0)
	for i := 0; i+1 < len(table); i += 2 {
		end += int32(table[i])
		step := int32(int8(table[i+1]))
		if step != -128 {
			line += step
		}
		if pos < end {
			if step == -128 {
				return 0
			}
			return line
		}
	}
	return 0
}

// Location codes of 3.11's table (Objects/locations.md): the rest hold
// columns and stay on the line.
const (
	locOneLine0  = 10
	locOneLine2  = 12
	locNoColumns = 13
	locLong      = 14
	locNone      = 15
)

// locationLine: entries whose first byte has the top bit set, a code in the
// next four and the range's length, in 2-byte units less one, in the last
// three.
func locationLine(table []byte, first, pos int32) int32 {
	line, end := first, int32(0)
	for i := 0; i < len(table); {
		head := table[i]
		i++
		end += (int32(head&7) + 1) * 2
		code := head >> 3 & 15
		switch {
		case code == locNoColumns || code == locLong:
			line += signedVarint(table[i:])
		case code >= locOneLine0 && code <= locOneLine2:
			line += int32(code - locOneLine0)
		}
		if pos < end {
			if code == locNone {
				return 0
			}
			return line
		}
		for i < len(table) && table[i]&0x80 == 0 {
			i++
		}
	}
	return 0
}

// signedVarint: 6 bits a byte, least first, 0x40 for more; the lowest bit is
// the sign.
func signedVarint(b []byte) int32 {
	var v uint32
	for i := 0; i < len(b) && i < 6; i++ {
		v |= uint32(b[i]&63) << (6 * i)
		if b[i]&64 == 0 {
			break
		}
	}
	if v&1 != 0 {
		return -int32(v >> 1)
	}
	return int32(v >> 1)
}
