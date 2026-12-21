// Package simplify removes code that has no effect.
package simplify

import (
	"github.com/jerr3n/rox/ast"
	"github.com/jerr3n/rox/scope"
)

// maxRounds is the maximum number of rounds in RemoveDead. inlining.maxRounds is the same type of limit.
const maxRounds = 64

// RemoveDead deletes local variables and local functions that no code reads,
// when their values have no side effects.
// One removal can make another symbol dead.
// For example, a deleted closure was possibly the only reader of an outer local.
// Thus RemoveDead repeats until a round removes nothing.
func RemoveDead(block *ast.Block) *ast.Block {
	for range maxRounds {
		if !removeOnce(block) {
			break
		}
	}
	return block
}

// deadSet is the set of symbols that this round deletes.
type deadSet map[*scope.Symbol]bool

// removeOnce resolves block once, selects the dead symbols,
// and deletes each statement that declares or writes them.
// It reports whether it changed something.
//
// removeOnce deletes a symbol only if it can remove each declaration and each write of it.
// If not, a remaining "x = ..." becomes a write to a global after the declaration is gone.
// It can also become a write to an outer variable with the same name.
func removeOnce(block *ast.Block) bool {
	info := scope.Resolve(block)
	owner := owners(block)

	dead := deadSet{}
	for _, sym := range info.Symbols {
		if isDead(sym, owner) {
			dead[sym] = true
		}
	}

	// When removeOnce keeps a symbol, it can block another symbol in the same statement, as in "local a, b = ...".
	// Thus repeat until the set does not change.
	for changed := true; changed; {
		changed = false
		for sym := range dead {
			if !deletable(info, sym, owner, dead) {
				delete(dead, sym)
				changed = true
			}
		}
	}
	if len(dead) == 0 {
		return false
	}

	ast.RewriteBlock(block, nil, func(st ast.Stmt) []ast.Stmt {
		out, ok := plan(info, st, dead)
		if !ok {
			// deletable already checked each statement that touches a dead symbol.
			panic("simplify: statement with a dead target can't be deleted")
		}
		return out
	})
	return true
}

// owners maps each Ident that a statement declares or assigns directly to that statement.
// t.x and t[k] are not direct assignments.
func owners(block *ast.Block) map[*ast.Ident]ast.Stmt {
	owner := map[*ast.Ident]ast.Stmt{}
	ast.Inspect(block, func(n ast.Node) bool {
		switch st := n.(type) {
		case *ast.Local:
			for _, b := range st.Names {
				owner[b.Name] = st
			}
		case *ast.LocalFunc:
			owner[st.Name] = st
		case *ast.Assign:
			for _, t := range st.Targets {
				if id, ok := t.(*ast.Ident); ok {
					owner[id] = st
				}
			}
		case *ast.FuncDecl:
			if len(st.Name.Path) == 1 && st.Name.Method == nil {
				owner[st.Name.Path[0]] = st
			}
		}
		return true
	})
	return owner
}

// deletable reports whether each statement that declares or writes sym can drop it.
// It assumes that all symbols in dead are also dropped.
func deletable(info *scope.Info, sym *scope.Symbol, owner map[*ast.Ident]ast.Stmt, dead deadSet) bool {
	for _, site := range append([]*ast.Ident{sym.Decl}, sym.Writes...) {
		st := owner[site]
		if st == nil {
			return false
		}
		if _, ok := plan(info, st, dead); !ok {
			return false
		}
	}
	return true
}

// plan returns what st becomes after the symbols in dead are gone:
//   - nil: plan deletes st.
//   - []Stmt{st}: plan keeps st as it is.
//   - another value: plan changes st, for example "local x = g()" becomes "g()".
//
// ok is false when st has a dead target that plan cannot drop.
// Examples are "local x = a + b", where + can call a metamethod,
// and "local a, b = ..." when only a is dead.
func plan(info *scope.Info, st ast.Stmt, dead deadSet) (out []ast.Stmt, ok bool) {
	keep := []ast.Stmt{st}
	isDeadIdent := func(e ast.Expr) bool {
		id, isIdent := e.(*ast.Ident)
		return isIdent && dead[info.Symbols[id]]
	}

	switch t := st.(type) {
	case *ast.LocalFunc:
		if dead[info.Symbols[t.Name]] {
			return nil, true
		}
	case *ast.FuncDecl:
		if len(t.Name.Path) == 1 && t.Name.Method == nil && isDeadIdent(t.Name.Path[0]) {
			// A function value has no side effects.
			return nil, true
		}
	case *ast.Local:
		n := 0
		for _, b := range t.Names {
			if isDeadIdent(b.Name) {
				n++
			}
		}
		switch n {
		case 0:
			return keep, true
		case len(t.Names):
			return effects(info, t.Values)
		default:
			return nil, false
		}
	case *ast.Assign:
		n := 0
		for _, target := range t.Targets {
			if isDeadIdent(target) {
				n++
			}
		}
		switch {
		case n == 0:
			return keep, true
		case n == len(t.Targets):
			return effects(info, t.Values)
		case len(t.Targets) != len(t.Values):
			return nil, false
		}
		// Some targets are dead, and each target has one value.
		// Drop the dead pairs only if the drop of their values changes nothing.
		var targets, values []ast.Expr
		for i, target := range t.Targets {
			if !isDeadIdent(target) {
				targets = append(targets, target)
				values = append(values, t.Values[i])
				continue
			}
			if !pure(info, t.Values[i]) {
				return nil, false
			}
		}
		// Make a new node, because deletable calls plan before any change occurs.
		return []ast.Stmt{&ast.Assign{Span: t.Span, Targets: targets, Values: values}}, true
	}
	return keep, true
}

