// ============================================================================
//  starcc-go —— StarC 语言编译器（Go 重写版）
//  ---------------------------------------------------------------------------
//  用法:
//      starcc-go <源1.starc> [源2.starc ...] [-o 输出] [-target windows|linux|mac] [-v]
//
//  流水线: .starc/.staro 源码 → 词法 → 语法 → x86-64 机器码 → 原生容器直出
//      windows → PE32+ (.exe)
//      linux   → ELF64
//      mac     → Mach-O64
//  全程不调用 gcc / as / ld / link.exe / 任何其他编译器。
//
//  ★ 只有关键字，零内建函数：能力一律在 .staro 内经
//    linx / Lux-o / Lux-u / Lux-r 导入外部二进制函数。★
// ============================================================================
package main

import (
	"fmt"
	"os"
	"runtime"
	"strings"
)

func readFile(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		fail(nil, fmt.Sprintf("错误: 打不开源文件 %s", path))
	}
	// 去 UTF-8 BOM
	if len(data) >= 3 && data[0] == 0xEF && data[1] == 0xBB && data[2] == 0xBF {
		data = data[3:]
	}
	return string(data)
}

func deriveOutput(src, target string) string {
	base := src
	if i := strings.LastIndexAny(base, "/\\"); i >= 0 {
		base = base[i+1:]
	}
	if i := strings.LastIndex(base, "."); i > 0 {
		base = base[:i]
	}
	if target == "windows" {
		return base + ".exe"
	}
	return base
}

// 目标平台(包级,供词法/代码生成的符号适配共享)
var target string

