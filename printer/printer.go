// Package printer writes an ast.Block as Luau source text.
package printer

import (
	"fmt"
	"strings"

	"github.com/jerr3n/rox/ast"
	"github.com/jerr3n/rox/util"
	"go.uber.org/zap"
)

// Config selects the output style.
// Indent is one level of indentation, for example "\t" or "  ".
// Minify writes the fewest bytes, with no indentation and no newlines.
type Config struct {
	Indent string
	Minify bool
}

// prec gives the binding strength of a binary operator.
// The numbers are the same as in binaryOps in the parser.
type prec struct {
	left, right int
}

// binaryText is the source text of each binary operator.
var binaryText = map[ast.BinaryOp]string{
	ast.OpAdd: "+", ast.OpSub: "-", ast.OpMul: "*", ast.OpDiv: "/",
	ast.OpFloorDiv: "//", ast.OpMod: "%", ast.OpPow: "^", ast.OpConcat: "..",
	ast.OpEq: "==", ast.OpNe: "~=", ast.OpLt: "<", ast.OpLe: "<=",
	ast.OpGt: ">", ast.OpGe: ">=", ast.OpAnd: "and", ast.OpOr: "or",
}

// unaryText is the source text of each unary operator. "not " keeps its space.
var unaryText = map[ast.UnaryOp]string{
	ast.OpNeg: "-", ast.OpNot: "not ", ast.OpLen: "#",
}

// binaryPrec is the priority of each binary operator. It is a copy of the parser values.
var binaryPrec = map[ast.BinaryOp]prec{
	ast.OpOr:  {1, 1},
	ast.OpAnd: {2, 2},

	ast.OpEq: {3, 3}, ast.OpNe: {3, 3}, ast.OpLt: {3, 3},
	ast.OpLe: {3, 3}, ast.OpGt: {3, 3}, ast.OpGe: {3, 3},

	// Concat is right-associative.
	ast.OpConcat: {5, 4},

	ast.OpAdd: {6, 6}, ast.OpSub: {6, 6},

	ast.OpMul: {7, 7}, ast.OpDiv: {7, 7}, ast.OpFloorDiv: {7, 7}, ast.OpMod: {7, 7},

	// Power is right-associative.
	ast.OpPow: {10, 9},
}

// unaryPrec is the same as unaryPriority in the parser.
const unaryPrec = 8

// maxPower is the power of an expression that an operator cannot split.
const maxPower = 100

// quote converts a decoded string back into a Luau literal in double quotes.
func quote(s string) string {
	var out strings.Builder
	out.WriteByte('"')
	// Use bytes, not runes. A string can hold UTF-8 that is not valid, and range changes it to U+FFFD.
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '"':
			out.WriteString(`\"`)
		case c == '\\':
			out.WriteString(`\\`)
		case c == '\n':
			out.WriteString(`\n`)
		case c == '\r':
			out.WriteString(`\r`)
		case c == '\t':
			out.WriteString(`\t`)
		case c < 0x20 || c == 0x7F:
			// Always write 3 digits, so that a digit after the escape is not part of it.
			fmt.Fprintf(&out, `\%03d`, c)
		default:
			// This includes bytes of 0x80 and more, so UTF-8 stays the same.
			out.WriteByte(c)
		}
	}
	out.WriteByte('"')
	return out.String()
}

// escapeInterp is quote for the parts of an interpolated string. It also escapes ` and {.
func escapeInterp(s string) string {
	// quote never writes ` or { in an escape, so to escape them after quote is safe.
	q := quote(s)
	return strings.NewReplacer("`", "\\`", "{", "\\{").Replace(q[1 : len(q)-1])
}

// power returns how strongly e holds its left neighbor and its right neighbor.
func power(e ast.Expr) (left, right int) {
	switch e := e.(type) {
	case *ast.Binary:
		return binaryPrec[e.Op].left, binaryPrec[e.Op].right
	case *ast.Unary:
		return maxPower, unaryPrec
	case *ast.IfExpr:
		return 0, 0
	default:
		return maxPower, maxPower
	}
}

