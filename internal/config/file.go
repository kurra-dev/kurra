package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"slices"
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
	values   map[string]string
	paths    []string
	warnings []string
	// unknown are keys no setting of this binary has. Validate refuses
	// them; FileError does not, so a helper command built without the
	// enterprise settings (migrate, bootstrapreset) can read the server's
	// file.
	unknown []error
	err     error
}

// unknownKeyError is a key that names no registered setting.
type unknownKeyError string

func (e unknownKeyError) Error() string { return string(e) }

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

// Source says where a setting's value came from.
type Source string

const (
	SourceEnv     Source = "env"
	SourceFile    Source = "file"
	SourceDefault Source = "default"
)

// lookupSource is Lookup with where the value came from.
func lookupSource(key string) (string, Source) {
	if v, ok := os.LookupEnv(key); ok && v != "" {
		return v, SourceEnv
	}
	if v, ok := currentFiles().values[key]; ok {
		return v, SourceFile
	}
	return "", SourceDefault
}

// Lookup returns a setting's value: a non-empty environment variable, else
// the config file's value, else not found. It is how code outside Load
// reads a setting, so the file reaches it too.
func Lookup(key string) (string, bool) {
	v, src := lookupSource(key)
	return v, src != SourceDefault
}

// Getenv is Lookup's value alone, empty when unset.
func Getenv(key string) string {
	v, _ := Lookup(key)
	return v
}

// InvalidValue is for code outside Load that finds a setting's value does
// not parse. From the config file it returns the error the caller fails
// startup with. From the environment it logs a warning and returns nil, and
// the caller keeps its default, as it always has.
func InvalidValue(key, raw, want string) error {
	if _, src := lookupSource(key); src == SourceFile {
		return fileValueError(key, raw, want)
	}
	slog.Warn(fmt.Sprintf("%s: %q is not %s; using the default", key, raw, want))
	return nil
}

func fileValueError(key, raw, want string) error {
	msg := fmt.Sprintf("%s: %q is not %s", key, raw, want)
	if p, ok := pathOf(key); ok {
		msg += " (" + key + " is " + p + " in the config file)"
	}
	return errors.New(msg)
}

func readFiles(list string) *fileValues {
	fv := &fileValues{values: map[string]string{}}
	for path := range strings.SplitSeq(list, ",") {
		if path = strings.TrimSpace(path); path == "" {
			continue
		}
		fv.paths = append(fv.paths, path)
		if err := readFile(path, fv); err != nil {
			fv.err = err
			return fv
		}
	}
	return fv
}

func readFile(path string, fv *fileValues) error {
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
	walk(root, "", func(keyPath string, n *yaml.Node, warning string, err error) {
		var unknown unknownKeyError
		switch {
		case errors.As(err, &unknown):
			fv.unknown = append(fv.unknown, fmt.Errorf("config file %s: %w", path, err))
			return
		case err != nil:
			errs = append(errs, err)
			return
		case warning != "":
			fv.warnings = append(fv.warnings, fmt.Sprintf("config file %s: %s", path, warning))
			return
		}
		s, _ := settingByPath(keyPath)
		v, err := scalarText(s, n)
		if err != nil {
			errs = append(errs, err)
			return
		}
		if v == nil {
			delete(fv.values, s.Env)
			return
		}
		fv.values[s.Env] = *v
	})
	if len(errs) > 0 {
		return fmt.Errorf("config file %s: %w", path, errors.Join(errs...))
	}
	return nil
}

