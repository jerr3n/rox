package xfile

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/jerr3n/rox/ast"
	"github.com/jerr3n/rox/lexer"
	"github.com/jerr3n/rox/parser"
)

// testProject is a Verde project with this layout:
//
//	rs/Shared/Signal.luau              -> ReplicatedStorage.Shared.Signal
//	rs/Shared/Signal.ModuleScript.inst.json
//	rs/Shared/Util/index.luau          -> ReplicatedStorage.Shared.Util
//	rs/Shared/Util/Strings.luau        -> ReplicatedStorage.Shared.Util.Strings
//	rs/Shared/config.json              makes no instance
//	sss/Server/main.server.luau        -> ServerScriptService.Server.main
var testProject = map[string]string{
	"project.yml": `version: 0
name: demo
sync:
  - {instance: ReplicatedStorage, path: rs}
  - {instance: ServerScriptService, path: sss}
`,
	"rs/Shared/Signal.luau":                   "",
	"rs/Shared/Signal.ModuleScript.inst.json": "{}",
	"rs/Shared/Util/index.luau":               "",
	"rs/Shared/Util/Strings.luau":             "",
	"rs/Shared/config.json":                   "{}",
	"sss/Server/main.server.luau":             "",
}

func loadTestProject(t *testing.T) (*Project, string) {
	t.Helper()
	dir := writeFiles(t, testProject)
	proj, err := LoadProject(filepath.Join(dir, ProjectFile))
	if err != nil {
		t.Fatal(err)
	}
	return proj, dir
}

func TestFile(t *testing.T) {
	proj, dir := loadTestProject(t)
	tests := map[string]string{
		dir + "/rs/Shared/Signal.luau":              "ReplicatedStorage.Shared.Signal",
		dir + "/rs/Shared/Util/index.luau":          "ReplicatedStorage.Shared.Util",
		dir + "/sss/../rs/Shared/Util/Strings.luau": "ReplicatedStorage.Shared.Util.Strings",
	}
	for path, want := range tests {
		inst := proj.File(path)
		if inst == nil {
			t.Errorf("File(%q) = nil, want %s", path, want)
			continue
		}
		if got := inst.FullName(); got != want {
			t.Errorf("File(%q) = %s, want %s", path, got, want)
		}
	}
	for _, name := range []string{"rs/Shared/Signal.ModuleScript.inst.json", "rs/Shared/config.json"} {
		if inst := proj.File(filepath.Join(dir, name)); inst != nil {
			t.Errorf("%s should not be indexed, got %s", name, inst.FullName())
		}
	}
	if n := len(proj.Files()); n != 4 {
		t.Errorf("len(Files()) = %d, want 4", n)
	}
}

// TestLoadProject uses each part of the Verde file layout.
func TestLoadProject(t *testing.T) {
	dir := writeFiles(t, map[string]string{
		"project.yml": `version: 0
name: game
hooks: [{name: format}]
sync:
  - {instance: ReplicatedStorage, path: ./shared/}
  - {instance: StarterPlayer/StarterPlayerScripts, path: local}
  - {instance: StarterPlayer/StarterCharacterScripts, path: char}
  - {instance: Workspace, path: world}
  - {instance: ServerStorage, path: does/not/exist}
ignore:
  paths: ["**/*.skip.luau"]
  instances: ["Workspace/Camera"]
  classes: [Decal]
`,
		"shared/Util.luau":                    "",
		"shared/50%off.luau":                  "",
		"shared/a%2Fb.luau":                   "",
		"shared/Shop/index.server.luau":       "",
		"shared/Shop/Item.luau":               "",
		"shared/Gate/index.client.luau":       "",
		"shared/Car/index.Model.inst.json":    `{"props": {}}`,
		"shared/Car/Seat.Seat.inst.json":      "{}",
		"shared/Lamp.Part.inst.json":          "{}",
		"shared/Part~3f.Part.inst.json":       `{"id": "x", "name": "Part"}`,
		"shared/Main.server.luau":             "",
		"shared/Main.Script.inst.json":        "{}",
		"shared/Old.luau":                     "",
		"shared/Old.ModuleScript.inst.json":   `{"name": "New"}`,
		"shared/lib~1/index.Folder.inst.json": `{"name": "lib"}`,
		"shared/data.json":                    "{}",
		"shared/old.lua":                      "",
		"shared/no.skip.luau":                 "",
		"shared/pic.Decal.inst.json":          "{}",
		"shared/package.lock.json":            "{}",
		"shared/.luau":                        "",
		"local/Client.client.luau":            "",
		"char/Run.server.luau":                "",
		"world/Camera/x.luau":                 "",
		"world/Sky/Star.luau":                 "",
	})
	if err := os.Symlink(filepath.Join(dir, "shared/Util.luau"), filepath.Join(dir, "shared/link.luau")); err != nil {
		t.Fatal(err)
	}
	proj, err := LoadProject(filepath.Join(dir, ProjectFile))
	if err != nil {
		t.Fatal(err)
	}
	want := `DataModel game
  ReplicatedStorage ReplicatedStorage
    ModuleScript 50%off  shared/50%off.luau
    Model Car
      Seat Seat
    LocalScript Gate  shared/Gate/index.client.luau
    Part Lamp
    Script Main  shared/Main.server.luau
    ModuleScript New  shared/Old.luau
    Part Part
    Script Shop  shared/Shop/index.server.luau
      ModuleScript Item  shared/Shop/Item.luau
    ModuleScript Util  shared/Util.luau
    ModuleScript a/b  shared/a%2Fb.luau
    Folder lib
  StarterPlayer StarterPlayer
    StarterPlayerScripts StarterPlayerScripts
      LocalScript Client  local/Client.client.luau
    StarterCharacterScripts StarterCharacterScripts
      Script Run  char/Run.server.luau
  Workspace Workspace
    Folder Sky
      ModuleScript Star  world/Sky/Star.luau
  ServerStorage ServerStorage
`
	if got := Dump(proj); got != want {
		t.Errorf("tree =\n%s\nwant:\n%s", got, want)
	}
	scripts := []string{"shared/Gate/index.client.luau", "shared/Main.server.luau", "shared/Shop/index.server.luau", "local/Client.client.luau", "char/Run.server.luau"}
	for i, s := range scripts {
		scripts[i] = filepath.Join(dir, s)
	}
	slices.Sort(scripts)
	if got := proj.Scripts(); !slices.Equal(got, scripts) {
		t.Errorf("Scripts() = %v, want %v", got, scripts)
	}
}

