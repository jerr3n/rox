// Package ast defines the syntax tree for Luau source.
// The parser builds this tree. The other passes read it, change it, and give it to the printer.
package ast

import (
	"github.com/jerr3n/rox/util"
)

// Pos is a byte offset into the source file.
type Pos int

// Span holds the source range of a node.
// Start is the offset of the first byte. Stop is the offset after the last byte.
// Each node type embeds Span to get Pos and End.
type Span struct {
	Start util.Pos
	Stop  util.Pos
}

func (s Span) Pos() util.Pos { return util.Pos(s.Start) }
func (s Span) End() util.Pos { return util.Pos(s.Stop) }

// Node is the interface that all nodes in the tree satisfy.
type Node interface {
	Pos() util.Pos
	End() util.Pos
}

// Expr is a node that gives a value.
type Expr interface {
	Node
	exprNode()
}

// Stmt is a node that can be an item in Block.Stmts.
type Stmt interface {
	Node
	stmtNode()
}

// UnaryOp is a unary operator: -x, not x, or #x.
// The AST does not use the lexer token kinds.
// The parser converts tokens to operators in one location.
type UnaryOp uint8

const (
	OpNeg UnaryOp = iota
	OpNot
	OpLen
)

// BinaryOp is a binary operator.
// OpFloorDiv is //. OpNe is ~=. OpConcat is "..".
type BinaryOp uint8

const (
	OpAdd BinaryOp = iota
	OpSub
	OpMul
	OpDiv
	OpFloorDiv
	OpMod
	OpPow
	OpConcat
	OpEq
	OpNe
	OpLt
	OpLe
	OpGt
	OpGe
	OpAnd
	OpOr
)

type (
	// Nil is the literal nil.
	Nil struct{ Span }

	// Bool is the literal true or false.
	Bool struct {
		Span
		Value bool
	}

	// Number is a numeric literal, for example 42, 0xFF, 1_000, .5 or 1e10.
	// Raw holds the source text. Parse Raw when you need the numeric value.
	Number struct {
		Span
		Raw string
	}

	// String is a string literal in any quote form.
	// Value holds the decoded text, with escapes already applied.
	String struct {
		Span
		Value string
	}

	// Vararg is the "..." expression.
	Vararg struct{ Span }

	// Ident is a name that the code uses, for example foo.
	// A name that the code declares is a Binding.
	Ident struct {
		Span
		Name string
	}

	// Field is the expression x.name.
	Field struct {
		Span
		X    Expr
		Name *Ident
	}

	// Index is the expression x[key].
	Index struct {
		Span
		X   Expr
		Key Expr
	}

	// Call is a function call, for example f(a, b).
	// The forms f"str" and f{...} give a Call with one argument.
	Call struct {
		Span
		Fn   Expr
		Args []Expr
	}

	// MethodCall is the expression obj:method(a, b).
	MethodCall struct {
		Span
		Recv   Expr
		Method *Ident
		Args   []Expr
	}

	// Unary is a unary operator applied to X.
	Unary struct {
		Span
		Op UnaryOp
		X  Expr
	}

	// Binary is a binary operator applied to L and R.
	Binary struct {
		Span
		Op BinaryOp
		L  Expr
		R  Expr
	}

	// Paren is an expression in parentheses.
	// The tree keeps it because parentheses cut a multi-value result to one value.
	Paren struct {
		Span
		X Expr
	}

	// Func is an anonymous function expression.
	Func struct {
		Span
		Body *FuncBody
	}

	// Table is a table constructor, for example {1, x = 2, [k] = 3}.
	Table struct {
		Span
		Items []*TableItem
	}

	// IfExpr is the expression form of if. Else is always present.
	IfExpr struct {
		Span
		Cond    Expr
		Then    Expr
		ElseIfs []*ElseIfExpr
		Else    Expr
	}

	// Interp is an interpolated string, for example `hello {name}!`.
	// Parts has one more item than Exprs.
	// The order in the source is Parts[0], Exprs[0], Parts[1], and so on.
	Interp struct {
		Span
		Parts []string
		Exprs []Expr
	}
)

// ElseIfExpr is one "elseif c then v" branch of an IfExpr.
type ElseIfExpr struct {
	Span
	Cond Expr
	Then Expr
}

// TableItemKind tells which form a TableItem has.
type TableItemKind uint8

const (
	// ItemPositional is "value". ItemNamed is "name = value". ItemKeyed is "[key] = value".
	ItemPositional TableItemKind = iota
	ItemNamed
	ItemKeyed
)

// TableItem is one entry in a table constructor.
// Name is set only for ItemNamed. Key is set only for ItemKeyed.
type TableItem struct {
	Span
	Kind  TableItemKind
	Name  *Ident
	Key   Expr
	Value Expr
}