func main() {
	var srcPaths []string
	outPath := ""
	verbose := false
	target = ""
	dllMode := false
	dllName := ""

	args := os.Args[1:]
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "-o" && i+1 < len(args):
			i++
			outPath = args[i]
		case a == "-target" && i+1 < len(args):
			i++
			target = args[i]
		case a == "-v":
			verbose = true
		case a == "--dll":
			dllMode = true
		case a == "--dll-name" && i+1 < len(args):
			i++
			dllName = args[i]
			dllMode = true
		case a == "-h" || a == "--help":
			usage()
			return
		case strings.HasPrefix(a, "-"):
			fail(nil, "未知选项 " + a)
		default:
			srcPaths = append(srcPaths, a)
		}
	}
	if len(srcPaths) == 0 {
		usage()
		os.Exit(1)
	}
	if target == "" {
		switch runtime.GOOS {
		case "windows":
			target = "windows"
		case "linux":
			target = "linux"
		case "darwin":
			target = "mac"
		default:
			fail(nil, "无法识别宿主系统，请用 -target 指定 windows|linux|mac")
		}
	}
	if target != "windows" && target != "linux" && target != "mac" {
		fail(nil, "未知目标 " + target + "（可用: windows linux mac）")
	}
	if dllMode && target != "windows" {
		fail(nil, "--dll 目前仅支持 windows 目标")
	}
	if outPath == "" {
		outPath = deriveOutput(srcPaths[0], target)
	}
	if dllMode && dllName == "" {
		dllName = outPath
		if i := strings.LastIndex(dllName, "."); i > 0 {
			dllName = dllName[:i]
		}
	}

	// ---------------- 前端：多文件按序合并 ----------------
	var prog *Node
	for _, p := range srcPaths {
		P := &Parser{L: lxInit(readFile(p))}
		func() {
			defer func() {
				if r := recover(); r != nil {
					if _, ok := r.(exitErr); !ok {
						panic(r)
					}
				}
			}()
			one := parseProgram(P)
			if prog == nil {
				prog = one
			} else {
				prog.List = append(prog.List, one.List...)
			}
		}()
	}
	if prog == nil {
		os.Exit(1)
	}

	// ---------------- 容器骨架 ----------------
	b := &Builder{Target: target}
	var textFlags, rdataFlags, dataFlags uint32
	switch target {
	case "windows":
		textFlags, rdataFlags, dataFlags = scRX, scR, scRW
	case "linux":
		textFlags, rdataFlags, dataFlags = 0x6, 0x2, 0x3
	case "mac":
		textFlags, rdataFlags, dataFlags = 0, 0, 0
	}
	textSec := b.Section(".text", textFlags)
	rdataSec := b.Section(".rodata", rdataFlags)
	dataSec := b.Section(".data", dataFlags)
	b.TextSec = textSec
	if target == "windows" {
		b.Section(".idata", scIDATA)
		if dllMode {
			b.Section(".edata", scR)
			b.Section(".reloc", scR)
		}
	} else if target == "linux" {
		b.Section(".plt", 0x6)
		b.Section(".gnu.hash", 0x2) // SHT_GNU_HASH 节（动态符号按名解析必需）
		b.Section(".dynsym", 0x2)
		b.Section(".dynstr", 0x2)
		b.Section(".rela.plt", 0x2)
		b.Section(".got.plt", 0x3)
		b.Section(".dynamic", 0x3)
	} else {
		b.Section(".got", 0)
	}

	// ---------------- 运行时基础导入（关键字实现所需） ----------------
	baseLib := ""
	switch target {
	case "windows":
		baseLib = "kernel32.dll"
		k := b.Import(baseLib)
		for _, f := range []string{"SetConsoleOutputCP", "GetStdHandle", "GetProcessHeap",
			"HeapAlloc", "WriteFile", "ExitProcess", "CreateThread", "WaitForSingleObject"} {
			b.ImportAdd(k, f)
		}
	case "linux":
		baseLib = "libc.so.6"
		k := b.Import(baseLib)
		for _, f := range []string{"write", "malloc", "exit", "pthread_create", "pthread_join"} {
			b.ImportAdd(k, f)
		}
	case "mac":
		baseLib = "libSystem.B.dylib"
		k := b.Import(baseLib)
		for _, f := range []string{"write", "malloc", "exit", "pthread_create", "pthread_join"} {
			b.ImportAdd(k, f)
		}
	}
	_ = baseLib

	// ---------------- 代码生成器 ----------------
	C := &Codegen{b: b, textSec: textSec, rdataSec: rdataSec, dataSec: dataSec}
	C.em = emInit(b, textSec)

	// .data 全局槽（stdout 句柄 / 堆句柄）
	C.offStdout = b.Secs[dataSec].Body.Len()
	b.Secs[dataSec].Body.U64(0)
	C.offHeap = b.Secs[dataSec].Body.Len()
	b.Secs[dataSec].Body.U64(0)

	// 关键字内部例程标签
	C.labRtInit = C.em.newLabel()
	C.labRtWrite = C.em.newLabel()
	C.labRtPstr = C.em.newLabel()
	C.labRtPint = C.em.newLabel()
	C.labRtNl = C.em.newLabel()
	C.labRtAlloc = C.em.newLabel()
	C.labRtI2s = C.em.newLabel()
	C.labRtConcat = C.em.newLabel()
	C.labRtThread = C.em.newLabel()
	C.labRtJoin = C.em.newLabel()

	// 收集用户函数
	for _, s := range prog.List {
		if s.Kind != NFunc {
			continue
		}
		C.funcs = append(C.funcs, CFunc{
			name: s.Name, lab: C.em.newLabel(), nparams: len(s.Names), def: s,
		})
	}

	// 收集 linx / Lux-o / Lux-u / Lux-r 导入（读真实源码字符串）
	var collect func(n *Node)
	collect = func(n *Node) {
		if n == nil {
			return
		}
		if n.Kind == NLinx && n.Sval != "" {
			spec := n.Sval
			if strings.HasPrefix(spec, "lux-a:") {
				// lux-a：全平台通用导入 → 宿主运行时库
				dll := luxLib(target)
				fn := spec[6:]
				// 平台符号适配:Windows(msvcrt)下 POSIX 名(无下划线)自动映射为 _ 前缀,
				// 如 read→_read, write→_write, exit→_exit。跨平台源码可统一用 POSIX 名。
				if target == "windows" {
					fn = winFn(fn)
				}
				b.ImportAdd(b.Import(dll), fn)
				C.linx = append(C.linx, CLinx{dll, fn})
			} else {
				sep := strings.IndexAny(spec, "!:!")
				if sep >= 0 {
					dll := normalizeLib(target, spec[:sep])
					fn := spec[sep+1:]
					b.ImportAdd(b.Import(dll), fn)
					C.linx = append(C.linx, CLinx{dll, fn})
				}
			}
		}
		collect(n.A)
		collect(n.B)
		collect(n.C)
		collect(n.D)
		for _, c := range n.List {
			collect(c)
		}
	}
	collect(prog)

	// DLL 导出
	if dllMode {
		b.IsDLL = true
		b.ExportName = dllName
		for _, s := range prog.List {
			if s.Kind != NExport {
				continue
			}
			found := -1
			for k := range C.funcs {
				if C.funcs[k].name == s.Name {
					found = k
					break
				}
			}
			if found < 0 {
				fail(nil, fmt.Sprintf("错误: export \"%s\" —— 找不到同名函数", s.Name))
			}
			b.Exports = append(b.Exports, s.Name)
			b.ExportLabOffs = append(b.ExportLabOffs, 0)
			C.exportLabs = append(C.exportLabs, C.funcs[found].lab)
		}
		if len(b.Exports) == 0 {
			fail(nil, "错误: --dll 模式但没有任何 export 声明")
		}
	}

	// ---------------- 发射入口 ----------------
	labMain := C.em.newLabel()
	C.em.bind(labMain)
	e := C.em
	e.push(RBP)
	e.movRR(RBP, RSP)
	e.subRI(RSP, 704)
	e.call(C.labRtInit)
	C.scopeReset()
	if dllMode {
		e.movRI32(RAX, 1)
		e.leave()
		e.ret()
	} else {
		for _, s := range prog.List {
			if s.Kind == NFunc || s.Kind == NExport {
				continue
			}
			genStmt(C, s)
		}
		e.xorRR(RAX, RAX)
		if target == "windows" {
			e.movRR(RCX, RAX)
			e.callExt("kernel32.dll!ExitProcess")
		} else {
			e.movRR(RDI, RAX)
			e.callExt(runtimeLib(target) + "!exit")
		}
		e.int3()
	}

	// 发射运行时与函数
	emitRuntime(C)
	// 发射函数：用下标循环——编译入口代码时可能现造"桩函数"追加进表，
	// 必须连它们一起发射（否则桩的标签未 bind，finish() 报未定义标签）
	for i := 0; i < len(C.funcs); i++ {
		emitFunction(C, &C.funcs[i])
	}

	// DLL DllMain
	labDllMain := 0
	if dllMode {
		labDllMain = e.newLabel()
		e.bind(labDllMain)
		e.push(RBP)
		e.movRR(RBP, RSP)
		e.subRI(RSP, 96)
		e.movRI32(RDX, 1)
		e.movRI32(RCX, 0)
		e.movRI32(R8, 0)
		e.call(C.labRtInit)
		e.movRI32(RAX, 1)
		e.leave()
		e.ret()
	}

	e.finish()

	if dllMode {
		for i, lab := range C.exportLabs {
			b.ExportLabOffs[i] = e.LabOff[lab]
		}
	}
	if dllMode {
		b.EntryOff = e.LabOff[labDllMain]
	} else {
		b.EntryOff = e.LabOff[labMain]
	}

	// ---------------- 写容器 ----------------
	switch target {
	case "windows":
		writePE(b, outPath)
	case "linux":
		writeELF(b, outPath)
	case "mac":
		writeMachO(b, outPath)
	}

	if verbose {
		fmt.Printf("目标        : %s\n", target)
		fmt.Printf("源文件      : %d 个\n", len(srcPaths))
		fmt.Printf("函数        : %d 个\n", len(C.funcs))
		fmt.Printf("导入        : %d 个库 / %d 个函数\n", len(b.Dlls), countImports(b))
		fmt.Printf(".text       : %d 字节机器码\n", b.Secs[textSec].Body.Len())
	}
	fmt.Printf("编译成功 -> %s\n", outPath)
}