// walk calls fn for every registered setting under n, with a warning for a
// retired key, and with an error for the version or a key that is neither a
// setting nor a section holding settings.
func walk(n *yaml.Node, prefix string, fn func(path string, value *yaml.Node, warning string, err error)) {
	for i := 0; i+1 < len(n.Content); i += 2 {
		k, v := resolve(n.Content[i]), resolve(n.Content[i+1])
		if k.Kind != yaml.ScalarNode || k.Value == "" {
			fn("", nil, "", fmt.Errorf("line %d: a key must be a plain name", k.Line))
			continue
		}
		path := k.Value
		if prefix != "" {
			path = prefix + "." + k.Value
		}
		if path == versionKey {
			if v.Kind != yaml.ScalarNode || (v.Value != FileVersion && !isNull(v)) {
				fn("", nil, "", fmt.Errorf("line %d: version %s is not supported; this kurra reads version %s", v.Line, v.Value, FileVersion))
			}
			continue
		}
		if note, ok := retiredNote(path); ok {
			fn("", nil, fmt.Sprintf("line %d: %s is no longer read and is ignored: %s", k.Line, path, note), nil)
			continue
		}
		switch {
		case isRegistered(path):
			fn(path, v, "", nil)
		case isSection(path):
			if isNull(v) {
				continue
			}
			if v.Kind != yaml.MappingNode {
				fn("", nil, "", fmt.Errorf("line %d: %s holds settings, so it must be a mapping", v.Line, path))
				continue
			}
			walk(v, path, fn)
		default:
			fn("", nil, "", unknownKeyError(fmt.Sprintf("line %d: %s is not a setting", k.Line, path)))
		}
	}
}

func isRegistered(path string) bool {
	_, ok := settingByPath(path)
	return ok
}

