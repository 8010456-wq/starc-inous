// ============================================================================
//  StarC 编译器（Go 版）· 代码生成器
//  ---------------------------------------------------------------------------
//  ★ 只有关键字与运算符语义，零内建函数 ★
//    编译器不提供任何可被源码调用的内建函数（连字符串、简单 ± 都没有），
//    一切能力由 .staro 经 linx / Lux-o / Lux-u / Lux-r 导入外部二进制实现。
//    保留的内部例程仅用于实现关键字本身（Ausgeben 打印、数组字面量分配、
//    Parallel 线程、字符串 + 运算符拼接）—— 源码无法直接调用它们。
//
//  ABI：
//    windows → Win64：参数 rcx rdx r8 r9，第 5 个起压栈（带 32 字节影子区）
//    linux/mac → SysV：参数 rdi rsi rdx rcx r8 r9，第 7 个起压栈
// ============================================================================
package main

import "fmt"

const maxVars = 96

type CVar struct {
	name string
	slot int
	ty   ValueType
}

type CFunc struct {
	name    string
	lab     int
	nparams int
	def     *Node
	isStub  bool
}

type CLinx struct {
	dll string
	fn  string
}

type Codegen struct {
	em       *EmitCtx
	b        *Builder
	textSec  int
	rdataSec int
	dataSec  int

	strs []struct {
		s   string
		off uint32
	}

	offStdout uint32
	offHeap   uint32

	labRtInit, labRtWrite, labRtPstr, labRtPint, labRtNl     int
	labRtAlloc, labRtConcat, labRtI2s                        int
	labRtThread, labRtJoin                                   int

	funcs []CFunc
	vars  []CVar
	nslots int

	linx []CLinx

	labRet     int
	exportLabs []int
}

// 返回 double 的外部函数（ABI 元数据：结果在 XMM0，需搬回 RAX）
func fnReturnsDouble(fn string) bool {
	for _, d := range []string{
		"atof", "strtod", "_strtod",
		"sqrt", "sin", "cos", "tan", "asin", "acos", "atan", "atan2",
		"log", "log10", "log2", "exp", "exp2", "pow", "hypot", "cbrt",
		"fmod", "remainder", "floor", "ceil", "round", "trunc", "fabs",
		"ldexp", "frexp", "modf", "copysign", "fdim", "fmax", "fmin",
		"sinh", "cosh", "tanh", "asinh", "acosh", "atanh",
		"erf", "erfc", "lgamma", "tgamma", "nearbyint", "rint",
		"lround", "llround", "lrint", "llrint",
	} {
		if fn == d {
			return true
		}
	}
	return false
}

// -------------------------------------------------- 字符串池（.rodata）

func (C *Codegen) addStr(s string) uint32 {
	for _, e := range C.strs {
		if e.s == s {
			return e.off
		}
	}
	rd := &C.b.Secs[C.rdataSec].Body
	off := rd.Len()
	rd.U64(uint64(len(s)))
	rd.Bytes([]byte(s))
	rd.U8(0)
	rd.Align(8)
	C.strs = append(C.strs, struct {
		s   string
		off uint32
	}{s, off})
	return off
}

func (C *Codegen) leaStr(reg int, s string) {
	off := C.addStr(s)
	m := &Mem{Base: -1, ToSec: C.rdataSec, ToOff: off, NeedFix: true}
	C.em.lea(reg, m)
}

// -------------------------------------------------- 作用域

func (C *Codegen) scopeReset() { C.vars = nil; C.nslots = 0 }

func (C *Codegen) declare(name string, ty ValueType) int {
	for i := range C.vars {
		if C.vars[i].name == name {
			if ty != TyAny {
				C.vars[i].ty = ty
			}
			return C.vars[i].slot
		}
	}
	if len(C.vars) >= maxVars {
		fail(nil, fmt.Sprintf("编译错误: 局部变量超过 %d 个", maxVars))
	}
	C.nslots++
	C.vars = append(C.vars, CVar{name, C.nslots, ty})
	return C.nslots
}

