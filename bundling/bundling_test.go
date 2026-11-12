package bundling

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jerr3n/rox/ast"
	"github.com/jerr3n/rox/printer"
	"github.com/jerr3n/rox/scope"
	"github.com/jerr3n/rox/strip"
	"github.com/jerr3n/rox/xfile"
)

func TestResolveExample(t *testing.T) {
	dir := filepath.Join("test", "example", "before")
	files, err := Load(&xfile.Project{}, filepath.Join(dir, "main.luau"), nil)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	infos := Resolve(files)
	for _, f := range files {
		info := infos[f.Path]
		if info == nil {
			t.Fatalf("%s has no Info", f.Path)
		}
		// Each require calls the real global, not a local with the name require.
		for _, r := range f.Requires {
			fn, ok := r.Call.Fn.(*ast.Ident)
			if !ok {
				t.Errorf("%s: require at byte %d isn't called by name", f.Path, r.Call.Start)
				continue
			}
			if sym := info.Symbols[fn]; sym == nil || sym.Kind != scope.Global {
				t.Errorf("%s: require at byte %d doesn't resolve to the global", f.Path, r.Call.Start)
			}
		}
	}

	var consts *scope.Symbol
	for _, sym := range infos[filepath.Join(dir, "sin.luau")].Symbols {
		if sym.Name == "consts" && sym.Kind == scope.Local {
			consts = sym
		}
	}
	if consts == nil {
		t.Fatal("sin.luau: no local consts")
	}
	if len(consts.Reads) != 2 || len(consts.Writes) != 0 {
		t.Errorf("sin.luau: consts has %d reads and %d writes, want 2 and 0", len(consts.Reads), len(consts.Writes))
	}
	if infos[filepath.Join(dir, "factorial.luau")].Globals["assert"] == nil {
		t.Error("factorial.luau: assert isn't a global")
	}
}

func TestBundleExample(t *testing.T) {
	out, err := Bundle(&xfile.Project{}, filepath.Join("test", "example", "before", "main.luau"), nil)
	if err != nil {
		t.Fatalf("Bundle: %v", err)
	}
	if strings.Contains(out, "require(") {
		t.Errorf("bundle still has a require:\n%s", out)
	}
}

func TestBundleCyclic(t *testing.T) {
	dir := filepath.Join("test", "cyclic")
	_, err := Bundle(&xfile.Project{}, filepath.Join(dir, "main.luau"), nil)
	var cycle *CycleError
	if !errors.As(err, &cycle) {
		t.Fatalf("err = %v, want a *CycleError", err)
	}
	even, odd := filepath.Join(dir, "even.luau"), filepath.Join(dir, "odd.luau")
	if want := []string{even, odd, even}; !slices.Equal(cycle.Cycle, want) {
		t.Errorf("cycle = %v, want %v", cycle.Cycle, want)
	}
}

func TestOrderEntryLast(t *testing.T) {
	files, err := Load(&xfile.Project{}, filepath.Join("test", "example", "before", "main.luau"), nil)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	ordered, err := Order(files)
	if err != nil {
		t.Fatalf("Order: %v", err)
	}
	if ordered[len(ordered)-1] != files[0] {
		t.Errorf("entry %s isn't last", files[0].Path)
	}
	// Each file comes after the files that it requires.
	pos := map[string]int{}
	for i, f := range ordered {
		pos[f.Path] = i
	}
	for _, f := range ordered {
		for _, r := range f.Requires {
			if pos[r.Path] > pos[f.Path] {
				t.Errorf("%s comes before %s, which it requires", f.Path, r.Path)
			}
		}
	}
}