// scalarText is the value a setting's environment variable would hold: a
// scalar as written, a list of scalars comma-separated, a JSON setting's
// mapping or list as JSON. Null is nil: the setting is unset.
func scalarText(s Setting, n *yaml.Node) (*string, error) {
	switch {
	case isNull(n):
		return nil, nil
	case n.Kind == yaml.ScalarNode:
		return &n.Value, nil
	case s.JSON && (n.Kind == yaml.MappingNode || n.Kind == yaml.SequenceNode):
		var v any
		if err := n.Decode(&v); err != nil {
			return nil, fmt.Errorf("line %d: %s: %w", n.Line, s.Path, err)
		}
		b, err := json.Marshal(v)
		if err != nil {
			return nil, fmt.Errorf("line %d: %s: %w", n.Line, s.Path, err)
		}
		out := string(b)
		return &out, nil
	case n.Kind == yaml.SequenceNode && !s.List:
		return nil, fmt.Errorf("line %d: %s takes a single value, not a list", n.Line, s.Path)
	case n.Kind == yaml.MappingNode:
		return nil, fmt.Errorf("line %d: %s takes a single value, not a mapping", n.Line, s.Path)
	case n.Kind == yaml.SequenceNode:
		items := make([]string, 0, len(n.Content))
		for _, item := range n.Content {
			item = resolve(item)
			if item.Kind != yaml.ScalarNode || isNull(item) {
				return nil, fmt.Errorf("line %d: %s must be a list of plain values", item.Line, s.Path)
			}
			if strings.Contains(item.Value, ",") {
				return nil, fmt.Errorf("line %d: %s: a list item cannot contain a comma", item.Line, s.Path)
			}
			items = append(items, item.Value)
		}
		joined := strings.Join(items, ",")
		return &joined, nil
	}
	return nil, fmt.Errorf("line %d: %s has a value of an unsupported kind", n.Line, s.Path)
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

// FileError reports a config file that could not be read or parsed, or that
// holds a value of the wrong kind. A key this binary does not know is not
// one (Validate refuses it): the helper commands share the server's file,
// which may hold settings only the enterprise server reads.
func (c Config) FileError() error { return c.configFileErr }

// ConfigFiles are the config files KURRA_CONFIG_FILE named, in order; none
// means every setting came from the environment or its default.
func (c Config) ConfigFiles() []string {
	if c.configFiles == nil {
		return nil
	}
	return slices.Clone(c.configFiles.paths)
}

// NoConfigFileHint is appended to a database connection failure when no
// config file was read and KURRA_DATABASE_URL is unset, so the built-in
// default (localhost:5432) was dialled.
func (c Config) NoConfigFileHint() string {
	if len(c.ConfigFiles()) > 0 {
		return ""
	}
	if _, set := Lookup("KURRA_DATABASE_URL"); set {
		return ""
	}
	return " (no config file was read and KURRA_DATABASE_URL is unset, so the built-in default was used: set " + FileEnv + ")"
}

// Warnings are problems that do not stop kurra: retired keys in a config
// file, environment variables that override a file's setting, and
// environment variables whose value does not parse (the setting keeps its
// default, as it always has; the same value in a file fails startup).
func (c Config) Warnings() []string {
	var out []string
	if c.configFiles != nil {
		out = append(out, c.configFiles.warnings...)
	}
	if shadowed := c.ShadowedFileSettings(); len(shadowed) > 0 {
		out = append(out, "environment variables override these config file settings, whose file values are ignored: "+strings.Join(shadowed, ", "))
	}
	for _, b := range append(c.badValues, checkedValues()...) {
		if b.source == SourceEnv {
			out = append(out, fmt.Sprintf("%s: %q is not %s; using the default", b.key, b.raw, b.want))
		}
	}
	return out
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

// badValue is a setting whose value did not parse, so Load used its default.
type badValue struct {
	key, raw, want string
	source         Source
}

// loadState collects what one Load call finds. Load holds loadMu while it
// runs, so the getEnv helpers can write it without locking.
type loadState struct {
	bad []badValue
}

var (
	loadMu  sync.Mutex
	loading *loadState

	defaultsMu sync.Mutex
	defaults   = map[string]string{}
)

func noteBadValue(key, raw, want string) {
	if loading == nil {
		return
	}
	_, src := lookupSource(key)
	loading.bad = append(loading.bad, badValue{key: key, raw: raw, want: want, source: src})
}

func noteDefault(key, value string) {
	defaultsMu.Lock()
	defaults[key] = value
	defaultsMu.Unlock()
}

// Default is the value Load uses for a setting nothing sets, as text, with
// whether Load records one (settings read outside Load do not).
func Default(key string) (string, bool) {
	if s, ok := settingByEnv(key); ok && s.DefaultDoc != "" {
		return s.DefaultDoc, true
	}
	defaultsMu.Lock()
	defer defaultsMu.Unlock()
	v, ok := defaults[key]
	return v, ok
}

// checkedValues runs the Check of every setting that has one and is set.
func checkedValues() []badValue {
	var out []badValue
	for _, s := range Settings() {
		if s.Check == nil {
			continue
		}
		v, src := lookupSource(s.Env)
		if src == SourceDefault {
			continue
		}
		if want := s.Check(v); want != "" {
			out = append(out, badValue{key: s.Env, raw: v, want: want, source: src})
		}
	}
	return out
}

// fileValueErrors are the errors for values from a config file that did not
// parse, skipping a setting another message already names.
func fileValueErrors(bad []badValue, existing []error) []error {
	var out []error
	for _, b := range bad {
		if b.source != SourceFile || mentionedIn(existing, b.key) {
			continue
		}
		out = append(out, fileValueError(b.key, b.raw, b.want))
	}
	return out
}

func mentionedIn(errs []error, key string) bool {
	for _, err := range errs {
		if err != nil && mentions(err.Error(), key) {
			return true
		}
	}
	return false
}

// annotateFileErrors names the config file path next to each setting a
// validation message names when the value came from the file.
func annotateFileErrors(errs []error, fv *fileValues) []error {
	if fv == nil || len(fv.values) == 0 {
		return errs
	}
	var fromFile []string
	for k := range fv.values {
		if v, ok := os.LookupEnv(k); !ok || v == "" {
			fromFile = append(fromFile, k)
		}
	}
	sort.Strings(fromFile)
	for i, err := range errs {
		if err == nil {
			continue
		}
		msg := err.Error()
		if strings.Contains(msg, "in the config file)") {
			continue
		}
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
