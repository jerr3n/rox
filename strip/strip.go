// Package strip renames locals so no source names survive in the output.
package strip

import (
	"slices"

	"github.com/jerr3n/rox/ast"
	"github.com/jerr3n/rox/lexer"
	"github.com/jerr3n/rox/scope"
)

// contextual are names the lexer doesn't treat as keywords but that would
// still read wrong, or shadow something special, as a local.
var contextual = []string{"continue", "type", "export", "typeof", "self"}

// Locals gives every local in block a short, meaningless name. Globals,
// fields and table keys keep theirs. Every local gets a name of its own that
// no global uses, so renaming can't change what any name refers to.
//
// Function declarations are turned into assignments first (see
// anonymizeFuncs), so the bytecode doesn't name them after their global or
// key either.
func Locals(block *ast.Block) *ast.Block {
	anonymizeFuncs(block)
	info := scope.Resolve(block)

	// first-seen order, so the output doesn't depend on map order
	seen := map[*scope.Symbol]bool{}
	var syms []*scope.Symbol
	ast.Inspect(block, func(n ast.Node) bool {
		id, ok := n.(*ast.Ident)
		if !ok {
			return true
		}
		sym := info.Symbols[id]
		if sym == nil || seen[sym] || sym.Kind == scope.Global || sym.Kind == scope.Self || sym.Decl == nil {
			return true
		}
		seen[sym] = true
		syms = append(syms, sym)
		return true
	})
	// most used first, so they get the shortest names
	slices.SortStableFunc(syms, func(a, b *scope.Symbol) int {
		return uses(b) - uses(a)
	})

	reserved := map[string]bool{}
	for name := range info.Globals {
		reserved[name] = true
	}
	for _, name := range contextual {
		reserved[name] = true
	}
	gen := &names{reserved: reserved}
	for _, sym := range syms {
		sym.Rename(gen.next())
	}
	return block
}

func uses(s *scope.Symbol) int {
	return len(s.Reads) + len(s.Writes)
}

const (
	firstChars = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ_"
	restChars  = firstChars + "0123456789"
)

// names hands out a, b, ..., _, aa, ab, ... skipping keywords and reserved
// names. It never hands out the same name twice.
type names struct {
	reserved map[string]bool
	n        int
}

func (g *names) next() string {
	for {
		name := nth(g.n)
		g.n++
		if !g.reserved[name] && !lexer.IsKeyword(name) {
			return name
		}
	}
}

// nth is the n'th identifier: one char from firstChars, then any number
// from restChars, shortest first.
func nth(n int) string {
	if n < len(firstChars) {
		return string(firstChars[n])
	}
	n -= len(firstChars)
	// count how many names of each longer length come before this one
	length, block := 2, len(firstChars)*len(restChars)
	for n >= block {
		n -= block
		length++
		block *= len(restChars)
	}
	buf := make([]byte, length)
	for i := length - 1; i > 0; i-- {
		buf[i] = restChars[n%len(restChars)]
		n /= len(restChars)
	}
	buf[0] = firstChars[n]
	return string(buf)
}

// anonymizeFuncs turns every function declaration in block into the
// assignment it's sugar for:
//
//	function f() end      ->  f = function() end
//	function a.b.c() end  ->  a.b.c = function() end
//	function a:m(x) end   ->  a.m = function(self, x) end
//
// They behave the same, but Luau names a function in its debug info after
// the declaration, and leaves a function assigned like this nameless. The
// explicit self is an ordinary param afterwards, so Locals renames it too.
func anonymizeFuncs(block *ast.Block) {
	ast.RewriteBlock(block, nil, func(stmt ast.Stmt) []ast.Stmt {
		decl, ok := stmt.(*ast.FuncDecl)
		if !ok || decl.Name == nil || decl.Body == nil {
			return []ast.Stmt{stmt}
		}
		var target ast.Expr = decl.Name.Path[0]
		for _, name := range decl.Name.Path[1:] {
			target = &ast.Field{X: target, Name: name}
		}
		body := decl.Body
		if decl.Name.Method != nil {
			target = &ast.Field{X: target, Name: decl.Name.Method}
			self := &ast.Binding{Name: &ast.Ident{Name: "self"}}
			body.Params = append([]*ast.Binding{self}, body.Params...)
		}
		return []ast.Stmt{&ast.Assign{
			Span:    decl.Span,
			Targets: []ast.Expr{target},
			Values:  []ast.Expr{&ast.Func{Span: body.Span, Body: body}},
		}}
	})
}
