// ============================================================================
//  StarC 编译器（Go 版）· x86-64 机器码编码器（精简版）
//  ---------------------------------------------------------------------------
//  ★ 只保留本编译器实际会发射的指令，不预留任何能力模板 ★
//  直接发机器码字节，不生成汇编、不调用 as/ld/gcc/link.exe。
// ============================================================================
package main

// 寄存器
const (
	RAX = iota
	RCX
	RDX
	RBX
	RSP
	RBP
	RSI
	RDI
	R8
	R9
)

// 条件码
const (
	CC_E  = 4
	CC_NE = 5
	CC_B  = 2
	CC_AE = 3
	CC_L  = 12
	CC_GE = 13
	CC_LE = 14
	CC_G  = 15
)

// 内存操作数：Base<0 表示 [rip+disp]，可挂跨段/导入引用
type Mem struct {
	Base    int
	Disp    int32
	ToSec   int
	ToOff   uint32
	NeedFix bool
}

type JmpFix struct {
	Pos uint32
	Lab int
}

// 回填种类：rip→段内偏移（通用）/ rip→导入槽（PE IAT、Mach-O got）
const (
	FixRipSec = iota
	FixRipImport
	FixRelPlt // rel32 → ELF PLT 桩
)

type Fix struct {
	FromSec int
	FromOff uint32
	Kind    int
	ToSec   int
	ToOff   uint32
	Sym     string
}

type EmitCtx struct {
	B      *Builder
	CurSec int
	LabOff []uint32
	LabDef []bool
	JmpFix []JmpFix
	LeaLab []JmpFix
	RipFix []Fix
}

func emInit(b *Builder, sec int) *EmitCtx { return &EmitCtx{B: b, CurSec: sec} }

func (e *EmitCtx) out() *Buf     { return &e.B.Secs[e.CurSec].Body }
func (e *EmitCtx) here() uint32  { return e.out().Len() }

// ---------------- 原始发射（特殊编码用） ----------------

func (e *EmitCtx) b(v byte)       { e.out().U8(v) }
func (e *EmitCtx) d(v uint32)     { e.out().U32(v) }
func (e *EmitCtx) q(v uint64)     { e.out().U64(v) }

func (e *EmitCtx) rex(w, reg, index, base int) {
	r := byte(0x40)
	if w != 0 {
		r |= 8
	}
	if reg&8 != 0 {
		r |= 4
	}
	if index&8 != 0 {
		r |= 2
	}
	if base&8 != 0 {
		r |= 1
	}
	if r != 0x40 {
		e.b(r)
	}
}

// modrm + sib + disp32（统一 disp32）
func (e *EmitCtx) modrmMem(reg int, m *Mem) {
	if m.Base < 0 {
		e.b(byte(0x00 | ((reg & 7) << 3) | 0x05))
		if m.NeedFix {
			e.RipFix = append(e.RipFix, Fix{
				FromSec: e.CurSec, FromOff: e.here(),
				Kind: FixRipSec, ToSec: m.ToSec, ToOff: m.ToOff,
			})
		}
		e.d(uint32(m.Disp))
		return
	}
	rm := m.Base & 7
	e.b(byte(0x02<<6 | ((reg & 7) << 3) | rm))
	if rm == 4 {
		e.b(0x24)
	}
	e.d(uint32(m.Disp))
}

// ---------------- 指令 ----------------

func (e *EmitCtx) push(r int) { e.rex(0, 0, 0, r); e.b(byte(0x50 + (r & 7))) }
func (e *EmitCtx) pop(r int)  { e.rex(0, 0, 0, r); e.b(byte(0x58 + (r & 7))) }
func (e *EmitCtx) ret()       { e.b(0xC3) }
func (e *EmitCtx) nop()       { e.b(0x90) }
func (e *EmitCtx) cqo()       { e.b(0x48); e.b(0x99) }
func (e *EmitCtx) int3()      { e.b(0xCC) }
func (e *EmitCtx) leave()     { e.b(0xC9) }

func (e *EmitCtx) movRR(dst, src int) {
	e.rex(1, src, 0, dst)
	e.b(0x89)
	e.b(byte(0xC0 | ((src & 7) << 3) | (dst & 7)))
}

// movabs r64, imm64
func (e *EmitCtx) movRI(r int, v int64) {
	e.rex(1, 0, 0, r)
	e.b(byte(0xB8 + (r & 7)))
	e.q(uint64(v))
}