// startsWithParen reports whether the text of a statement starts with "(".
func startsWithParen(s ast.Stmt) bool {
	var e ast.Expr
	switch s := s.(type) {
	case *ast.CallStmt:
		e = s.Call
	case *ast.Assign:
		e = s.Targets[0]
	case *ast.CompoundAssign:
		e = s.Target
	default:
		return false
	}
	_, ok := leftmost(e).(*ast.Paren)
	return ok
}

// leftmost follows the left edge of a suffix chain. For (a).b[c]:d() it returns (a).
func leftmost(e ast.Expr) ast.Expr {
	for {
		switch x := e.(type) {
		case *ast.Field:
			e = x.X
		case *ast.Index:
			e = x.X
		case *ast.Call:
			e = x.Fn
		case *ast.MethodCall:
			e = x.Recv
		default:
			return e
		}
	}
}

// fitsOnOneLine selects a one-line table or a multi-line table.
// A short table with no nested items goes on one line.
// A table that holds a table or a function body gets one line for each item.
func fitsOnOneLine(t *ast.Table) bool {
	if len(t.Items) > 4 {
		return false
	}
	for _, it := range t.Items {
		for _, e := range []ast.Expr{it.Key, it.Value} {
			switch e.(type) {
			case *ast.Table, *ast.Func:
				return false
			}
		}
	}
	return true
}

