package ehframe

import "encoding/binary"

// Pointer encodings (DW_EH_PE_*).
const (
	peUdata4  = 0x03
	peSdata4  = 0x0b
	pePcrel   = 0x10
	peDatarel = 0x30
	peOmit    = 0xff
)

// ruleKind is how a caller's register is found.
type ruleKind uint8

const (
	ruleSame      ruleKind = iota // unchanged; also the default
	ruleUndefined                 // lost
	ruleOffset                    // at CFA + off
	ruleValOffset                 // is CFA + off
	ruleRegister                  // in register off
	ruleExpr                      // at the expression's value
	ruleValExpr                   // is the expression's value
)

type rule struct {
	kind ruleKind
	off  int64
	expr []byte
}

// row is the rules in force at one address: the CFA, the stack pointer
// before the call, and each register's.
type row struct {
	cfaReg  int
	cfaOff  int64
	cfaExpr []byte
	regs    [Regs]rule
}

// clone copies the rules; expressions are shared, they never change.
func (r *row) clone() *row {
	c := *r
	return &c
}

func (r *row) cfaValue(regs *Registers, mem Memory) (uint64, bool) {
	if r.cfaExpr != nil {
		return evaluate(r.cfaExpr, nil, regs, mem)
	}
	v, ok := regs.Get(r.cfaReg)
	return v + uint64(r.cfaOff), ok
}

func (u rule) value(i int, cfa uint64, regs *Registers, mem Memory) (uint64, bool) {
	switch u.kind {
	case ruleSame:
		return regs.Get(i)
	case ruleOffset:
		return mem(cfa + uint64(u.off))
	case ruleValOffset:
		return cfa + uint64(u.off), true
	case ruleRegister:
		return regs.Get(int(u.off))
	case ruleExpr:
		addr, ok := evaluate(u.expr, []uint64{cfa}, regs, mem)
		if !ok {
			return 0, false
		}
		return mem(addr)
	case ruleValExpr:
		return evaluate(u.expr, []uint64{cfa}, regs, mem)
	}
	return 0, false
}

// cursor reads a byte slice at virtual address addr; a read past the end
// sets bad and gives zeros.
type cursor struct {
	b    []byte
	off  int
	addr uint64
	bad  bool
}

func (c *cursor) take(n int) []byte {
	if c.bad || n < 0 || n > len(c.b)-c.off {
		c.bad = true
		return nil
	}
	b := c.b[c.off : c.off+n]
	c.off += n
	return b
}

func (c *cursor) u8() byte {
	if b := c.take(1); b != nil {
		return b[0]
	}
	return 0
}

func (c *cursor) u16() uint16 {
	if b := c.take(2); b != nil {
		return binary.LittleEndian.Uint16(b)
	}
	return 0
}

func (c *cursor) u32() uint32 {
	if b := c.take(4); b != nil {
		return binary.LittleEndian.Uint32(b)
	}
	return 0
}

func (c *cursor) u64() uint64 {
	if b := c.take(8); b != nil {
		return binary.LittleEndian.Uint64(b)
	}
	return 0
}

func (c *cursor) uleb() uint64 {
	var v uint64
	for shift := 0; shift < 70; shift += 7 {
		b := c.u8()
		if shift < 64 {
			v |= uint64(b&0x7f) << shift
		}
		if b < 0x80 {
			return v
		}
	}
	c.bad = true
	return 0
}

func (c *cursor) sleb() int64 {
	var v int64
	for shift := 0; shift < 70; shift += 7 {
		b := c.u8()
		if shift < 64 {
			v |= int64(b&0x7f) << shift
		}
		if b < 0x80 {
			if shift+7 < 64 && b&0x40 != 0 {
				v |= -1 << (shift + 7)
			}
			return v
		}
	}
	c.bad = true
	return 0
}

// pointer reads an encoded pointer; dataAddr is what "datarel" is relative
// to. An indirect one is returned as the address of the pointer: only
// personality routines use it, and nobody here calls them.
func (c *cursor) pointer(enc byte, dataAddr uint64) uint64 {
	if enc == peOmit {
		return 0
	}
	at := c.addr + uint64(c.off)
	var v uint64
	switch enc & 0x0f {
	case 0x00, 0x04, 0x0c:
		v = c.u64()
	case 0x01:
		v = c.uleb()
	case 0x02:
		v = uint64(c.u16())
	case peUdata4:
		v = uint64(c.u32())
	case 0x09:
		v = uint64(c.sleb())
	case 0x0a:
		v = uint64(int64(int16(c.u16())))
	case peSdata4:
		v = uint64(int64(int32(c.u32())))
	default:
		c.bad = true
	}
	switch enc & 0x70 {
	case 0:
	case pePcrel:
		v += at
	case peDatarel:
		v += dataAddr
	default:
		c.bad = true
	}
	return v
}