// lux-a 全平台通用导入所解析到的宿主 C 运行时库
func luxLib(target string) string {
	switch target {
	case "windows":
		return "msvcrt.dll"
	case "linux":
		return "libc.so.6"
	case "mac":
		return "libSystem.B.dylib"
	}
	return ""
}

// winFn:Windows(msvcrt)下 POSIX libc 名 → msvcrt 下划线名。
// 无下划线的标准 C 名(malloc/memcmp/free 等)原样保留。
func winFn(name string) string {
	switch name {
	case "read":
		return "_read"
	case "write":
		return "_write"
	case "exit":
		return "_exit"
	case "open":
		return "_open"
	case "close":
		return "_close"
	case "lseek":
		return "_lseek"
	case "fstat":
		return "_fstat"
	case "stat":
		return "_stat64"
	case "mmap":
		return "_mmap64"
	}
	return name
}

func countImports(b *Builder) int {
	n := 0
	for _, d := range b.Dlls {
		n += len(d.Funcs)
	}
	return n
}

func usage() {
	fmt.Println("StarC 编译器 starcc-go —— Go 重写版 · 零外部工具链 · 直出原生可执行文件")
	fmt.Println("用法: starcc-go <源1.starc> [源2.starc ...] [选项]")
	fmt.Println("  可一次传多个 .starc/.staro，按顺序合并成一个程序编译")
	fmt.Println("  -o <文件>     指定输出（默认与第一个源文件同名，windows 加 .exe）")
	fmt.Println("  -target <平台> windows | linux | mac（默认跟随宿主系统）")
	fmt.Println("  -v            显示编译统计")
	fmt.Println("  --dll         产出 DLL（仅 windows，需源码含 export 声明）")
	fmt.Println("  -h            帮助")
}