func (*Nil) exprNode()        {}
func (*Bool) exprNode()       {}
func (*Number) exprNode()     {}
func (*String) exprNode()     {}
func (*Vararg) exprNode()     {}
func (*Ident) exprNode()      {}
func (*Field) exprNode()      {}
func (*Index) exprNode()      {}
func (*Call) exprNode()       {}
func (*MethodCall) exprNode() {}
func (*Unary) exprNode()      {}
func (*Binary) exprNode()     {}
func (*Paren) exprNode()      {}
func (*Func) exprNode()       {}
func (*Table) exprNode()      {}
func (*IfExpr) exprNode()     {}
func (*Interp) exprNode()     {}

type (
	// Local is a local declaration, for example "local a, b = 1, 2".
	// Values can be empty.
	Local struct {
		Span
		Names  []*Binding
		Values []Expr
	}

	// LocalFunc is the statement "local function f() end".
	LocalFunc struct {
		Span
		Name *Ident
		Body *FuncBody
	}

	// FuncDecl is a function statement with a dotted name, for example "function a.b.c:d() end".
	FuncDecl struct {
		Span
		Name *FuncName
		Body *FuncBody
	}

	// Assign is an assignment, for example "a, t.x, t[k] = 1, 2, 3".
	// Each target is an *Ident, a *Field or an *Index. The parser checks this.
	Assign struct {
		Span
		Targets []Expr
		Values  []Expr
	}

	// CompoundAssign is a compound assignment, for example "x += 1".
	// Op is an arithmetic operator or OpConcat.
	CompoundAssign struct {
		Span
		Op     BinaryOp
		Target Expr
		Value  Expr
	}

	// CallStmt is a call used as a statement.
	// Call is a *Call or a *MethodCall.
	CallStmt struct {
		Span
		Call Expr
	}

	// Do is the statement "do ... end".
	Do struct {
		Span
		Body *Block
	}

	// While is the statement "while cond do ... end".
	While struct {
		Span
		Cond Expr
		Body *Block
	}

	// Repeat is the statement "repeat ... until cond".
	// Cond is in the scope of Body, so Cond can read the locals of Body.
	Repeat struct {
		Span
		Body *Block
		Cond Expr
	}

	// If is the statement form of if. Else is nil when there is no else branch.
	If struct {
		Span
		Cond    Expr
		Then    *Block
		ElseIfs []*ElseIf
		Else    *Block
	}

	// NumericFor is the loop "for i = start, stop, step do ... end".
	// Step is nil when the source does not give a step.
	NumericFor struct {
		Span
		Var   *Binding
		Start Expr
		Stop  Expr
		Step  Expr
		Body  *Block
	}

	// GenericFor is the loop "for k, v in exprs do ... end".
	GenericFor struct {
		Span
		Vars  []*Binding
		Exprs []Expr
		Body  *Block
	}

	// Return is the statement "return a, b".
	Return struct {
		Span
		Values []Expr
	}

	// Break is the statement "break".
	Break struct{ Span }

	// Continue is the statement "continue".
	Continue struct{ Span }
)

// ElseIf is one "elseif c then ..." branch of an If statement.
type ElseIf struct {
	Span
	Cond Expr
	Body *Block
}

func (*Local) stmtNode()          {}
func (*LocalFunc) stmtNode()      {}
func (*FuncDecl) stmtNode()       {}
func (*Assign) stmtNode()         {}
func (*CompoundAssign) stmtNode() {}
func (*CallStmt) stmtNode()       {}
func (*Do) stmtNode()             {}
func (*While) stmtNode()          {}
func (*Repeat) stmtNode()         {}
func (*If) stmtNode()             {}
func (*NumericFor) stmtNode()     {}
func (*GenericFor) stmtNode()     {}
func (*Return) stmtNode()         {}
func (*Break) stmtNode()          {}
func (*Continue) stmtNode()       {}

// Block is a list of statements.
// A file, a function body, a loop body and each branch of an if are all blocks.
// Each Block starts a new scope.
type Block struct {
	Span
	Stmts []Stmt
}

// Binding is a name that the code declares: a local, a loop variable or a parameter.
// The parser reads type annotations and then discards them.
type Binding struct {
	Span
	Name *Ident
}

// FuncBody is the part of a function after the "function" keyword.
// It also holds the attributes before the keyword.
// Func, LocalFunc and FuncDecl all use FuncBody.
// Vararg is true when the parameter list ends with "...".
type FuncBody struct {
	Span
	Attributes []*Attribute
	Params     []*Binding
	Vararg     bool
	Body       *Block
}

// FuncName is the name in "function a.b.c:d()".
// Path holds a, b and c, and always has one or more items.
// Method holds d. Method is nil when the name has no colon.
type FuncName struct {
	Span
	Path   []*Ident
	Method *Ident
}

// Attribute is a function attribute, for example @native.
type Attribute struct {
	Span
	Name string
}