func (C *Codegen) lookup(name string) (int, ValueType) {
	for i := range C.vars {
		if C.vars[i].name == name {
			return C.vars[i].slot, C.vars[i].ty
		}
	}
	return -1, TyInt
}

func (C *Codegen) retype(name string, ty ValueType) {
	for i := range C.vars {
		if C.vars[i].name == name {
			C.vars[i].ty = ty
			return
		}
	}
}

// 内存操作数构造
func S(slot int) *Mem             { return &Mem{Base: RBP, Disp: int32(-8 * slot)} }
func MRA(reg int, d int32) *Mem   { return &Mem{Base: reg, Disp: d} }
func MABS(sec int, off uint32) *Mem { return &Mem{Base: -1, ToSec: sec, ToOff: off, NeedFix: true} }

// 当前目标的参数寄存器
func (C *Codegen) argRegs() []int {
	if C.b.Target == "windows" {
		return []int{RCX, RDX, R8, R9}
	}
	return []int{RDI, RSI, RDX, RCX, R8, R9}
}

// ================================================================ 关键字内部例程
// 仅服务关键字语义（Ausgeben / 数组字面量 / Parallel / 字符串 +），源码不可调用。

func emitRuntime(C *Codegen) {
	e := C.em
	t := C.b.Target

	// ---- rt_init ----
	e.bind(C.labRtInit)
	e.push(RBP)
	e.movRR(RBP, RSP)
	e.subRI(RSP, 96)
	if t == "windows" {
		e.movRI32(RCX, 65001)
		e.callExt("kernel32.dll!SetConsoleOutputCP")
		e.movRI32(RCX, -11)
		e.callExt("kernel32.dll!GetStdHandle")
		e.st(MABS(C.dataSec, C.offStdout), RAX)
		e.callExt("kernel32.dll!GetProcessHeap")
		e.st(MABS(C.dataSec, C.offHeap), RAX)
	}
	// linux/mac：stdout=1、malloc 免初始化，无需做什么
	e.leave()
	e.ret()

	// ---- rt_write(rdi=buf, rsi=len) ----
	e.bind(C.labRtWrite)
	e.push(RBP)
	e.movRR(RBP, RSP)
	e.subRI(RSP, 96)
	e.st(S(1), RDI)
	e.st(S(2), RSI)
	if t == "windows" {
		e.ld(RCX, MABS(C.dataSec, C.offStdout))
		e.ld(RDX, S(1))
		e.ld(R8, S(2))
		e.lea(R9, S(3))
		e.stI32(S(8), 0) // lpOverlapped
		e.callExt("kernel32.dll!WriteFile")
	} else {
		// write(1, buf, len)：rdi=1, rsi=buf, rdx=len
		e.movRR(RDX, RSI)
		e.movRR(RSI, RDI)
		e.movRI32(RDI, 1)
		e.callExt(runtimeLib(t) + "!write")
	}
	e.leave()
	e.ret()

	// ---- rt_pstr(rdi=strptr)：Ausgeben 输出字符串 ----
	e.bind(C.labRtPstr)
	e.push(RBP)
	e.movRR(RBP, RSP)
	e.subRI(RSP, 32)
	e.movRR(RAX, RDI)
	e.ld(RSI, MRA(RAX, 0))
	e.addRI(RAX, 8)
	e.movRR(RDI, RAX)
	e.call(C.labRtWrite)
	e.call(C.labRtNl)
	e.leave()
	e.ret()

	// ---- rt_pint(rdi=n)：Ausgeben 输出整数 ----
	e.bind(C.labRtPint)
	e.push(RBP)
	e.movRR(RBP, RSP)
	e.subRI(RSP, 96)
	e.movRR(RAX, RDI)
	e.lea(RBX, MRA(RBP, -16))
	e.xorRR(R8, R8)
	e.testRR(RAX, RAX)
	e.movRI32(R9, 10)
	pPos := e.newLabel()
	pLoop := e.newLabel()
	pDone := e.newLabel()
	e.jcc(CC_GE, pPos)
	e.movRI32(R8, 1)
	e.neg(RAX)
	e.bind(pPos)
	e.bind(pLoop)
	e.xorRR(RDX, RDX)
	e.idiv(R9)
	e.addRI(RDX, 48)
	e.subRI(RBX, 1)
	e.rex(0, 0, 0, RBX)
	e.b(0x88)
	e.b(0x13) // mov [rbx], dl
	e.testRR(RAX, RAX)
	e.jcc(CC_NE, pLoop)
	e.testRR(R8, R8)
	e.jcc(CC_E, pDone)
	e.subRI(RBX, 1)
	e.b(0xC6)
	e.b(0x03)
	e.b(0x2D) // mov byte [rbx], '-'
	e.bind(pDone)
	e.lea(RSI, MRA(RBP, -16))
	e.subRR(RSI, RBX)
	e.movRR(RDI, RBX)
	e.call(C.labRtWrite)
	e.call(C.labRtNl)
	e.leave()
	e.ret()

	// ---- rt_nl ----
	e.bind(C.labRtNl)
	e.push(RBP)
	e.movRR(RBP, RSP)
	e.subRI(RSP, 32)
	e.b(0xC6)
	e.b(0x04)
	e.b(0x24)
	e.b(0x0A) // mov byte [rsp], 10
	e.movRR(RDI, RSP)
	e.movRI32(RSI, 1)
	e.call(C.labRtWrite)
	e.leave()
	e.ret()

	// ---- rt_alloc(rdi=size) → rax ----
	e.bind(C.labRtAlloc)
	e.push(RBP)
	e.movRR(RBP, RSP)
	e.subRI(RSP, 96)
	if t == "windows" {
		e.movRR(R8, RDI)
		e.ld(RCX, MABS(C.dataSec, C.offHeap))
		e.testRR(RCX, RCX)
		allocHasHeap := e.newLabel()
		e.jcc(CC_NE, allocHasHeap)
		e.callExt("kernel32.dll!GetProcessHeap")
		e.st(MABS(C.dataSec, C.offHeap), RAX)
		e.ld(RCX, MABS(C.dataSec, C.offHeap))
		e.bind(allocHasHeap)
		e.xorRR(RDX, RDX)
		e.callExt("kernel32.dll!HeapAlloc")
	} else {
		// malloc(rdi)：参数已在 RDI（SysV 原生）
		e.callExt(runtimeLib(t) + "!malloc")
	}
	e.leave()
	e.ret()

	// ---- rt_i2s(rdi=n) → rax ----
	e.bind(C.labRtI2s)
	e.push(RBP)
	e.movRR(RBP, RSP)
	e.subRI(RSP, 96)
	e.st(S(1), RDI)
	e.movRI32(RDI, 48)
	e.call(C.labRtAlloc)
	e.movRR(R12, RAX) // R12/R13 越界保护：这里 R12 属扩展寄存器
	e.movRR(RBX, RAX)
	e.addRI(RBX, 48)
	e.ld(RAX, S(1))
	e.xorRR(R8, R8)
	e.movRI32(R9, 10)
	qPos := e.newLabel()
	qLoop := e.newLabel()
	qDone := e.newLabel()
	e.testRR(RAX, RAX)
	e.jcc(CC_GE, qPos)
	e.movRI32(R8, 1)
	e.neg(RAX)
	e.bind(qPos)
	e.bind(qLoop)
	e.xorRR(RDX, RDX)
	e.idiv(R9)
	e.addRI(RDX, 48)
	e.subRI(RBX, 1)
	e.rex(0, 0, 0, RBX)
	e.b(0x88)
	e.b(0x13)
	e.testRR(RAX, RAX)
	e.jcc(CC_NE, qLoop)
	e.testRR(R8, R8)
	e.jcc(CC_E, qDone)
	e.subRI(RBX, 1)
	e.b(0xC6)
	e.b(0x03)
	e.b(0x2D)
	e.bind(qDone)
	e.movRR(RSI, R12)
	e.addRI(RSI, 48)
	e.subRR(RSI, RBX)
	e.st(MRA(R12, 0), RSI)
	e.movRR(RDI, R12)
	e.addRI(RDI, 8)
	e.movRR(RSI, RBX)
	e.movRR(RCX, R12)
	e.ld(RCX, MRA(RCX, 0))
	e.repMovsb()
	e.movRR(RAX, R12)
	e.leave()
	e.ret()

	// ---- rt_concat(rdi=a, rsi=b) → rax（字符串 + 运算符的实现）----
	// 注意：无独立栈帧 —— 从 gen_bin 的 16 字节临时槽里被 call 进来
	e.bind(C.labRtConcat)
	e.st(S(1), RDI)
	e.st(S(2), RSI)
	e.ld(RAX, S(1))
	e.ld(RCX, MRA(RAX, 0))
	e.ld(RDX, S(2))
	e.ld(RDX, MRA(RDX, 0))
	e.addRR(RCX, RDX)
	e.st(S(3), RCX)
	e.movRR(RDI, RCX)
	e.addRI(RDI, 8)
	e.call(C.labRtAlloc)
	e.st(S(4), RAX)
	e.ld(RCX, S(3))
	e.st(MRA(RAX, 0), RCX)
	e.movRR(RDI, RAX)
	e.addRI(RDI, 8)
	e.ld(RSI, S(1))
	e.addRI(RSI, 8)
	e.ld(RCX, S(1))
	e.ld(RCX, MRA(RCX, 0))
	e.repMovsb()
	e.ld(RSI, S(2))
	e.addRI(RSI, 8)
	e.ld(RCX, S(2))
	e.ld(RCX, MRA(RCX, 0))
	e.repMovsb()
	e.ld(RAX, S(4))
	e.leave()
	e.ret()

	// ---- rt_thread(rdi=fnptr) → rax ----
	e.bind(C.labRtThread)
	e.push(RBP)
	e.movRR(RBP, RSP)
	e.subRI(RSP, 96)
	if t == "windows" {
		e.movRR(R8, RDI)
		e.xorRR(RCX, RCX)
		e.xorRR(RDX, RDX)
		e.xorRR(R9, R9)
		e.stI32(MRA(RBP, -64), 0)
		e.lea(RAX, MRA(RBP, -72))
		e.st(MRA(RBP, -56), RAX)
		e.callExt("kernel32.dll!CreateThread")
	} else {
		// pthread_create(&tid, NULL, fn, NULL)
		e.st(S(1), RDI) // 保存 fn
		e.lea(RDI, MRA(RBP, -8))
		e.xorRR(RSI, RSI)
		e.ld(RDX, S(1))
		e.xorRR(RCX, RCX)
		e.callExt(runtimeLib(t) + "!pthread_create")
		e.ld(RAX, MRA(RBP, -8))
	}
	e.leave()
	e.ret()

	// ---- rt_join(rdi=handle) ----
	e.bind(C.labRtJoin)
	e.push(RBP)
	e.movRR(RBP, RSP)
	e.subRI(RSP, 96)
	if t == "windows" {
		e.movRR(RCX, RDI)
		e.movRI32(RDX, -1)
		e.callExt("kernel32.dll!WaitForSingleObject")
	} else {
		// pthread_join(tid, NULL)：tid 已在 RDI
		e.xorRR(RSI, RSI)
		e.callExt(runtimeLib(t) + "!pthread_join")
	}
	e.leave()
	e.ret()
}

