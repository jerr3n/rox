package ast

import (
	"fmt"
	"slices"
)

// CloneBlock returns a deep copy of b.
// The copy shares no nodes, slices or idents with b.
// You can change the copy or b, and the other one stays the same.
//
// If ident is not nil, CloneBlock calls ident(orig, copy) for each Ident that it copies.
// ident can change copy, for example to rename it:
//
//	CloneBlock(body, func(orig, copy *Ident) {
//	    if sym := info.Symbols[orig]; internal[sym] {
//	        copy.Name = names[sym]
//	    }
//	})
//
// Use orig for lookups, because a scope.Info knows only the original idents.
// Names that are not variables, such as the name in x.name, are not in info.Symbols.
func CloneBlock(b *Block, ident func(orig, copy *Ident)) *Block {
	c := cloner{ident: ident}
	return c.block(b)
}

// CloneStmt returns a deep copy of s. See CloneBlock for ident.
func CloneStmt(s Stmt, ident func(orig, copy *Ident)) Stmt {
	c := cloner{ident: ident}
	return c.stmt(s)
}

// CloneExpr returns a deep copy of e. See CloneBlock for ident.
func CloneExpr(e Expr, ident func(orig, copy *Ident)) Expr {
	c := cloner{ident: ident}
	return c.expr(e)
}

// cloner holds the ident callback for one clone operation.
type cloner struct {
	ident func(orig, copy *Ident)
}

// expr copies e by value, and then replaces each pointer, interface and slice field with a copy.
// A nil Expr must give an untyped nil and not a typed nil pointer.
// If not, the checks "x != nil" on optional fields stop working.
func (c *cloner) expr(e Expr) Expr {
	if e == nil {
		return nil
	}
	switch e := e.(type) {
	case *Nil:
		n := *e
		return &n
	case *Bool:
		n := *e
		return &n
	case *Number:
		n := *e
		return &n
	case *String:
		n := *e
		return &n
	case *Vararg:
		n := *e
		return &n
	case *Ident:
		return c.identNode(e)
	case *Field:
		n := *e
		n.X = c.expr(e.X)
		n.Name = c.identNode(e.Name)
		return &n
	case *Index:
		n := *e
		n.X = c.expr(e.X)
		n.Key = c.expr(e.Key)
		return &n
	case *Call:
		n := *e
		n.Fn = c.expr(e.Fn)
		n.Args = cloneAll(e.Args, c.expr)
		return &n
	case *MethodCall:
		n := *e
		n.Recv = c.expr(e.Recv)
		n.Method = c.identNode(e.Method)
		n.Args = cloneAll(e.Args, c.expr)
		return &n
	case *Unary:
		n := *e
		n.X = c.expr(e.X)
		return &n
	case *Binary:
		n := *e
		n.L = c.expr(e.L)
		n.R = c.expr(e.R)
		return &n
	case *Paren:
		n := *e
		n.X = c.expr(e.X)
		return &n
	case *Func:
		n := *e
		n.Body = c.funcBody(e.Body)
		return &n
	case *Table:
		n := *e
		n.Items = cloneAll(e.Items, c.tableItem)
		return &n
	case *IfExpr:
		n := *e
		n.Cond = c.expr(e.Cond)
		n.Then = c.expr(e.Then)
		n.ElseIfs = cloneAll(e.ElseIfs, c.elseIfExpr)
		n.Else = c.expr(e.Else)
		return &n
	case *Interp:
		n := *e
		// The strings do not change, but the slice can change.
		n.Parts = slices.Clone(e.Parts)
		n.Exprs = cloneAll(e.Exprs, c.expr)
		return &n
	default:
		panic(fmt.Sprintf("ast: clone: unhandled expression %T", e))
	}
}