func TestLoadProjectFails(t *testing.T) {
	sync := func(path string) string {
		return "version: 0\nsync:\n  - {instance: ReplicatedStorage, path: " + path + "}\n"
	}
	tests := map[string]map[string]string{
		"not a Verde project": {"project.yml": "name: other\n"},
		"later version":       {"project.yml": "version: 1\nsync:\n  - {instance: A, path: a}\n"},
		"invalid yaml":        {"project.yml": "sync: ["},
		"path outside":        {"project.yml": sync("../other")},
		"path is the root":    {"project.yml": sync(".")},
		"path is a file":      {"project.yml": sync("a"), "a": ""},
		"bad instance":        {"project.yml": "version: 0\nsync:\n  - {instance: A//B, path: a}\n"},
		"bad ignore pattern":  {"project.yml": "version: 0\nignore: {paths: ['[']}\nsync:\n  - {instance: A, path: a}\n", "a/x.luau": ""},
		"index on a service":  {"project.yml": sync("a"), "a/index.luau": ""},
		"two index files":     {"project.yml": sync("a"), "a/b/index.luau": "", "a/b/index.server.luau": ""},
		"bad .inst.json":      {"project.yml": sync("a"), "a/Lamp.Part.inst.json": "{"},
	}
	for name, files := range tests {
		t.Run(name, func(t *testing.T) {
			if _, err := LoadProject(filepath.Join(writeFiles(t, files), ProjectFile)); err == nil {
				t.Error("LoadProject should fail")
			}
		})
	}
	if _, err := LoadProject(filepath.Join(t.TempDir(), ProjectFile)); err == nil {
		t.Error("LoadProject of a missing file should fail")
	}
}

