package inlining

import (
	"github.com/jerr3n/rox/ast"
	"github.com/jerr3n/rox/scope"
)

// returnShape tells where a function body returns.
// returnsNone: the body has no return.
// returnsTrailing: the only return is the last statement of the body.
// returnsEarly: returns are also in the branches of top-level if statements.
// returnsUnsupported: a return is in a loop, a do block or a nested if. Inline cannot copy this body.
type returnShape int

const (
	returnsNone returnShape = iota
	returnsTrailing
	returnsEarly
	returnsUnsupported
)

// candidate is a local function that Inline can copy into its call sites.
// Decl is the statement that declares the function.
// Internal holds the symbols that the body declares. Each copy renames them.
// Returns is the highest number of values that a return gives, or unknownCount.
type candidate struct {
	Sym      *scope.Symbol
	Decl     ast.Stmt
	Body     *ast.FuncBody
	Internal map[*scope.Symbol]bool
	Shape    returnShape
	Returns  int
}

// returnScan collects the return shape and the return count of a body.
type returnScan struct {
	Shape   returnShape
	Returns int
}

// place tells where a statement is in the body.
// atTop is the top level of the body. atTopIf is a branch of a top-level if. atOther is all other places.
type place int

const (
	atTop place = iota
	atTopIf
	atOther
)

// unknownCount means that the number of values is not known before the code runs.
const unknownCount int = -1

// returnCount returns the number of values that ret gives.
// It returns unknownCount when the last value is a call or "...", because these can give many values.
func returnCount(ret *ast.Return) int {
	if len(ret.Values) == 0 {
		return 0
	}
	last := ret.Values[len(ret.Values)-1]
	switch last.(type) {
	case *ast.Call, *ast.MethodCall, *ast.Vararg:
		return unknownCount
	}
	return len(ret.Values)

}

// found records a return of the given shape. The worst shape and the highest count stay.
func (s *returnScan) found(shape returnShape, ret *ast.Return) {
	if shape > s.Shape {
		s.Shape = shape
	}

	n := returnCount(ret)
	if n == unknownCount || s.Returns == unknownCount {
		s.Returns = unknownCount
	} else if n > s.Returns {
		s.Returns = n
	}
}

// block scans each statement of b.
func (s *returnScan) block(b *ast.Block, at place) {
	if b == nil {
		return
	}
	for _, st := range b.Stmts {
		s.stmt(st, at)
	}
}

// stmt records the returns in st and in the blocks inside st.
// It does not go into nested functions.
func (s *returnScan) stmt(st ast.Stmt, at place) {
	switch t := st.(type) {
	case *ast.Return:
		if at == atTop {
			s.found(returnsTrailing, t)
		} else if at == atTopIf {
			s.found(returnsEarly, t)
		} else {
			s.found(returnsUnsupported, t)
		}
	case *ast.If:
		var inner place
		if at == atTop {
			inner = atTopIf
		} else {
			inner = atOther
		}
		s.block(t.Then, inner)
		for _, elif := range t.ElseIfs {
			s.block(elif.Body, inner)
		}
		s.block(t.Else, inner)
	case *ast.While:
		s.block(t.Body, atOther)
	case *ast.Repeat:
		s.block(t.Body, atOther)
	case *ast.NumericFor:
		s.block(t.Body, atOther)
	case *ast.GenericFor:
		s.block(t.Body, atOther)
	case *ast.Do:
		s.block(t.Body, atOther)
	}
}

// scanReturns returns the return shape and the return count of body.
func scanReturns(body *ast.FuncBody) (returnShape, int) {
	s := returnScan{
		Shape:   returnsNone,
		Returns: 0,
	}
	s.block(body.Body, atTop)
	return s.Shape, s.Returns
}

// isRecursive reports whether body uses sym, the name of its own function.
func isRecursive(sym *scope.Symbol, body *ast.FuncBody, info *scope.Info) bool {
	found := false
	ast.Inspect(body, func(n ast.Node) bool {
		if found {
			return false
		}
		ident, isIdent := n.(*ast.Ident)
		if isIdent && info.Symbols[ident] == sym {
			found = true
			return false
		}
		return true
	})
	return found
}

// internalSymbols returns the symbols that body declares.
func internalSymbols(body *ast.FuncBody, info *scope.Info) map[*scope.Symbol]bool {
	set := map[*scope.Symbol]bool{}
	ast.Inspect(body, func(node ast.Node) bool {
		ident, isIdent := node.(*ast.Ident)
		if isIdent {
			sym := info.Symbols[ident]
			if sym != nil && sym.Decl == ident {
				set[sym] = true
			}
		}
		return true
	})
	return set
}

// newCandidate makes a candidate when it is safe to copy the body to call sites.
// It refuses these functions:
//   - a function that the code assigns again
//   - a function with "..." or attributes
//   - a recursive function
//   - a body with returns in unsupported places
func newCandidate(sym *scope.Symbol, decl ast.Stmt, body *ast.FuncBody, info *scope.Info) (*candidate, bool) {
	if len(sym.Writes) != 0 || body.Vararg || len(body.Attributes) != 0 || isRecursive(sym, body, info) {
		return nil, false
	}
	shape, returns := scanReturns(body)
	if shape == returnsUnsupported {
		return nil, false
	}
	return &candidate{
		Sym:      sym,
		Decl:     decl,
		Body:     body,
		Internal: internalSymbols(body, info),
		Shape:    shape,
		Returns:  returns,
	}, true
}

// findCandidates returns a candidate for each local function in block that newCandidate accepts.
func findCandidates(ix *scope.Index, block *ast.Block) map[*scope.Symbol]*candidate {
	res := map[*scope.Symbol]*candidate{}
	ast.Inspect(block, func(node ast.Node) bool {
		sym, body, ok := declOf(node, ix.Info)
		if ok {

			c, ok := newCandidate(sym, node.(ast.Stmt), body, ix.Info)
			if ok {
				res[sym] = c
			}
		}
		return true
	})
	return res
}

// declOf matches "local function f" and "local f = function".
// It returns the symbol of f and the function body.
func declOf(n ast.Node, info *scope.Info) (sym *scope.Symbol, body *ast.FuncBody, ok bool) {
	local, isLocal := n.(*ast.Local)
	localFunc, isLocalFunc := n.(*ast.LocalFunc)
	if isLocalFunc {
		sym = info.Symbols[localFunc.Name]
		if sym == nil {
			ok = false
			return
		}
		body = localFunc.Body
		ok = true
		return
	}

	if isLocal {
		if len(local.Values) != 1 || len(local.Names) != 1 {
			return nil, nil, false
		}
		fn, isFn := local.Values[0].(*ast.Func)
		if !isFn {
			return nil, nil, false
		}
		sym = info.Symbols[local.Names[0].Name]
		if sym == nil {
			return nil, nil, false
		}
		body = fn.Body
		ok = true
		return
	}
	return nil, nil, false
}
