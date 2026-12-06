// ============================================================================
//  StarC 编译器（Go 版）· Mach-O64 可执行文件生成（mac 目标）
//  导入走 __got + LC_DYLD_INFO_ONLY bind 操作码，LC_LOAD_DYLIB 加载动态库，
//  LC_MAIN 指定入口，零外部链接器。
//  布局：[头+命令][__text][__rodata][__got][__data][bind 操作码]
// ============================================================================
package main

import "os"

const machBase = 0x100000000

// bind 用段索引：0=PAGEZERO 1=__TEXT 2=__DATA_CONST 3=__DATA 4=__LINKEDIT
const machSegGot = 2

func writeMachO(b *Builder, path string) {
	textSec := b.TextSec
	rodataSec := b.secIndex(".rodata")
	dataSec := b.secIndex(".data")
	gotSec := b.secIndex(".got")

	// 导入符号（保序去重）
	impSyms := []string{}
	seen := map[string]bool{}
	for _, d := range b.Dlls {
		for _, f := range d.Funcs {
			sym := d.Dll + "!" + f
			if !seen[sym] {
				seen[sym] = true
				impSyms = append(impSyms, sym)
			}
		}
	}

	// 动态库列表：libSystem.B.dylib 固定 ordinal 1
	libs := []string{"libSystem.B.dylib"}
	libOrd := map[string]int{"libSystem.B.dylib": 1}
	for _, d := range b.Dlls {
		if d.Dll == "" {
			continue
		}
		if _, ok := libOrd[d.Dll]; !ok {
			libOrd[d.Dll] = len(libs) + 1
			libs = append(libs, d.Dll)
		}
	}

	// 命令区大小（先解析定，再算布局）
	cmdSize := uint32(0)
	cmdSize += 80                       // PAGEZERO
	cmdSize += 8 + 72 + 80              // __TEXT + __text
	cmdSize += 8 + 72 + 80              // __DATA_CONST + __got
	cmdSize += 8 + 72 + 80              // __DATA + __data
	cmdSize += 8 + 72                   // __LINKEDIT
	for _, lib := range libs {
		n := len("/usr/lib/" + lib) + 1
		cmdSize += 8 + 24 + uint32((n+7)&^7)
	}
	cmdSize += 8 + 48 // LC_DYLD_INFO_ONLY
	cmdSize += 8 + 16 // LC_MAIN

	const pgAlign = uint32(0x1000)
	textOff := alignUp(28+cmdSize, 16)
	textLen := b.Secs[textSec].Body.Len()
	rodataLen := b.Secs[rodataSec].Body.Len()
	textRodataEnd := textOff + textLen + rodataLen
	// got 必须落在页对齐的 __DATA_CONST 段首（bind 偏移以段首为基准）
	gotOff := alignUp(textRodataEnd, pgAlign)
	gotLen := uint32(len(impSyms)) * 8
	dataOff := alignUp(gotOff+gotLen, 16)
	dataLen := b.Secs[dataSec].Body.Len()
	bindOff := alignUp(dataOff+dataLen, 8)

	// bind 操作码
	var bind Buf
	for i, sym := range impSyms {
		dl, _ := splitSym(sym)
		ord, ok := libOrd[dl]
		if !ok {
			ord = 1
		}
		bind.U8(0x11)               // SET_TYPE POINTER
		bind.U8(byte(0x40 | ord))   // SET_DYLIB_ORDINAL_IMM
		bind.U8(0x50 | machSegGot)  // SET_SEGMENT_AND_OFFSET_ULEB
		uleb(&bind, uint64(i*8))    // __DATA_CONST 段内偏移
		bind.U8(0x90)               // DO_BIND
	}
	bind.U8(0x00) // DONE
	bindSize := bind.Len()

	// __got 内容（初始 0，dyld 绑定）
	got := &b.Secs[gotSec].Body
	got.P = nil
	for range impSyms {
		got.U64(0)
	}

	// rip 相对回填
	vaddrOf := func(sec int, off uint32) int64 {
		switch sec {
		case textSec:
			return int64(machBase) + int64(textOff) + int64(off)
		case rodataSec:
			return int64(machBase) + int64(textOff+textLen) + int64(off)
		case gotSec:
			return int64(machBase) + int64(gotOff) + int64(off)
		case dataSec:
			return int64(machBase) + int64(dataOff) + int64(off)
		}
		return 0
	}
	for _, f := range b.Fixes {
		var target int64
		if f.ToSec >= 0 {
			target = vaddrOf(f.ToSec, f.ToOff)
		} else {
			idx := -1
			for k, s := range impSyms {
				if s == f.Sym {
					idx = k
					break
				}
			}
			if idx < 0 {
				fail(nil, "Mach-O: 未解析导入 " + f.Sym)
			}
			target = int64(machBase) + int64(gotOff) + int64(idx*8)
		}
		from := b.Secs[f.FromSec]
		here := vaddrOf(f.FromSec, f.FromOff) + 4
		from.Body.PatchU32(f.FromOff, uint32(int32(target-here)))
	}

	// 段地址
	gotSegAddr := machBase + uint64(alignUp(textRodataEnd, pgAlign))
	dataSegAddr := gotSegAddr + uint64(alignUp(gotLen, pgAlign))
	textSegSize := alignUp(textRodataEnd, pgAlign)
	gotSegSize := alignUp(gotLen, pgAlign)
	dataSegSize := alignUp(dataLen, pgAlign)

	// 写出
	var out Buf
	out.U32(0xFEEDFACF)
	out.U32(0x01000007) // x86_64
	out.U32(2)          // MH_EXECUTE
	out.U32(5 + uint32(len(libs)) + 2)
	out.U32(cmdSize)
	out.U32(0x1 | 0x8 | 0x100) // NOUNDEFS|DYLINKER|TWOLEVEL
	out.U32(0)

	segHdr := func(bb *Buf, name string, vmaddr, vmsize, fileoff, filesize uint64, maxprot, initprot, nsects uint32) {
		nm := make([]byte, 16)
		copy(nm, name)
		bb.Bytes(nm)
		bb.U64(vmaddr)
		bb.U64(vmsize)
		bb.U64(fileoff)
		bb.U64(filesize)
		bb.U32(maxprot)
		bb.U32(initprot)
		bb.U32(nsects)
		bb.U32(0)
	}
	secHdr := func(bb *Buf, name, seg string, addr uint64, size uint32, off uint32, flags uint32) {
		nm := make([]byte, 16)
		copy(nm, name)
		bb.Bytes(nm)
		sn := make([]byte, 16)
		copy(sn, seg)
		bb.Bytes(sn)
		bb.U64(addr)
		bb.U64(uint64(size))
		bb.U32(off)
		bb.U32(8)
		bb.U32(0)
		bb.U32(0)
		bb.U32(flags)
		bb.U32(0)
		bb.U32(0)
		bb.U32(0)
	}
	// LC_SEGMENT_64 __PAGEZERO
	out.U32(0x19)
	out.U32(80)
	segHdr(&out, "__PAGEZERO", 0, 0x100000000, 0, 0, 0, 0, 0)
	// __TEXT
	out.U32(0x19)
	out.U32(8 + 72 + 80)
	segHdr(&out, "__TEXT", machBase, uint64(textSegSize), 0, uint64(textSegSize), 5, 5, 1)
	secHdr(&out, "__text", "__TEXT", machBase+uint64(textOff), textLen, textOff, 0x80000400)
	// __DATA_CONST
	out.U32(0x19)
	out.U32(8 + 72 + 80)
	segHdr(&out, "__DATA_CONST", gotSegAddr, uint64(gotSegSize), uint64(gotOff), uint64(gotSegSize), 3, 3, 1)
	secHdr(&out, "__got", "__DATA_CONST", gotSegAddr, gotLen, gotOff, 6)
	// __DATA
	out.U32(0x19)
	out.U32(8 + 72 + 80)
	segHdr(&out, "__DATA", dataSegAddr, uint64(dataSegSize), uint64(dataOff), uint64(dataSegSize), 3, 3, 1)
	secHdr(&out, "__data", "__DATA", dataSegAddr, dataLen, dataOff, 0)
	// __LINKEDIT
	out.U32(0x19)
	out.U32(80)
	segHdr(&out, "__LINKEDIT", 0, 0, uint64(bindOff), uint64(bindSize), 1, 1, 0)
	// LC_LOAD_DYLIB
	for _, lib := range libs {
		name := "/usr/lib/" + lib
		start := out.Len()
		out.U32(0xC)
		sz := uint32(8 + 24 + (len(name)+1+7)&^7)
		out.U32(sz)
		out.U32(0)
		out.U32(0)
		out.U32(0)
		out.U32(0)
		out.U32(0)
		out.U32(0)
		out.Str(name)
		out.U8(0)
		for (out.Len()-start)%8 != 0 {
			out.U8(0)
		}
		_ = sz
	}
	// LC_DYLD_INFO_ONLY
	out.U32(0x22)
	out.U32(8 + 48)
	out.U32(0)
	out.U32(0)
	out.U32(bindOff)
	out.U32(bindSize)
	out.U32(0)
	out.U32(0)
	out.U32(0)
	out.U32(0)
	out.U32(0)
	out.U32(0)
	// LC_MAIN
	out.U32(0x28 | 0x80000000)
	out.U32(8 + 16)
	out.U64(uint64(textOff + b.EntryOff))
	out.U64(0)

	if uint32(out.Len()) > textOff {
		fail(nil, "Mach-O: 加载命令区超出预留")
	}
	cmdsEnd := uint32(len(out.P)) // 实际命令区结束位置
	for uint32(len(out.P)) < textOff {
		out.U8(0)
	}
	out.PatchU32(16, cmdsEnd-28) // sizeofcmds 回填为真实值
	// 内容
	out.Bytes(b.Secs[textSec].Body.P)
	out.Bytes(b.Secs[rodataSec].Body.P)
	for uint32(len(out.P)) < gotOff {
		out.U8(0)
	}
	out.Bytes(got.P)
	for uint32(len(out.P)) < dataOff {
		out.U8(0)
	}
	out.Bytes(b.Secs[dataSec].Body.P)
	for uint32(len(out.P)) < bindOff {
		out.U8(0)
	}
	out.Bytes(bind.P)

	if err := os.WriteFile(path, out.P, 0o755); err != nil {
		fail(nil, "Mach-O: 写 " + path + " 失败")
	}
}
