package validate

import (
	"path/filepath"

	"github.com/j0hnsmith/autoship-platform/schema"
)

const defaultRegion = "lhr" // as in schema/autoship.schema.json

var autoshipSchema = mustSchema(schema.Autoship, true)

// app is what fly.toml must agree with, defaults filled in.
type app struct {
	name       string
	region     string
	access     string
	memory     int64
	sqlite     bool
	allowEmpty bool
}

// App checks dir/autoship.yaml against the schema, and dir/fly.toml against
// autoship.yaml. It returns the app's name when both are valid.
func App(dir string) (string, *Report) {
	r := &Report{}
	autoshipFile := filepath.Join(dir, "autoship.yaml")
	flyFile := filepath.Join(dir, "fly.toml")

	a := readApp(autoshipFile, r)
	fly := readFly(flyFile, r)
	switch {
	case a != nil && fly != nil:
		checkFly(flyFile, fly, a, r)
	case fly != nil:
		r.noticef("%s: not compared with autoship.yaml until that file is valid", flyFile)
	}
	if len(r.Errors) > 0 {
		return "", r
	}
	return a.name, r
}

func readApp(file string, r *Report) *app {
	data := readFile(file, r)
	if data == nil {
		return nil
	}
	d := parseYAML(file, data, r)
	if d == nil {
		return nil
	}
	before := len(r.Errors)
	autoshipSchema.check(d, r)
	if len(r.Errors) > before {
		return nil
	}

	// The schema has checked the types of everything read here.
	m := d.root.(map[string]any)
	a := &app{name: m["name"].(string), region: defaultRegion, access: m["access"].(string)}
	if region, ok := m["region"].(string); ok {
		a.region = region
	}
	switch memory := m["vm"].(map[string]any)["memory"].(type) {
	case int:
		a.memory = int64(memory)
	default: // 256.0, or a number too large for an int
		r.errorf("%s: vm.memory: write it as a whole number, such as 256", d.at([]string{"vm", "memory"}))
		return nil
	}
	if sqlite, ok := m["sqlite"].(map[string]any); ok {
		a.sqlite = true
		a.allowEmpty, _ = sqlite["allow_empty_on_restore_failure"].(bool)
	}
	return a
}
