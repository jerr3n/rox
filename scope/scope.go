// Package scope links each variable name in a file to the symbol that it refers to.
package scope

import "github.com/jerr3n/rox/ast"

// Kind tells how the code declared a symbol.
type Kind uint8

const (
	// Local is "local x". Param is a function parameter. LocalFunc is "local function x".
	// ForVar is a loop variable. Self is the implicit self in "function a:b()".
	// Global is a name that the code never declares. Resolve makes it at its first use.
	Local Kind = iota
	Param
	LocalFunc
	ForVar
	Self
	Global
)

// Symbol is one variable. Two locals with the same name are two symbols.
// Decl is the name in the declaration. Decl is nil for Self and Global.
// Func is the function that declares the symbol. Func is nil at the top level and for globals.
// Captured is true when a function other than Func uses the symbol.
type Symbol struct {
	Name string
	Kind Kind
	Decl *ast.Ident
	Func *ast.FuncBody

	Reads  []*ast.Ident
	Writes []*ast.Ident

	Captured bool
}

// Rename changes the name of s at its declaration and at each use.
// Rename does not change a symbol that has no declaration, such as Self or Global.
func (s *Symbol) Rename(name string) {
	if s == nil || s.Decl == nil {
		return
	}
	s.Decl.Name = name
	for _, target := range [][]*ast.Ident{s.Reads, s.Writes} {
		for _, v := range target {
			v.Name = name
		}
	}
	s.Name = name
}

// Scope is the set of names that one block can see.
// Func is the function that holds the scope. Func is nil at the top level.
type Scope struct {
	Parent *Scope
	Func   *ast.FuncBody
	names  map[string]*Symbol
}

// Declare adds a new symbol to s.
// The new symbol hides an earlier symbol with the same name.
func (s *Scope) Declare(name string, kind Kind, decl *ast.Ident) *Symbol {
	if s.names == nil {
		s.names = map[string]*Symbol{}
	}
	sym := Symbol{
		Name:     name,
		Kind:     kind,
		Decl:     decl,
		Func:     s.Func,
		Reads:    nil,
		Writes:   nil,
		Captured: false,
	}
	s.names[name] = &sym
	return &sym
}

// Lookup finds name in s or in a parent of s.
// It also returns the scope that holds the symbol.
// It returns nil, nil when it does not find name.
func (s *Scope) Lookup(name string) (*Symbol, *Scope) {
	var res *Symbol
	for cur := s; cur != nil; cur = cur.Parent {
		res = cur.names[name]
		if res != nil {
			return res, cur
		}
	}
	return nil, nil
}

// Info is the result of Resolve for one file.
// Symbols maps each variable Ident, in a declaration or in a use, to its symbol.
// Idents that are not variables, such as x.name and obj:method, are not in Symbols.
// Globals maps each global name to its symbol.
type Info struct {
	Symbols map[*ast.Ident]*Symbol
	Globals map[string]*Symbol
}

// Resolve links each variable Ident in file to its symbol.
func Resolve(file *ast.Block) *Info {
	r := &resolver{info: &Info{
		Symbols: map[*ast.Ident]*Symbol{},
		Globals: map[string]*Symbol{},
	}}
	r.block(file)
	return r.info
}

// access tells how a use touches a variable.
// write is an assignment target. readWrite is a compound assignment target.
type access uint8

const (
	read access = iota
	write
	readWrite
)

// resolver holds the state of one Resolve call. scope is the innermost scope.
type resolver struct {
	info  *Info
	scope *Scope
}

// push opens a new scope in the current scope.
// fn is the function of the new scope when the scope starts a function.
// fn is nil when the scope stays in the current function.
func (r *resolver) push(fn *ast.FuncBody) {
	s := Scope{
		Parent: r.scope,
	}
	if fn != nil {
		s.Func = fn
	} else if s.Parent != nil {
		s.Func = s.Parent.Func
	}
	r.scope = &s
}

// pop closes the current scope.
func (r *resolver) pop() {
	r.scope = r.scope.Parent
}

// declare makes a new symbol for id in the current scope.
func (r *resolver) declare(id *ast.Ident, kind Kind) {
	sym := r.scope.Declare(id.Name, kind, id)
	r.info.Symbols[id] = sym
}

// use resolves id and records it as a read, a write or both.
func (r *resolver) use(id *ast.Ident, acc access) {
	sym, scp := r.scope.Lookup(id.Name)
	if sym == nil {
		sym = r.global(id.Name)
	}
	r.info.Symbols[id] = sym
	switch acc {
	case read:
		sym.Reads = append(sym.Reads, id)
	case write:
		sym.Writes = append(sym.Writes, id)
	case readWrite:
		sym.Writes = append(sym.Writes, id)
		sym.Reads = append(sym.Reads, id)
	}
	// The use is in a different function from the declaration, so the symbol is captured.
	if scp != nil && scp.Func != r.scope.Func {
		sym.Captured = true
	}
}

// global returns the global symbol for name. It makes the symbol if it does not exist.
func (r *resolver) global(name string) *Symbol {
	t := r.info.Globals[name]
	if t != nil {
		return t
	}
	sym := Symbol{
		Name:     name,
		Kind:     Global,
		Decl:     nil,
		Func:     nil,
		Reads:    nil,
		Writes:   nil,
		Captured: false,
	}
	r.info.Globals[name] = &sym
	return &sym
}

