package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
	"sync"

	"gopkg.in/yaml.v3"
)

// FileEnv names the config files, comma-separated and merged in order: a
// later file wins key by key. It is read only from the environment.
const FileEnv = "KURRA_CONFIG_FILE"

// fileValues is what the config files set, by environment variable name.
type fileValues struct {
	values map[string]string
	paths  []string
	err    error
}

var (
	fileMu     sync.Mutex
	fileLoaded *fileValues
)

// reloadFiles reads the files KURRA_CONFIG_FILE names again.
func reloadFiles() *fileValues {
	fv := readFiles(os.Getenv(FileEnv))
	fileMu.Lock()
	fileLoaded = fv
	fileMu.Unlock()
	return fv
}

func currentFiles() *fileValues {
	fileMu.Lock()
	fv := fileLoaded
	fileMu.Unlock()
	if fv == nil {
		return reloadFiles()
	}
	return fv
}

// Lookup returns a setting's value: a non-empty environment variable, else
// the config file's value, else not found. It is how code outside Load
// reads a setting, so the file reaches it too.
func Lookup(key string) (string, bool) {
	if v, ok := os.LookupEnv(key); ok && v != "" {
		return v, true
	}
	if v, ok := currentFiles().values[key]; ok {
		return v, true
	}
	return "", false
}

// Getenv is Lookup's value alone, empty when unset.
func Getenv(key string) string {
	v, _ := Lookup(key)
	return v
}

func readFiles(list string) *fileValues {
	fv := &fileValues{values: map[string]string{}}
	for path := range strings.SplitSeq(list, ",") {
		if path = strings.TrimSpace(path); path == "" {
			continue
		}
		fv.paths = append(fv.paths, path)
		if err := readFile(path, fv.values); err != nil {
			fv.err = err
			return fv
		}
	}
	return fv
}

func readFile(path string, into map[string]string) error {
	raw, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("config file %s: %w", path, err)
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		return fmt.Errorf("config file %s: %w", path, err)
	}
	if doc.Kind == 0 || len(doc.Content) == 0 {
		return nil
	}
	root := resolve(doc.Content[0])
	if isNull(root) {
		return nil
	}
	if root.Kind != yaml.MappingNode {
		return fmt.Errorf("config file %s: the top level must be a mapping of settings", path)
	}
	var errs []error
	walk(root, "", func(keyPath string, n *yaml.Node, err error) {
		if err != nil {
			errs = append(errs, err)
			return
		}
		env, _ := envOf(keyPath)
		v, err := scalarText(keyPath, n)
		if err != nil {
			errs = append(errs, err)
			return
		}
		if v == nil {
			delete(into, env)
			return
		}
		into[env] = *v
	})
	if len(errs) > 0 {
		return fmt.Errorf("config file %s: %w", path, errors.Join(errs...))
	}
	return nil
}

// walk calls fn for every registered setting under n, and with an error for
// a key that is neither a setting nor a section holding settings.
func walk(n *yaml.Node, prefix string, fn func(path string, value *yaml.Node, err error)) {
	for i := 0; i+1 < len(n.Content); i += 2 {
		k, v := resolve(n.Content[i]), resolve(n.Content[i+1])
		if k.Kind != yaml.ScalarNode || k.Value == "" {
			fn("", nil, fmt.Errorf("line %d: a key must be a plain name", k.Line))
			continue
		}
		path := k.Value
		if prefix != "" {
			path = prefix + "." + k.Value
		}
		switch {
		case isRegistered(path):
			fn(path, v, nil)
		case isSection(path):
			if isNull(v) {
				continue
			}
			if v.Kind != yaml.MappingNode {
				fn("", nil, fmt.Errorf("line %d: %s holds settings, so it must be a mapping", v.Line, path))
				continue
			}
			walk(v, path, fn)
		default:
			fn("", nil, fmt.Errorf("line %d: %s is not a setting", k.Line, path))
		}
	}
}

func isRegistered(path string) bool {
	_, ok := envOf(path)
	return ok
}