// Printer converts a block back into Luau source. logger can be nil.
func Printer(file *ast.Block, cfg Config, logger *zap.Logger) string {
	if logger == nil {
		logger = zap.NewNop()
	}
	stmts := 0
	if file != nil {
		stmts = len(file.Stmts)
	}
	logger.Debug("print start", zap.Int("stmts", stmts), zap.Bool("minify", cfg.Minify))
	// out holds the text so far. depth is the current indent level.
	// lineStart is true directly after a newline. The next write then writes the indent first.
	// last is the last byte written, or 0 at the start.
	// lastNumber is true when the last token written was a Number literal.
	var out strings.Builder
	depth := 0
	lineStart := true
	var last byte
	lastNumber := false

	var write func(str string)

	var newline func()
	var indent func()
	var dedent func()
	var list func(n int, sep string, item func(i int))
	var needSpace func(a, b byte) bool

	var blockStmts func(b *ast.Block)
	var body func(b *ast.Block)

	var stmt func(s ast.Stmt)
	var local func(s *ast.Local)
	var localFunc func(s *ast.LocalFunc)
	var funcDecl func(s *ast.FuncDecl)
	var assign func(s *ast.Assign)
	var compoundAssign func(s *ast.CompoundAssign)
	var callStmt func(s *ast.CallStmt)
	var doStmt func(s *ast.Do)
	var whileStmt func(s *ast.While)
	var repeatStmt func(s *ast.Repeat)
	var ifStmt func(s *ast.If)
	var numericFor func(s *ast.NumericFor)
	var genericFor func(s *ast.GenericFor)
	var returnStmt func(s *ast.Return)
	var breakStmt func(s *ast.Break)
	var continueStmt func(s *ast.Continue)

	var exprList func(es []ast.Expr)
	var bindingList func(bs []*ast.Binding)
	var attrs func(f *ast.FuncBody)
	var funcBody func(f *ast.FuncBody)
	var funcName func(n *ast.FuncName)

	var expr func(e ast.Expr)
	var number func(e *ast.Number)
	var prefix func(e ast.Expr)
	var field func(e *ast.Field)
	var index func(e *ast.Index)
	var call func(e *ast.Call)
	var methodCall func(e *ast.MethodCall)
	var paren func(e *ast.Paren)
	var funcExpr func(e *ast.Func)
	var table func(t *ast.Table)
	var item func(it *ast.TableItem)
	var ifExpr func(e *ast.IfExpr)
	var interp func(e *ast.Interp)

	var unary func(e *ast.Unary)
	var binary func(e *ast.Binary)
	var operand func(e ast.Expr, wrap bool)

	// write appends s. At the start of a line, it writes the indent first.
	// In minify mode, it removes spaces at the edges and adds one space only where needSpace says.
	write = func(s string) {
		if cfg.Minify {
			s = strings.Trim(s, " ")
		}
		if s == "" {
			return
		}
		if lineStart && !cfg.Minify {
			out.WriteString(strings.Repeat(cfg.Indent, depth))
		}
		lineStart = false
		// The check also runs in pretty mode, so a missing space cannot join two tokens.
		if last != 0 && needSpace(last, s[0]) {
			out.WriteByte(' ')
		}
		out.WriteString(s)
		last = s[len(s)-1]
		lastNumber = false
	}
	// newline ends the current line. It does nothing in minify mode.
	newline = func() {
		if cfg.Minify {
			return
		}
		out.WriteString("\n")
		last = '\n'
		lineStart = true
	}
	indent = func() {
		depth++
	}
	dedent = func() {
		depth--
	}
	// list prints n items with sep between them.
	list = func(n int, sep string, item func(i int)) {
		for i := range n {
			if i > 0 {
				write(sep)
			}
			item(i)
		}
	}
	// needSpace reports whether the text a followed by b can become one token or a comment.
	// Examples: "local x" and "1 and" need a space.
	// "- -x" needs a space, because "--" starts a comment.
	// "a .. ..." and "a .. .5" need a space.
	// "1 .. x" needs a space, because "1." is a number.
	needSpace = func(a, b byte) bool {
		switch {
		case util.IsWordChar(a) && util.IsWordChar(b):
			return true
		case a == '-' && b == '-':
			return true
		case a == '.' && b == '.':
			return true
		case lastNumber && b == '.':
			return true
		}
		return false
	}

	// blockStmts prints each statement on its own line.
	// It adds ";" when the next statement starts with "(".
	blockStmts = func(b *ast.Block) {
		if b == nil {
			return
		}
		for i, s := range b.Stmts {
			stmt(s)
			if i+1 < len(b.Stmts) && startsWithParen(b.Stmts[i+1]) {
				write(";")
			}
			newline()
		}
	}
	// body prints a nested block one level deeper.
	// It stops on a new line at the current level, before "end", "else" or "until".
	body = func(b *ast.Block) {
		newline()
		indent()
		blockStmts(b)
		dedent()
	}

	// stmt sends each statement to its own function. An unknown type causes a panic.
	stmt = func(s ast.Stmt) {
		switch s := s.(type) {
		case *ast.Local:
			local(s)
		case *ast.LocalFunc:
			localFunc(s)
		case *ast.FuncDecl:
			funcDecl(s)
		case *ast.Assign:
			assign(s)
		case *ast.CompoundAssign:
			compoundAssign(s)
		case *ast.CallStmt:
			callStmt(s)
		case *ast.Do:
			doStmt(s)
		case *ast.While:
			whileStmt(s)
		case *ast.Repeat:
			repeatStmt(s)
		case *ast.If:
			ifStmt(s)
		case *ast.NumericFor:
			numericFor(s)
		case *ast.GenericFor:
			genericFor(s)
		case *ast.Return:
			returnStmt(s)
		case *ast.Break:
			breakStmt(s)
		case *ast.Continue:
			continueStmt(s)
		default:
			logger.Error("unknown statement", zap.String("type", fmt.Sprintf("%T", s)))
			panic(fmt.Sprintf("printer: unknown statement %T", s))
		}
	}
	local = func(s *ast.Local) {
		write("local ")
		bindingList(s.Names)
		if len(s.Values) != 0 {
			write(" = ")
			exprList(s.Values)
		}
	}
	localFunc = func(s *ast.LocalFunc) {
		attrs(s.Body)
		write("local function " + s.Name.Name)
		funcBody(s.Body)
	}
	funcDecl = func(s *ast.FuncDecl) {
		attrs(s.Body)
		write("function ")
		funcName(s.Name)
		funcBody(s.Body)
	}
	assign = func(s *ast.Assign) {
		exprList(s.Targets)
		write(" = ")
		exprList(s.Values)
	}
	compoundAssign = func(s *ast.CompoundAssign) {
		expr(s.Target)
		write(" " + binaryText[s.Op] + "= ")
		expr(s.Value)
	}
	callStmt = func(s *ast.CallStmt) {
		expr(s.Call)
	}
	doStmt = func(s *ast.Do) {
		write("do")
		body(s.Body)
		write("end")
	}
	whileStmt = func(s *ast.While) {
		write("while ")
		expr(s.Cond)
		write(" do")
		body(s.Body)
		write("end")
	}
	repeatStmt = func(s *ast.Repeat) {
		write("repeat")
		body(s.Body)
		write("until ")
		expr(s.Cond)
	}
	ifStmt = func(s *ast.If) {
		write("if ")
		expr(s.Cond)
		write(" then")
		body(s.Then)
		for _, e := range s.ElseIfs {
			write("elseif ")
			expr(e.Cond)
			write(" then")
			body(e.Body)
		}
		if s.Else != nil {
			write("else")
			body(s.Else)
		}
		write("end")
	}
	numericFor = func(s *ast.NumericFor) {
		// Use separate writes, because minify removes spaces only at the edges of one string.
		write("for " + s.Var.Name.Name)
		write(" = ")
		expr(s.Start)
		write(", ")
		expr(s.Stop)
		if s.Step != nil {
			write(", ")
			expr(s.Step)
		}
		write(" do")
		body(s.Body)
		write("end")
	}
	genericFor = func(s *ast.GenericFor) {
		write("for ")
		bindingList(s.Vars)
		write(" in ")
		exprList(s.Exprs)
		write(" do")
		body(s.Body)
		write("end")
	}
	returnStmt = func(s *ast.Return) {
		write("return")
		if len(s.Values) != 0 {
			write(" ")
			exprList(s.Values)
		}
	}
	breakStmt = func(s *ast.Break) {
		write("break")
	}
	continueStmt = func(s *ast.Continue) {
		write("continue")
	}

	exprList = func(es []ast.Expr) {
		list(len(es), ", ", func(i int) {
			expr(es[i])
		})
	}
	bindingList = func(bs []*ast.Binding) {
		list(len(bs), ", ", func(i int) {
			write(bs[i].Name.Name)
		})
	}
	// attrs prints "@native @checked " before the function keyword.
	attrs = func(f *ast.FuncBody) {
		for _, a := range f.Attributes {
			write("@" + a.Name + " ")
		}
	}
	// funcBody prints the part after the name: "(a, b, ...)", the body and "end".
	funcBody = func(f *ast.FuncBody) {
		write("(")
		bindingList(f.Params)
		if f.Vararg {
			if len(f.Params) > 0 {
				write(", ")
			}
			write("...")
		}
		write(")")
		body(f.Body)
		write("end")
	}
	// funcName prints a.b.c:d.
	funcName = func(n *ast.FuncName) {
		list(len(n.Path), ".", func(i int) {
			write(n.Path[i].Name)
		})
		if n.Method != nil {
			write(":" + n.Method.Name)
		}
	}

	// expr sends each expression to its own function. An unknown type causes a panic.
	expr = func(e ast.Expr) {
		switch e := e.(type) {
		case *ast.Nil:
			write("nil")
		case *ast.Bool:
			if e.Value {
				write("true")
			} else {
				write("false")
			}
		case *ast.Number:
			number(e)
		case *ast.String:
			write(quote(e.Value))
		case *ast.Vararg:
			write("...")
		case *ast.Ident:
			write(e.Name)
		case *ast.Field:
			field(e)
		case *ast.Index:
			index(e)
		case *ast.Call:
			call(e)
		case *ast.MethodCall:
			methodCall(e)
		case *ast.Unary:
			unary(e)
		case *ast.Binary:
			binary(e)
		case *ast.Paren:
			paren(e)
		case *ast.Func:
			funcExpr(e)
		case *ast.Table:
			table(e)
		case *ast.IfExpr:
			ifExpr(e)
		case *ast.Interp:
			interp(e)
		default:
			logger.Error("unknown expression", zap.String("type", fmt.Sprintf("%T", e)))
			panic(fmt.Sprintf("printer: unknown expression %T", e))
		}
	}
	// number writes Raw and records that the last token was a number.
	number = func(e *ast.Number) {
		write(e.Raw)
		lastNumber = true
	}
	// prefix prints e. It adds parentheses when e is not already a prefix expression.
	prefix = func(e ast.Expr) {
		switch e.(type) {
		case *ast.Ident, *ast.Field, *ast.Index, *ast.Call, *ast.MethodCall, *ast.Paren:
			expr(e)
		default:
			write("(")
			expr(e)
			write(")")
		}
	}
	field = func(e *ast.Field) {
		prefix(e.X)
		write("." + e.Name.Name)
	}
	index = func(e *ast.Index) {
		prefix(e.X)
		write("[")
		expr(e.Key)
		write("]")
	}
	call = func(e *ast.Call) {
		prefix(e.Fn)
		write("(")
		exprList(e.Args)
		write(")")
	}
	methodCall = func(e *ast.MethodCall) {
		prefix(e.Recv)
		write(":" + e.Method.Name)
		write("(")
		exprList(e.Args)
		write(")")
	}
	paren = func(e *ast.Paren) {
		write("(")
		expr(e.X)
		write(")")
	}
	funcExpr = func(e *ast.Func) {
		attrs(e.Body)
		write("function")
		funcBody(e.Body)
	}
	table = func(t *ast.Table) {
		if len(t.Items) == 0 {
			write("{}")
			return
		}
		// Minify has no newlines, so the multi-line form only adds commas.
		if cfg.Minify || fitsOnOneLine(t) {
			write("{")
			list(len(t.Items), ", ", func(i int) {
				item(t.Items[i])
			})
			write("}")
		} else {
			write("{")
			newline()
			indent()
			for _, i := range t.Items {
				item(i)
				write(",")
				newline()
			}
			dedent()
			write("}")
		}
	}
	item = func(it *ast.TableItem) {
		switch it.Kind {
		case ast.ItemPositional:
			expr(it.Value)
		case ast.ItemNamed:
			write(it.Name.Name + " = ")
			expr(it.Value)
		case ast.ItemKeyed:
			write("[")
			expr(it.Key)
			write("]")
			write(" = ")
			expr(it.Value)
		}
	}
	ifExpr = func(e *ast.IfExpr) {
		write("if ")
		expr(e.Cond)
		write(" then ")
		expr(e.Then)
		for _, b := range e.ElseIfs {
			write(" elseif ")
			expr(b.Cond)
			write(" then ")
			expr(b.Then)
		}
		write(" else ")
		expr(e.Else)
	}
	interp = func(e *ast.Interp) {
		write("`")
		for i, p := range e.Parts {
			write(escapeInterp(p))
			if i < len(e.Exprs) {
				write("{")
				expr(e.Exprs[i])
				write("}")
			}
		}
		write("`")
	}

	// unary writes "- -x" with a space, because "--" starts a comment.
	unary = func(e *ast.Unary) {
		write(unaryText[e.Op])
		u, isUnary := e.X.(*ast.Unary)
		if e.Op == ast.OpNeg && isUnary && u.Op == ast.OpNeg {
			write(" ")
		}
		l, _ := power(e.X)
		operand(e.X, l <= unaryPrec)
	}
	// binary adds parentheses to an operand that binds less strongly than the operator.
	// A tie on the left side needs no parentheses. A tie on the right side needs them.
	// For a right-associative operator, right is one less than left, so a tie on the right does not occur.
	binary = func(e *ast.Binary) {
		p := binaryPrec[e.Op]
		_, lr := power(e.L)
		operand(e.L, lr < p.left)
		write(" " + binaryText[e.Op] + " ")
		rl, _ := power(e.R)
		operand(e.R, rl <= p.right)
	}
	// operand prints e. It adds parentheses when wrap is true.
	operand = func(e ast.Expr, wrap bool) {
		if wrap {
			write("(")
			expr(e)
			write(")")
		} else {
			expr(e)
		}
	}

	blockStmts(file)
	logger.Debug("print done", zap.Int("bytes", out.Len()))
	return out.String()
}
