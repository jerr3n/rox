package bundling

import (
	"github.com/jerr3n/rox/ast"
	"github.com/jerr3n/rox/scope"
	"github.com/jerr3n/rox/xfile"
	"go.uber.org/zap"
)

// After bundling, each module runs in the entry script.
// Thus the script global of a module refers to the entry and not to the module.
// bindScripts gives each module that reads script a local that refers to its own instance:
//
//	local script = script.Parent:WaitForChild("Shared"):WaitForChild("Signal")
//
// The path starts at the script of the entry when the two have a common ancestor that does not move.
// Thus the path still works after Roblox copies StarterGui or StarterPlayerScripts into each player,
// or copies an Actor that holds both.
// If not, the path starts at game:GetService.
// The path goes down with WaitForChild, because on the client the instance can be not yet replicated.
//
// cloned holds the classes whose contents Roblox copies to a different location at run time,
// into each player or character. A path through one of them is correct only from inside it.
var cloned = map[string]bool{
	"StarterGui":              true,
	"StarterPack":             true,
	"StarterPlayerScripts":    true,
	"StarterCharacterScripts": true,
}

// bindScripts runs after Emit, on the same files.
// Emit put the Block of each module into the bundle with no copy, so a change here changes the bundle.
func bindScripts(ordered []*xfile.File, logger *zap.Logger) {
	entry := ordered[len(ordered)-1]
	for _, f := range ordered[:len(ordered)-1] {
		g := scope.Resolve(f.Block).Globals["script"]
		if g == nil || len(g.Reads) == 0 {
			continue
		}
		path, warning := scriptPath(entry.Instance, f.Instance)
		if path == nil {
			logger.Warn("module reads script, which will be the entry script once bundled",
				zap.String("path", f.Path), zap.String("reason", warning))
			continue
		}
		if warning != "" {
			logger.Warn("module's script may not be the instance it was", zap.String("path", f.Path), zap.String("reason", warning))
		}
		bind := &ast.Local{
			Names:  []*ast.Binding{{Name: &ast.Ident{Name: "script"}}},
			Values: []ast.Expr{path},
		}
		f.Block.Stmts = append([]ast.Stmt{bind}, f.Block.Stmts...)
	}
}

// scriptPath returns an expression for the instance of mod, as seen from the code of entry.
// If it cannot make one, it returns nil and the reason.
// A path that can still be incorrect comes with a warning.
func scriptPath(entry, mod *xfile.Instance) (ast.Expr, string) {
	if entry == nil || mod == nil {
		return nil, "not in the project"
	}
	above := map[*xfile.Instance]bool{}
	for i := entry; i != nil; i = i.Parent {
		above[i] = true
	}
	common := mod
	for common != nil && !above[common] {
		common = common.Parent
	}
	if common == nil {
		return nil, "the module and the entry are in different trees"
	}
	relative := common.Parent != nil
	for i := entry; i != common && relative; i = i.Parent {
		// The entry moves at run time, so its parents change.
		// Actors are frequently templates that Roblox copies to a different location, so they count too.
		if cloned[i.ClassName] || i.ClassName == "Actor" {
			relative = false
		}
	}
	var expr ast.Expr
	// The path goes down from top.
	top := common
	if relative {
		expr = &ast.Ident{Name: "script"}
		for i := entry; i != common; i = i.Parent {
			expr = &ast.Field{X: expr, Name: &ast.Ident{Name: "Parent"}}
		}
	} else {
		// The topmost instance below the DataModel is a service.
		top = mod
		for top.Parent != nil && top.Parent.Parent != nil {
			top = top.Parent
		}
		if top.Parent == nil {
			return nil, "the module is the DataModel"
		}
		expr = method(&ast.Ident{Name: "game"}, "GetService", top.ClassName)
	}
	// down holds the ancestors of mod below top, with the outermost first.
	var down []*xfile.Instance
	for i := mod; i != top; i = i.Parent {
		down = append([]*xfile.Instance{i}, down...)
	}
	warning := ""
	if !relative && cloned[top.ClassName] {
		warning = "it's under " + top.FullName() + ", which Roblox copies into each player, so this is the original, not the player's copy"
	}
	for _, i := range down {
		if i.Parent.Child(i.Name) != i {
			return nil, i.FullName() + " has a sibling with the same name"
		}
		expr = method(expr, "WaitForChild", i.Name)
		if !relative && cloned[i.ClassName] {
			warning = "it's under " + i.FullName() + ", which Roblox copies into each player, so this is the original, not the player's copy"
		}
	}
	return expr, warning
}

// method makes recv:name("arg").
func method(recv ast.Expr, name, arg string) ast.Expr {
	return &ast.MethodCall{Recv: recv, Method: &ast.Ident{Name: name}, Args: []ast.Expr{&ast.String{Value: arg}}}
}
