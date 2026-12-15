package validate

import (
	"bytes"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/santhosh-tekuri/jsonschema/v6"
	"github.com/santhosh-tekuri/jsonschema/v6/kind"
)

// blank marks a registry value that is not filled in yet.
const blank = "TODO"

// notYet holds values that are planned but not built. The schemas leave them
// out; this says why instead of only listing what is allowed.
var notYet = map[string][]string{
	"access": {"tailnet"},
	"target": {"home"},
}

// typeWords says JSON Schema's type names in plain words.
var typeWords = map[string]string{
	"array":   "a list",
	"boolean": "true or false",
	"integer": "a whole number",
	"null":    "empty",
	"number":  "a number",
	"object":  "a block of keys",
	"string":  "text",
}

type fileSchema struct {
	raw      any // the schema as plain values, to look up descriptions
	compiled *jsonschema.Schema
	// quoteValues repeats a refused value in its message. It is off for the
	// registry: if someone pastes a key there by mistake, it must not be
	// copied into a build log.
	quoteValues bool
}

func mustSchema(data []byte, quoteValues bool) *fileSchema {
	raw, err := jsonschema.UnmarshalJSON(bytes.NewReader(data))
	if err != nil {
		panic(err)
	}
	const name = "mem:///schema.json"
	c := jsonschema.NewCompiler()
	if err := c.AddResource(name, raw); err != nil {
		panic(err)
	}
	return &fileSchema{raw: raw, compiled: c.MustCompile(name), quoteValues: quoteValues}
}

// check validates d and adds one error per problem, in file order.
func (s *fileSchema) check(d *document, r *Report) {
	err := s.compiled.Validate(d.root)
	if err == nil {
		return
	}
	var ve *jsonschema.ValidationError
	if !errors.As(err, &ve) {
		r.errorf("%s: %s", d.file, oneLine(err))
		return
	}
	type finding struct {
		line int
		text string
	}
	var found []finding
	for _, leaf := range leaves(ve) {
		for path, msg := range s.messages(d, leaf) {
			p := strings.Split(path, "\x00")
			if path == "" {
				p = nil
			}
			line := d.lines[pointer(p)]
			if line == 0 { // a missing key: point at the block it belongs in
				line = d.lines[pointer(p[:len(p)-1])]
			}
			found = append(found, finding{line, fmt.Sprintf("%s:%d: %s: %s", d.file, line, d.label(p), msg)})
		}
	}
	sort.Slice(found, func(i, j int) bool {
		if found[i].line != found[j].line {
			return found[i].line < found[j].line
		}
		return found[i].text < found[j].text
	})
	for i, f := range found {
		if i == 0 || f != found[i-1] {
			r.Errors = append(r.Errors, f.text)
		}
	}
}

// leaves returns the errors that say what is wrong. Where the schema allows a
// blank or a real value, only what is wrong with the value is kept.
func leaves(e *jsonschema.ValidationError) []*jsonschema.ValidationError {
	if len(e.Causes) == 0 {
		return []*jsonschema.ValidationError{e}
	}
	var out []*jsonschema.ValidationError
	for _, c := range e.Causes {
		for _, l := range leaves(c) {
			if k, ok := l.ErrorKind.(*kind.Const); ok && k.Want == blank {
				continue
			}
			out = append(out, l)
		}
	}
	return out
}

// messages describes one schema error, by the path of the key at fault.
func (s *fileSchema) messages(d *document, e *jsonschema.ValidationError) map[string]string {
	path := e.InstanceLocation
	key := strings.Join(path, "\x00")
	last := ""
	if len(path) > 0 {
		last = path[len(path)-1]
	}
	child := func(name string) string {
		return strings.Join(append(slices.Clone(path), name), "\x00")
	}
	value := lookup(d.root, path)
	got := ""
	if s.quoteValues {
		got = show(value) + " "
	}
	node, _ := s.node(e.SchemaURL).(map[string]any)
	want, _ := node["description"].(string)

	switch k := e.ErrorKind.(type) {
	case *kind.Required:
		out := map[string]string{}
		for _, m := range k.Missing {
			out[child(m)] = "is missing"
			if len(path) == 0 && m == "domain" {
				out[child(m)] = ssoNeedsDomain
			}
		}
		return out
	case *kind.AdditionalProperties:
		known := make([]string, 0)
		props, _ := node["properties"].(map[string]any)
		for p := range props {
			known = append(known, p)
		}
		sort.Strings(known)
		out := map[string]string{}
		for _, p := range k.Properties {
			out[child(p)] = "unknown key; the keys allowed here are " + strings.Join(known, ", ")
		}
		return out
	case *kind.Enum:
		if v, ok := value.(string); ok && slices.Contains(notYet[last], v) {
			return map[string]string{key: fmt.Sprintf("%q is not supported yet; use %s", v, list(k.Want))}
		}
		return map[string]string{key: got + "is not allowed; use " + list(k.Want)}
	case *kind.Type:
		if last == "domain" && k.Got == "null" && !slices.Contains(k.Want, "null") && want == "" {
			return map[string]string{key: ssoNeedsDomain}
		}
		var types []string
		for _, w := range k.Want {
			types = append(types, typeWords[w])
		}
		msg := fmt.Sprintf("must be %s, not %s", strings.Join(types, " or "), typeWords[k.Got])
		if want != "" {
			msg += "; want " + want
		}
		return map[string]string{key: msg}
	case *kind.MinLength:
		if last == "domain" {
			return map[string]string{key: ssoNeedsDomain}
		}
	}
	if want != "" {
		return map[string]string{key: got + "is not valid; want " + want}
	}
	return map[string]string{key: got + "is not valid"}
}

const ssoNeedsDomain = "access sso needs a domain in Cloudflare, so domain cannot be empty"

func list(values []any) string {
	var out []string
	for _, v := range values {
		out = append(out, fmt.Sprint(v))
	}
	return strings.Join(out, " or ")
}

// node finds the part of the schema that a schema URL points at.
func (s *fileSchema) node(schemaURL string) any {
	_, fragment, _ := strings.Cut(schemaURL, "#")
	fragment, err := url.PathUnescape(fragment)
	if err != nil || fragment == "" {
		return s.raw
	}
	var path []string
	for _, p := range strings.Split(strings.TrimPrefix(fragment, "/"), "/") {
		path = append(path, strings.NewReplacer("~1", "/", "~0", "~").Replace(p))
	}
	return lookup(s.raw, path)
}

func lookup(v any, path []string) any {
	for _, p := range path {
		switch c := v.(type) {
		case map[string]any:
			v = c[p]
		case []any:
			i, err := strconv.Atoi(p)
			if err != nil || i < 0 || i >= len(c) {
				return nil
			}
			v = c[i]
		default:
			return nil
		}
	}
	return v
}