func TestResolve(t *testing.T) {
	proj, dir := loadTestProject(t)
	main := filepath.Join(dir, "sss/Server/main.server.luau")
	util := filepath.Join(dir, "rs/Shared/Util/index.luau")
	tests := []struct {
		from string
		code string
		// "" means that the require is unresolved.
		want string
	}{
		{main, `require(game:GetService("ReplicatedStorage").Shared.Signal)`, "ReplicatedStorage.Shared.Signal"},
		{main, `require(game.ReplicatedStorage.Shared.Util.Strings)`, "ReplicatedStorage.Shared.Util.Strings"},
		{main, `require(game.ReplicatedStorage["Shared"].Signal)`, "ReplicatedStorage.Shared.Signal"},
		{main, `require(game.ReplicatedStorage.Shared:WaitForChild("Signal"))`, "ReplicatedStorage.Shared.Signal"},
		{main, `require(game.ReplicatedStorage.Shared:WaitForChild("Signal", 5))`, "ReplicatedStorage.Shared.Signal"},
		{main, `require(game.ReplicatedStorage.Shared:FindFirstChild("Util", false))`, "ReplicatedStorage.Shared.Util"},
		{main, `require(script.Parent.Parent.Parent.ReplicatedStorage.Shared.Signal)`, "ReplicatedStorage.Shared.Signal"},
		{main, `require((game.ReplicatedStorage).Shared.Signal)`, "ReplicatedStorage.Shared.Signal"},

		// In index.luau, script is the instance of the directory.
		{util, `require(script.Strings)`, "ReplicatedStorage.Shared.Util.Strings"},
		{util, `require(script.Parent.Signal)`, "ReplicatedStorage.Shared.Signal"},

		// Locals are followed back to their values.
		{main, `local RS = game:GetService("ReplicatedStorage") local Shared = RS:WaitForChild("Shared") require(Shared.Signal)`, "ReplicatedStorage.Shared.Signal"},
		{main, `local s = script.Parent require(s.Parent.Parent.ReplicatedStorage.Shared.Signal)`, "ReplicatedStorage.Shared.Signal"},
		{main, `require(game:FindService("ReplicatedStorage").Shared.Signal)`, "ReplicatedStorage.Shared.Signal"},
		// config.json makes no instance.
		{main, `require(game.ReplicatedStorage.Shared.config)`, ""},
		// The code assigns RS again.
		{main, `local RS = game.ReplicatedStorage RS = nil require(RS.Shared.Signal)`, ""},
		// A local, which is followed.
		{main, `local script = game.ReplicatedStorage require(script.Shared.Signal)`, "ReplicatedStorage.Shared.Signal"},
		// This project has no Workspace.
		{main, `local script = workspace require(script.Shared.Signal)`, ""},
		// A parameter.
		{main, `local function f(script) return require(script.Signal) end`, ""},

		{main, `require(12345)`, ""},
		{main, `require(game.ReplicatedStorage.Missing)`, ""},
		{main, `require(shared.Signal)`, ""},
		{main, `require(game.ReplicatedStorage[name])`, ""},
		{main, `require(game.ReplicatedStorage:FindFirstChild("Signal", true))`, ""},
		{main, `require(game.ReplicatedStorage.Shared:GetService("Signal"))`, ""},
	}
	for _, tt := range tests {
		t.Run(tt.code, func(t *testing.T) {
			reqs := proj.Requires(parse(t, tt.code), tt.from)
			if len(reqs) != 1 {
				t.Fatalf("got %d requires, want 1", len(reqs))
			}
			got := ""
			if reqs[0].Target != nil {
				got = reqs[0].Target.FullName()
			}
			if got != tt.want {
				t.Errorf("resolved to %q, want %q", got, tt.want)
			}
		})
	}
}

func TestDuplicateChild(t *testing.T) {
	parent := &Instance{Children: []*Instance{{Name: "A"}, {Name: "A"}, {Name: "B"}}}
	if c := parent.Child("A"); c != nil {
		t.Errorf("Child(A) with duplicates = %v, want nil", c)
	}
	if c := parent.Child("B"); c == nil {
		t.Error("Child(B) = nil")
	}
}

func parse(t *testing.T, code string) *ast.Block {
	t.Helper()
	lex, err := lexer.Lexer(code, nil)
	if err != nil {
		t.Fatal(err)
	}
	block, err := parser.Parser(*lex, nil)
	if err != nil {
		t.Fatal(err)
	}
	return block
}

func TestDump(t *testing.T) {
	proj, dir := loadTestProject(t)
	want := `DataModel demo
  ReplicatedStorage ReplicatedStorage
    Folder Shared
      ModuleScript Signal  rs/Shared/Signal.luau
      ModuleScript Util  rs/Shared/Util/index.luau
        ModuleScript Strings  rs/Shared/Util/Strings.luau
  ServerScriptService ServerScriptService
    Folder Server
      Script main  sss/Server/main.server.luau
`
	if got := Dump(proj); got != want {
		t.Errorf("Dump(proj) =\n%s\nwant:\n%s", got, want)
	}

	main := filepath.Join(dir, "sss/Server/main.server.luau")
	reqs := proj.Requires(parse(t, `require(game.ReplicatedStorage.Shared.Signal) require(shared.X)`), main)
	want = `Require → ReplicatedStorage.Shared.Signal  ` + filepath.Join(dir, "rs/Shared/Signal.luau") + `
  Field .Signal
    Field .Shared
      Field .ReplicatedStorage
        Ident game
Require ✗ unresolved
  Field .X
    Ident shared
`
	if got := Dump(reqs); got != want {
		t.Errorf("Dump(reqs) =\n%s\nwant:\n%s", got, want)
	}
}

