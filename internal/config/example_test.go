package config

import (
	"flag"
	"os"
	"strings"
	"testing"
)

var updateExample = flag.Bool("update", false, "rewrite deploy/kurra.example.yaml from the settings registry")

const examplePath = "../../deploy/kurra.example.yaml"

const exampleHeader = `# Every setting a kurra config file can hold, each beside the environment
# variable that sets the same thing. Point KURRA_CONFIG_FILE at a copy (a
# comma-separated list of files is merged in order, a later file winning key
# by key). An environment variable that is set and non-empty wins over the
# file. A key left empty, as every key is here, is unset and keeps its
# default; see deploy/README.md for what each setting does.
#
# Generated from internal/config's registry: make config-example.
`

type exampleNode struct {
	name     string
	env      string
	children []*exampleNode
}

func (n *exampleNode) child(name string) *exampleNode {
	for _, c := range n.children {
		if c.name == name {
			return c
		}
	}
	c := &exampleNode{name: name}
	n.children = append(n.children, c)
	return c
}

func exampleYAML(settings []Setting) string {
	root := &exampleNode{}
	for _, s := range settings {
		n := root
		for _, part := range strings.Split(s.Path, ".") {
			n = n.child(part)
		}
		n.env = s.Env
	}
	var b strings.Builder
	b.WriteString(exampleHeader)
	var write func(n *exampleNode, depth int)
	write = func(n *exampleNode, depth int) {
		for _, c := range n.children {
			indent := strings.Repeat("  ", depth)
			if depth == 0 {
				b.WriteString("\n")
			}
			if c.env != "" {
				b.WriteString(indent + c.name + ": # " + c.env + "\n")
				continue
			}
			b.WriteString(indent + c.name + ":\n")
			write(c, depth+1)
		}
	}
	write(root, 0)
	return b.String()
}

func TestExampleFile(t *testing.T) {
	want := exampleYAML(coreSettings)
	if *updateExample {
		if err := os.WriteFile(examplePath, []byte(want), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	got, err := os.ReadFile(examplePath)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != want {
		t.Fatalf("%s is out of date; run make config-example", examplePath)
	}
	cfg := loadWith(t, examplePath)
	if err := cfg.Validate(); err != nil {
		t.Fatalf("the example file does not load: %v", err)
	}
	if n := len(cfg.configFiles.values); n != 0 {
		t.Fatalf("the example file sets %d settings, want none", n)
	}
}