// ================================================================ 表达式

func typeOf(C *Codegen, n *Node) ValueType {
	if n == nil {
		return TyInt
	}
	switch n.Kind {
	case NNum:
		return TyInt
	case NStr:
		return TyStr
	case NVar:
		_, ty := C.lookup(n.Name)
		return ty
	case NArray:
		return TyArr
	case NIndex:
		return TyInt
	case NCall:
		return TyInt
	case NUn:
		return TyInt
	case NBin:
		if n.Name == "+" {
			if typeOf(C, n.A) == TyStr || typeOf(C, n.B) == TyStr {
				return TyStr
			}
		}
		return TyInt
	}
	return TyInt
}

// 统一发参数：寄存器装满后压栈，返回占用的栈字节数
func emitArgs(C *Codegen, n *Node) int {
	e := C.em
	cnt := len(n.List)
	if cnt <= 0 {
		return 0
	}
	regs := C.argRegs()
	nregs := len(regs)
	var need int
	if C.b.Target == "windows" {
		need = 32 + max(0, 8*(cnt-4))
	} else {
		need = max(0, 8*(cnt-6))
	}
	size := (need + 15) / 16 * 16
	if size > 0 {
		e.subRI(RSP, int32(size))
	}
	for i := 0; i < cnt; i++ {
		genExpr(C, n.List[i])
		e.st(MRA(RSP, int32(8*i)), RAX)
	}
	e.movRI32(RAX, 0) // AL=0（变参约定）
	for i := 0; i < nregs && i < cnt; i++ {
		e.ld(regs[i], MRA(RSP, int32(8*i)))
	}
	return size
}

