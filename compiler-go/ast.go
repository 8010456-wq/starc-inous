// ============================================================================
//  StarC 编译器（Go 重写版）· 语法树与递归下降语法分析
//  与 C 版 ast.h 逐节点对齐。
// ============================================================================
package main

import "fmt"

type ValueType int

const (
	TyInt ValueType = iota
	TyStr
	TyArr
	TyAny
)

type NodeKind int

const (
	NProgram NodeKind = iota
	NFunc
	NBlock
	NAssign
	NPrint
	NReturn
	NIf
	NWhile
	NLinx
	NParallel
	NBin
	NUn
	NNum
	NStr
	NVar
	NCall
	NIndex
	NArray
	NExport
	NAssignIdx
)

type Node struct {
	Kind  NodeKind
	Line  int
	Name  string
	Ival  int64
	Sval  string
	A, B, C, D *Node
	List  []*Node
	Names []string
}

func nodeNew(k NodeKind, line int) *Node { return &Node{Kind: k, Line: line} }

func nodePush(p *Node, c *Node) { p.List = append(p.List, c) }

// ---------------- 表达式 ----------------

func (P *Parser) expr() *Node { return P.or() }

func (P *Parser) primary() *Node {
	t := P.cur
	switch t.Kind {
	case TkNum:
		P.next()
		x := nodeNew(NNum, t.Line)
		x.Ival = t.Ival
		return x
	case TkStr:
		P.next()
		x := nodeNew(NStr, t.Line)
		x.Sval = t.Sval
		return x
	case TkWahr:
		P.next()
		x := nodeNew(NNum, t.Line)
		x.Ival = 1
		return x
	case TkFalsch:
		P.next()
		x := nodeNew(NNum, t.Line)
		x.Ival = 0
		return x
	case TkLparen:
		P.next()
		e := P.expr()
		P.expect(TkRparen, ")")
		return e
	case TkLbrack:
		P.next()
		arr := nodeNew(NArray, t.Line)
		if !P.at(TkRbrack) {
			nodePush(arr, P.expr())
			for P.accept(TkComma) {
				nodePush(arr, P.expr())
			}
		}
		P.expect(TkRbrack, "]")
		return arr
	case TkID:
		nm := t.Sval
		P.next()
		if P.at(TkLparen) {
			P.next()
			call := nodeNew(NCall, t.Line)
			call.Name = nm
			if !P.at(TkRparen) {
				nodePush(call, P.expr())
				for P.accept(TkComma) {
					nodePush(call, P.expr())
				}
			}
			P.expect(TkRparen, ")")
			return call
		}
		v := nodeNew(NVar, t.Line)
		v.Name = nm
		return v
	}
	failAt(t, fmt.Sprintf("意外的 %s", t.name()))
	return nil
}

func (P *Parser) postfix() *Node {
	e := P.primary()
	for P.at(TkLbrack) {
		ln := P.cur.Line
		P.next()
		idx := P.expr()
		P.expect(TkRbrack, "]")
		n := nodeNew(NIndex, ln)
		n.A = e
		n.B = idx
		e = n
	}
	return e
}

func (P *Parser) unary() *Node {
	if P.accept(TkMinus) {
		n := nodeNew(NUn, P.cur.Line)
		n.Name = "-"
		n.A = P.unary()
		return n
	}
	if P.accept(TkNicht) {
		n := nodeNew(NUn, P.cur.Line)
		n.Name = "nicht"
		n.A = P.unary()
		return n
	}
	return P.postfix()
}

func binOp(P *Parser, ln int, op string, l, r *Node) *Node {
	n := nodeNew(NBin, ln)
	n.Name = op
	n.A = l
	n.B = r
	return n
}

func (P *Parser) mul() *Node {
	l := P.unary()
	for {
		k := P.cur.Kind
		if k != TkStar && k != TkSlash && k != TkPercent {
			break
		}
		ln := P.cur.Line
		op := map[TokenKind]string{TkStar: "*", TkSlash: "/", TkPercent: "%"}[k]
		P.next()
		l = binOp(P, ln, op, l, P.unary())
	}
	return l
}

func (P *Parser) add() *Node {
	l := P.mul()
	for {
		k := P.cur.Kind
		if k != TkPlus && k != TkMinus {
			break
		}
		ln := P.cur.Line
		op := map[TokenKind]string{TkPlus: "+", TkMinus: "-"}[k]
		P.next()
		l = binOp(P, ln, op, l, P.mul())
	}
	return l
}

func (P *Parser) cmp() *Node {
	l := P.add()
	var op string
	switch P.cur.Kind {
	case TkEq:
		op = "=="
	case TkNe:
		op = "!="
	case TkLt:
		op = "<"
	case TkGt:
		op = ">"
	case TkLe:
		op = "<="
	case TkGe:
		op = ">="
	}
	if op != "" {
		ln := P.cur.Line
		P.next()
		return binOp(P, ln, op, l, P.add())
	}
	return l
}

func (P *Parser) and() *Node {
	l := P.cmp()
	for P.cur.Kind == TkUnd {
		ln := P.cur.Line
		P.next()
		l = binOp(P, ln, "und", l, P.cmp())
	}
	return l
}

func (P *Parser) or() *Node {
	l := P.and()
	for P.cur.Kind == TkOder {
		ln := P.cur.Line
		P.next()
		l = binOp(P, ln, "oder", l, P.and())
	}
	return l
}

// ---------------- 语句 ----------------

