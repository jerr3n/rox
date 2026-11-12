package xfile

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/bmatcuk/doublestar/v4"
)

// The scanner makes the same tree from the files as "verde serve" does.
// Verde keeps this code in internal packages, so rox cannot import it.
// A change to the layout in verde/executable/internal/project needs the same change here.
//
//	Main.server.luau            Script
//	Input.client.luau           LocalScript
//	Util.luau                   ModuleScript
//	lib/                        Folder
//	Shop/index.server.luau      Shop, as a Script whose children are the rest of Shop/
//	Lamp.Part.inst.json         Lamp, as a Part
//	Car/index.Model.inst.json   Car, as a Model whose children are the rest of Car/
//	Main.Script.inst.json       the properties of Main.server.luau
//
// A .inst.json file can also hold the name of the instance. All other files make no instance.
// The scanner reads only names and classes. Verde reports the other errors in these files.

// instSuffix ends the files that store instances.
const instSuffix = ".inst.json"

// ignore is the ignore table of project.yml.
type ignore struct {
	Paths     []string `yaml:"paths"`
	Instances []string `yaml:"instances"`
	Classes   []string `yaml:"classes"`
}

// scanner adds the files of a project to its tree.
// All paths are slash-separated and relative to the project root.
type scanner struct {
	proj   *Project
	files  fs.FS
	ignore ignore
}

// sync adds one sync entry of project.yml.
// A folder that does not exist counts as empty, so a new project can still build.
func (s *scanner) sync(instance, dir string) error {
	cleaned := filepath.Clean(dir)
	if dir == "" || cleaned == "." || !filepath.IsLocal(cleaned) {
		return fmt.Errorf("path %q is not a folder inside the project", dir)
	}
	dir = filepath.ToSlash(cleaned)
	mount, err := s.mount(instance)
	if err != nil {
		return err
	}
	info, err := fs.Stat(s.files, dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("%s is not a folder", dir)
	}
	index, err := s.findIndex(dir)
	if err != nil {
		return err
	}
	if index != "" {
		return fmt.Errorf("%s: a service can't have an index file", dir)
	}
	return s.children(dir, instance, mount)
}

// mount returns the instance of a sync target such as "StarterPlayer/StarterPlayerScripts".
// It adds the target and the parents of the target when they are not in the tree.
// The class of each is its name, because the name of a service is the same as its class.
func (s *scanner) mount(instance string) (*Instance, error) {
	names := strings.Split(instance, "/")
	if slices.Contains(names, "") {
		return nil, fmt.Errorf("%q is not a /-separated instance path", instance)
	}
	at := s.proj.Root
	for _, name := range names {
		next := at.Child(name)
		if next == nil {
			next = s.add(at, name, name, "")
		}
		at = next
	}
	return at, nil
}

// add puts a new instance below parent and records its source.
func (s *scanner) add(parent *Instance, name, class, source string) *Instance {
	inst := &Instance{Name: name, ClassName: class, Source: filepath.FromSlash(source), Parent: parent}
	parent.Children = append(parent.Children, inst)
	if source != "" {
		s.proj.files[filepath.Join(s.proj.dir, inst.Source)] = inst
	}
	return inst
}