// effects converts the values of a fully dead local or assignment into the statements that must still run.
// Pure values go away, and calls become call statements.
// Other values, such as a + b or t.x, can have an effect that no statement can express.
// For these values, effects fails.
func effects(info *scope.Info, values []ast.Expr) ([]ast.Stmt, bool) {
	var out []ast.Stmt
	for _, v := range values {
		switch v.(type) {
		case *ast.Call, *ast.MethodCall:
			out = append(out, &ast.CallStmt{Call: v})
			continue
		}
		if !pure(info, v) {
			return nil, false
		}
	}
	return out, true
}

// isDead reports whether this pass can delete sym and no code reads sym.
// A call from a local function to itself is not a read.
func isDead(sym *scope.Symbol, owner map[*ast.Ident]ast.Stmt) bool {
	if sym == nil || sym.Decl == nil || !removableKind(sym.Kind) {
		return false
	}
	if len(sym.Reads) == 0 {
		return true
	}
	fn, ok := owner[sym.Decl].(*ast.LocalFunc)
	if !ok {
		return false
	}
	inside := map[*ast.Ident]bool{}
	ast.Inspect(fn.Body, func(n ast.Node) bool {
		if id, ok := n.(*ast.Ident); ok {
			inside[id] = true
		}
		return true
	})
	for _, r := range sym.Reads {
		if !inside[r] {
			return false
		}
	}
	return true
}

// removableKind reports whether the pass can delete symbols of kind k.
// Only Local and LocalFunc are removable. Globals, parameters, loop variables and self are not.
func removableKind(k scope.Kind) bool {
	return k == scope.Local || k == scope.LocalFunc
}

// pure reports whether the evaluation of e can do nothing that the program can see:
// no calls, no errors and no metamethods.
// pure is conservative. When it is not sure, it returns false.
func pure(info *scope.Info, e ast.Expr) bool {
	switch t := e.(type) {
	case nil:
		return true
	case *ast.Nil, *ast.Bool, *ast.Number, *ast.String, *ast.Vararg, *ast.Func:
		return true
	case *ast.Ident:
		// A global read can use a metamethod of the environment.
		sym := info.Symbols[t]
		return sym != nil && sym.Kind != scope.Global
	case *ast.Paren:
		return pure(info, t.X)
	case *ast.Table:
		for _, item := range t.Items {
			if item.Kind == ast.ItemKeyed && !safeKey(item.Key) {
				return false
			}
			if !pure(info, item.Value) {
				return false
			}
		}
		return true
	case *ast.IfExpr:
		if !pure(info, t.Cond) || !pure(info, t.Then) || !pure(info, t.Else) {
			return false
		}
		for _, ei := range t.ElseIfs {
			if !pure(info, ei.Cond) || !pure(info, ei.Then) {
				return false
			}
		}
		return true
	case *ast.Unary:
		if t.Op == ast.OpNot {
			return pure(info, t.X)
		}
		return t.Op == ast.OpNeg && numeric(t.X)
	case *ast.Binary:
		if t.Op == ast.OpAnd || t.Op == ast.OpOr {
			return pure(info, t.L) && pure(info, t.R)
		}
		return numeric(t)
	}
	return false
}

// safeKey reports whether e is safe as a [key] in a table constructor.
// [nil] and [0/0] cause an error, so only plain literals are safe.
func safeKey(e ast.Expr) bool {
	switch e.(type) {
	case *ast.String, *ast.Bool, *ast.Number:
		return true
	}
	return false
}

// numeric reports whether e is arithmetic on number literals only, such as 1 / 0 or -1.
// Arithmetic on plain numbers never causes an error in Luau.
func numeric(e ast.Expr) bool {
	switch t := e.(type) {
	case *ast.Number:
		return true
	case *ast.Paren:
		return numeric(t.X)
	case *ast.Unary:
		return t.Op == ast.OpNeg && numeric(t.X)
	case *ast.Binary:
		// OpAdd through OpPow are the arithmetic operators.
		if t.Op > ast.OpPow {
			return false
		}
		return numeric(t.L) && numeric(t.R)
	}
	return false
}
