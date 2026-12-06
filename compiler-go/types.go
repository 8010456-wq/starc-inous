// ============================================================================
//  StarC 编译器（Go 版）· 共享类型与字节缓冲
// ============================================================================
package main

import (
	"encoding/binary"
	"os"
)

var stderrW = os.Stderr

func fail(_ any, msg string) {
	stderrW.WriteString(msg + "\n")
	panic(exitErr{})
}

type exitErr struct{}

// ---------------------------------------------------------------- 字节缓冲

type Buf struct{ P []byte }

func (b *Buf) U8(v byte) { b.P = append(b.P, v) }
func (b *Buf) U16(v uint16) {
	b.P = append(b.P, byte(v), byte(v>>8))
}
func (b *Buf) U32(v uint32) {
	b.P = append(b.P, byte(v), byte(v>>8), byte(v>>16), byte(v>>24))
}
func (b *Buf) U64(v uint64) {
	for i := 0; i < 8; i++ {
		b.P = append(b.P, byte(v>>(8*uint(i))))
	}
}
func (b *Buf) Bytes(d []byte) { b.P = append(b.P, d...) }
func (b *Buf) Str(s string)   { b.P = append(b.P, s...) }
func (b *Buf) Zeros(n int)    { b.P = append(b.P, make([]byte, n)...) }
func (b *Buf) PatchU32(off uint32, v uint32) {
	binary.LittleEndian.PutUint32(b.P[off:off+4], v)
}
func (b *Buf) PatchU64(off uint32, v uint64) {
	binary.LittleEndian.PutUint64(b.P[off:off+8], v)
}
func (b *Buf) Len() uint32 { return uint32(len(b.P)) }
func (b *Buf) Align(a uint32) {
	for b.Len()%a != 0 {
		b.U8(0)
	}
}

// ---------------------------------------------------------------- 段与导入

type Section struct {
	Name  string
	Body  Buf
	VAddr uint32
	Flags uint32
}

type ImportDll struct {
	Dll     string
	Funcs   []string
	IltRva  uint32
	IatRva  uint32
	NameRva uint32
}

type PltCall struct {
	FromSec int
	FromOff uint32
	Sym     string
}

type Builder struct {
	Target   string // windows | linux | mac
	Secs     []*Section
	Dlls     []*ImportDll
	Fixes    []Fix
	PltCalls []PltCall
	EntryOff uint32 // 入口在 .text 段内偏移
	IsDLL    bool
	ExportName    string
	Exports       []string
	ExportLabOffs []uint32
	ExportOrdMap  []uint16
	ExportRelAF   uint32
	TextSec int
}

func (b *Builder) Section(name string, flags uint32) int {
	for i, s := range b.Secs {
		if s.Name == name {
			return i
		}
	}
	b.Secs = append(b.Secs, &Section{Name: name, Flags: flags})
	return len(b.Secs) - 1
}

func (b *Builder) RecordPltCall(sec int, off uint32, sym string) {
	b.PltCalls = append(b.PltCalls, PltCall{sec, off, sym})
}