// stmt copies s in the same way that expr copies an expression.
func (c *cloner) stmt(s Stmt) Stmt {
	if s == nil {
		return nil
	}
	switch s := s.(type) {
	case *Local:
		n := *s
		n.Names = cloneAll(s.Names, c.binding)
		n.Values = cloneAll(s.Values, c.expr)
		return &n
	case *LocalFunc:
		n := *s
		n.Name = c.identNode(s.Name)
		n.Body = c.funcBody(s.Body)
		return &n
	case *FuncDecl:
		n := *s
		n.Name = c.funcName(s.Name)
		n.Body = c.funcBody(s.Body)
		return &n
	case *Assign:
		n := *s
		n.Targets = cloneAll(s.Targets, c.expr)
		n.Values = cloneAll(s.Values, c.expr)
		return &n
	case *CompoundAssign:
		n := *s
		n.Target = c.expr(s.Target)
		n.Value = c.expr(s.Value)
		return &n
	case *CallStmt:
		n := *s
		n.Call = c.expr(s.Call)
		return &n
	case *Do:
		n := *s
		n.Body = c.block(s.Body)
		return &n
	case *While:
		n := *s
		n.Cond = c.expr(s.Cond)
		n.Body = c.block(s.Body)
		return &n
	case *Repeat:
		n := *s
		n.Body = c.block(s.Body)
		n.Cond = c.expr(s.Cond)
		return &n
	case *If:
		n := *s
		n.Cond = c.expr(s.Cond)
		n.Then = c.block(s.Then)
		n.ElseIfs = cloneAll(s.ElseIfs, c.elseIf)
		n.Else = c.block(s.Else)
		return &n
	case *NumericFor:
		n := *s
		n.Var = c.binding(s.Var)
		n.Start = c.expr(s.Start)
		n.Stop = c.expr(s.Stop)
		n.Step = c.expr(s.Step)
		n.Body = c.block(s.Body)
		return &n
	case *GenericFor:
		n := *s
		n.Vars = cloneAll(s.Vars, c.binding)
		n.Exprs = cloneAll(s.Exprs, c.expr)
		n.Body = c.block(s.Body)
		return &n
	case *Return:
		n := *s
		n.Values = cloneAll(s.Values, c.expr)
		return &n
	case *Break:
		n := *s
		return &n
	case *Continue:
		n := *s
		return &n
	default:
		panic(fmt.Sprintf("ast: clone: unhandled statement %T", s))
	}
}

// block copies b. The support types are concrete pointers, so a nil result is safe.
func (c *cloner) block(b *Block) *Block {
	if b == nil {
		return nil
	}
	n := *b
	n.Stmts = cloneAll(b.Stmts, c.stmt)
	return &n
}

// identNode copies id and gives the original and the copy to the ident callback.
func (c *cloner) identNode(id *Ident) *Ident {
	if id == nil {
		return nil
	}
	n := *id
	if c.ident != nil {
		c.ident(id, &n)
	}
	return &n
}

func (c *cloner) binding(b *Binding) *Binding {
	if b == nil {
		return nil
	}
	n := *b
	n.Name = c.identNode(b.Name)
	return &n
}

func (c *cloner) funcBody(f *FuncBody) *FuncBody {
	if f == nil {
		return nil
	}
	n := *f
	n.Attributes = cloneAll(f.Attributes, c.attribute)
	n.Params = cloneAll(f.Params, c.binding)
	n.Body = c.block(f.Body)
	return &n
}

func (c *cloner) funcName(f *FuncName) *FuncName {
	if f == nil {
		return nil
	}
	n := *f
	n.Path = cloneAll(f.Path, c.identNode)
	n.Method = c.identNode(f.Method)
	return &n
}

func (c *cloner) attribute(a *Attribute) *Attribute {
	if a == nil {
		return nil
	}
	n := *a
	return &n
}

func (c *cloner) tableItem(t *TableItem) *TableItem {
	if t == nil {
		return nil
	}
	n := *t
	n.Name = c.identNode(t.Name)
	n.Key = c.expr(t.Key)
	n.Value = c.expr(t.Value)
	return &n
}

func (c *cloner) elseIf(e *ElseIf) *ElseIf {
	if e == nil {
		return nil
	}
	n := *e
	n.Cond = c.expr(e.Cond)
	n.Body = c.block(e.Body)
	return &n
}

func (c *cloner) elseIfExpr(e *ElseIfExpr) *ElseIfExpr {
	if e == nil {
		return nil
	}
	n := *e
	n.Cond = c.expr(e.Cond)
	n.Then = c.expr(e.Then)
	return &n
}

// cloneAll returns a new slice that holds f(x) for each x in s.
// A nil s gives a nil result, so reflect.DeepEqual finds the copy equal to the original.
func cloneAll[T any](s []T, f func(T) T) []T {
	if s == nil {
		return nil
	}
	out := make([]T, len(s))
	for i, v := range s {
		out[i] = f(v)
	}
	return out
}