// writeProject makes files and a project.yml in a temporary directory, and loads the project.
// writeProject returns the directory and the project.
func writeProject(t *testing.T, files map[string]string, config string) (string, *xfile.Project) {
	t.Helper()
	dir := t.TempDir()
	write := func(name, src string) {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for name, src := range files {
		write(name, src)
	}
	write(xfile.ProjectFile, config)
	proj, err := xfile.LoadProject(filepath.Join(dir, xfile.ProjectFile))
	if err != nil {
		t.Fatal(err)
	}
	return dir, proj
}

const verdeConfig = `version: 0
name: demo
serve: {port: 45678}
sync:
  - {instance: ReplicatedStorage, path: src/replicated}
  - {instance: ServerScriptService, path: src/server}
  - {instance: StarterGui, path: src/gui}
`

// emptyConfig is for a test that needs a project but no instances.
const emptyConfig = "version: 0\nsync:\n  - {instance: Workspace, path: world}\n"

var verdeFiles = map[string]string{
	"src/server/main.server.luau": `local RS = game:GetService("ReplicatedStorage")
local Signal = require(RS.Shared.Signal)
local Shared = RS:WaitForChild("Shared")
local remote = require(12345)
print(script.Name, Signal.new(), Shared, remote)`,
	"src/replicated/Shared/Signal.luau":                   `return { new = function() return script.Parent.Assets end }`,
	"src/replicated/Shared/Assets/index.Folder.inst.json": `{}`,
	"src/replicated/Shared/config.json":                   `{"max-players": 12}`,
	"src/gui/Gui/index.ScreenGui.inst.json":               `{}`,
	"src/gui/Gui/client.client.luau":                      `require(script.Parent.Button).init()`,
	"src/gui/Gui/Button.luau":                             `return { init = function() print(script.Parent) end }`,
}

func TestBundleVerde(t *testing.T) {
	dir, proj := writeProject(t, verdeFiles, verdeConfig)
	out, err := Bundle(proj, filepath.Join(dir, "src/server/main.server.luau"), nil)
	if err != nil {
		t.Fatalf("Bundle: %v", err)
	}
	for _, want := range []string{
		// Signal has only the DataModel as a common ancestor with main, so its path is absolute.
		`local script = game:GetService("ReplicatedStorage"):WaitForChild("Shared"):WaitForChild("Signal")`,
		// Roblox loads this require at run time.
		`require(12345)`,
		`print(script.Name,`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("bundle is missing %q:\n%s", want, out)
		}
	}
	if n := strings.Count(out, "require("); n != 1 {
		t.Errorf("bundle has %d requires, want only require(12345):\n%s", n, out)
	}
}

func TestBundleVerdeRelativeScript(t *testing.T) {
	dir, proj := writeProject(t, verdeFiles, verdeConfig)
	out, err := Bundle(proj, filepath.Join(dir, "src/gui/Gui/client.client.luau"), nil)
	if err != nil {
		t.Fatalf("Bundle: %v", err)
	}
	// Both scripts are in StarterGui, which Roblox copies into each player.
	// Thus the path starts at the entry.
	if want := `local script = script.Parent:WaitForChild("Button")`; !strings.Contains(out, want) {
		t.Errorf("bundle is missing %q:\n%s", want, out)
	}
}

func TestBundleMissingStringRequire(t *testing.T) {
	dir, proj := writeProject(t, map[string]string{"main.luau": `require("./missing")`}, emptyConfig)
	if _, err := Bundle(proj, filepath.Join(dir, "main.luau"), nil); err == nil {
		t.Error("a string require that names no file should fail")
	}
}

