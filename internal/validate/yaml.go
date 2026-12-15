package validate

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"math"
	"regexp"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"
)

// document is a YAML file as plain values, with the line each value is on.
type document struct {
	file  string
	root  any
	lines map[string]int // by pointer(path)
}

// appName is the rule for app names in both schemas.
var appName = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

// pointer joins a path into a map key. Keys may hold any character, so it
// escapes like a JSON pointer.
func pointer(path []string) string {
	var b strings.Builder
	for _, p := range path {
		b.WriteByte('/')
		b.WriteString(strings.NewReplacer("~", "~0", "/", "~1").Replace(p))
	}
	return b.String()
}

// at is the "file:line" of a value.
func (d *document) at(path []string) string {
	return fmt.Sprintf("%s:%d", d.file, d.lines[pointer(path)])
}

// label names a value for a person: vm.memory, or
// namespaces.personal.apps[acca].fly_app for an app in the registry. A name
// that is not a valid app name is left out, so that a refused value never shows
// up in a label.
func (d *document) label(path []string) string {
	var b strings.Builder
	cur := d.root
	for depth, p := range path {
		if list, ok := cur.([]any); ok {
			i, err := strconv.Atoi(p)
			if err != nil || i >= len(list) {
				return b.String()
			}
			cur = list[i]
			name := p
			if m, ok := cur.(map[string]any); ok && depth > 0 && path[depth-1] == "apps" {
				if s, ok := m["name"].(string); ok && appName.MatchString(s) {
					name = s
				}
			}
			fmt.Fprintf(&b, "[%s]", name)
			continue
		}
		if b.Len() > 0 {
			b.WriteByte('.')
		}
		b.WriteString(printable(p))
		m, _ := cur.(map[string]any)
		cur = m[p]
	}
	if b.Len() == 0 {
		return "the file"
	}
	return b.String()
}

// printable quotes a key only when it needs it, so that it stays on one line.
func printable(s string) string {
	if q := strconv.Quote(s); q != `"`+s+`"` || s == "" {
		return q
	}
	return s
}

// parseYAML reads one YAML document. It refuses what would make the file mean
// something other than it seems to: a key written twice, anchors and aliases,
// and a second document.
func parseYAML(file string, data []byte, r *Report) *document {
	dec := yaml.NewDecoder(bytes.NewReader(data))
	var n yaml.Node
	if err := dec.Decode(&n); err != nil {
		if errors.Is(err, io.EOF) {
			r.errorf("%s: the file is empty", file)
		} else {
			r.errorf("%s: not valid YAML: %s", file, oneLine(err))
		}
		return nil
	}
	var second yaml.Node
	if err := dec.Decode(&second); err == nil {
		r.errorf("%s:%d: a second YAML document starts here; write everything in one", file, second.Line)
		return nil
	} else if !errors.Is(err, io.EOF) {
		r.errorf("%s: not valid YAML: %s", file, oneLine(err))
		return nil
	}
	d := &document{file: file, lines: map[string]int{}}
	before := len(r.Errors)
	d.root = d.convert(n.Content[0], nil, r)
	if len(r.Errors) > before {
		return nil
	}
	return d
}

func (d *document) convert(n *yaml.Node, path []string, r *Report) any {
	d.lines[pointer(path)] = n.Line
	fail := func(format string, args ...any) any {
		where := strings.Join(path, ".")
		if where == "" {
			where = "the file"
		}
		r.errorf("%s:%d: %s: %s", d.file, n.Line, printable(where), fmt.Sprintf(format, args...))
		return nil
	}
	if n.Kind == yaml.AliasNode || n.Anchor != "" {
		return fail("YAML anchors and aliases (& and *) are not allowed; write the value out")
	}
	switch n.Kind {
	case yaml.MappingNode:
		m := map[string]any{}
		first := map[string]int{}
		for i := 0; i < len(n.Content); i += 2 {
			k, v := n.Content[i], n.Content[i+1]
			if k.Kind != yaml.ScalarNode || k.ShortTag() != "!!str" {
				r.errorf("%s:%d: the key %s is not plain text; put it in quotes or fix it", d.file, k.Line, strconv.Quote(k.Value))
				continue
			}
			child := append(append([]string{}, path...), k.Value)
			if line, ok := first[k.Value]; ok {
				r.errorf("%s:%d: %s: the key is written twice (first on line %d)", d.file, k.Line, printable(strings.Join(child, ".")), line)
				continue
			}
			first[k.Value] = k.Line
			m[k.Value] = d.convert(v, child, r)
			d.lines[pointer(child)] = k.Line
		}
		return m
	case yaml.SequenceNode:
		list := make([]any, 0, len(n.Content))
		for i, c := range n.Content {
			list = append(list, d.convert(c, append(append([]string{}, path...), strconv.Itoa(i)), r))
		}
		return list
	}
	switch n.ShortTag() {
	case "!!str", "!!timestamp": // an unquoted date is just text here
		return n.Value
	case "!!null":
		return nil
	case "!!bool", "!!int", "!!float":
		var v any
		if err := n.Decode(&v); err != nil {
			return fail("%s", oneLine(err))
		}
		if f, ok := v.(float64); ok && (math.IsNaN(f) || math.IsInf(f, 0)) {
			return fail("%s is not a usable number", n.Value)
		}
		return v
	}
	return fail("the YAML type %s is not allowed", n.ShortTag())
}

func oneLine(err error) string {
	return strings.Join(strings.Fields(err.Error()), " ")
}