// writeFiles makes each file in a temporary directory and returns the directory.
func writeFiles(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, src := range files {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestResolvePath(t *testing.T) {
	dir := writeFiles(t, map[string]string{
		"main.luau":              "",
		"foo.luau":               "",
		"lib.lua":                "",
		"pkg/init.luau":          "",
		"pkg/a.luau":             "",
		"both.luau":              "",
		"both/init.luau":         "",
		"idx/index.luau":         "",
		"idx/a.luau":             "",
		"srv/index.server.luau":  "",
		"srv/a.luau":             "",
		"two/index.luau":         "",
		"two/init.luau":          "",
		"mod.luau":               "",
		"mod/child.luau":         "",
		"empty/readme.txt":       "",
		"data.json":              "{}",
		"Packages/sig.luau":      "",
		"Packages/net/init.luau": "",
		"sub/inner.luau":         "",
		"sub/Local/x.luau":       "",
		".luaurc": `{
			// comments and trailing commas are allowed
			"aliases": { "Pkg": "./Packages", "local": "./nowhere", /* both kinds */ },
		}`,
		"sub/.luaurc": `{"aliases": {"local": "./Local"}}`,
	})
	tests := []struct {
		from string
		req  string
		// "" means that the require is unresolved.
		want string
	}{
		{"main.luau", "./foo", "foo.luau"},
		{"main.luau", "./lib", "lib.lua"},
		{"main.luau", "./pkg", "pkg/init.luau"},
		{"main.luau", "./pkg/a", "pkg/a.luau"},
		{"pkg/a.luau", "../foo", "foo.luau"},
		{"pkg/a.luau", "./init", "pkg/init.luau"},

		// In init.luau the module is the directory, so ./ refers to the items next to it.
		{"pkg/init.luau", "./foo", "foo.luau"},
		{"pkg/init.luau", "@self/a", "pkg/a.luau"},
		{"mod.luau", "@self/child", "mod/child.luau"},

		// In Verde, the script of a directory is index.luau.
		{"main.luau", "./idx", "idx/index.luau"},
		{"idx/index.luau", "./foo", "foo.luau"},
		{"idx/index.luau", "@self/a", "idx/a.luau"},
		{"srv/index.server.luau", "./foo", "foo.luau"},
		{"srv/index.server.luau", "@self/a", "srv/a.luau"},
		{"main.luau", "./two", ""},

		// Both both.luau and both/init.luau exist.
		{"main.luau", "./both", ""},
		{"main.luau", "./missing", ""},
		// A directory without init.luau.
		{"main.luau", "./empty", ""},
		// A plain name needs ./
		{"main.luau", "foo", ""},
		// A .json file is not a module.
		{"main.luau", "./data", ""},

		// Aliases come from the nearest .luaurc that has them.
		// Alias names ignore case.
		{"main.luau", "@pkg/sig", "Packages/sig.luau"},
		{"pkg/a.luau", "@Pkg/net", "Packages/net/init.luau"},
		// The alias comes from the parent directory.
		{"sub/inner.luau", "@pkg/sig", "Packages/sig.luau"},
		// sub/.luaurc has priority.
		{"sub/inner.luau", "@local/x", "sub/Local/x.luau"},
		{"main.luau", "@local/x", ""},
		{"main.luau", "@missing/foo", ""},
	}
	for _, tt := range tests {
		t.Run(tt.from+" "+tt.req, func(t *testing.T) {
			got := ResolvePath(tt.req, filepath.Join(dir, tt.from))
			want := ""
			if tt.want != "" {
				want = filepath.Join(dir, tt.want)
			}
			if got != want {
				t.Errorf("got %q, want %q", got, want)
			}
		})
	}
}

func TestFollow(t *testing.T) {
	dir := writeFiles(t, map[string]string{
		"main.luau": `local foo = require("./foo") local pkg = require("./pkg") require("./missing")`,
		// A cycle back to main.
		"foo.luau":      `require("./main") return 1`,
		"pkg/init.luau": `return require("@self/a")`,
		// A parse error.
		"pkg/a.luau":  `require("../foo") return {`,
		"unused.luau": `return 1`,
	})
	files := (&Project{}).Follow(filepath.Join(dir, "main.luau"))

	var got []string
	for _, f := range files {
		rel, _ := filepath.Rel(dir, f.Path)
		got = append(got, rel)
	}
	want := []string{"main.luau", "foo.luau", "pkg/init.luau", "pkg/a.luau"}
	if !slices.Equal(got, want) {
		t.Fatalf("followed %v, want %v", got, want)
	}
	if n := len(files[0].Requires); n != 3 {
		t.Errorf("main.luau has %d requires, want 3", n)
	}
	if files[3].Err == nil {
		t.Error("pkg/a.luau should fail to parse")
	}
}
