// ============================================================================
//  StarC 编译器（Go 版）· 目标容器：PE32+（windows）
//  机器码 + 数据 + 导入表直接拼成原生 PE32+，零外部链接器。
// ============================================================================
package main

import "os"

// 运行时基础库名（按目标）
func runtimeLib(target string) string {
	switch target {
	case "windows":
		return "kernel32.dll"
	case "linux":
		return "libc.so.6"
	case "mac":
		return "libSystem.B.dylib"
	}
	return ""
}

// 导入库规范化：缺扩展名时按目标补默认扩展名
func normalizeLib(target, lib string) string {
	hasDot := false
	for i := 0; i < len(lib); i++ {
		if lib[i] == '.' {
			hasDot = true
			break
		}
	}
	if hasDot {
		return lib
	}
	switch target {
	case "windows":
		return lib + ".dll"
	case "linux":
		return lib + ".so"
	case "mac":
		return lib + ".dylib"
	}
	return lib
}

const (
	peImageBase = 0x140000000
	peSecAlign  = 0x1000
	peFileAlign = 0x200
	scRX        = 0x00000020 | 0x60000000
	scR         = 0x40000000
	scRW        = 0x00000040 | 0x40000000 | 0x80000000
	scIDATA     = 0x00000040 | 0x40000000 | 0xC0000000
)

func alignUp(v, a uint32) uint32 { return (v + a - 1) / a * a }

func (b *Builder) secIndex(name string) int {
	for i, s := range b.Secs {
		if s.Name == name {
			return i
		}
	}
	fail(nil, "内部错误: 缺少段 " + name)
	return -1
}

func (b *Builder) FindImport(dll string) *ImportDll {
	for _, d := range b.Dlls {
		if d.Dll == dll {
			return d
		}
	}
	return nil
}

func (b *Builder) Import(dll string) *ImportDll {
	if d := b.FindImport(dll); d != nil {
		return d
	}
	d := &ImportDll{Dll: dll}
	b.Dlls = append(b.Dlls, d)
	return d
}

func (b *Builder) ImportAdd(d *ImportDll, fn string) {
	for _, f := range d.Funcs {
		if f == fn {
			return
		}
	}
	d.Funcs = append(d.Funcs, fn)
}

func splitSym(sym string) (string, string) {
	for i := 0; i < len(sym); i++ {
		if sym[i] == '!' || sym[i] == ':' {
			return sym[:i], sym[i+1:]
		}
	}
	return "", sym
}

