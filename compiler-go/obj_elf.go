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

// 动态链接器路径（PT_INTERP）：没有它，内核会直接从第一条指令开始跑，
// 而第一条指令就要经 PLT 调外部函数 → 必崩。
const elfInterp = "/lib64/ld-linux-x86-64.so.2\x00"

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
	order := []string{".text", ".plt", ".rodata", ".gnu.hash", ".dynsym", ".dynstr", ".rela.plt", ".data", ".got.plt", ".dynamic"}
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
	gnuHashSec := b.secIndex(".gnu.hash")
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

	// .gnu.hash：ld.so 按名字解析 write/malloc/... 必需
	// 格式: nbuckets u32 | symoffset u32 | bloom_size u32 | bloom_shift u32
	//       bloom[bloom_size] u64 | buckets[nbuckets] u32 | chain[N-symoffset] u32
	{
		const nbuckets, symoffset, bloomSize, bloomShift uint32 = 1, 1, 1, 6
		var bloom uint64
		var chains []uint32
		if len(impSyms) > 0 {
			chains = make([]uint32, len(impSyms))
		}
		for i, sym := range impSyms {
			_, nm := splitSym(sym)
			var h uint32 = 5381
			for j := 0; j < len(nm); j++ {
				h = h*33 + uint32(nm[j])
			}
			bloom |= uint64(1) << (uint(h) % 64)
			bloom |= uint64(1) << ((uint(h) >> bloomShift) % 64)
			chains[i] = h &^ 1 // 末位=0（非链尾）
		}
		if len(chains) > 0 {
			chains[len(chains)-1] |= 1 // 链尾
		}
		gh := &b.Secs[gnuHashSec].Body
		gh.P = nil
		gh.U32(nbuckets)
		gh.U32(symoffset)
		gh.U32(bloomSize)
		gh.U32(bloomShift)
		gh.U64(bloom)
		if len(impSyms) > 0 {
			gh.U32(symoffset) // 唯一桶：第 1 个动态符号
		} else {
			gh.U32(0)
		}
		for _, c := range chains {
			gh.U32(c)
		}
	}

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
	// 13 个 tag/val 对：GNU_HASH/PLTGOT/PLTRELSZ/PLTREL/JMPREL/RELA/RELASZ/
	// RELAENT/SYMTAB/SYMENT/STRTAB/STRSZ/NULL
	for i := 0; i < 13; i++ {
		ddyn.U64(0)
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
		// Elf64_Rela 每条 24 字节：r_offset(8) + r_info(8) + r_addend(8)
		// 之前步长写成 8，覆盖了后续记录的 r_info / r_addend
		b.Secs[relSec].Body.PatchU64(uint32(24*i), uint64(gotV+gotEntryOff[i]))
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
	_ = plt.Len() // plt0 固定 16 字节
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
		// 两边都是 .plt 段内偏移，不能把段内偏移和虚拟地址相减；
		// 目标是 PT0 起点（偏移 0），不是第一桩的起点 plt0End
		plt.PatchU32(pltJmpPos[i], uint32(-int32(pltJmpPos[i]+4)))
	}
	// GOT.PLT 懒绑定初值：指向对应桩的 `push imm8` 指令（桩起点 +6）
	for i := range impSyms {
		got.PatchU64(gotEntryOff[i], uint64(pltV)+uint64(pltOff[i])+6)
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

	// .dynamic 回填：Elf64_Dyn = { d_tag:u64, d_val:u64 }，每项 16 字节。
	// tag 在 o，val 在 o+8 —— 之前错把 val 写进 o / o+4，整张表全错位。
	{
		patchDyn := func(slot int, tag uint64, val uint64) {
			o := uint32(slot) * 16
			ddyn.PatchU64(o, tag)
			ddyn.PatchU64(o+8, val)
		}
		for d := range b.Dlls {
			o := uint32(d) * 16
			ddyn.PatchU64(o, 1) // DT_NEEDED
			ddyn.PatchU64(o+8, uint64(libOff[b.Dlls[d].Dll]))
		}
		slot := len(b.Dlls)
		g := func() uint32 { r := slot; slot++; return uint32(r) }
		relaV := uint64(b.Secs[relSec].VAddr)
		relaSz := uint64(len(impSyms)) * 24
		patchDyn(int(g()), 0x6ffffef5, uint64(b.Secs[gnuHashSec].VAddr)) // DT_GNU_HASH
		patchDyn(int(g()), 3, uint64(gotV)) // DT_PLTGOT
		patchDyn(int(g()), 2, relaSz)       // DT_PLTRELSZ
		patchDyn(int(g()), 20, 7)           // DT_PLTREL = DT_RELA
		patchDyn(int(g()), 23, relaV)       // DT_JMPREL
		patchDyn(int(g()), 7, relaV)        // DT_RELA
		patchDyn(int(g()), 8, relaSz)       // DT_RELASZ
		patchDyn(int(g()), 9, 24)           // DT_RELAENT
		patchDyn(int(g()), 6, uint64(b.Secs[symSec].VAddr)) // DT_SYMTAB
		patchDyn(int(g()), 11, 24)          // DT_SYMENT
		patchDyn(int(g()), 5, uint64(b.Secs[strSec].VAddr)) // DT_STRTAB
		patchDyn(int(g()), 10, uint64(strsz)) // DT_STRSZ
		patchDyn(int(g()), 0, 0)            // DT_NULL
	}

	// 程序头：PT_INTERP + 3 个 LOAD + PT_DYNAMIC
	segOf := map[string]int{
		".text": 0, ".plt": 0,
		".rodata": 1, ".gnu.hash": 1, ".dynsym": 1, ".dynstr": 1, ".rela.plt": 1,
		".data": 2, ".got.plt": 2, ".dynamic": 2,
	}
	segFlags := []uint32{5, 4, 6} // R-X, R--, RW-
	type PH struct {
		typ                 uint32
		fl                  uint32
		off, vaddr, fsz, msz, align uint64
	}
	const (
		phInterp = 0
		phLoad0  = 1 // LOAD #0 / #1 / #2 → 索引 1..3
		phDyn    = 4
	)
	phs := make([]PH, 5)
	for i := 0; i < 3; i++ {
		phs[phLoad0+i] = PH{typ: 1, fl: segFlags[i], align: 0x1000}
	}
	phs[phDyn] = PH{typ: 2, align: 8}
	// PT_INTERP：路径字符串紧跟在程序头表之后
	interpOff := uint64(64 + len(phs)*56)
	interpLen := uint64(len(elfInterp))
	phs[phInterp] = PH{
		typ: 3, fl: 4, // PT_INTERP, PF_R
		off: interpOff, vaddr: uint64(elfBase) + interpOff,
		fsz: interpLen, msz: interpLen, align: 1,
	}
	for _, s := range b.Secs {
		seg := segOf[s.Name]
		fo := uint64(elfFileOff[s.Name])
		end := fo + uint64(s.Body.Len())
		p := &phs[phLoad0+seg]
		if p.msz == 0 {
			p.off, p.vaddr = fo, uint64(elfBase)+fo
		}
		if end-p.off > p.msz {
			p.msz = end - p.off
		}
	}
	for i := 0; i < 3; i++ {
		phs[phLoad0+i].fsz = phs[phLoad0+i].msz
	}
	phs[phDyn].off = uint64(elfFileOff[".dynamic"])
	phs[phDyn].vaddr = uint64(elfBase) + phs[phDyn].off
	phs[phDyn].fsz = uint64(ddyn.Len())
	phs[phDyn].msz = phs[phDyn].fsz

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
	// 动态链接器路径紧跟程序头表——PT_INTERP 指向这里
	if uint32(len(out.P)) != uint32(interpOff) {
		fail(nil, "ELF: PT_INTERP 偏移不一致")
	}
	out.Str(elfInterp)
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
	shoff := uint64(len(out.P))
	nsh := len(b.Secs) + 1         // 0 号空节 + 真实节
	shnum := nsh + 1               // 再加 .shstrtab 自身的节头
	out.Zeros(shnum * 64)
	shstrFileOff := uint32(len(out.P))
	out.Bytes(shstr.P)

	// ELF header
	out.P[0], out.P[1], out.P[2], out.P[3] = 0x7F, 'E', 'L', 'F'
	out.P[4] = 2  // 64-bit
	out.P[5] = 1  // LE
	out.P[6] = 1  // EV_CURRENT
	out.P[7] = 3  // EI_OSABI = ELFOSABI_LINUX（e_type 在 out.P[16]，那里已是 ET_EXEC=2）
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
	binary.LittleEndian.PutUint32(out.P[60:], uint32(shnum)) // e_shnum = 节头总数
	binary.LittleEndian.PutUint32(out.P[62:], uint32(nsh))   // e_shstrndx = .shstrtab 的节头下标（0..shnum-1）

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
		".text": 0x6, ".plt": 0x6, ".rodata": 0x2, ".gnu.hash": 0x2,
		".dynsym": 0x2, ".dynstr": 0x2, ".rela.plt": 0x2,
		".data": 0x3, ".got.plt": 0x3, ".dynamic": 0x3,
	}
	// SHT_PROGBITS=1 / DYNSYM=11 / STRTAB=3 / RELA=4 / DYNAMIC=6
	elfShType := map[string]uint32{
		".text": 1, ".plt": 1, ".rodata": 1, ".data": 1, ".got.plt": 1,
		".gnu.hash": 0x6ffffff6, // SHT_GNU_HASH
		".dynsym": 11, ".dynstr": 3, ".rela.plt": 4, ".dynamic": 6,
	}
	for i, s := range b.Secs {
		o := int(shoff) + (i+1)*64
		binary.LittleEndian.PutUint32(out.P[o+4:], elfShType[s.Name]) // sh_type
		binary.LittleEndian.PutUint32(out.P[o+8:], elfShFlags[s.Name]) // sh_flags
		binary.LittleEndian.PutUint64(out.P[o+16:], uint64(s.VAddr))
		binary.LittleEndian.PutUint32(out.P[o+24:], elfFileOff[s.Name])
		binary.LittleEndian.PutUint32(out.P[o+32:], s.Body.Len())
		var link, info, align, entsize uint32
		switch s.Name {
		case ".dynsym":
			link, align, entsize = uint32(strSec+1), 8, 24 // 关联 .dynstr
		case ".rela.plt":
			link, info, align, entsize = uint32(symSec+1), uint32(pltSec+1), 8, 24
		default:
			align = 1
		}
		binary.LittleEndian.PutUint32(out.P[o+0:], shName[s.Name]) // sh_name
		binary.LittleEndian.PutUint32(out.P[o+40:], link)          // sh_link
		binary.LittleEndian.PutUint32(out.P[o+44:], info)          // sh_info
		binary.LittleEndian.PutUint32(out.P[o+48:], align)         // sh_addralign
		binary.LittleEndian.PutUint32(out.P[o+56:], entsize)       // sh_entsize
	}
	{
		o := int(shoff) + nsh*64 // .shstrtab 自己的节头
		binary.LittleEndian.PutUint32(out.P[o+0:], shstrName)
		binary.LittleEndian.PutUint32(out.P[o+4:], 3) // SHT_STRTAB
		binary.LittleEndian.PutUint32(out.P[o+24:], shstrFileOff)
		binary.LittleEndian.PutUint32(out.P[o+32:], uint32(len(shstr.P)))
		binary.LittleEndian.PutUint32(out.P[o+48:], 1)
	}

	if err := os.WriteFile(path, out.P, 0o755); err != nil {
		fail(nil, "ELF: 写 " + path + " 失败")
	}
}