// record returns a cursor over the CIE or FDE at address at, its length word
// and, for a CIE, everything behind it included.
func (t *Table) record(at uint64) (c cursor, ok bool) {
	off := at - t.ehAddr
	if at < t.ehAddr || off >= uint64(len(t.eh)) {
		return c, false
	}
	c = cursor{b: t.eh, off: int(off), addr: t.ehAddr}
	n := uint64(c.u32())
	if n == 0xffffffff {
		n = c.u64()
	}
	if c.bad || n == 0 || n > uint64(len(t.eh)-c.off) {
		return c, false
	}
	c.b = t.eh[:c.off+int(n)]
	return c, true
}

// cie is what the functions of a compilation unit share.
type cie struct {
	codeAlign uint64
	dataAlign int64
	ptrEnc    byte
	aug       bool
	initial   []byte
}

func (t *Table) cie(at uint64) (out cie, ok bool) {
	c, ok := t.record(at)
	if !ok || c.u32() != 0 {
		return out, false
	}
	version := c.u8()
	var aug []byte
	for b := c.u8(); b != 0 && !c.bad; b = c.u8() {
		aug = append(aug, b)
	}
	if version != 1 && version != 3 && version != 4 {
		return out, false
	}
	if version == 4 {
		c.take(2) // address and segment selector size
	}
	out.codeAlign, out.dataAlign = c.uleb(), c.sleb()
	if version == 1 {
		c.u8()
	} else {
		c.uleb()
	}
	if len(aug) > 0 {
		if aug[0] != 'z' {
			return out, false
		}
		out.aug = true
		size := c.uleb()
		if size > uint64(len(c.b)) {
			return out, false
		}
		end := c.off + int(size)
		for _, a := range aug[1:] {
			switch a {
			case 'R':
				out.ptrEnc = c.u8()
			case 'P':
				c.pointer(c.u8(), 0)
			case 'L':
				c.u8()
			}
		}
		if end > len(c.b) {
			return out, false
		}
		c.off = end
	}
	out.initial = c.b[c.off:]
	return out, !c.bad
}

// build finds the rules at pc in the function description at address fde.
func (t *Table) build(fde, pc uint64, arch *Arch) *row {
	c, ok := t.record(fde)
	if !ok {
		return nil
	}
	at := t.ehAddr + uint64(c.off)
	back := c.u32()
	if back == 0 {
		return nil
	}
	info, ok := t.cie(at - uint64(back))
	if !ok {
		return nil
	}
	start := c.pointer(info.ptrEnc, 0)
	size := c.pointer(info.ptrEnc&0x0f, 0)
	if info.aug {
		c.take(int(min(c.uleb(), uint64(len(c.b)))))
	}
	if c.bad || pc < start || pc-start >= size {
		return nil
	}
	r := &row{cfaReg: -1}
	if !arch.RAInRegister {
		r.regs[arch.RA].kind = ruleUndefined
	}
	m := machine{cie: info, loc: start, pc: pc, row: r}
	if !m.run(info.initial, t.ehAddr) {
		return nil
	}
	m.initial = m.row.clone()
	if !m.run(c.b[c.off:], t.ehAddr) {
		return nil
	}
	return m.row
}

// machine runs call frame instructions up to an address.
type machine struct {
	cie     cie
	loc, pc uint64
	row     *row
	initial *row
	stack   []*row
}

// Call frame instructions (DW_CFA_*).
const (
	cfaAdvance          = 0x40
	cfaOffset           = 0x80
	cfaRestore          = 0xc0
	cfaNop              = 0x00
	cfaSetLoc           = 0x01
	cfaAdvance1         = 0x02
	cfaAdvance2         = 0x03
	cfaAdvance4         = 0x04
	cfaOffsetExtended   = 0x05
	cfaRestoreExtended  = 0x06
	cfaUndefined        = 0x07
	cfaSameValue        = 0x08
	cfaRegister         = 0x09
	cfaRememberState    = 0x0a
	cfaRestoreState     = 0x0b
	cfaDefCfa           = 0x0c
	cfaDefCfaRegister   = 0x0d
	cfaDefCfaOffset     = 0x0e
	cfaDefCfaExpression = 0x0f
	cfaExpression       = 0x10
	cfaOffsetExtendedSf = 0x11
	cfaDefCfaSf         = 0x12
	cfaDefCfaOffsetSf   = 0x13
	cfaValOffset        = 0x14
	cfaValOffsetSf      = 0x15
	cfaValExpression    = 0x16
	cfaNegateRaState    = 0x2d // arm64: the return address is signed from here on
	cfaGnuArgsSize      = 0x2e
	cfaGnuNegOffset     = 0x2f
)

const maxStates = 64

