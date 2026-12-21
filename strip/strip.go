// Package strip renames locals, so that no source names stay in the output.
package strip

import (
	"slices"

	"github.com/jerr3n/rox/ast"
	"github.com/jerr3n/rox/lexer"
	"github.com/jerr3n/rox/scope"
)

// contextual holds names that the lexer does not treat as keywords.
// As a local, each of these names can read incorrectly or hide something special.
var contextual = []string{"continue", "type", "export", "typeof", "self"}

// Locals gives each local in block a short name that has no meaning.
// Globals, fields and table keys keep their names.
// Each local gets its own name, and no global uses that name.
// Thus the rename cannot change what a name refers to.
//
// Locals first converts function declarations into assignments (see anonymizeFuncs).
// Thus the bytecode does not name these functions after their global or key.
func Locals(block *ast.Block) *ast.Block {
	anonymizeFuncs(block)
	info := scope.Resolve(block)

	// Keep the order of first use, so the output does not depend on map order.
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
	// Sort the most used symbols first, so they get the shortest names.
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

// names gives a, b, ..., _, aa, ab, and so on.
// It skips keywords and reserved names. It never gives the same name two times.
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

// nth returns identifier number n.
// The identifier has one character from firstChars and then zero or more characters from restChars.
// Shorter identifiers come first.
func nth(n int) string {
	if n < len(firstChars) {
		return string(firstChars[n])
	}
	n -= len(firstChars)
	// Count the names of each longer length that come before this one.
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

// anonymizeFuncs converts each function declaration in block into the equivalent assignment:
//
//	function f() end      ->  f = function() end
//	function a.b.c() end  ->  a.b.c = function() end
//	function a:m(x) end   ->  a.m = function(self, x) end
//
// The two forms behave the same.
// But Luau names a declared function in its debug info, and gives no name to an assigned function.
// After this change, self is a usual parameter, so Locals renames it too.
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
