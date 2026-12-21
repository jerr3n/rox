package ast

// Rewrite walks e like Inspect, but it can replace nodes.
// It rewrites the children of e first. Then it returns callback(e).
// Rewrite also rewrites the expressions in function bodies, but it keeps the statements.
//
// Rewrite does not give names that are not expressions to the callback.
// These names are the name in x.name, the method in a:m, bindings and function names.
func Rewrite(e Expr, callback func(expr Expr) Expr) Expr {
	r := rewriter{expr: callback}
	return r.rewrite(e)
}

// RewriteBlock changes b in place.
// It gives each expression to expr and then each statement to stmt.
// The statement is replaced by the slice that stmt returns.
// An empty slice deletes the statement.
// expr and stmt can be nil.
//
// Example: replace each literal 1 with 2.
//
//	RewriteBlock(block, func(e Expr) Expr {
//	    if n, ok := e.(*Number); ok && n.Raw == "1" {
//	        return &Number{Raw: "2"}
//	    }
//	    return e
//	}, nil)
func RewriteBlock(b *Block, expr func(Expr) Expr, stmt func(Stmt) []Stmt) {
	r := rewriter{expr: expr, stmt: stmt}
	r.block(b)
}

// rewriter holds the callbacks for one call to Rewrite or RewriteBlock.
type rewriter struct {
	expr func(Expr) Expr
	stmt func(Stmt) []Stmt
}

// rewrite rewrites the children of e, then gives e to r.expr.
// Leaf expressions have no children, so they have no case.
func (r *rewriter) rewrite(e Expr) Expr {
	if e == nil {
		return nil
	}
	switch e := e.(type) {
	case *Interp:
		r.exprs(e.Exprs)
	case *Field:
		e.X = r.rewrite(e.X)
	case *Index:
		e.X = r.rewrite(e.X)
		e.Key = r.rewrite(e.Key)
	case *Call:
		e.Fn = r.rewrite(e.Fn)
		r.exprs(e.Args)
	case *MethodCall:
		e.Recv = r.rewrite(e.Recv)
		r.exprs(e.Args)
	case *Unary:
		e.X = r.rewrite(e.X)
	case *Binary:
		e.L = r.rewrite(e.L)
		e.R = r.rewrite(e.R)
	case *Paren:
		e.X = r.rewrite(e.X)
	case *Func:
		r.funcBody(e.Body)
	case *Table:
		for _, item := range e.Items {
			item.Key = r.rewrite(item.Key)
			item.Value = r.rewrite(item.Value)
		}
	case *IfExpr:
		e.Cond = r.rewrite(e.Cond)
		e.Then = r.rewrite(e.Then)
		for _, ei := range e.ElseIfs {
			ei.Cond = r.rewrite(ei.Cond)
			ei.Then = r.rewrite(ei.Then)
		}
		e.Else = r.rewrite(e.Else)
	}
	if r.expr == nil {
		return e
	}
	return r.expr(e)
}

// exprs rewrites each item of es in place.
func (r *rewriter) exprs(es []Expr) {
	for i := range es {
		es[i] = r.rewrite(es[i])
	}
}

// block rewrites the children of each statement, then the statement.
// It collects the results of r.stmt into a new Stmts slice.
func (r *rewriter) block(b *Block) {
	if b == nil {
		return
	}
	out := make([]Stmt, 0, len(b.Stmts))
	for _, s := range b.Stmts {
		r.children(s)
		if r.stmt == nil {
			out = append(out, s)
		} else {
			out = append(out, r.stmt(s)...)
		}
	}
	b.Stmts = out
}

// children rewrites the expressions and blocks inside s.
func (r *rewriter) children(s Stmt) {
	switch s := s.(type) {
	case *Local:
		r.exprs(s.Values)
	case *LocalFunc:
		r.funcBody(s.Body)
	case *FuncDecl:
		r.funcBody(s.Body)
	case *Assign:
		r.exprs(s.Targets)
		r.exprs(s.Values)
	case *CompoundAssign:
		s.Target = r.rewrite(s.Target)
		s.Value = r.rewrite(s.Value)
	case *CallStmt:
		s.Call = r.rewrite(s.Call)
	case *Do:
		r.block(s.Body)
	case *While:
		s.Cond = r.rewrite(s.Cond)
		r.block(s.Body)
	case *Repeat:
		r.block(s.Body)
		s.Cond = r.rewrite(s.Cond)
	case *If:
		s.Cond = r.rewrite(s.Cond)
		r.block(s.Then)
		for _, ei := range s.ElseIfs {
			ei.Cond = r.rewrite(ei.Cond)
			r.block(ei.Body)
		}
		r.block(s.Else)
	case *NumericFor:
		s.Start = r.rewrite(s.Start)
		s.Stop = r.rewrite(s.Stop)
		s.Step = r.rewrite(s.Step)
		r.block(s.Body)
	case *GenericFor:
		r.exprs(s.Exprs)
		r.block(s.Body)
	case *Return:
		r.exprs(s.Values)
	}
}

// funcBody rewrites the body block of f.
func (r *rewriter) funcBody(f *FuncBody) {
	if f != nil {
		r.block(f.Body)
	}
}
