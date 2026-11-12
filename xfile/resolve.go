package xfile

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/jerr3n/rox/ast"
	"github.com/jerr3n/rox/scope"
)

// Require is one require(x) call in a file.
// Target is the instance that an instance require such as require(script.X) refers to in the project.
// Target is nil for a string require.
// Path is the file that the require loads, or "" when Requires could not find it.
type Require struct {
	Call   *ast.Call
	Target *Instance
	Path   string
}

// IsString reports whether r is a require by string, such as require("./x").
func (r Require) IsString() bool {
	_, ok := r.Call.Args[0].(*ast.String)
	return ok
}

// Requires finds each require(x) in file. The file is at path.
func (proj *Project) Requires(file *ast.Block, path string) []Require {
	res := proj.resolverFor(file, path)
	var out []Require
	ast.Inspect(file, func(n ast.Node) bool {
		call, ok := ast.CallTo(n, "require")
		if !ok || len(call.Args) != 1 {
			return true
		}
		if fn := call.Fn.(*ast.Ident); res.info.Symbols[fn] != nil && res.info.Symbols[fn].Kind != scope.Global {
			// A local with the name require is not the real require.
			return true
		}
		r := Require{Call: call}
		if s, ok := call.Args[0].(*ast.String); ok {
			r.Path = ResolvePath(s.Value, path)
		} else if r.Target = res.resolve(call.Args[0], 0); r.Target != nil {
			if r.Target.Source != "" {
				r.Path = joinPath(proj.dir, r.Target.Source)
			}
		}
		out = append(out, r)
		return true
	})
	return out
}

// Resolve returns the instance that e refers to in the file at path.
// It returns nil when it cannot tell.
// file is the full file that holds e, so Resolve can follow a local back to its value.
func (proj *Project) Resolve(e ast.Expr, file *ast.Block, path string) *Instance {
	return proj.resolverFor(file, path).resolve(e, 0)
}

// maxDepth is the maximum number of locals that resolve follows.
const maxDepth = 32

// resolver converts instance expressions in one file into instances.
// from is the instance of the file, which is what script refers to.
// decls maps the declared name of each local to its value.
type resolver struct {
	proj  *Project
	from  *Instance
	info  *scope.Info
	decls map[*ast.Ident]ast.Expr
}

// resolverFor makes a resolver for the file at path.
func (proj *Project) resolverFor(file *ast.Block, path string) *resolver {
	r := &resolver{proj: proj, from: proj.File(path), info: scope.Resolve(file), decls: map[*ast.Ident]ast.Expr{}}
	ast.Inspect(file, func(n ast.Node) bool {
		if l, ok := n.(*ast.Local); ok {
			for i, b := range l.Names {
				if i < len(l.Values) {
					r.decls[b.Name] = l.Values[i]
				}
			}
		}
		return true
	})
	return r
}

// ResolvePath resolves a string require such as require("./foo") in the file at from.
// It uses the require-by-string rules of Luau:
//   - "./x" and "../x" are relative to the directory that holds the module.
//     For pkg/index.luau the module is pkg, so "./x" is next to pkg.
//   - "@self/x" is in the module: pkg/x for pkg/index.luau, and a/x for a.luau.
//   - "@alias/x" is x in the path that the nearest .luaurc gives for alias.
//   - "x" refers to x.luau, x.lua, x/index.luau, x/init.luau or x/init.lua.
//     Exactly one of them must exist.
//
// index is the name of the script of a folder in Verde. init is the name in plain Luau.
func ResolvePath(req, from string) string {
	module := strings.TrimSuffix(from, filepath.Ext(from))
	switch filepath.Base(module) {
	case "init", "index", "index.server", "index.client":
		module = filepath.Dir(module)
	}
	var p string
	switch {
	case req == "@self" || strings.HasPrefix(req, "@self/"):
		p = filepath.Join(module, strings.TrimPrefix(req, "@self"))
	case strings.HasPrefix(req, "./"), strings.HasPrefix(req, "../"):
		p = filepath.Join(filepath.Dir(module), req)
	case strings.HasPrefix(req, "@"):
		alias, rest, _ := strings.Cut(req[1:], "/")
		target := resolveAlias(alias, filepath.Dir(from))
		if target == "" {
			return ""
		}
		p = filepath.Join(target, rest)
	default:
		return ""
	}
	found := ""
	for _, c := range []string{p + ".luau", p + ".lua", filepath.Join(p, "index.luau"), filepath.Join(p, "init.luau"), filepath.Join(p, "init.lua")} {
		if info, err := os.Stat(c); err != nil || info.IsDir() {
			continue
		}
		if found != "" {
			return ""
		}
		found = c
	}
	return found
}

// resolve returns the instance that e refers to, or nil.
// It follows parentheses, names, fields, string indexes and the methods that method knows.
func (r *resolver) resolve(e ast.Expr, depth int) *Instance {
	if depth > maxDepth {
		return nil
	}
	switch e := e.(type) {
	case *ast.Paren:
		return r.resolve(e.X, depth)
	case *ast.Ident:
		return r.ident(e, depth)
	case *ast.Field:
		return member(r.resolve(e.X, depth), e.Name.Name)
	case *ast.Index:
		key, ok := e.Key.(*ast.String)
		if !ok {
			return nil
		}
		return member(r.resolve(e.X, depth), key.Value)
	case *ast.MethodCall:
		return r.method(e, depth)
	}
	return nil
}

// ident resolves the globals script, game and workspace.
// It also resolves a local that the code never assigns again, through the value of its declaration.
func (r *resolver) ident(id *ast.Ident, depth int) *Instance {
	sym := r.info.Symbols[id]
	if sym == nil {
		return nil
	}
	switch sym.Kind {
	case scope.Global:
		switch id.Name {
		case "script":
			return r.from
		case "game":
			return r.proj.Root
		case "workspace":
			if r.proj.Root == nil {
				return nil
			}
			return r.proj.Root.Child("Workspace")
		}
	case scope.Local:
		if len(sym.Writes) > 0 {
			return nil
		}
		if v, ok := r.decls[sym.Decl]; ok {
			return r.resolve(v, depth+1)
		}
	}
	return nil
}

// member returns the child of inst with the given name. The name Parent gives the parent.
func member(inst *Instance, name string) *Instance {
	if inst == nil {
		return nil
	}
	if name == "Parent" {
		return inst.Parent
	}
	return inst.Child(name)
}

// method resolves recv:WaitForChild("x"), recv:FindFirstChild("x") and game:GetService("x").
// FindFirstChild resolves only when it has no second argument, or when the second argument is the literal false.
func (r *resolver) method(m *ast.MethodCall, depth int) *Instance {
	recv := r.resolve(m.Recv, depth)
	if recv == nil || len(m.Args) == 0 {
		return nil
	}
	name, ok := m.Args[0].(*ast.String)
	if !ok {
		return nil
	}
	switch m.Method.Name {
	case "WaitForChild":
		return recv.Child(name.Value)
	case "FindFirstChild":
		if len(m.Args) > 1 && !isFalse(m.Args[1]) {
			return nil
		}
		return recv.Child(name.Value)
	case "GetService", "FindService":
		if recv != r.proj.Root {
			return nil
		}
		return recv.Child(name.Value)
	}
	return nil
}

// isFalse reports whether e is the literal false.
func isFalse(e ast.Expr) bool {
	b, ok := e.(*ast.Bool)
	return ok && !b.Value
}