func writePE(b *Builder, path string) {
	for _, s := range b.Secs {
		if s.Body.Len() == 0 {
			s.Body.U8(0)
		}
	}
	// .idata 挪到末尾（RVA 递增）
	idataIdx := b.secIndex(".idata")
	if idataIdx != len(b.Secs)-1 {
		tmp := b.Secs[idataIdx]
		b.Secs = append(b.Secs[:idataIdx], b.Secs[idataIdx+1:]...)
		b.Secs = append(b.Secs, tmp)
	}
	var edata, reloc *Section
	if b.IsDLL {
		edata = b.Secs[b.secIndex(".edata")]
		reloc = b.Secs[b.secIndex(".reloc")]
		reloc.Body.P = nil
		reloc.Body.U32(0)
		reloc.Body.U32(8)
	}

	// .idata 长度先算准
	idata := b.Secs[b.secIndex(".idata")]
	{
		sz := uint32((len(b.Dlls) + 1) * 20)
		for _, d := range b.Dlls {
			sz += (uint32(len(d.Funcs)) + 1) * 8 * 2
			for _, f := range d.Funcs {
				sz += 2 + uint32(len(f)) + 1 + 1
			}
			sz++
		}
		idata.Body.P = nil
		idata.Body.Zeros(int(sz + 64))
	}

	// 分配 RVA
	rva := uint32(0x1000)
	for _, s := range b.Secs {
		s.VAddr = rva
		rva += alignUp(s.Body.Len(), peSecAlign)
	}

	// DLL 导出表（.edata）
	var edataRelAF uint32
	if b.IsDLL {
		n := uint32(len(b.Exports))
		ord := make([]int, n)
		for i := range ord {
			ord[i] = i
		}
		for i := 1; i < int(n); i++ {
			key := ord[i]
			j := i - 1
			for j >= 0 && b.Exports[ord[j]] > b.Exports[key] {
				ord[j+1] = ord[j]
				j--
			}
			ord[j+1] = key
		}
		sorted := make([]string, n)
		ordMap := make([]uint16, n)
		for i, o := range ord {
			sorted[i] = b.Exports[o]
			ordMap[i] = uint16(o)
		}
		b.Exports = sorted
		b.ExportOrdMap = ordMap
		edataRelAF = 40
		edataSize := 40 + 4*n + 4*n + 2*n
		for _, en := range b.Exports {
			edataSize += uint32(len(en)) + 1
		}
		edataSize += uint32(len(b.ExportName)) + 1
		edata.Body.P = nil
		edata.Body.Zeros(int(edataSize))
		b.ExportRelAF = edataRelAF

		eb := &edata.Body
		afRva := edata.VAddr + edataRelAF
		anRva := afRva + 4*n
		aoRva := anRva + 4*n
		strRva := aoRva + 2*n
		cur := strRva
		strOff := make([]uint32, n)
		for i := range b.Exports {
			strOff[i] = cur
			cur += uint32(len(b.Exports[i])) + 1
		}
		dllNameRva := cur
		eb.U32(0)
		eb.U32(0)
		eb.U16(0)
		eb.U16(0)
		eb.U32(dllNameRva)
		eb.U32(1)
		eb.U32(n)
		eb.U32(n)
		eb.U32(afRva)
		eb.U32(anRva)
		eb.U32(aoRva)
		for i := uint32(0); i < n; i++ {
			eb.U32(0)
		}
		for i := uint32(0); i < n; i++ {
			eb.U32(strOff[i])
		}
		for i := uint32(0); i < n; i++ {
			eb.U16(ordMap[i])
		}
		for _, en := range b.Exports {
			eb.Str(en)
			eb.U8(0)
		}
		eb.Str(b.ExportName)
		eb.U8(0)
	}

	// 导入表（.idata）
	{
		bb := &idata.Body
		bb.P = nil
		bb.Zeros((len(b.Dlls) + 1) * 20)
		cur := idata.VAddr + uint32((len(b.Dlls)+1)*20)
		iltRvas := make([]uint32, len(b.Dlls))
		iatRvas := make([]uint32, len(b.Dlls))
		hnRva := make([]uint32, len(b.Dlls))
		nmRva := make([]uint32, len(b.Dlls))
		for d := range b.Dlls {
			iltRvas[d] = cur
			cur += (uint32(len(b.Dlls[d].Funcs)) + 1) * 8
		}
		for d := range b.Dlls {
			iatRvas[d] = cur
			cur += (uint32(len(b.Dlls[d].Funcs)) + 1) * 8
		}
		for d := range b.Dlls {
			hnRva[d] = cur
			for _, f := range b.Dlls[d].Funcs {
				cur += 2 + uint32(len(f)) + 1
				cur = (cur + 1) & ^uint32(1)
			}
			cur = (cur + 1) & ^uint32(1)
		}
		for d := range b.Dlls {
			nmRva[d] = cur
			cur += uint32(len(b.Dlls[d].Dll)) + 1
			cur = (cur + 1) & ^uint32(1)
		}
		for d, dl := range b.Dlls {
			dl.IltRva = iltRvas[d]
			dl.IatRva = iatRvas[d]
			dl.NameRva = nmRva[d]
			hn := hnRva[d]
			for _, f := range dl.Funcs {
				bb.U64(uint64(hn))
				hn += 2 + uint32(len(f)) + 1
				hn = (hn + 1) & ^uint32(1)
			}
			bb.U64(0)
		}
		for _, dl := range b.Dlls {
			hn := hnRva[b.dllIdx(dl.Dll)]
			for _, f := range dl.Funcs {
				bb.U64(uint64(hn))
				hn += 2 + uint32(len(f)) + 1
				hn = (hn + 1) & ^uint32(1)
			}
			bb.U64(0)
		}
		for _, dl := range b.Dlls {
			for _, f := range dl.Funcs {
				bb.U16(0)
				bb.Str(f)
				bb.U8(0)
				bb.Align(2)
			}
		}
		for _, dl := range b.Dlls {
			bb.Str(dl.Dll)
			bb.U8(0)
			bb.Align(2)
		}
		for d, dl := range b.Dlls {
			o := d * 20
			bb.PatchU32(uint32(o), dl.IltRva)
			bb.PatchU32(uint32(o+12), dl.NameRva)
			bb.PatchU32(uint32(o+16), dl.IatRva)
		}
	}

	// 回填导出函数地址表
	if b.IsDLL && edata != nil {
		textRva := b.Secs[b.TextSec].VAddr
		for i := range b.Exports {
			edata.Body.PatchU32(b.ExportRelAF+4*uint32(i), textRva+b.ExportLabOffs[i])
		}
	}

	// 镜像大小
	imageSize := uint32(0)
	for _, s := range b.Secs {
		if en := s.VAddr + alignUp(s.Body.Len(), peSecAlign); en > imageSize {
			imageSize = en
		}
	}

	// rip 相对回填（含导入符号 → IAT 槽）
	for _, f := range b.Fixes {
		from := b.Secs[f.FromSec]
		here := int64(from.VAddr) + int64(f.FromOff) + 4
		var target int64
		if f.ToSec >= 0 {
			target = int64(b.Secs[f.ToSec].VAddr) + int64(f.ToOff)
		} else {
			dl, fn := splitSym(f.Sym)
			d := b.FindImport(dl)
			if d == nil {
				fail(nil, "PE: 未解析导入 " + f.Sym)
			}
			idx := -1
			for k, g := range d.Funcs {
				if g == fn {
					idx = k
					break
				}
			}
			if idx < 0 {
				fail(nil, "PE: 未解析导入 " + f.Sym)
			}
			target = int64(d.IatRva) + int64(idx)*8
		}
		b.Secs[f.FromSec].Body.PatchU32(f.FromOff, uint32(int32(target-here)))
	}

	// 文件布局
	nsec := uint32(len(b.Secs))
	headersSize := 0x40 + 4 + 20 + 240 + nsec*40
	headersAligned := alignUp(headersSize, peFileAlign)
	textRva := b.Secs[b.TextSec].VAddr
	textSize := b.Secs[b.TextSec].Body.Len()

	var f Buf
	f.Zeros(64)
	f.P[0], f.P[1] = 'M', 'Z'
	f.PatchU32(0x3C, 0x40)
	f.U32(0x00004550)
	f.U16(0x8664)
	f.U16(uint16(nsec))
	f.U32(0)
	f.U32(0)
	f.U32(0)
	f.U16(240)
	if b.IsDLL {
		f.U16(0x2022)
	} else {
		f.U16(0x0022)
	}
	f.U16(0x20B)
	f.U8(1)
	f.U8(0)
	f.U32(textSize)
	f.U32(0)
	f.U32(0)
	f.U32(textRva + b.EntryOff)
	f.U32(textRva)
	f.U64(peImageBase)
	f.U32(peSecAlign)
	f.U32(peFileAlign)
	f.U16(6)
	f.U16(0)
	f.U16(0)
	f.U16(0)
	f.U16(6)
	f.U16(0)
	f.U32(0)
	f.U32(imageSize)
	f.U32(headersAligned)
	f.U32(0)
	f.U16(3)
	f.U16(0x8100)
	f.U64(0x4000000)
	f.U64(0x100000)
	f.U64(0x100000)
	f.U64(0x1000)
	f.U32(0)
	f.U32(16)
	for i := 0; i < 16; i++ {
		f.U32(0)
		f.U32(0)
	}
	{
		o := uint32(0x40 + 4 + 20 + 112 + 8*1)
		f.PatchU32(o, idata.VAddr)
		f.PatchU32(o+4, uint32((len(b.Dlls)+1)*20))
	}
	if b.IsDLL && edata != nil {
		o := uint32(0x40 + 4 + 20 + 112 + 8*0)
		f.PatchU32(o, edata.VAddr)
		f.PatchU32(o+4, edata.Body.Len())
	}
	if b.IsDLL && reloc != nil {
		o := uint32(0x40 + 4 + 20 + 112 + 8*5)
		f.PatchU32(o, reloc.VAddr)
		f.PatchU32(o+4, reloc.Body.Len())
	}
	off := headersAligned
	for _, s := range b.Secs {
		nm := make([]byte, 8)
		copy(nm, s.Name)
		f.Bytes(nm)
		f.U32(s.Body.Len())
		f.U32(s.VAddr)
		f.U32(alignUp(s.Body.Len(), peFileAlign))
		f.U32(off)
		f.U32(0)
		f.U32(0)
		f.U16(0)
		f.U16(0)
		f.U32(s.Flags)
		off += alignUp(s.Body.Len(), peFileAlign)
	}
	f.Align(peFileAlign)
	for _, s := range b.Secs {
		f.Bytes(s.Body.P)
		f.Align(peFileAlign)
	}
	if err := os.WriteFile(path, f.P, 0o644); err != nil {
		fail(nil, "PE: 写 " + path + " 失败")
	}
}

func (b *Builder) dllIdx(dll string) int {
	for i, d := range b.Dlls {
		if d.Dll == dll {
			return i
		}
	}
	return -1
}