func TestScriptPath(t *testing.T) {
	_, proj := writeProject(t, map[string]string{
		"rs/Mod.luau":                          "",
		"rs/Pool/Lib.luau":                     "",
		"rs/Pool/Worker/index.Actor.inst.json": "{}",
		"rs/Pool/Worker/run.server.luau":       "",
		"rs/Pool/Worker/Job.luau":              "",
		"rs/Dup/keep.txt":                      "",
		"rs/Dup~2/index.Folder.inst.json":      `{"id": "b", "name": "Dup"}`,
		"rs/Dup~2/In.luau":                     "",
		"gui/Gui.luau":                         "",
		"sps/entry.client.luau":                "",
		"sps/Near.luau":                        "",
		"scs/Char.luau":                        "",
	}, `version: 0
sync:
  - {instance: ReplicatedStorage, path: rs}
  - {instance: StarterGui, path: gui}
  - {instance: StarterPlayer/StarterPlayerScripts, path: sps}
  - {instance: StarterPlayer/StarterCharacterScripts, path: scs}
`)
	at := func(path ...string) *xfile.Instance {
		inst := proj.Root
		for _, name := range path {
			for _, c := range inst.Children {
				if c.Name == name {
					inst = c
				}
			}
		}
		return inst
	}
	entry := at("StarterPlayer", "StarterPlayerScripts", "entry")
	tests := []struct {
		mod *xfile.Instance
		// "" means no path.
		want    string
		warning bool
	}{
		{at("StarterPlayer", "StarterPlayerScripts", "Near"), `script.Parent:WaitForChild("Near")`, false},
		{at("ReplicatedStorage", "Mod"), `game:GetService("ReplicatedStorage"):WaitForChild("Mod")`, false},
		// The entry moves into the player.
		// Thus script.Parent.Parent is not StarterPlayer at run time.
		{at("StarterPlayer", "StarterCharacterScripts", "Char"), `game:GetService("StarterPlayer"):WaitForChild("StarterCharacterScripts"):WaitForChild("Char")`, true},
		{at("StarterGui", "Gui"), `game:GetService("StarterGui"):WaitForChild("Gui")`, true},
		{at("ReplicatedStorage", "Dup", "In"), "", false},
		{nil, "", false},
	}
	worker := at("ReplicatedStorage", "Pool", "Worker", "run")
	fromWorker := map[*xfile.Instance]string{
		// In the same Actor the path is relative, so it follows the copies of the Actor.
		at("ReplicatedStorage", "Pool", "Worker", "Job"): `script.Parent:WaitForChild("Job")`,
		// Above the Actor the path is absolute, because the parents of a copy are not Pool.
		at("ReplicatedStorage", "Pool", "Lib"): `game:GetService("ReplicatedStorage"):WaitForChild("Pool"):WaitForChild("Lib")`,
	}
	for mod, want := range fromWorker {
		expr, _ := scriptPath(worker, mod)
		got := printer.Printer(&ast.Block{Stmts: []ast.Stmt{&ast.Return{Values: []ast.Expr{expr}}}}, printer.Config{}, nil)
		if got = strings.TrimSpace(strings.TrimPrefix(got, "return ")); got != want {
			t.Errorf("scriptPath from an Actor = %q, want %q", got, want)
		}
	}
	for _, tt := range tests {
		expr, warning := scriptPath(entry, tt.mod)
		got := ""
		if expr != nil {
			got = printer.Printer(&ast.Block{Stmts: []ast.Stmt{&ast.Return{Values: []ast.Expr{expr}}}}, printer.Config{}, nil)
			got = strings.TrimSpace(strings.TrimPrefix(got, "return "))
		}
		if got != tt.want {
			t.Errorf("scriptPath = %q, want %q", got, tt.want)
		}
		if expr != nil && (warning != "") != tt.warning {
			t.Errorf("scriptPath(%s) warning = %q, want one: %v", tt.want, warning, tt.warning)
		}
	}
}

