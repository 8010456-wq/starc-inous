// ============================================================================
//  StarC 编译器（Go 版）· ELF64 可执行文件生成（linux 目标）
//  导入走 PLT/GOT.PLT 懒绑定，DT_NEEDED 动态库，零外部链接器。
// ============================================================================
package main

import (
	"encoding/binary"
	"os"
)

const elfBase = 0x400000

// 段文件偏移表（写出期使用）
var elfFileOff = map[string]uint32{}

func uleb(b *Buf, v uint64) {
	for {
		x := byte(v & 0x7F)
		v >>= 7
		if v != 0 {
			x |= 0x80
		}
		b.U8(x)
		if v == 0 {
			break
		}
	}
}

func writeELF(b *Builder, path string) {
	// 期望段顺序（= LOAD 覆盖顺序）
	order := []string{".text", ".plt", ".rodata", ".dynsym", ".dynstr", ".rela.plt", ".data", ".got.plt", ".dynamic"}
	secs := make([]*Section, 0, len(order))
	for _, nm := range order {
		for _, s := range b.Secs {
			if s.Name == nm {
				secs = append(secs, s)
			}
		}
	}
	b.Secs = secs
	pltSec := b.secIndex(".plt")
	symSec := b.secIndex(".dynsym")
	strSec := b.secIndex(".dynstr")
	relSec := b.secIndex(".rela.plt")
	dynSec := b.secIndex(".dynamic")
	gotSec := b.secIndex(".got.plt")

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

	// .dynstr
	dstr := &b.Secs[strSec].Body
	dstr.P = nil
	dstr.U8(0)
	strOff := func(s string) uint32 {
		o := dstr.Len()
		dstr.Str(s)
		dstr.U8(0)
		return o
	}
	libOff := map[string]uint32{}
	for _, d := range b.Dlls {
		libOff[d.Dll] = strOff(d.Dll)
	}
	fnNameOff := map[string]uint32{}
	for _, sym := range impSyms {
		_, fn := splitSym(sym)
		fnNameOff[fn] = strOff(fn)
	}
	strsz := dstr.Len()

	// .dynsym（[0]=null）
	dsym := &b.Secs[symSec].Body
	dsym.P = nil
	dsym.Zeros(24)
	for range impSyms {
		// st_name 在下面按顺序写
	}
	symNameOffs := make([]uint32, len(impSyms))
	for i, sym := range impSyms {
		_, fn := splitSym(sym)
		symNameOffs[i] = fnNameOff[fn]
	}
	{
		buf := &b.Secs[symSec].Body
		buf.P = nil
		buf.Zeros(24)
		for i := range impSyms {
			buf.U32(symNameOffs[i])
			buf.U8(0x12) // GLOBAL|FUNC
			buf.U8(0)
			buf.U16(0)
			buf.U64(0)
			buf.U64(0)
		}
	}

	// .rela.plt（r_offset 在 vaddr 分配后回填）
	drel := &b.Secs[relSec].Body
	drel.P = nil
	for i := range impSyms {
		drel.U64(0) // r_offset
		drel.U64(uint64(i+1)<<32 | 7)
		drel.U64(0)
	}

	// .dynamic（回填值在 vaddr 分配后写入）
	ddyn := &b.Secs[dynSec].Body
	ddyn.P = nil
	for range b.Dlls {
		ddyn.U64(1) // DT_NEEDED
		ddyn.U64(0) // val 回填
	}
	for i := 0; i < 9*2; i++ { // PLTGOT/PLTRELSZ/PLTREL/JMPREL/SYMTAB/SYMENT/STRTAB/STRSZ/NULL
		ddyn.U64(0)
	}

	// 空段补字节
	for _, s := range b.Secs {
		if s.Body.Len() == 0 {
			s.Body.U8(0)
		}
	}

	// vaddr = elfBase + fileoff（恒等映射，页对齐）
	cur := uint32(0x1000)
	for _, s := range b.Secs {
		cur = alignUp(cur, 0x1000)
		elfFileOff[s.Name] = cur
		s.VAddr = elfBase + cur
		cur += alignUp(s.Body.Len(), 0x1000)
	}
	totalSize := cur

	// .got.plt
	got := &b.Secs[gotSec].Body
	got.P = nil
	got.U64(uint64(b.Secs[dynSec].VAddr)) // got[0] = _DYNAMIC
	got.U64(0)
	got.U64(0)
	gotEntryOff := make([]uint32, len(impSyms))
	for i := range impSyms {
		gotEntryOff[i] = got.Len()
		got.U64(0)
	}
	gotV := b.Secs[gotSec].VAddr
	for i := range impSyms {
		b.Secs[relSec].Body.PatchU32(uint32(8*i), gotV+gotEntryOff[i])
	}

	// .plt：plt0 + 桩
	plt := &b.Secs[pltSec].Body
	plt.P = nil
	pltV := b.Secs[pltSec].VAddr
	// plt0: push [rip+got[1]] (FF 35 disp32) ; jmp [rip+got[2]] (FF 25 disp32)
	plt.U8(0xFF); plt.U8(0x35); plt.U32(0)
	plt.U8(0xFF); plt.U8(0x25); plt.U32(0)
	plt0Disp1 := uint32(2)
	plt0Disp2 := uint32(8)
	plt0End := plt.Len() // 16
	pltOff := make([]uint32, len(impSyms))
	pltGotDispPos := make([]uint32, len(impSyms))
	pltJmpPos := make([]uint32, len(impSyms))
	for i := range impSyms {
		pltOff[i] = plt.Len()
		plt.U8(0xFF)
		plt.U8(0x25)
		pltGotDispPos[i] = plt.Len() // disp 字段位置
		plt.U32(0)
		if i < 128 {
			plt.U8(0x6A)
			plt.U8(byte(i))
		} else {
			plt.U8(0x68)
			plt.U32(uint32(i))
		}
		plt.U8(0xE9)
		pltJmpPos[i] = plt.Len()
		plt.U32(0)
	}
	// 回填 PLT 内部
	plt.PatchU32(plt0Disp1, (gotV+8)-(pltV+plt0Disp1+4))
	plt.PatchU32(plt0Disp2, (gotV+16)-(pltV+plt0Disp2+4))
	for i := range impSyms {
		plt.PatchU32(pltGotDispPos[i], (gotV+gotEntryOff[i])-(pltV+pltGotDispPos[i]+4))
		plt.PatchU32(pltJmpPos[i], plt0End-(pltV+pltJmpPos[i]+4))
	}

	// call rel32 → PLT 桩
	for _, pc := range b.PltCalls {
		idx := -1
		for k, s := range impSyms {
			if s == pc.Sym {
				idx = k
				break
			}
		}
		if idx < 0 {
			fail(nil, "ELF: 未解析导入 " + pc.Sym)
		}
		from := b.Secs[pc.FromSec]
		here := int64(from.VAddr) + int64(pc.FromOff) + 4
		target := int64(pltV) + int64(pltOff[idx])
		from.Body.PatchU32(pc.FromOff, uint32(int32(target-here)))
	}

	// rip → 段内偏移
	for _, f := range b.Fixes {
		if f.Kind != FixRipSec {
			continue
		}
		from := b.Secs[f.FromSec]
		here := int64(from.VAddr) + int64(f.FromOff) + 4
		target := int64(b.Secs[f.ToSec].VAddr) + int64(f.ToOff)
		from.Body.PatchU32(f.FromOff, uint32(int32(target-here)))
	}

	// .dynamic 回填
	{
		patchDyn := func(slot int, val uint64) {
			o := uint32(slot) * 16
			ddyn.PatchU64(o, uint64(val))
		}
		for d := range b.Dlls {
			o := uint32(d) * 16
			ddyn.PatchU64(o+4, uint64(libOff[b.Dlls[d].Dll]))
		}
		slot := len(b.Dlls)
		g := func() uint32 { r := slot; slot++; return uint32(r) }
		patchDyn(int(g()), uint64(gotV))
		patchDyn(int(g()), uint64(len(impSyms))*24) // DT_PLTRELSZ
		patchDyn(int(g()), 7)                       // DT_PLTREL = RELA
		patchDyn(int(g()), uint64(b.Secs[relSec].VAddr))
		patchDyn(int(g()), uint64(b.Secs[symSec].VAddr))
		patchDyn(int(g()), 24) // DT_SYMENT
		patchDyn(int(g()), uint64(b.Secs[strSec].VAddr))
		patchDyn(int(g()), uint64(strsz))
		patchDyn(int(g()), 0) // DT_NULL
	}

	// 程序头：3 个 LOAD + PT_DYNAMIC
	segOf := map[string]int{
		".text": 0, ".plt": 0,
		".rodata": 1, ".dynsym": 1, ".dynstr": 1, ".rela.plt": 1,
		".data": 2, ".got.plt": 2, ".dynamic": 2,
	}
	segFlags := []uint32{5, 4, 6} // R-X, R--, RW-
	type PH struct {
		typ                 uint32
		fl                  uint32
		off, vaddr, fsz, msz, align uint64
	}
	phs := make([]PH, 4)
	for i := 0; i < 3; i++ {
		phs[i] = PH{typ: 1, fl: segFlags[i], align: 0x1000}
	}
	phs[3] = PH{typ: 2, align: 8}
	for _, s := range b.Secs {
		seg := segOf[s.Name]
		fo := uint64(elfFileOff[s.Name])
		end := fo + uint64(s.Body.Len())
		p := &phs[seg]
		if p.msz == 0 {
			p.off, p.vaddr = fo, uint64(elfBase)+fo
		}
		if end-p.off > p.msz {
			p.msz = end - p.off
		}
	}
	for i := 0; i < 3; i++ {
		phs[i].fsz = phs[i].msz
	}
	phs[3].off = uint64(elfFileOff[".dynamic"])
	phs[3].vaddr = uint64(elfBase) + phs[3].off
	phs[3].fsz = uint64(ddyn.Len())
	phs[3].msz = phs[3].fsz

	// shstrtab
	shstr := &Buf{}
	shstr.U8(0)
	shName := map[string]uint32{}
	for _, s := range b.Secs {
		shName[s.Name] = shstr.Len()
		shstr.Str(s.Name)
		shstr.U8(0)
	}
	shstrName := shstr.Len()
	shstr.Str(".shstrtab")
	shstr.U8(0)

	// 组装文件
	phnum := len(phs)
	phoff := uint64(64)
	var out Buf
	out.Zeros(64)
	out.Zeros(phnum * 56)
	for _, s := range b.Secs {
		fo := elfFileOff[s.Name]
		for uint32(len(out.P)) < fo {
			out.U8(0)
		}
		out.Bytes(s.Body.P)
	}
	for uint32(len(out.P)) < totalSize {
		out.U8(0)
	}
	shstrFileOff := uint32(len(out.P))
	shoff := uint64(len(out.P))
	nsh := len(b.Secs) + 1
	out.Zeros(nsh * 64)
	out.Bytes(shstr.P)

	// ELF header
	out.P[0], out.P[1], out.P[2], out.P[3] = 0x7F, 'E', 'L', 'F'
	out.P[4] = 2  // 64-bit
	out.P[5] = 1  // LE
	out.P[6] = 1  // EV_CURRENT
	out.P[7] = 2  // ET_EXEC
	binary.LittleEndian.PutUint16(out.P[16:], 2)
	binary.LittleEndian.PutUint16(out.P[18:], 0x3E)
	binary.LittleEndian.PutUint32(out.P[20:], 1)
	binary.LittleEndian.PutUint64(out.P[24:], uint64(elfBase)+uint64(elfFileOff[".text"])+uint64(b.EntryOff))
	binary.LittleEndian.PutUint64(out.P[32:], phoff)
	binary.LittleEndian.PutUint64(out.P[40:], shoff)
	binary.LittleEndian.PutUint32(out.P[52:], 64)
	binary.LittleEndian.PutUint32(out.P[54:], 56)
	binary.LittleEndian.PutUint32(out.P[56:], uint32(phnum))
	binary.LittleEndian.PutUint32(out.P[58:], 64)
	binary.LittleEndian.PutUint32(out.P[60:], uint32(nsh))
	binary.LittleEndian.PutUint32(out.P[62:], uint32(nsh))

	for i, p := range phs {
		o := 64 + i*56
		binary.LittleEndian.PutUint32(out.P[o:], p.typ)
		binary.LittleEndian.PutUint32(out.P[o+4:], p.fl)
		binary.LittleEndian.PutUint64(out.P[o+8:], p.off)
		binary.LittleEndian.PutUint64(out.P[o+16:], p.vaddr)
		binary.LittleEndian.PutUint64(out.P[o+24:], p.vaddr)
		binary.LittleEndian.PutUint64(out.P[o+32:], p.fsz)
		binary.LittleEndian.PutUint64(out.P[o+40:], p.msz)
		binary.LittleEndian.PutUint64(out.P[o+48:], p.align)
	}

	elfShFlags := map[string]uint32{
		".text": 0x6, ".plt": 0x6, ".rodata": 0x2,
		".dynsym": 0x2, ".dynstr": 0x2, ".rela.plt": 0x2,
		".data": 0x3, ".got.plt": 0x3, ".dynamic": 0x3,
	}
	for i, s := range b.Secs {
		o := int(shoff) + (i+1)*64
		binary.LittleEndian.PutUint32(out.P[o+4:], 1) // sh_type = PROGBITS
		binary.LittleEndian.PutUint32(out.P[o+8:], elfShFlags[s.Name]) // sh_flags
		binary.LittleEndian.PutUint64(out.P[o+16:], uint64(s.VAddr))
		binary.LittleEndian.PutUint32(out.P[o+24:], elfFileOff[s.Name])
		binary.LittleEndian.PutUint32(out.P[o+32:], s.Body.Len())
		binary.LittleEndian.PutUint32(out.P[o+40:], 0) // link
		binary.LittleEndian.PutUint32(out.P[o+44:], 0) // info
		binary.LittleEndian.PutUint32(out.P[o+48:], 1) // sh_addralign
		binary.LittleEndian.PutUint32(out.P[o+56:], shName[s.Name])
	}
	{
		o := int(shoff) + nsh*64
		binary.LittleEndian.PutUint32(out.P[o+24:], shstrFileOff)
		binary.LittleEndian.PutUint32(out.P[o+32:], uint32(len(shstr.P)))
		binary.LittleEndian.PutUint32(out.P[o+56:], shstrName)
	}

	if err := os.WriteFile(path, out.P, 0o755); err != nil {
		fail(nil, "ELF: 写 " + path + " 失败")
	}
}