func max(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func genCall(C *Codegen, n *Node) ValueType {
	e := C.em
	fn := n.Name

	// ---- 用户函数 ----
	idx := -1
	for i := range C.funcs {
		if C.funcs[i].name == fn {
			idx = i
			break
		}
	}
	if idx < 0 {
		// linx / Lux-* 导入的外部函数
		for i := range C.linx {
			// 平台符号适配:源码用 POSIX 名(read/write/exit),Windows 下经 winFn 映射
			// 到 msvcrt 下划线名(_read/_write/_exit)后与导入表匹配,实现跨平台同一源码。
			if C.linx[i].fn == fn || (target == "windows" && C.linx[i].fn == winFn(fn)) {
				asz := emitArgs(C, n)
				e.callExt(C.linx[i].dll + "!" + C.linx[i].fn)
				if fnReturnsDouble(C.linx[i].fn) {
					// double 返回在 XMM0 → 搬回 RAX（66 REX.W 0F 7E /r）
					e.b(0x66)
					e.rex(1, 0, 0, RAX)
					e.b(0x0F)
					e.b(0x7E)
					e.b(0xC0)
				}
				if asz > 0 {
					e.addRI(RSP, int32(asz))
				}
				return TyInt
			}
		}
		// 未定义函数：生成返回 0 的桩
		C.funcs = append(C.funcs, CFunc{name: fn, lab: e.newLabel(), nparams: len(n.List), isStub: true})
		idx = len(C.funcs) - 1
	}
	asz := emitArgs(C, n)
	e.call(C.funcs[idx].lab)
	if asz > 0 {
		e.addRI(RSP, int32(asz))
	}
	return TyInt
}

func genBin(C *Codegen, n *Node) ValueType {
	e := C.em
	op := n.Name

	// 短路逻辑
	if op == "und" {
		genExpr(C, n.A)
		l := e.newLabel()
		e.testRR(RAX, RAX)
		e.jcc(CC_E, l)
		genExpr(C, n.B)
		e.bind(l)
		return TyInt
	}
	if op == "oder" {
		genExpr(C, n.A)
		l := e.newLabel()
		e.testRR(RAX, RAX)
		e.jcc(CC_NE, l)
		genExpr(C, n.B)
		e.bind(l)
		return TyInt
	}

	// 快路径：右操作数是变量/常量
	if n.B != nil && (n.B.Kind == NVar || n.B.Kind == NNum) &&
		typeOf(C, n.A) == TyInt && typeOf(C, n.B) == TyInt &&
		(op == "+" || op == "-" || op == "*" || op == "<" || op == ">" ||
			op == "<=" || op == ">=" || op == "==") {
		genExpr(C, n.A)
		if n.B.Kind == NNum {
			iv := int32(n.B.Ival)
			switch op {
			case "+":
				e.addRI(RAX, iv)
			case "-":
				e.subRI(RAX, iv)
			case "<":
				e.cmpRI(RAX, iv); e.setcc(CC_L, RAX); e.movzx8(RAX, RAX)
			case ">":
				e.cmpRI(RAX, iv); e.setcc(CC_G, RAX); e.movzx8(RAX, RAX)
			case "<=":
				e.cmpRI(RAX, iv); e.setcc(CC_LE, RAX); e.movzx8(RAX, RAX)
			case ">=":
				e.cmpRI(RAX, iv); e.setcc(CC_GE, RAX); e.movzx8(RAX, RAX)
			case "==":
				e.cmpRI(RAX, iv); e.setcc(CC_E, RAX); e.movzx8(RAX, RAX)
			default:
				k := n.B.Ival
				if k == 2 || k == 4 || k == 8 {
					sh := 1
					if k == 4 {
						sh = 2
					}
					if k == 8 {
						sh = 3
					}
					e.b(0x48)
					e.b(0xC1)
					e.b(byte(0xE0 | (RAX & 7)))
					e.b(byte(sh))
				} else {
					e.movRI(RBX, k)
					e.imulRR(RAX, RBX)
				}
			}
			return TyInt
		}
		slot, vt := C.lookup(n.B.Name)
		if slot > 0 && vt == TyInt {
			switch op {
			case "+":
				e.addRM(RAX, S(slot))
			case "-":
				e.subRM(RAX, S(slot))
			case "*":
				e.imulRM(RAX, S(slot))
			default:
				e.cmpRM(RAX, S(slot))
				cc := CC_E
				switch op {
				case "<":
					cc = CC_L
				case ">":
					cc = CC_G
				case "<=":
					cc = CC_LE
				case ">=":
					cc = CC_GE
				}
				e.setcc(cc, RAX)
				e.movzx8(RAX, RAX)
			}
			return TyInt
		}
	}

	lt := genExpr(C, n.A)
	e.subRI(RSP, 16)
	e.st(MRA(RSP, 8), RAX)
	rt := genExpr(C, n.B)
	e.st(MRA(RSP, 0), RAX)

	// 字符串拼接（+ 运算符的字符串语义）
	if op == "+" && (lt == TyStr || rt == TyStr) {
		if lt == TyInt {
			e.ld(RDI, MRA(RSP, 8))
			e.call(C.labRtI2s)
			e.st(MRA(RSP, 8), RAX)
		}
		if rt == TyInt {
			e.ld(RDI, MRA(RSP, 0))
			e.call(C.labRtI2s)
			e.st(MRA(RSP, 0), RAX)
		}
		e.ld(RDI, MRA(RSP, 8))
		e.ld(RSI, MRA(RSP, 0))
		e.call(C.labRtConcat)
		e.addRI(RSP, 16)
		return TyStr
	}

	e.ld(RBX, MRA(RSP, 0))
	e.ld(RAX, MRA(RSP, 8))
	e.addRI(RSP, 16)
	switch op {
	case "+":
		e.addRR(RAX, RBX)
	case "-":
		e.subRR(RAX, RBX)
	case "*":
		e.imulRR(RAX, RBX)
	case "/":
		e.cqo()
		e.idiv(RBX)
	case "%":
		e.cqo()
		e.idiv(RBX)
		e.movRR(RAX, RDX)
	default:
		cc := CC_E
		switch op {
		case "!=":
			cc = CC_NE
		case "<":
			cc = CC_L
		case ">":
			cc = CC_G
		case "<=":
			cc = CC_LE
		case ">=":
			cc = CC_GE
		}
		e.cmpRR(RAX, RBX)
		e.setcc(cc, RAX)
		e.movzx8(RAX, RAX)
	}
	return TyInt
}

func genExpr(C *Codegen, n *Node) ValueType {
	e := C.em
	if n == nil {
		return TyInt
	}
	switch n.Kind {
	case NNum:
		e.movRI(RAX, n.Ival)
		return TyInt
	case NStr:
		C.leaStr(RAX, n.Sval)
		return TyStr
	case NVar:
		slot, ty := C.lookup(n.Name)
		if slot < 0 {
			fail(nil, fmt.Sprintf("编译错误 第%d行: 未声明的变量 %s", n.Line, n.Name))
		}
		e.ld(RAX, S(slot))
		return ty
	case NBin:
		return genBin(C, n)
	case NUn:
		genExpr(C, n.A)
		if n.Name == "-" {
			e.neg(RAX)
		} else {
			e.testRR(RAX, RAX)
			e.setcc(CC_E, RAX)
			e.movzx8(RAX, RAX)
		}
		return TyInt
	case NCall:
		return genCall(C, n)
	case NArray:
		cnt := len(n.List)
		e.movRI32(RDI, int32(8+8*cnt))
		e.call(C.labRtAlloc)
		e.subRI(RSP, 16)
		e.st(MRA(RSP, 0), RAX)
		e.movRI32(RCX, int32(cnt))
		e.st(MRA(RAX, 0), RCX)
		for i := 0; i < cnt; i++ {
			genExpr(C, n.List[i])
			e.ld(RCX, MRA(RSP, 0))
			e.st(MRA(RCX, int32(8+8*i)), RAX)
		}
		e.ld(RAX, MRA(RSP, 0))
		e.addRI(RSP, 16)
		return TyArr
	case NIndex:
		genExpr(C, n.A)
		e.subRI(RSP, 16)
		e.st(MRA(RSP, 0), RAX)
		genExpr(C, n.B)
		e.ld(RCX, MRA(RSP, 0))
		e.addRI(RSP, 16)
		e.ldIndexScaled()
		return TyInt
	case NLinx:
		e.nop()
		return TyInt
	}
	return TyInt
}

// ================================================================ 语句

func genStmt(C *Codegen, n *Node) {
	e := C.em
	if n == nil {
		return
	}
	switch n.Kind {
	case NBlock:
		for _, s := range n.List {
			genStmt(C, s)
		}
	case NAssign:
		ty := genExpr(C, n.A)
		slot, _ := C.lookup(n.Name)
		if slot < 0 {
			slot = C.declare(n.Name, ty)
		} else {
			C.retype(n.Name, ty)
		}
		e.st(S(slot), RAX)
	case NAssignIdx:
		// a[i] = v：地址 = arr + 8 + i*8
		genExpr(C, n.B)        // RAX = 数组指针
		e.subRI(RSP, 16)
		e.st(MRA(RSP, 8), RAX) // 保存数组指针
		genExpr(C, n.C)        // RAX = 下标
		e.movRR(RCX, RAX)      // RCX = 下标
		e.shlRI(RCX, 3)        // RCX = 下标*8
		e.ld(RAX, MRA(RSP, 8)) // RAX = 数组
		e.addRR(RAX, RCX)      // RAX = arr + idx*8
		e.addRI(RAX, 8)        // RAX = 元素地址
		e.st(MRA(RSP, 8), RAX)
		genExpr(C, n.A)        // RAX = 值
		e.movRR(RCX, RAX)      // RCX = 值
		e.ld(RAX, MRA(RSP, 8)) // RAX = 地址
		e.addRI(RSP, 16)
		e.st(&Mem{Base: RAX}, RCX) // mov [rax], rcx
	case NPrint: // Ausgeben
		ty := genExpr(C, n.A)
		e.movRR(RDI, RAX)
		if ty == TyStr || ty == TyArr {
			e.call(C.labRtPstr)
		} else {
			e.call(C.labRtPint)
		}
	case NReturn:
		if n.A != nil {
			genExpr(C, n.A)
		} else {
			e.xorRR(RAX, RAX)
		}
		e.leave()
		e.ret()
	case NIf:
		lElse := e.newLabel()
		lEnd := e.newLabel()
		genExpr(C, n.A)
		e.testRR(RAX, RAX)
		e.jcc(CC_E, lElse)
		genStmt(C, n.B)
		e.jmp(lEnd)
		e.bind(lElse)
		if n.C != nil {
			genStmt(C, n.C)
		}
		e.bind(lEnd)
	case NWhile:
		lTop := e.newLabel()
		lEnd := e.newLabel()
		e.bind(lTop)
		genExpr(C, n.A)
		e.testRR(RAX, RAX)
		e.jcc(CC_E, lEnd)
		genStmt(C, n.B)
		e.jmp(lTop)
		e.bind(lEnd)
	case NFunc:
		// 函数体单独发射
	case NLinx:
		e.nop()
	case NParallel:
		cnt := len(n.List)
		if cnt <= 0 {
			break
		}
		qwords := (cnt + 1) / 2 * 2
		e.subRI(RSP, int32(8*qwords))
		for _, s := range n.List {
			if s == nil || s.Kind != NCall {
				line := n.Line
				if s != nil {
					line = s.Line
				}
				fail(nil, fmt.Sprintf("编译错误 第%d行: Parallel 块里只能放函数调用", line))
			}
			idx := -1
			for k := range C.funcs {
				if C.funcs[k].name == s.Name {
					idx = k
					break
				}
			}
			if idx < 0 {
				fail(nil, fmt.Sprintf("编译错误 第%d行: Parallel 里调用了未定义函数 %s", s.Line, s.Name))
			}
			e.leaLab(RAX, C.funcs[idx].lab)
			e.movRR(RDI, RAX)
			e.call(C.labRtThread)
			e.st(MRA(RSP, int32(8*idxOf(C, s.Name))), RAX)
		}
		for i := range n.List {
			e.ld(RDI, MRA(RSP, int32(8*i)))
			e.call(C.labRtJoin)
		}
		e.addRI(RSP, int32(8*qwords))
	default:
		genExpr(C, n)
	}
}

func idxOf(C *Codegen, name string) int {
	for k := range C.funcs {
		if C.funcs[k].name == name {
			return k
		}
	}
	return 0
}

// ================================================================ 函数发射

// R12（emit.go 常量表之外的第 12 号寄存器，rt_i2s 用）
const R12 = 12

func prescanVars(n *Node, names *[]string) {
	if n == nil {
		return
	}
	if (n.Kind == NAssign && n.Name != "") || (n.Kind == NAssignIdx && n.B != nil && n.B.Kind == NVar) {
		nm := n.Name
		if n.Kind == NAssignIdx {
			nm = n.B.Name
		}
		found := false
		for _, x := range *names {
			if x == nm {
				found = true
				break
			}
		}
		if !found {
			*names = append(*names, nm)
		}
	}
	prescanVars(n.A, names)
	prescanVars(n.B, names)
	prescanVars(n.C, names)
	prescanVars(n.D, names)
	for _, c := range n.List {
		prescanVars(c, names)
	}
}

func emitFunction(C *Codegen, f *CFunc) {
	e := C.em
	e.bind(f.lab)
	e.push(RBP)
	e.movRR(RBP, RSP)

	if f.isStub {
		e.subRI(RSP, 64)
		e.xorRR(RAX, RAX)
		e.leave()
		e.ret()
		return
	}

	// 按需栈帧
	var assigned []string
	prescanVars(f.def.A, &assigned)
	nv := len(assigned)
	need := 8*(nv+f.nparams) + 48
	frame := (need + 15) / 16 * 16
	if frame < 64 {
		frame = 64
	}
	e.subRI(RSP, int32(frame))
	C.scopeReset()

	// 参数入槽（按目标 ABI）
	regs := C.argRegs()
	for i := 0; i < f.nparams; i++ {
		slot := C.declare(f.def.Names[i], TyAny)
		if i < len(regs) {
			e.st(S(slot), regs[i])
		} else {
			// 栈参数：caller 放在 [rsp+argOff+8*(i-nregs)]，callee 侧 [rbp+16+8*i]
			e.ld(RAX, MRA(RBP, int32(16+8*i)))
			e.st(S(slot), RAX)
		}
	}
	// 局部变量清零（槽位顺序 = prescan 收集顺序 = 声明顺序）
	i := f.nparams + 1
	for _, nm := range assigned {
		_ = nm
		e.movRI32(RAX, 0)
		e.st(S(i), RAX)
		i++
		if i > maxVars {
			break
		}
	}
	genStmt(C, f.def.A)
	e.xorRR(RAX, RAX)
	e.leave()
	e.ret()
}