// block resolves b in a new scope.
func (r *resolver) block(b *ast.Block) {
	r.push(nil)
	r.stmts(b)
	r.pop()
}

// stmts resolves the statements of b in the current scope.
// Loops, repeat and function bodies push their own scope first and then call stmts.
func (r *resolver) stmts(b *ast.Block) {
	if b == nil {
		return
	}
	for _, s := range b.Stmts {
		r.stmt(s)
	}
}

// stmt resolves the names in one statement.
func (r *resolver) stmt(s ast.Stmt) {
	switch s := s.(type) {
	// Resolve the values first. In "local x = x", the right side is the outer x.
	case *ast.Local:
		r.exprs(s.Values)
		for _, b := range s.Names {
			r.declare(b.Name, Local)
		}
	// Declare the name first, so the body can call itself.
	case *ast.LocalFunc:
		r.declare(s.Name, LocalFunc)
		r.funcBody(s.Body, false)
	// Only Path[0] is a variable.
	// "function f()" writes f. "function a.b()" and "function a:b()" only read a.
	case *ast.FuncDecl:
		path := s.Name.Path
		if len(path) == 1 && s.Name.Method == nil {
			r.use(path[0], write)
		} else {
			r.use(path[0], read)
		}
		r.funcBody(s.Body, s.Name.Method != nil)
	case *ast.Assign:
		r.exprs(s.Values)
		for _, t := range s.Targets {
			r.target(t, write)
		}
	case *ast.CompoundAssign:
		r.expr(s.Value)
		r.target(s.Target, readWrite)
	case *ast.CallStmt:
		r.expr(s.Call)
	case *ast.Do:
		r.block(s.Body)
	case *ast.While:
		r.expr(s.Cond)
		r.block(s.Body)
	// The condition can see the locals of the body.
	// Thus the resolver resolves the condition before it closes the body scope.
	case *ast.Repeat:
		r.push(nil)
		r.stmts(s.Body)
		r.expr(s.Cond)
		r.pop()
	case *ast.If:
		r.expr(s.Cond)
		r.block(s.Then)
		for _, e := range s.ElseIfs {
			r.expr(e.Cond)
			r.block(e.Body)
		}
		if s.Else != nil {
			r.block(s.Else)
		}
	// The range expressions are outside the loop scope. The loop variable is in the loop scope.
	case *ast.NumericFor:
		r.expr(s.Start)
		r.expr(s.Stop)
		r.expr(s.Step)
		r.push(nil)
		r.declare(s.Var.Name, ForVar)
		r.stmts(s.Body)
		r.pop()
	case *ast.GenericFor:
		r.exprs(s.Exprs)
		r.push(nil)
		for _, b := range s.Vars {
			r.declare(b.Name, ForVar)
		}
		r.stmts(s.Body)
		r.pop()
	case *ast.Return:
		r.exprs(s.Values)
	case *ast.Break, *ast.Continue:
	}
}

// target resolves an assignment target.
// Only a bare name gets a write. In t.x and t[k], t and k get only a read.
func (r *resolver) target(e ast.Expr, acc access) {
	if id, ok := e.(*ast.Ident); ok {
		r.use(id, acc)
		return
	}
	r.expr(e)
}

// exprs resolves each expression in es.
func (r *resolver) exprs(es []ast.Expr) {
	for _, e := range es {
		r.expr(e)
	}
}

// expr resolves the names in one expression.
func (r *resolver) expr(e ast.Expr) {
	switch e := e.(type) {
	case nil:
	case *ast.Nil, *ast.Bool, *ast.Number, *ast.String:
	case *ast.Vararg:
	case *ast.Ident:
		r.use(e, read)
	// e.Name is a field name, not a variable.
	case *ast.Field:
		r.expr(e.X)
	case *ast.Index:
		r.expr(e.X)
		r.expr(e.Key)
	case *ast.Call:
		r.expr(e.Fn)
		r.exprs(e.Args)
	// e.Method is a method name, not a variable.
	case *ast.MethodCall:
		r.expr(e.Recv)
		r.exprs(e.Args)
	case *ast.Unary:
		r.expr(e.X)
	case *ast.Binary:
		r.expr(e.L)
		r.expr(e.R)
	case *ast.Paren:
		r.expr(e.X)
	case *ast.Func:
		r.funcBody(e.Body, false)
	// In {name = v}, item.Name is a key, not a variable.
	case *ast.Table:
		for _, item := range e.Items {
			r.expr(item.Key)
			r.expr(item.Value)
		}
	case *ast.IfExpr:
		r.expr(e.Cond)
		r.expr(e.Then)
		for _, ei := range e.ElseIfs {
			r.expr(ei.Cond)
			r.expr(ei.Then)
		}
		r.expr(e.Else)
	case *ast.Interp:
		r.exprs(e.Exprs)
	}
}

// funcBody resolves the parameters and the body of f in a new function scope.
// method is true for "function a:b()", which gets an implicit self.
// The parameters and the body share one scope, so a local in the body hides a parameter.
func (r *resolver) funcBody(f *ast.FuncBody, method bool) {
	if f == nil {
		return
	}
	r.push(f)
	if method {
		r.scope.Declare("self", Self, nil)
	}
	for _, p := range f.Params {
		r.declare(p.Name, Param)
	}
	r.stmts(f.Body)
	r.pop()
}