// children adds each entry of dir below parent, in the order of the file names.
// It does not follow symlinks.
func (s *scanner) children(dir, instancePath string, parent *Instance) error {
	entries, err := fs.ReadDir(s.files, dir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if !entry.IsDir() && !entry.Type().IsRegular() {
			continue
		}
		full := path.Join(dir, entry.Name())
		ignored, err := s.pathIgnored(full)
		if err != nil {
			return err
		}
		if ignored {
			continue
		}
		if entry.IsDir() {
			err = s.dir(full, decodeName(entry.Name()), instancePath, parent)
		} else {
			err = s.file(full, entry.Name(), instancePath, parent)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// dir adds a folder and its contents. Its index file sets the class. With no index file, it is a Folder.
func (s *scanner) dir(full, name, instancePath string, parent *Instance) error {
	index, err := s.findIndex(full)
	if err != nil {
		return err
	}
	class := indexClass(index)
	var source, named string
	if isIndex(index) {
		source = path.Join(full, index)
		named, err = s.optionalName(path.Join(full, "index."+class+instSuffix))
	} else if index != "" {
		named, err = s.instName(path.Join(full, index))
	}
	if err != nil {
		return err
	}
	if named != "" {
		name = named
	}
	childPath := instancePath + "/" + name
	if s.instanceIgnored(childPath, class) {
		return nil
	}
	return s.children(full, childPath, s.add(parent, name, class, source))
}

// file adds a script or a .inst.json file.
// It skips index files, because dir reads them, and the .inst.json file of a script, because it is read with its script.
func (s *scanner) file(full, filename, instancePath string, parent *Instance) error {
	var name, class, source, named string
	var err error
	if stem, instClass, ok := classifyInst(filename); ok {
		if stem == "index" || scriptSuffix(instClass) != "" {
			return nil
		}
		name, class = stem, instClass
		named, err = s.instName(full)
	} else {
		stem, scriptClass, ok := classify(filename)
		if !ok || isIndex(filename) {
			return nil
		}
		name, class, source = stem, scriptClass, full
		named, err = s.optionalName(strings.TrimSuffix(full, scriptSuffix(class)) + "." + class + instSuffix)
	}
	if err != nil {
		return err
	}
	name = decodeName(name)
	if named != "" {
		name = named
	}
	if !s.instanceIgnored(instancePath+"/"+name, class) {
		s.add(parent, name, class, source)
	}
	return nil
}

// findIndex returns the index file of dir, or "" when it has none.
// More than one is an error, because a folder can become only one instance.
func (s *scanner) findIndex(dir string) (string, error) {
	entries, err := fs.ReadDir(s.files, dir)
	if err != nil {
		return "", err
	}
	found := ""
	for _, entry := range entries {
		if !entry.Type().IsRegular() || !(isIndex(entry.Name()) || isInstIndex(entry.Name())) {
			continue
		}
		ignored, err := s.pathIgnored(path.Join(dir, entry.Name()))
		if err != nil {
			return "", err
		}
		if ignored {
			continue
		}
		if found != "" {
			return "", fmt.Errorf("%s has both %s and %s", dir, found, entry.Name())
		}
		found = entry.Name()
	}
	return found, nil
}

// instName returns the name in a .inst.json file, or "" when the file name gives the name.
func (s *scanner) instName(full string) (string, error) {
	text, err := fs.ReadFile(s.files, full)
	if err != nil {
		return "", err
	}
	var file struct {
		Name string `json:"name"`
	}
	if err := json.Unmarshal(text, &file); err != nil {
		return "", fmt.Errorf("%s: %w", full, err)
	}
	return file.Name, nil
}

// optionalName is instName for a .inst.json file that can be missing or ignored.
func (s *scanner) optionalName(full string) (string, error) {
	ignored, err := s.pathIgnored(full)
	if err != nil || ignored {
		return "", err
	}
	info, err := fs.Stat(s.files, full)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", nil
	}
	return s.instName(full)
}

// pathIgnored reports whether a path matches ignore.paths.
func (s *scanner) pathIgnored(full string) (bool, error) {
	for _, pattern := range s.ignore.Paths {
		matched, err := doublestar.Match(pattern, full)
		if err != nil {
			return false, fmt.Errorf("ignore.paths %q: %w", pattern, err)
		}
		if matched {
			return true, nil
		}
	}
	return false, nil
}

// instanceIgnored reports whether an instance matches ignore.instances or ignore.classes.
func (s *scanner) instanceIgnored(instancePath, class string) bool {
	return slices.Contains(s.ignore.Instances, instancePath) || slices.Contains(s.ignore.Classes, class)
}

// scriptKinds starts with the most specific suffix, because ".luau" also matches the other two.
var scriptKinds = []struct{ suffix, class string }{
	{".server.luau", "Script"},
	{".client.luau", "LocalScript"},
	{".luau", "ModuleScript"},
}

// classify gets the name and class of a script from its file name. ok is false for other files.
func classify(filename string) (name, class string, ok bool) {
	for _, kind := range scriptKinds {
		if name, found := strings.CutSuffix(filename, kind.suffix); found {
			return name, kind.class, name != ""
		}
	}
	return "", "", false
}

// scriptSuffix returns the file suffix of a script class, or "" for other classes.
func scriptSuffix(class string) string {
	for _, kind := range scriptKinds {
		if kind.class == class {
			return kind.suffix
		}
	}
	return ""
}

// isIndex reports whether a file is the script of its folder.
func isIndex(filename string) bool {
	name, _, ok := classify(filename)
	return ok && name == "index"
}

// classifyInst splits Lamp.Part.inst.json into its name and class.
// The class comes after the last dot, because names can hold dots.
func classifyInst(filename string) (name, class string, ok bool) {
	stem, found := strings.CutSuffix(filename, instSuffix)
	if !found {
		return "", "", false
	}
	dot := strings.LastIndexByte(stem, '.')
	if dot <= 0 || !validClass(stem[dot+1:]) {
		return "", "", false
	}
	return stem[:dot], stem[dot+1:], true
}

// validClass reports whether class is safe in a file name.
func validClass(class string) bool {
	if class == "" || (class[0] >= '0' && class[0] <= '9') {
		return false
	}
	for i := range len(class) {
		c := class[i]
		if !(c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')) {
			return false
		}
	}
	return true
}

// isInstIndex reports whether a file gives its folder a class.
// The .inst.json file of a script does not, because it only adds to the script next to it.
func isInstIndex(filename string) bool {
	name, class, ok := classifyInst(filename)
	return ok && name == "index" && scriptSuffix(class) == ""
}

// indexClass returns the class of a folder from its index file.
func indexClass(index string) string {
	if _, class, ok := classify(index); ok {
		return class
	}
	if _, class, ok := classifyInst(index); ok {
		return class
	}
	return "Folder"
}

// decodeName converts a file or folder name into an instance name.
// It decodes only what Verde could have encoded, so 50%off.luau keeps its name.
func decodeName(s string) string {
	if !strings.Contains(s, "%") {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '%' && i+2 < len(s) && isUpperHex(s[i+1]) && isUpperHex(s[i+2]) {
			value, err := strconv.ParseUint(s[i+1:i+3], 16, 8)
			if err == nil && value < 0x80 {
				b.WriteByte(byte(value))
				i += 2
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

func isUpperHex(c byte) bool {
	return (c >= '0' && c <= '9') || (c >= 'A' && c <= 'F')
}