func TestBuildProject(t *testing.T) {
	files := map[string]string{
		".luaurc":                       `{}`,
		".git/HEAD":                     "ref",
		"src/replicated/notes.txt":      "kept",
		"src/server/broken.server.luau": `require("./missing")`,
	}
	for k, v := range verdeFiles {
		files[k] = v
	}
	dir, proj := writeProject(t, files, verdeConfig)
	if err := os.MkdirAll(filepath.Join(dir, "src", "empty"), 0o755); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "build")

	written, err := BuildProject(proj, out, nil, Passes{})
	var failed *ScriptError
	if !errors.As(err, &failed) || len(failed.Failed) != 1 {
		t.Fatalf("err = %v, want a *ScriptError for broken.server.luau", err)
	}
	// The output has the two scripts that bundled and both ModuleScripts.
	if len(written) != 4 {
		t.Errorf("rox wrote %v, want the 2 scripts and 2 modules", written)
	}
	read := func(rel string) string {
		t.Helper()
		b, err := os.ReadFile(filepath.Join(out, rel))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	if got := read("src/server/main.server.luau"); strings.Contains(got, "require(RS") {
		t.Errorf("main.server.luau wasn't bundled:\n%s", got)
	}
	if got := read("src/gui/Gui/client.client.luau"); !strings.Contains(got, `script.Parent:WaitForChild("Button")`) {
		t.Errorf("client.client.luau wasn't bundled:\n%s", got)
	}
	// BuildProject compiles each module alone. rox prints it, and the code stays the same.
	if got := read("src/replicated/Shared/Signal.luau"); got == verdeFiles["src/replicated/Shared/Signal.luau"] || !strings.Contains(got, "script.Parent.Assets") {
		t.Errorf("Signal.luau wasn't compiled on its own:\n%s", got)
	}
	if got := read("src/server/broken.server.luau"); got != files["src/server/broken.server.luau"] {
		t.Errorf("a script that failed should be the original, got:\n%s", got)
	}
	// BuildProject copies all other files with no change.
	if got := read("src/replicated/Shared/config.json"); got != verdeFiles["src/replicated/Shared/config.json"] {
		t.Errorf("config.json changed:\n%s", got)
	}
	if got := read(xfile.ProjectFile); got != verdeConfig {
		t.Errorf("project.yml changed:\n%s", got)
	}
	read(".luaurc")
	read("src/replicated/notes.txt")
	if _, err := os.Stat(filepath.Join(out, "src", "empty")); err != nil {
		t.Error("empty directories should be kept")
	}
	if _, err := os.Stat(filepath.Join(out, ".git")); err == nil {
		t.Error(".git shouldn't be copied")
	}
	if _, err := os.Stat(filepath.Join(out, "build")); err == nil {
		t.Error("the output shouldn't copy itself")
	}

	// A second build writes only the changed files, so a sync tool sees no false changes.
	// A file with no change keeps its old modification time.
	signal := filepath.Join(out, "src/replicated/Shared/Signal.luau")
	past := time.Now().Add(-time.Hour).Truncate(time.Second)
	if err := os.Chtimes(signal, past, past); err != nil {
		t.Fatal(err)
	}
	os.Remove(filepath.Join(dir, "src/replicated/notes.txt"))
	if _, err := BuildProject(proj, out, nil, Passes{}); !errors.As(err, &failed) {
		t.Fatalf("second build: %v", err)
	}
	if _, err := os.Stat(filepath.Join(out, "src/replicated/notes.txt")); err == nil {
		t.Error("a file removed from the project should be gone from the next build")
	}
	if info, err := os.Stat(signal); err != nil || !info.ModTime().Equal(past) {
		t.Errorf("an unchanged file was rewritten (err %v)", err)
	}
}

func TestBuildProjectRefuses(t *testing.T) {
	dir, proj := writeProject(t, map[string]string{"other/keep.txt": "mine"}, emptyConfig)
	for _, out := range []string{dir, filepath.Dir(dir), filepath.Join(dir, "other")} {
		if _, err := BuildProject(proj, out, nil, Passes{}); err == nil {
			t.Errorf("BuildProject into %s should fail", out)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "other", "keep.txt")); err != nil {
		t.Error("a directory rox didn't make must not be touched")
	}
}

func TestCompileKeepsRequires(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "mod.luau")
	src := `local Other = require(script.Parent.Other)
local Lib = require("./lib")
local function helper(value) return Other.go(value) end
return { run = function(x) return helper(x), Lib end }`
	if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := Compile(path, nil, strip.Locals)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`require(script.Parent.Other)`, `require("./lib")`} {
		if !strings.Contains(out, want) {
			t.Errorf("Compile dropped %s:\n%s", want, out)
		}
	}
	if strings.Contains(out, "helper") {
		t.Errorf("-strip should have renamed helper:\n%s", out)
	}
}
