package ast

// Inspect calls f on n and then on each child of n.
// The order is depth first, in source order.
// If f returns false, Inspect does not visit the children of n.
//
// f can change n before it returns, for example to replace items in Block.Stmts.
// Inspect then visits the new children.
//
// Example: find each call to math.random.
//
//	Inspect(block, func(n Node) bool {
//	    if call, ok := CallTo(n, "math.random"); ok {
//	        use(call.Args)
//	    }
//	    return true
//	})
func Inspect(n Node, f func(Node) bool) {
	if n == nil || !f(n) {
		return
	}
	// Leaf nodes have no children, so they have no case here.
	switch n := n.(type) {
	case *Interp:
		inspectExprs(n.Exprs, f)
	case *Field:
		Inspect(n.X, f)
		Inspect(n.Name, f)
	case *Index:
		Inspect(n.X, f)
		Inspect(n.Key, f)
	case *Call:
		Inspect(n.Fn, f)
		inspectExprs(n.Args, f)
	case *MethodCall:
		Inspect(n.Recv, f)
		Inspect(n.Method, f)
		inspectExprs(n.Args, f)
	case *Unary:
		Inspect(n.X, f)
	case *Binary:
		Inspect(n.L, f)
		Inspect(n.R, f)
	case *Paren:
		Inspect(n.X, f)
	case *Func:
		if n.Body != nil {
			Inspect(n.Body, f)
		}
	case *Table:
		for _, item := range n.Items {
			Inspect(item, f)
		}
	case *IfExpr:
		Inspect(n.Cond, f)
		Inspect(n.Then, f)
		for _, e := range n.ElseIfs {
			Inspect(e, f)
		}
		Inspect(n.Else, f)

	case *Local:
		for _, b := range n.Names {
			Inspect(b, f)
		}
		inspectExprs(n.Values, f)
	case *LocalFunc:
		Inspect(n.Name, f)
		if n.Body != nil {
			Inspect(n.Body, f)
		}
	case *FuncDecl:
		if n.Name != nil {
			Inspect(n.Name, f)
		}
		if n.Body != nil {
			Inspect(n.Body, f)
		}
	case *Assign:
		inspectExprs(n.Targets, f)
		inspectExprs(n.Values, f)
	case *CompoundAssign:
		Inspect(n.Target, f)
		Inspect(n.Value, f)
	case *CallStmt:
		Inspect(n.Call, f)
	case *Do:
		inspectBlock(n.Body, f)
	case *While:
		Inspect(n.Cond, f)
		inspectBlock(n.Body, f)
	case *Repeat:
		inspectBlock(n.Body, f)
		Inspect(n.Cond, f)
	case *If:
		Inspect(n.Cond, f)
		inspectBlock(n.Then, f)
		for _, e := range n.ElseIfs {
			Inspect(e, f)
		}
		inspectBlock(n.Else, f)
	case *NumericFor:
		Inspect(n.Var, f)
		Inspect(n.Start, f)
		Inspect(n.Stop, f)
		Inspect(n.Step, f)
		inspectBlock(n.Body, f)
	case *GenericFor:
		for _, b := range n.Vars {
			Inspect(b, f)
		}
		inspectExprs(n.Exprs, f)
		inspectBlock(n.Body, f)
	case *Return:
		inspectExprs(n.Values, f)

	case *Block:
		for _, s := range n.Stmts {
			Inspect(s, f)
		}
	case *ElseIf:
		Inspect(n.Cond, f)
		inspectBlock(n.Body, f)
	case *ElseIfExpr:
		Inspect(n.Cond, f)
		Inspect(n.Then, f)
	case *TableItem:
		if n.Name != nil {
			Inspect(n.Name, f)
		}
		Inspect(n.Key, f)
		Inspect(n.Value, f)
	case *Binding:
		if n.Name != nil {
			Inspect(n.Name, f)
		}
	case *FuncBody:
		for _, a := range n.Attributes {
			Inspect(a, f)
		}
		for _, p := range n.Params {
			Inspect(p, f)
		}
		inspectBlock(n.Body, f)
	case *FuncName:
		for _, id := range n.Path {
			Inspect(id, f)
		}
		if n.Method != nil {
			Inspect(n.Method, f)
		}
	}
}

// inspectExprs calls Inspect on each expression in exprs.
func inspectExprs(exprs []Expr, f func(Node) bool) {
	for _, e := range exprs {
		Inspect(e, f)
	}
}

// inspectBlock calls Inspect on b only when b is not nil.
// A nil *Block in a Node interface is not equal to nil, so f would get a nil pointer.
func inspectBlock(b *Block, f func(Node) bool) {
	if b != nil {
		Inspect(b, f)
	}
}

// IsPath reports whether n is the chain of names in path.
// For example, IsPath(n, "math.random") matches the expression math.random.
// IsPath compares names only. It cannot tell a global from a local with the same name.
func IsPath(n Node, path string) bool {
	e, ok := n.(Expr)
	return ok && pathName(e) == path
}

// CallTo returns n as a *Call if n calls path.
// For example, CallTo(n, "table.insert") matches table.insert(t, v).
// A method call such as obj:f() never matches.
func CallTo(n Node, path string) (*Call, bool) {
	call, ok := n.(*Call)
	if !ok || !IsPath(call.Fn, path) {
		return nil, false
	}
	return call, true
}
