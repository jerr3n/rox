// Command rox bundles Luau files for Roblox.
// With an entry file, rox bundles that file and the files that it requires into one file.
// With no entry in a Verde project, rox builds a copy of the project with each script bundled.
package main

import (
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"

	"github.com/jerr3n/rox/ast"
	"github.com/jerr3n/rox/bundling"
	"github.com/jerr3n/rox/hoisting"
	"github.com/jerr3n/rox/inlining"
	"github.com/jerr3n/rox/simplify"
	"github.com/jerr3n/rox/strip"
	"github.com/jerr3n/rox/xfile"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
)

func main() {
	wrap := flag.Bool("wrap", false, "keep every module in its own function instead of hoisting them into one scope")
	inline := flag.Bool("inline", true, "inline calls to local functions after hoisting; -inline=false stops after hoisting")
	stripNames := flag.Bool("strip", false, "rename every local to a short meaningless name so no source names survive")
	output := flag.String("o", "", `with an entry: file to write the output to, or "-" for stdout (default compiled_<entry> next to the entry, hoist_<entry> with -inline=false, or bundle_<entry> with -wrap). With no entry in a Verde project: the directory to build the project into (default build/ next to project.yml)`)
	projectPath := flag.String("project", "", "Verde project file, which also gives instance requires like require(script.Parent.X) their files (default: the nearest project.yml in the entry's directory or above, or in the current directory or above with no entry)")
	watch := flag.Bool("watch", false, "project mode: rebuild whenever a file in the project changes")
	verbose := flag.Bool("v", false, "log every step (debug level)")
	flag.Usage = func() {
		fmt.Fprintf(flag.CommandLine.Output(), `usage:
  rox [flags]          in a Verde project: bundle every Script and LocalScript into
                       a copy of the project (build/)
  rox -watch           ...and rebuild the copy while you edit
  rox [flags] <entry>  bundle one file and the files it requires

flags:
`)
		flag.PrintDefaults()
	}
	flag.Parse()

	config := zap.NewDevelopmentConfig()
	config.EncoderConfig.EncodeLevel = zapcore.CapitalColorLevelEncoder
	if !*verbose {
		config.Level = zap.NewAtomicLevelAt(zapcore.InfoLevel)
		// The file:line of the caller is necessary only for debugging.
		config.EncoderConfig.CallerKey = ""
	}
	// Warnings are expected here, for example a require that stays for run time.
	// Thus only errors get a stack trace.
	logger, err := config.Build(zap.AddStacktrace(zapcore.ErrorLevel))
	if err != nil {
		log.Fatalf("zap failed to start, error %v", err)
	}
	defer logger.Sync()
	// modulePasses run on each ModuleScript alone in project mode.
	// They do not include hoisting.Unwrap, which is only for the module wrappers in a bundle.
	var passes, modulePasses []func(*ast.Block) *ast.Block
	prefix := "bundle_"
	if !*wrap {
		passes = append(passes, hoisting.Unwrap, hoisting.InlineAliases, hoisting.SplitTables)
		modulePasses = append(modulePasses, hoisting.InlineAliases, hoisting.SplitTables)
		prefix = "hoist_"
		if *inline {
			passes = append(passes, inlining.Inline, simplify.RemoveDead)
			modulePasses = append(modulePasses, inlining.Inline, simplify.RemoveDead)
			prefix = "compiled_"
		}
	}
	if *stripNames {
		// strip runs last, so it sees each name that the other passes made.
		passes = append(passes, strip.Locals)
		modulePasses = append(modulePasses, strip.Locals)
	}
	if flag.NArg() == 0 {
		p := project{
			file:   *projectPath,
			out:    *output,
			passes: bundling.Passes{Script: passes, Module: modulePasses},
			logger: logger,
		}
		if p.find() {
			os.Exit(p.run(*watch))
		}
	}
	entry := "main.luau"
	if flag.NArg() > 0 {
		entry = flag.Arg(0)
	}
	proj := loadEntryProject(*projectPath, entry, logger)
	out, err := bundling.Bundle(proj, entry, logger, passes...)
	if err != nil {
		logger.Fatal("bundle failed", zap.Error(err))
	}
	if *output == "-" {
		// zap logs to stderr, so stdout holds only the bundle.
		fmt.Print(out)
		return
	}
	path := *output
	if path == "" {
		path = filepath.Join(filepath.Dir(entry), prefix+filepath.Base(entry))
	}
	// rox must never change a source file. It writes only path, so it stops if path is the entry.
	if filepath.Clean(path) == filepath.Clean(entry) {
		logger.Fatal("output would overwrite the entry", zap.String("path", path))
	}
	if err := os.WriteFile(path, []byte(out), 0o644); err != nil {
		logger.Fatal("write failed", zap.String("path", path), zap.Error(err))
	}
	logger.Info("wrote output", zap.String("path", path), zap.Int("bytes", len(out)))
}

// loadEntryProject returns the project of a single entry, or an empty project when there is none.
// A failure stops rox only for a -project file. A project.yml that rox found itself
// can belong to another tool, so rox then continues with only string requires.
func loadEntryProject(path, entry string, logger *zap.Logger) *xfile.Project {
	explicit := path != ""
	if !explicit {
		path = findUp(filepath.Dir(entry), xfile.ProjectFile)
	}
	if path == "" {
		logger.Info("no project.yml found; only string requires will resolve")
		return &xfile.Project{}
	}
	proj, err := xfile.LoadProject(path)
	if err != nil {
		if explicit {
			logger.Fatal("project failed", zap.String("path", path), zap.Error(err))
		}
		logger.Warn("ignoring project.yml; only string requires will resolve", zap.String("path", path), zap.Error(err))
		return &xfile.Project{}
	}
	logger.Info("using project", zap.String("path", path))
	if proj.File(entry) == nil {
		logger.Warn("entry isn't in the project; it's outside every sync path, or ignored", zap.String("entry", entry))
	}
	return proj
}

// findUp returns the nearest file with the given name in dir or in a directory above it.
// It returns "" when there is none.
func findUp(dir, name string) string {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return ""
	}
	for {
		p := filepath.Join(dir, name)
		if info, err := os.Stat(p); err == nil && !info.IsDir() {
			return p
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return ""
		}
		dir = parent
	}
}
