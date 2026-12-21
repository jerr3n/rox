package bundling

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/jerr3n/rox/ast"
	"github.com/jerr3n/rox/xfile"
	"go.uber.org/zap"
)

// BuildProject copies a Verde project into an output directory.
// It replaces each Script and LocalScript there with its bundle.
// It copies all other files with no change.
// The bundles still need the ModuleScripts, folders and models around them at run time.
// For example, the "local script = ..." line of a module waits for its instance.
// Also, a require that stays for run time loads its module from the tree.
// Thus the output is a full project: "verde build -o game.rbxlx" works in out.
// buildMarker marks a directory that BuildProject made.
// BuildProject deletes only directories with this marker.
const buildMarker = ".rox-build"

// ScriptError lists the files that BuildProject could not bundle or compile.
// The output holds the original files for them.
// Failed maps each script path to its error.
type ScriptError struct {
	Failed map[string]error
}

func (e *ScriptError) Error() string {
	var b strings.Builder
	fmt.Fprintf(&b, "%d file(s) couldn't be processed:", len(e.Failed))
	for p, err := range e.Failed {
		fmt.Fprintf(&b, "\n  %s: %v", p, err)
	}
	return b.String()
}

// Passes are the passes that BuildProject runs.
// Script runs on each Script and LocalScript, bundled with the modules that it requires.
// Module runs on each ModuleScript alone.
// Its requires stay as they are, because other code can still require it at run time.
type Passes struct {
	Script []func(*ast.Block) *ast.Block
	Module []func(*ast.Block) *ast.Block
}

// BuildProject makes a copy of the project that proj describes, in out.
// It bundles each script and compiles each ModuleScript alone, through passes.
// It copies each other file. It returns the paths in out that rox wrote.
// When a file fails, BuildProject logs the error, keeps the original file and continues.
// It then returns a *ScriptError.
//
// BuildProject writes only the files whose contents changed.
// It deletes the files that are no longer in the project.
// Thus a sync tool that watches out sees only real changes.
func BuildProject(proj *xfile.Project, out string, logger *zap.Logger, passes Passes) ([]string, error) {
	if logger == nil {
		logger = zap.NewNop()
	}
	root := proj.Dir()
	out, err := filepath.Abs(out)
	if err != nil {
		return nil, err
	}
	if contains(out, root) {
		return nil, fmt.Errorf("output %s would hold the project itself; pick a directory inside or beside it", out)
	}
	if err := checkOutput(out); err != nil {
		return nil, err
	}

	// processed maps a path in root to the output that rox made from it.
	processed := map[string][]byte{}
	failed := map[string]error{}
	run := func(paths []string, what string, f func(string) (string, error)) int {
		n := 0
		for _, path := range paths {
			if !contains(root, path) {
				logger.Warn(what+" is outside the project, skipped", zap.String("path", path))
				continue
			}
			code, err := f(path)
			if err != nil {
				logger.Error(what+" failed, kept the original", zap.String("path", path), zap.Error(err))
				failed[path] = err
				continue
			}
			processed[path] = []byte(code)
			n++
		}
		return n
	}
	scripts := run(proj.Scripts(), "bundle", func(path string) (string, error) {
		return Bundle(proj, path, logger, passes.Script...)
	})
	modules := run(proj.Modules(), "module", func(path string) (string, error) {
		return Compile(path, logger, passes.Module...)
	})

	changed, err := mirror(root, out, processed)
	if err != nil {
		return nil, err
	}
	var written []string
	for path := range processed {
		rel, _ := filepath.Rel(root, path)
		written = append(written, filepath.Join(out, rel))
	}
	slices.Sort(written)
	logger.Info("synced", zap.Int("scripts", scripts), zap.Int("modules", modules), zap.Int("files changed", changed))
	if len(failed) > 0 {
		return written, &ScriptError{Failed: failed}
	}
	return written, nil
}

// contains reports whether path is dir or is in dir. Both paths are absolute.
func contains(dir, path string) bool {
	rel, err := filepath.Rel(dir, path)
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// checkOutput refuses an output directory that holds files that rox did not make.
// Thus a build never overwrites or deletes other files.
func checkOutput(out string) error {
	entries, err := os.ReadDir(out)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if len(entries) == 0 {
		return nil
	}
	if _, err := os.Stat(filepath.Join(out, buildMarker)); err != nil {
		return fmt.Errorf("%s already has files rox didn't make; remove it or pick another output", out)
	}
	return nil
}

// SkipDir reports whether a build ignores the directory at path.
// It ignores the output, other rox builds and hidden directories such as .git and .vscode.
func SkipDir(path, out string) bool {
	if path == out || strings.HasPrefix(filepath.Base(path), ".") {
		return true
	}
	_, err := os.Stat(filepath.Join(path, buildMarker))
	return err == nil
}

// mirror makes out a copy of root, and replaces each file in bundles with its bundle.
// It writes only files that are different, and deletes the files that root no longer has.
// It returns the number of files that it wrote or deleted.
func mirror(root, out string, bundles map[string][]byte) (int, error) {
	if err := os.MkdirAll(out, 0o755); err != nil {
		return 0, err
	}
	marker := filepath.Join(out, buildMarker)
	keep := map[string]bool{out: true, marker: true}
	changed := 0
	if _, err := os.Stat(marker); err != nil {
		if err := os.WriteFile(marker, []byte("made by rox; kept in sync with the project on every build\n"), 0o644); err != nil {
			return 0, err
		}
	}
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if path == root {
			return nil
		}
		if d.IsDir() && SkipDir(path, out) {
			return filepath.SkipDir
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		dst := filepath.Join(out, rel)
		keep[dst] = true
		if d.IsDir() {
			return os.MkdirAll(dst, 0o755)
		}
		if !d.Type().IsRegular() {
			// Do not copy symlinks and other special files.
			return nil
		}
		data, ok := bundles[path]
		if !ok {
			if data, err = os.ReadFile(path); err != nil {
				return err
			}
		}
		if old, err := os.ReadFile(dst); err == nil && bytes.Equal(old, data) {
			return nil
		}
		changed++
		return os.WriteFile(dst, data, 0o644)
	})
	if err != nil {
		return changed, err
	}
	// Delete the files that the project no longer has, the deepest first.
	var stale []string
	err = filepath.WalkDir(out, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !keep[path] {
			stale = append(stale, path)
			if d.IsDir() {
				return filepath.SkipDir
			}
		}
		return nil
	})
	for _, p := range stale {
		if err := os.RemoveAll(p); err != nil {
			return changed, err
		}
		changed++
	}
	return changed, err
}
