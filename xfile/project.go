// Package xfile reads Verde projects and finds the file that each require loads.
package xfile

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"go.yaml.in/yaml/v4"
)

// ProjectFile is the name of the config file of a Verde project.
const ProjectFile = "project.yml"

// Instance is one node of the instance tree of a project.
// Source is the Luau file of the instance, relative to the project root, or "" when there is none.
// Parent is nil for the root, which is the DataModel.
type Instance struct {
	Name      string
	ClassName string
	Source    string
	Children  []*Instance
	Parent    *Instance
}

// Child returns the child with the given name.
// It returns nil when there is no such child, or when more than one child has the name.
func (inst *Instance) Child(name string) *Instance {
	var found *Instance
	for _, c := range inst.Children {
		if c.Name != name {
			continue
		}
		if found != nil {
			return nil
		}
		found = c
	}
	return found
}

// FullName returns the dotted path of inst below the DataModel, for example "ReplicatedStorage.Shared.Signal".
// It returns "" for the DataModel.
func (inst *Instance) FullName() string {
	if inst.Parent == nil {
		return ""
	}
	if inst.Parent.Parent == nil {
		return inst.Name
	}
	return inst.Parent.FullName() + "." + inst.Name
}

// Project is the instance tree of a Verde project.
// files maps the absolute path of each Luau file to its instance.
// dir is the absolute path of the project root, which holds project.yml.
type Project struct {
	Root *Instance

	files map[string]*Instance
	dir   string
}

// config holds the parts of project.yml that change the instance tree.
// Verde validates the other parts when it loads the file.
type config struct {
	Version int    `yaml:"version"`
	Name    string `yaml:"name"`
	Sync    []struct {
		Instance string `yaml:"instance"`
		Path     string `yaml:"path"`
	} `yaml:"sync"`
	Ignore ignore `yaml:"ignore"`
}

// LoadProject reads the project.yml at path and the sync folders that it names.
func LoadProject(path string) (*Project, error) {
	src, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var cfg config
	if err := yaml.Unmarshal(src, &cfg); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	if cfg.Version != 0 {
		return nil, fmt.Errorf("%s: unsupported version %d (expected 0)", path, cfg.Version)
	}
	if len(cfg.Sync) == 0 {
		return nil, fmt.Errorf("%s: sync: need at least one entry", path)
	}
	dir, err := filepath.Abs(filepath.Dir(path))
	if err != nil {
		return nil, err
	}
	proj := &Project{
		Root:  &Instance{Name: cfg.Name, ClassName: "DataModel"},
		files: map[string]*Instance{},
		dir:   dir,
	}
	s := &scanner{proj: proj, files: os.DirFS(dir), ignore: cfg.Ignore}
	for _, entry := range cfg.Sync {
		if err := s.sync(entry.Instance, entry.Path); err != nil {
			return nil, fmt.Errorf("%s: sync %s: %w", path, entry.Instance, err)
		}
	}
	return proj, nil
}

// File returns the instance made from the file at path, or nil if the project has none.
// path can be relative to the working directory.
func (proj *Project) File(path string) *Instance {
	if abs, err := filepath.Abs(path); err == nil {
		path = abs
	}
	return proj.files[filepath.Clean(path)]
}

// Dir returns the root of the project.
func (proj *Project) Dir() string {
	return proj.dir
}

// Scripts returns the sorted sources of each Script and LocalScript.
// These are the files that run alone.
func (proj *Project) Scripts() []string {
	var out []string
	for p, inst := range proj.files {
		if inst.ClassName == "Script" || inst.ClassName == "LocalScript" {
			out = append(out, p)
		}
	}
	slices.Sort(out)
	return out
}

// Modules returns the sorted sources of each ModuleScript.
func (proj *Project) Modules() []string {
	var out []string
	for p, inst := range proj.files {
		if inst.ClassName == "ModuleScript" {
			out = append(out, p)
		}
	}
	slices.Sort(out)
	return out
}

// Files returns the path of each Luau file in the project, in no fixed order.
func (proj *Project) Files() []string {
	out := make([]string, 0, len(proj.files))
	for p := range proj.files {
		out = append(out, p)
	}
	return out
}

// joinPath joins p to dir, unless p is already absolute.
func joinPath(dir, p string) string {
	if filepath.IsAbs(p) {
		return filepath.Clean(p)
	}
	return filepath.Join(dir, p)
}
