// ============================================================================
//  StarC 编译器（Go 重写版）· 词法分析器
//  ---------------------------------------------------------------------------
//  ★ 本编译器只保留关键字，零内建函数 ★
//    语言的所有能力（字符串、算术之外的一切）一律在 .staro 内部实现，
//    经 linx / Lux-o / Lux-u / Lux-r 导入外部二进制函数。
//
//  关键字（德语派生）:
//    Funktion Ende Solange Wenn dann Sonst Ausgeben gebe_zurueck
//    wahr falsch und oder nicht
//  导入:
//    linx   "库名!函数名"      —— 通用导入
//    Lux-o  "库名!函数名"      —— Windows 二进制 / 程序扩展
//    Lux-u  "库名!函数名"      —— Linux   二进制 / 程序扩展
//    Lux-r  "库名!函数名"      —— Mac     二进制 / 程序扩展
//    Parallel export
//  ★ linx-o 已不再受支持（详见仓库根 AI_RULES.md）★
// ============================================================================
package main

import "fmt"

type TokenKind int

const (
	TkEOF TokenKind = iota
	TkNum
	TkStr
	TkID
	TkFunktion
	TkEnde
	TkSolange
	TkWenn
	TkDann
	TkSonst
	TkAusgeben
	TkZurueck
	TkWahr
	TkFalsch
	TkUnd
	TkOder
	TkNicht
	TkLinx
	TkLuxO
	TkLuxU
	TkLuxR
	TkLuxA
	TkParallel
	TkExport
	TkAssign
	TkPlus
	TkMinus
	TkStar
	TkSlash
	TkPercent
	TkEq
	TkNe
	TkLt
	TkGt
	TkLe
	TkGe
	TkLparen
	TkRparen
	TkLbrack
	TkRbrack
	TkLbrace
	TkRbrace
	TkComma
	TkDot
	TkSemi
	TkError
)

type Token struct {
	Kind TokenKind
	Ival int64
	Sval string
	Line int
	Col  int
}

var tkNames = map[TokenKind]string{
	TkEOF: "EOF", TkNum: "数字", TkStr: "字符串", TkID: "标识符",
	TkFunktion: "Funktion", TkEnde: "Ende", TkSolange: "Solange",
	TkWenn: "Wenn", TkDann: "dann", TkSonst: "Sonst",
	TkAusgeben: "Ausgeben", TkZurueck: "gebe_zurueck",
	TkWahr: "wahr", TkFalsch: "falsch", TkUnd: "und", TkOder: "oder",
	TkNicht: "nicht", TkLinx: "linx",
	TkLuxO: "Lux-o", TkLuxU: "Lux-u", TkLuxR: "Lux-r",
	TkLuxA: "Lux-a",
	TkParallel: "Parallel", TkExport: "export",
	TkAssign: "=", TkPlus: "+", TkMinus: "-", TkStar: "*", TkSlash: "/",
	TkPercent: "%", TkEq: "==", TkNe: "!=", TkLt: "<", TkGt: ">",
	TkLe: "<=", TkGe: ">=", TkLparen: "(", TkRparen: ")", TkLbrack: "[",
	TkRbrack: "]", TkLbrace: "{", TkRbrace: "}", TkComma: ",",
	TkDot: ".", TkSemi: ";", TkError: "?",
}

func (t Token) name() string { return tkNames[t.Kind] }

type Lexer struct {
	src []rune
	pos int
	line, col int
}

func isDigit(c rune) bool { return c >= '0' && c <= '9' }
func isAlpha(c rune) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == '_'
}

func lxKeyword(w string) TokenKind {
	switch w {
	case "Funktion":
		return TkFunktion
	case "Ende":
		return TkEnde
	case "Solange":
		return TkSolange
	case "Wenn":
		return TkWenn
	case "dann":
		return TkDann
	case "Sonst":
		return TkSonst
	case "Ausgeben":
		return TkAusgeben
	case "gebe_zurueck":
		return TkZurueck
	case "wahr":
		return TkWahr
	case "falsch":
		return TkFalsch
	case "und":
		return TkUnd
	case "oder":
		return TkOder
	case "nicht":
		return TkNicht
	case "linx":
		return TkLinx
	case "Lux-o":
		return TkLuxO
	case "Lux-u":
		return TkLuxU
	case "Lux-r":
		return TkLuxR
	case "Lux-m":
		return TkLuxR
	case "Lux-a":
		return TkLuxA
	case "Parallel":
		return TkParallel
	case "export":
		return TkExport
	}
	return TkID
}

func lxInit(src string) *Lexer {
	return &Lexer{src: []rune(src), line: 1, col: 1}
}

func (L *Lexer) peekc() rune {
	if L.pos >= len(L.src) {
		return 0
	}
	return L.src[L.pos]
}