// run executes code until its end or an advance past pc; false on code it
// cannot follow.
func (m *machine) run(code []byte, ehAddr uint64) bool {
	c := cursor{b: code}
	for c.off < len(c.b) && !c.bad {
		op := c.u8()
		var ok, done bool
		switch op & 0xc0 {
		case cfaAdvance:
			ok, done = true, m.advance(uint64(op&0x3f))
		case cfaOffset:
			ok = m.set(uint64(op&0x3f), rule{kind: ruleOffset, off: int64(c.uleb()) * m.cie.dataAlign})
		case cfaRestore:
			ok = m.restore(uint64(op & 0x3f))
		default:
			ok, done = m.extended(op, &c)
		}
		if !ok {
			return false
		}
		if done {
			break
		}
	}
	return !c.bad
}

// advance moves to the next row's address and reports whether that is past
// pc, so that the row in hand is the one looked for.
func (m *machine) advance(delta uint64) (done bool) {
	next := m.loc + delta*m.cie.codeAlign
	if next > m.pc {
		return true
	}
	m.loc = next
	return false
}

// set gives register reg a rule; registers beyond the followed ones, vector
// ones say, are passed over.
func (m *machine) set(reg uint64, r rule) bool {
	if reg < Regs {
		m.row.regs[reg] = r
	}
	return true
}

func (m *machine) restore(reg uint64) bool {
	if m.initial == nil {
		return false
	}
	if reg < Regs {
		m.row.regs[reg] = m.initial.regs[reg]
	}
	return true
}

// extended executes the instructions whose code fills the byte.
func (m *machine) extended(op byte, c *cursor) (ok, done bool) {
	switch op {
	case cfaNop, cfaNegateRaState:
	case cfaSetLoc:
		return false, false // no compiler writes it into .eh_frame
	case cfaAdvance1:
		return true, m.advance(uint64(c.u8()))
	case cfaAdvance2:
		return true, m.advance(uint64(c.u16()))
	case cfaAdvance4:
		return true, m.advance(uint64(c.u32()))
	case cfaRememberState:
		if len(m.stack) >= maxStates {
			return false, false
		}
		m.stack = append(m.stack, m.row.clone())
	case cfaRestoreState:
		if len(m.stack) == 0 {
			return false, false
		}
		m.row = m.stack[len(m.stack)-1]
		m.stack = m.stack[:len(m.stack)-1]
	case cfaGnuArgsSize:
		c.uleb()
	default:
		return m.define(op, c), false
	}
	return true, false
}

// define executes the instructions that change one rule.
func (m *machine) define(op byte, c *cursor) bool {
	align := m.cie.dataAlign
	switch op {
	case cfaDefCfa:
		m.row.cfaReg, m.row.cfaOff, m.row.cfaExpr = int(c.uleb()), int64(c.uleb()), nil
	case cfaDefCfaSf:
		m.row.cfaReg, m.row.cfaOff, m.row.cfaExpr = int(c.uleb()), c.sleb()*align, nil
	case cfaDefCfaRegister:
		m.row.cfaReg = int(c.uleb())
	case cfaDefCfaOffset:
		m.row.cfaOff = int64(c.uleb())
	case cfaDefCfaOffsetSf:
		m.row.cfaOff = c.sleb() * align
	case cfaDefCfaExpression:
		m.row.cfaExpr = c.take(int(min(c.uleb(), maxTable)))
	case cfaOffsetExtended:
		return m.set(c.uleb(), rule{kind: ruleOffset, off: int64(c.uleb()) * align})
	case cfaOffsetExtendedSf:
		return m.set(c.uleb(), rule{kind: ruleOffset, off: c.sleb() * align})
	case cfaGnuNegOffset:
		return m.set(c.uleb(), rule{kind: ruleOffset, off: -int64(c.uleb()) * align})
	case cfaValOffset:
		return m.set(c.uleb(), rule{kind: ruleValOffset, off: int64(c.uleb()) * align})
	case cfaValOffsetSf:
		return m.set(c.uleb(), rule{kind: ruleValOffset, off: c.sleb() * align})
	case cfaRegister:
		return m.set(c.uleb(), rule{kind: ruleRegister, off: int64(c.uleb())})
	case cfaUndefined:
		return m.set(c.uleb(), rule{kind: ruleUndefined})
	case cfaSameValue:
		return m.set(c.uleb(), rule{})
	case cfaRestoreExtended:
		return m.restore(c.uleb())
	case cfaExpression:
		return m.set(c.uleb(), rule{kind: ruleExpr, expr: c.take(int(min(c.uleb(), maxTable)))})
	case cfaValExpression:
		return m.set(c.uleb(), rule{kind: ruleValExpr, expr: c.take(int(min(c.uleb(), maxTable)))})
	default:
		return false
	}
	return true
}