// mov r64, imm32（符号扩展）
func (e *EmitCtx) movRI32(r int, v int32) {
	e.rex(1, 0, 0, r)
	e.b(0xC7)
	e.b(byte(0xC0 | (r & 7)))
	e.d(uint32(v))
}

func (e *EmitCtx) ld(dst int, m *Mem) {
	e.rex(1, dst, 0, m.Base)
	e.b(0x8B)
	e.modrmMem(dst, m)
}

func (e *EmitCtx) st(m *Mem, src int) {
	e.rex(1, src, 0, m.Base)
	e.b(0x89)
	e.modrmMem(src, m)
}

func (e *EmitCtx) stI32(m *Mem, v int32) {
	e.rex(1, 0, 0, m.Base)
	e.b(0xC7)
	e.modrmMem(0, m)
	e.d(uint32(v))
}

func (e *EmitCtx) stI8(m *Mem, v byte) {
	e.rex(0, 0, 0, m.Base)
	e.b(0xC6)
	e.modrmMem(0, m)
	e.b(v)
}

func (e *EmitCtx) lea(dst int, m *Mem) {
	e.rex(1, dst, 0, m.Base)
	e.b(0x8D)
	e.modrmMem(dst, m)
}

// mov byte [base], r8  （88 /r）
func (e *EmitCtx) stR8(base int, r8 int) {
	e.rex(0, r8, 0, base)
	e.b(0x88)
	e.modrmMem(r8, &Mem{Base: base})
}

// movzx r64, r/m8（寄存器形式）
func (e *EmitCtx) movzx8(dst, src int) {
	e.rex(1, dst, 0, src)
	e.b(0x0F)
	e.b(0xB6)
	e.b(byte(0xC0 | ((dst & 7) << 3) | (src & 7)))
}

// movzx r64, byte [mem]
func (e *EmitCtx) ldU8(dst int, m *Mem) {
	e.rex(1, dst, 0, m.Base)
	e.b(0x0F)
	e.b(0xB6)
	e.modrmMem(dst, m)
}

// rep movsb（rcx 计数，rsi 源，rdi 目的）
func (e *EmitCtx) repMovsb() { e.b(0xF3); e.b(0xA4) }

// rax = [rcx + 8 + rax*8]（数组下标取值）
func (e *EmitCtx) ldIndexScaled() {
	e.rex(1, RAX, RAX, RCX)
	e.b(0x8B)
	e.b(0x84)
	e.b(0xC1)
	e.d(8)
}

func (e *EmitCtx) aluRR(op byte, dst, src int) {
	e.rex(1, src, 0, dst)
	e.b(op)
	e.b(byte(0xC0 | ((src & 7) << 3) | (dst & 7)))
}

func (e *EmitCtx) addRR(d, s int) { e.aluRR(0x01, d, s) }
func (e *EmitCtx) subRR(d, s int) { e.aluRR(0x29, d, s) }
func (e *EmitCtx) andRR(d, s int) { e.aluRR(0x21, d, s) }
func (e *EmitCtx) xorRR(d, s int) { e.aluRR(0x31, d, s) }
func (e *EmitCtx) cmpRR(d, s int) { e.aluRR(0x39, d, s) }

func (e *EmitCtx) aluRI(ext byte, r int, v int32) {
	e.rex(1, 0, 0, r)
	e.b(0x81)
	e.b(byte(0xC0 | (int(ext&7) << 3) | (r & 7)))
	e.d(uint32(v))
}

func (e *EmitCtx) addRI(r int, v int32) { e.aluRI(0, r, v) }
func (e *EmitCtx) subRI(r int, v int32) { e.aluRI(5, r, v) }
func (e *EmitCtx) cmpRI(r int, v int32) { e.aluRI(7, r, v) }

// shl r64, imm8（C1 /4 ib）
func (e *EmitCtx) shlRI(r int, v int32) {
	e.rex(1, 0, 0, r)
	e.b(0xC1)
	e.b(byte(0xE0 | (r & 7)))
	e.b(byte(v))
}

func (e *EmitCtx) aluRM(op byte, dst int, m *Mem) {
	e.rex(1, dst, 0, m.Base)
	e.b(op)
	e.modrmMem(dst, m)
}