func (L *Lexer) getc() rune {
	c := L.peekc()
	if c == 0 {
		return 0
	}
	L.pos++
	if c == '\n' {
		L.line++
		L.col = 1
	} else {
		L.col++
	}
	return c
}

func (L *Lexer) scan() Token {
	var t Token
	// 跳过空白与注释（// 与 #）
	for {
		c := L.peekc()
		if c == 0 {
			break
		}
		if c == ' ' || c == '\t' || c == '\r' || c == '\n' {
			L.getc()
			continue
		}
		if c == '/' && L.pos+1 < len(L.src) && L.src[L.pos+1] == '/' {
			for L.peekc() != 0 && L.peekc() != '\n' {
				L.getc()
			}
			continue
		}
		if c == '#' {
			for L.peekc() != 0 && L.peekc() != '\n' {
				L.getc()
			}
			continue
		}
		break
	}
	t.Line, t.Col = L.line, L.col
	c := L.peekc()
	if c == 0 {
		t.Kind = TkEOF
		return t
	}
	// 数字
	if isDigit(c) {
		var v int64
		for isDigit(L.peekc()) {
			v = v*10 + int64(L.getc()-'0')
		}
		t.Kind = TkNum
		t.Ival = v
		return t
	}
	// 标识符 / 关键字（允许连字符：linx / Lux-o / Lux-u / Lux-r）
	if isAlpha(c) {
		st := L.pos
		for isAlpha(L.peekc()) || isDigit(L.peekc()) || L.peekc() == '-' {
			L.getc()
		}
		w := string(L.src[st:L.pos])
		t.Kind = lxKeyword(w)
		t.Sval = w
		return t
	}
	// 字符串
	if c == '"' {
		L.getc()
		var b []rune
		for L.peekc() != 0 && L.peekc() != '"' {
			ch := L.getc()
			if ch == '\\' {
				e := L.getc()
				switch e {
				case 'n':
					ch = '\n'
				case 't':
					ch = '\t'
				case 'r':
					ch = '\r'
				case '0':
					ch = 0
				case '\\':
					ch = '\\'
				case '"':
					ch = '"'
				}
			}
			b = append(b, ch)
		}
		if L.peekc() == '"' {
			L.getc()
		}
		t.Kind = TkStr
		t.Sval = string(b)
		return t
	}
	L.getc()
	switch c {
	case '=':
		if L.peekc() == '=' {
			L.getc()
			t.Kind = TkEq
		} else {
			t.Kind = TkAssign
		}
	case '!':
		if L.peekc() == '=' {
			L.getc()
			t.Kind = TkNe
		} else {
			t.Kind = TkNicht
		}
	case '<':
		if L.peekc() == '=' {
			L.getc()
			t.Kind = TkLe
		} else if L.peekc() == '>' {
			L.getc()
			t.Kind = TkNe
		} else {
			t.Kind = TkLt
		}
	case '>':
		if L.peekc() == '=' {
			L.getc()
			t.Kind = TkGe
		} else {
			t.Kind = TkGt
		}
	case '+':
		t.Kind = TkPlus
	case '-':
		t.Kind = TkMinus
	case '*':
		t.Kind = TkStar
	case '/':
		t.Kind = TkSlash
	case '%':
		t.Kind = TkPercent
	case '(':
		t.Kind = TkLparen
	case ')':
		t.Kind = TkRparen
	case '[':
		t.Kind = TkLbrack
	case ']':
		t.Kind = TkRbrack
	case '{':
		t.Kind = TkLbrace
	case '}':
		t.Kind = TkRbrace
	case ',':
		t.Kind = TkComma
	case '.':
		t.Kind = TkDot
	case ';':
		t.Kind = TkSemi
	default:
		t.Kind = TkError
	}
	return t
}

// Parser: 带一个前瞻 token
type Parser struct {
	L     *Lexer
	cur   Token
	ahead Token
	hasAhead bool
}

func (P *Parser) next() {
	if P.hasAhead {
		P.cur = P.ahead
		P.hasAhead = false
	} else {
		P.cur = P.L.scan()
	}
}

func (P *Parser) peek() *Token {
	if !P.hasAhead {
		P.ahead = P.L.scan()
		P.hasAhead = true
	}
	return &P.ahead
}

func (P *Parser) at(k TokenKind) bool { return P.cur.Kind == k }

func (P *Parser) accept(k TokenKind) bool {
	if P.cur.Kind == k {
		P.next()
		return true
	}
	return false
}

func (P *Parser) expect(k TokenKind, what string) {
	if P.cur.Kind != k {
		failAt(P.cur, fmt.Sprintf("期望 %s，实际是 %s", what, P.cur.name()))
	}
	P.next()
}

func failAt(t Token, msg string) {
	fmt.Fprintf(stderrW, "语法错误 第%d行 第%d列: %s\n", t.Line, t.Col, msg)
	panic(exitErr{})
}