// scalarText is the value a setting's environment variable would hold: a
// scalar as written, a list of scalars comma-separated, a mapping as JSON.
// Null is nil: the setting is unset.
func scalarText(path string, n *yaml.Node) (*string, error) {
	env, _ := envOf(path)
	switch {
	case isNull(n):
		return nil, nil
	case n.Kind == yaml.ScalarNode:
		return &n.Value, nil
	case n.Kind == yaml.SequenceNode && !isListSetting(env):
		return nil, fmt.Errorf("line %d: %s takes a single value, not a list", n.Line, path)
	case n.Kind == yaml.MappingNode && !mappingSettings[env]:
		return nil, fmt.Errorf("line %d: %s takes a single value, not a mapping", n.Line, path)
	case n.Kind == yaml.SequenceNode:
		items := make([]string, 0, len(n.Content))
		for _, item := range n.Content {
			item = resolve(item)
			if item.Kind != yaml.ScalarNode || isNull(item) {
				return nil, fmt.Errorf("line %d: %s must be a list of plain values", item.Line, path)
			}
			if strings.Contains(item.Value, ",") {
				return nil, fmt.Errorf("line %d: %s: a list item cannot contain a comma", item.Line, path)
			}
			items = append(items, item.Value)
		}
		s := strings.Join(items, ",")
		return &s, nil
	case n.Kind == yaml.MappingNode:
		var v any
		if err := n.Decode(&v); err != nil {
			return nil, fmt.Errorf("line %d: %s: %w", n.Line, path, err)
		}
		b, err := json.Marshal(v)
		if err != nil {
			return nil, fmt.Errorf("line %d: %s: %w", n.Line, path, err)
		}
		s := string(b)
		return &s, nil
	}
	return nil, fmt.Errorf("line %d: %s has a value of an unsupported kind", n.Line, path)
}

func resolve(n *yaml.Node) *yaml.Node {
	for n.Kind == yaml.AliasNode && n.Alias != nil {
		n = n.Alias
	}
	return n
}

func isNull(n *yaml.Node) bool {
	return n.Kind == yaml.ScalarNode && n.Tag == "!!null"
}

// fromFile lists the settings a config file set and no environment variable
// overrides, sorted.
func (fv *fileValues) fromFile() []string {
	var keys []string
	for k := range fv.values {
		if v, ok := os.LookupEnv(k); ok && v != "" {
			continue
		}
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// ShadowedFileSettings lists the settings a config file sets that an
// environment variable overrides, as "KURRA_X (path.in.file)", sorted.
func (c Config) ShadowedFileSettings() []string {
	if c.configFiles == nil {
		return nil
	}
	var out []string
	for env := range c.configFiles.values {
		if v, ok := os.LookupEnv(env); ok && v != "" {
			p, _ := pathOf(env)
			out = append(out, env+" ("+p+")")
		}
	}
	sort.Strings(out)
	return out
}

// FileError reports a config file that could not be read, parsed or that
// sets something kurra does not know. Commands that skip Validate check it.
func (c Config) FileError() error { return c.configFileErr }

// annotateFileErrors names the config file path next to each setting a
// validation message names when the value came from the file.
func annotateFileErrors(errs []error, fv *fileValues) []error {
	if fv == nil || len(fv.values) == 0 {
		return errs
	}
	fromFile := fv.fromFile()
	for i, err := range errs {
		if err == nil {
			continue
		}
		msg := err.Error()
		var notes []string
		for _, env := range fromFile {
			if !mentions(msg, env) {
				continue
			}
			if p, ok := pathOf(env); ok {
				notes = append(notes, env+" is "+p+" in the config file")
			}
		}
		if len(notes) > 0 {
			errs[i] = fmt.Errorf("%w (%s)", err, strings.Join(notes, "; "))
		}
	}
	return errs
}

// mentions reports whether msg names env as a whole word.
func mentions(msg, env string) bool {
	for i := 0; ; {
		j := strings.Index(msg[i:], env)
		if j < 0 {
			return false
		}
		end := i + j + len(env)
		if end == len(msg) || !isNameByte(msg[end]) {
			return true
		}
		i = end
	}
}

func isNameByte(b byte) bool {
	return b == '_' || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9')
}