func (P *Parser) block() *Node {
	b := nodeNew(NBlock, P.cur.Line)
	for !P.at(TkEnde) && !P.at(TkEOF) && !P.at(TkSonst) {
		s := P.stmt()
		if s != nil {
			nodePush(b, s)
		}
	}
	return b
}

func (P *Parser) stmt() *Node {
	L := P.cur
	ln := L.Line

	if P.accept(TkWenn) {
		cond := P.expr()
		P.accept(TkDann)
		th := P.block()
		var el *Node
		if P.accept(TkSonst) {
			el = P.block()
		}
		P.expect(TkEnde, "Ende")
		if P.at(TkWenn) {
			k2 := P.peek().Kind
			if !(k2 == TkID || k2 == TkNum || k2 == TkLparen || k2 == TkStr ||
				k2 == TkWahr || k2 == TkFalsch || k2 == TkNicht || k2 == TkMinus) {
				P.next()
			}
		}
		n := nodeNew(NIf, ln)
		n.A, n.B, n.C = cond, th, el
		return n
	}
	if P.accept(TkSolange) {
		cond := P.expr()
		body := P.block()
		P.expect(TkEnde, "Ende")
		if P.at(TkSolange) {
			k2 := P.peek().Kind
			if !(k2 == TkID || k2 == TkNum || k2 == TkLparen || k2 == TkStr ||
				k2 == TkWahr || k2 == TkFalsch || k2 == TkNicht || k2 == TkMinus) {
				P.next()
			}
		}
		n := nodeNew(NWhile, ln)
		n.A, n.B = cond, body
		return n
	}
	if P.accept(TkAusgeben) {
		n := nodeNew(NPrint, ln)
		n.A = P.expr()
		return n
	}
	if P.accept(TkZurueck) {
		n := nodeNew(NReturn, ln)
		if !P.at(TkEnde) && !P.at(TkEOF) && !P.at(TkSonst) {
			n.A = P.expr()
		}
		return n
	}
	if P.accept(TkParallel) {
		n := nodeNew(NParallel, ln)
		for !P.at(TkEnde) && !P.at(TkEOF) {
			nodePush(n, P.stmt())
		}
		P.expect(TkEnde, "Ende")
		if P.at(TkParallel) {
			P.next()
		}
		return n
	}
	// linx / Lux-o / Lux-u / Lux-r / Lux-a <导入说明> —— 统一导入机制
	for _, kw := range []TokenKind{TkLinx, TkLuxO, TkLuxU, TkLuxR, TkLuxA} {
		if P.accept(kw) {
			n := nodeNew(NLinx, ln)
			if P.cur.Kind == TkStr || P.cur.Kind == TkID {
				n.Sval = P.cur.Sval
				if kw == TkLuxA {
					// lux-a：全平台通用导入，spec 为纯函数名，编译期解析到宿主运行时库
					n.Sval = "lux-a:" + n.Sval
				}
				P.next()
			} else {
				failAt(P.cur, kwName(kw)+" 后面要跟导入说明（如 \"kernel32.dll!CreateFileA\"）")
			}
			return n
		}
	}
	// 数组元素赋值: a[i] = v
	if P.cur.Kind == TkID && P.peek().Kind == TkLbrack {
		nm := P.cur.Sval
		ln = P.cur.Line
		P.next()
		P.next()
		idx := P.expr()
		P.expect(TkRbrack, "]")
		P.expect(TkAssign, "=")
		n := nodeNew(NAssignIdx, ln)
		v := nodeNew(NVar, ln)
		v.Name = nm
		n.B = v
		n.C = idx
		n.A = P.expr()
		return n
	}
	// 赋值
	if P.cur.Kind == TkID && P.peek().Kind == TkAssign {
		nm := P.cur.Sval
		P.next()
		P.next()
		n := nodeNew(NAssign, ln)
		n.Name = nm
		n.A = P.expr()
		return n
	}
	return P.expr()
}

func kwName(k TokenKind) string { return tkNames[k] }

func parseProgram(P *Parser) *Node {
	prog := nodeNew(NProgram, 1)
	P.next()
	for !P.at(TkEOF) {
		if P.at(TkExport) {
			ln := P.cur.Line
			P.next()
			if !P.at(TkStr) {
				failAt(P.cur, "export 后面要跟字符串形式的函数名")
			}
			ex := nodeNew(NExport, ln)
			ex.Name = P.cur.Sval
			P.next()
			nodePush(prog, ex)
			continue
		}
		if P.at(TkFunktion) {
			ln := P.cur.Line
			P.next()
			if !P.at(TkID) {
				failAt(P.cur, "Funktion 后面要跟函数名")
			}
			f := nodeNew(NFunc, ln)
			f.Name = P.cur.Sval
			P.next()
			P.expect(TkLparen, "(")
			if !P.at(TkRparen) {
				if !P.at(TkID) {
					failAt(P.cur, "参数名无效")
				}
				f.Names = append(f.Names, P.cur.Sval)
				P.next()
				for P.accept(TkComma) {
					if !P.at(TkID) {
						failAt(P.cur, "参数名无效")
					}
					f.Names = append(f.Names, P.cur.Sval)
					P.next()
				}
			}
			P.expect(TkRparen, ")")
			f.A = P.block()
			P.expect(TkEnde, "Ende")
			if P.at(TkFunktion) && P.peek().Kind != TkID {
				P.next()
			}
			nodePush(prog, f)
			continue
		}
		s := P.stmt()
		if s != nil {
			nodePush(prog, s)
		}
	}
	return prog
}
