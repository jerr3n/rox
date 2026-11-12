// Package inlining replaces calls to local functions with a copy of the function body.
package inlining

import (
	"github.com/jerr3n/rox/ast"
	"github.com/jerr3n/rox/scope"
)

// maxRounds is the maximum number of rounds in Inline.
const maxRounds = 64

// Inline replaces calls to candidate functions with their bodies.
// It repeats until a round changes nothing, or until maxRounds rounds.
// Inline does not remove the function declarations.
// simplify.RemoveDead removes them when no code reads them.
func Inline(block *ast.Block) *ast.Block {
	for range maxRounds {
		if !inlineOnce(block) {
			break
		}
	}
	return block
}

// inlineOnce does one round of Inline and reports whether it changed something.
// It does not go into the bodies of candidates.
// Thus it does not change a body during the round that copies it.
func inlineOnce(block *ast.Block) bool {
	uniquify(block)
	ix := scope.NewIndex(block)
	cands := findCandidates(ix, block)
	bodies := map[*ast.FuncBody]bool{}
	for _, c := range cands {
		bodies[c.Body] = true
	}

	changed := false
	ast.Inspect(block, func(n ast.Node) bool {
		switch t := n.(type) {
		case *ast.FuncBody:
			return !bodies[t]
		case *ast.Block:
			out := make([]ast.Stmt, 0, len(t.Stmts))
			for _, st := range t.Stmts {
				stmts, ok := liftStmt(ix, cands, st)
				out = append(out, stmts...)
				changed = changed || ok
			}
			t.Stmts = out
		}
		return true
	})
	return changed
}

// uniquify gives each declared local in block a name that no other symbol uses.
// The globals keep their names.
// After this, a name in a copied body cannot refer to a different symbol at the call site.
func uniquify(block *ast.Block) {
	ix := scope.NewIndex(block)
	kept := map[string]bool{}
	for name := range ix.Info.Globals {
		kept[name] = true
		ix.Take(name)
	}
	ast.Inspect(block, func(n ast.Node) bool {
		id, ok := n.(*ast.Ident)
		if !ok {
			return true
		}
		sym := ix.Info.Symbols[id]
		if sym == nil || sym.Decl != id {
			return true
		}
		if !kept[sym.Name] {
			kept[sym.Name] = true
			ix.Take(sym.Name)
			return true
		}
		sym.Rename(ix.FreshName(sym.Name))
		return true
	})
}
