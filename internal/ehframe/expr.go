package ehframe

// Expression operations (DW_OP_*) that occur in .eh_frame: the linker's PLT
// stubs, the C library's signal return and hand-written assembly.
const (
	opDeref      = 0x06
	opConst1u    = 0x08
	opConst1s    = 0x09
	opConst2u    = 0x0a
	opConst2s    = 0x0b
	opConst4u    = 0x0c
	opConst4s    = 0x0d
	opConst8u    = 0x0e
	opConst8s    = 0x0f
	opConstu     = 0x10
	opConsts     = 0x11
	opDup        = 0x12
	opDrop       = 0x13
	opOver       = 0x14
	opSwap       = 0x16
	opAnd        = 0x1a
	opMinus      = 0x1c
	opMul        = 0x1e
	opOr         = 0x21
	opPlus       = 0x22
	opPlusUconst = 0x23
	opShl        = 0x24
	opShr        = 0x25
	opXor        = 0x27
	opEq         = 0x29
	opGe         = 0x2a
	opGt         = 0x2b
	opLe         = 0x2c
	opLt         = 0x2d
	opNe         = 0x2e
	opLit0       = 0x30
	opBreg0      = 0x70
	opBreg31     = 0x8f
	opNop        = 0x96
)

const maxExprStack = 64

// evaluate runs a DWARF expression, which has no loops as no branch is
// supported; false for an operation not listed above or a value not known.
func evaluate(code []byte, stack []uint64, regs *Registers, mem Memory) (uint64, bool) {
	c := cursor{b: code}
	for c.off < len(c.b) {
		op := c.u8()
		if v, ok := constant(op, &c); ok {
			stack = append(stack, v)
		} else if op >= opBreg0 && op <= opBreg31 {
			v, known := regs.Get(int(op - opBreg0))
			if !known {
				return 0, false
			}
			stack = append(stack, v+uint64(c.sleb()))
		} else if stack, ok = operate(op, &c, stack, mem); !ok {
			return 0, false
		}
		if c.bad || len(stack) > maxExprStack {
			return 0, false
		}
	}
	if len(stack) == 0 {
		return 0, false
	}
	return stack[len(stack)-1], true
}

// constant is the value of an operation that pushes one from the code.
func constant(op byte, c *cursor) (uint64, bool) {
	switch op {
	case opConst1u:
		return uint64(c.u8()), true
	case opConst1s:
		return uint64(int64(int8(c.u8()))), true
	case opConst2u:
		return uint64(c.u16()), true
	case opConst2s:
		return uint64(int64(int16(c.u16()))), true
	case opConst4u:
		return uint64(c.u32()), true
	case opConst4s:
		return uint64(int64(int32(c.u32()))), true
	case opConst8u, opConst8s:
		return c.u64(), true
	case opConstu:
		return c.uleb(), true
	case opConsts:
		return uint64(c.sleb()), true
	}
	if op >= opLit0 && op < opLit0+32 {
		return uint64(op - opLit0), true
	}
	return 0, false
}

// operate runs an operation on the stack.
func operate(op byte, c *cursor, s []uint64, mem Memory) ([]uint64, bool) {
	n := len(s)
	switch {
	case op == opNop:
		return s, true
	case n < 1:
		return s, false
	}
	switch op {
	case opDeref:
		v, ok := mem(s[n-1])
		s[n-1] = v
		return s, ok
	case opPlusUconst:
		s[n-1] += c.uleb()
		return s, true
	case opDup:
		return append(s, s[n-1]), true
	case opDrop:
		return s[:n-1], true
	}
	if n < 2 {
		return s, false
	}
	switch op {
	case opOver:
		return append(s, s[n-2]), true
	case opSwap:
		s[n-1], s[n-2] = s[n-2], s[n-1]
		return s, true
	}
	v, ok := binaryOp(op, s[n-2], s[n-1])
	s[n-2] = v
	return s[:n-1], ok
}

func binaryOp(op byte, a, b uint64) (uint64, bool) {
	switch op {
	case opAnd:
		return a & b, true
	case opOr:
		return a | b, true
	case opXor:
		return a ^ b, true
	case opPlus:
		return a + b, true
	case opMinus:
		return a - b, true
	case opMul:
		return a * b, true
	case opShl:
		return a << b, true
	case opShr:
		return a >> b, true
	}
	return compare(op, int64(a), int64(b))
}

func compare(op byte, a, b int64) (uint64, bool) {
	var is bool
	switch op {
	case opEq:
		is = a == b
	case opNe:
		is = a != b
	case opGe:
		is = a >= b
	case opGt:
		is = a > b
	case opLe:
		is = a <= b
	case opLt:
		is = a < b
	default:
		return 0, false
	}
	if is {
		return 1, true
	}
	return 0, true
}