func (e *EmitCtx) addRM(d int, m *Mem) { e.aluRM(0x03, d, m) }
func (e *EmitCtx) subRM(d int, m *Mem) { e.aluRM(0x2B, d, m) }
func (e *EmitCtx) cmpRM(d int, m *Mem) { e.aluRM(0x3B, d, m) }
func (e *EmitCtx) imulRM(d int, m *Mem) {
	e.rex(1, d, 0, m.Base)
	e.b(0x0F)
	e.b(0xAF)
	e.modrmMem(d, m)
}

func (e *EmitCtx) imulRR(d, s int) {
	e.rex(1, d, 0, s)
	e.b(0x0F)
	e.b(0xAF)
	e.b(byte(0xC0 | ((d & 7) << 3) | (s & 7)))
}

func (e *EmitCtx) idiv(r int) {
	e.rex(1, 0, 0, r)
	e.b(0xF7)
	e.b(byte(0xF8 | (r & 7)))
}

func (e *EmitCtx) neg(r int) {
	e.rex(1, 0, 0, r)
	e.b(0xF7)
	e.b(byte(0xD8 | (r & 7)))
}

func (e *EmitCtx) testRR(d, s int) {
	e.rex(1, s, 0, d)
	e.b(0x85)
	e.b(byte(0xC0 | ((s & 7) << 3) | (d & 7)))
}

func (e *EmitCtx) setcc(cc int, r int) {
	e.rex(0, 0, 0, r)
	e.b(0x0F)
	e.b(byte(0x90 | cc))
	e.b(byte(0xC0 | (r & 7)))
}

// ---------------- 跳转与标签 ----------------

func (e *EmitCtx) newLabel() int {
	e.LabOff = append(e.LabOff, 0)
	e.LabDef = append(e.LabDef, false)
	return len(e.LabOff) - 1
}

func (e *EmitCtx) bind(lab int) {
	e.LabOff[lab] = e.here()
	e.LabDef[lab] = true
}

func (e *EmitCtx) jmp(lab int) {
	e.b(0xE9)
	e.JmpFix = append(e.JmpFix, JmpFix{Pos: e.here(), Lab: lab})
	e.d(0)
}

func (e *EmitCtx) jcc(cc int, lab int) {
	e.b(0x0F)
	e.b(byte(0x80 | cc))
	e.JmpFix = append(e.JmpFix, JmpFix{Pos: e.here(), Lab: lab})
	e.d(0)
}

func (e *EmitCtx) call(lab int) {
	e.b(0xE8)
	e.JmpFix = append(e.JmpFix, JmpFix{Pos: e.here(), Lab: lab})
	e.d(0)
}

// call 外部导入：windows/mac 走 [rip+槽]，linux 走 rel32→PLT 桩
func (e *EmitCtx) callExt(sym string) {
	switch e.B.Target {
	case "windows", "mac":
		e.b(0xFF)
		e.b(0x15)
		e.RipFix = append(e.RipFix, Fix{
			FromSec: e.CurSec, FromOff: e.here(),
			Kind: FixRipImport, ToSec: -1, Sym: sym,
		})
		e.d(0)
	case "linux":
		e.b(0xE8)
		e.B.RecordPltCall(e.CurSec, e.here(), sym)
		e.d(0)
	}
}

// lea r64, [rip+本段标签]（取函数首地址，Parallel 用）
func (e *EmitCtx) leaLab(reg int, lab int) {
	e.rex(1, reg, 0, 0)
	e.b(0x8D)
	e.b(byte(0x00 | ((reg & 7) << 3) | 0x05))
	e.LeaLab = append(e.LeaLab, JmpFix{Pos: e.here(), Lab: lab})
	e.d(0)
}

// 收尾：回填段内标签位移，rip 引用移交容器层
func (e *EmitCtx) finish() {
	for _, f := range e.JmpFix {
		if !e.LabDef[f.Lab] {
			fail(nil, "emit: 未定义标签")
		}
		disp := int64(e.LabOff[f.Lab]) - (int64(f.Pos) + 4)
		e.out().PatchU32(f.Pos, uint32(int32(disp)))
	}
	for _, f := range e.LeaLab {
		if !e.LabDef[f.Lab] {
			fail(nil, "emit: 未定义标签 (lea)")
		}
		disp := int64(e.LabOff[f.Lab]) - (int64(f.Pos) + 4)
		e.out().PatchU32(f.Pos, uint32(int32(disp)))
	}
	for _, f := range e.RipFix {
		e.B.Fixes = append(e.B.Fixes, f)
	}
}
