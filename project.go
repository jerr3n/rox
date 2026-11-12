package main

import (
	"errors"
	"io/fs"
	"maps"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/jerr3n/rox/bundling"
	"github.com/jerr3n/rox/xfile"
	"go.uber.org/zap"
)

// project is rox with no entry in a Verde project.
// It builds each script into a copy of the project.
// With -watch, it keeps the copy the same as the project while the project changes.
// file is the project.yml of the project.
type project struct {
	file   string
	out    string
	passes bundling.Passes
	logger *zap.Logger
}

// find sets the project file. It searches from the current directory up.
// It reports whether this is a Verde project.
func (p *project) find() bool {
	if p.file == "" {
		p.file = findUp(".", xfile.ProjectFile)
	}
	if p.file == "" {
		return false
	}
	p.file, _ = filepath.Abs(p.file)
	if p.out == "" {
		p.out = filepath.Join(p.root(), "build")
	}
	return true
}

// root returns the directory of the project, where its file paths start.
func (p *project) root() string {
	return filepath.Dir(p.file)
}

// build makes the output the same as the project one time.
// It reads the project again each time, so that it also finds files added after the last build.
func (p *project) build() error {
	start := time.Now()
	proj, err := xfile.LoadProject(p.file)
	if err != nil {
		return err
	}
	if _, err := bundling.BuildProject(proj, p.out, p.logger, p.passes); err != nil {
		return err
	}
	p.logger.Info("built", zap.String("out", p.out), zap.Duration("took", time.Since(start).Round(time.Millisecond)))
	return nil
}

// run builds the project one time.
// With watch, it builds again after each change.
// run returns the exit code.
func (p *project) run(watch bool) int {
	p.logger.Info("project", zap.String("root", p.root()))
	err := p.build()
	var scriptErr *bundling.ScriptError
	switch {
	case err == nil:
	case errors.As(err, &scriptErr) && watch:
		p.logger.Error("some scripts failed; fix them and save to rebuild", zap.Error(err))
	default:
		p.logger.Error("build failed", zap.Error(err))
		return 1
	}
	if !watch {
		return 0
	}

	interrupt := make(chan os.Signal, 1)
	signal.Notify(interrupt, os.Interrupt, syscall.SIGTERM)
	tick := time.NewTicker(300 * time.Millisecond)
	defer tick.Stop()
	last := p.snapshot()
	p.logger.Info("watching for changes (Ctrl-C to stop)")
	for {
		select {
		case <-interrupt:
			return 0
		case <-tick.C:
			now := p.snapshot()
			if maps.Equal(now, last) {
				continue
			}
			// Editors frequently save a file in more than one step. Wait until the files stop changing.
			for {
				time.Sleep(100 * time.Millisecond)
				next := p.snapshot()
				if maps.Equal(next, now) {
					break
				}
				now = next
			}
			last = now
			if err := p.build(); err != nil {
				p.logger.Error("rebuild failed; still watching", zap.Error(err))
			}
		}
	}
}

// stamp holds the data about a file that snapshot uses to see a change.
type stamp struct {
	mod  time.Time
	size int64
}

// snapshot makes a stamp for each file that a build reads.
func (p *project) snapshot() map[string]stamp {
	files := map[string]stamp{}
	filepath.WalkDir(p.root(), func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			// A file removed during the walk shows up at the next snapshot.
			return nil
		}
		if d.IsDir() {
			if path != p.root() && bundling.SkipDir(path, p.out) {
				return filepath.SkipDir
			}
			return nil
		}
		if info, err := d.Info(); err == nil {
			files[path] = stamp{info.ModTime(), info.Size()}
		}
		return nil
	})
	return files
}
