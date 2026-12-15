package validate

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/pelletier/go-toml/v2"
)

// Until the platform generates fly.toml, it is written by hand and must agree
// with autoship.yaml (docs/design.md section 5). These checks accept the
// spellings that flyctl reads as the same value, and refuse or report others:
// they never pass over something they did not understand.

func readFly(file string, r *Report) map[string]any {
	data := readFile(file, r)
	if data == nil {
		return nil
	}
	var m map[string]any
	if err := toml.Unmarshal(data, &m); err != nil {
		at := file
		var de *toml.DecodeError
		if errors.As(err, &de) {
			row, _ := de.Position()
			at = fmt.Sprintf("%s:%d", file, row)
		}
		r.errorf("%s: not valid TOML: %s", at, oneLine(err))
		return nil
	}
	if m == nil {
		m = map[string]any{}
	}
	return m
}

func checkFly(file string, fly map[string]any, a *app, r *Report) {
	c := &flyCheck{file: file, fly: fly, app: a, r: r}

	c.equal("app", fly["app"], "name", a.name)
	c.equal("primary_region", fly["primary_region"], "region", a.region)
	c.memory()
	c.env()
	c.mounts()
	c.httpService()

	for _, key := range []string{"services", "processes"} {
		if _, ok := fly[key]; ok {
			c.notice(key, "is not checked; autoship apps use one [http_service] and one process")
		}
	}
}

type flyCheck struct {
	file string
	fly  map[string]any
	app  *app
	r    *Report
}

func (c *flyCheck) fail(key, format string, args ...any) {
	c.r.errorf("%s: %s: %s", c.file, key, fmt.Sprintf(format, args...))
}

func (c *flyCheck) notice(key, format string, args ...any) {
	c.r.noticef("%s: %s: %s", c.file, key, fmt.Sprintf(format, args...))
}

func (c *flyCheck) equal(key string, got any, autoshipKey, want string) {
	if got == nil {
		c.fail(key, "is missing; autoship.yaml has %s %q", autoshipKey, want)
	} else if got != want {
		c.fail(key, "is %s but autoship.yaml has %s %q", show(got), autoshipKey, want)
	}
}

func (c *flyCheck) memory() {
	const key = "[[vm]] memory"
	for _, old := range []string{"compute", "computes"} {
		if _, ok := c.fly[old]; ok {
			c.fail(old, "is an old name for [[vm]]; write [[vm]]")
			return
		}
	}
	vms, ok := tables(c.fly["vm"])
	if !ok {
		c.fail("vm", "must be a [[vm]] section")
		return
	}
	if len(vms) == 0 {
		c.fail(key, "is missing; autoship.yaml has vm.memory %d", c.app.memory)
	}
	for _, vm := range vms {
		if _, ok := vm["memory_mb"]; ok {
			c.fail("[[vm]] memory_mb", "is not understood here; write memory = \"%dmb\" instead", c.app.memory)
			continue
		}
		v, ok := vm["memory"]
		if !ok {
			c.fail(key, "is missing; autoship.yaml has vm.memory %d", c.app.memory)
			continue
		}
		mb, ok := parseMB(v)
		if !ok {
			c.fail(key, "%s is not understood; write it like \"%dmb\"", show(v), c.app.memory)
		} else if mb != c.app.memory {
			c.fail(key, "is %s but autoship.yaml has vm.memory %d", show(v), c.app.memory)
		}
	}
}

var memoryText = regexp.MustCompile(`^([0-9]{1,9}) ?(?:([mg])(?:i?b)?)?$`)

// parseMB reads a [[vm]] memory the way flyctl does: a bare number is MB, and
// units are binary and in either case.
func parseMB(v any) (int64, bool) {
	switch v := v.(type) {
	case int64:
		return v, true
	case string:
		m := memoryText.FindStringSubmatch(strings.ToLower(v))
		if m == nil {
			return 0, false
		}
		n, err := strconv.ParseInt(m[1], 10, 64)
		if err != nil {
			return 0, false
		}
		if m[2] == "g" {
			n *= 1024
		}
		return n, true
	}
	return 0, false
}

func (c *flyCheck) env() {
	env := map[string]any{}
	if v, ok := c.fly["env"]; ok {
		if env, ok = v.(map[string]any); !ok {
			c.fail("env", "must be one [env] section")
			return
		}
	}
	value := func(name string) (string, bool) {
		v, ok := env[name]
		if !ok {
			return "", false
		}
		switch v.(type) {
		case string, int64, bool, float64: // flyctl turns these into text
			return fmt.Sprint(v), true
		}
		c.fail("[env] "+name, "must be text, not %s", show(v))
		return "", false
	}

	var mode any
	if v, ok := env["ACCESS_MODE"]; ok {
		mode = v
	}
	c.equal("[env] ACCESS_MODE", mode, "access", c.app.access)

	const dbKey = "[env] DATABASE_PATH"
	path, set := value("DATABASE_PATH")
	switch {
	case c.app.sqlite && path == "":
		if _, present := env["DATABASE_PATH"]; !present || set {
			c.fail(dbKey, "is missing or empty but autoship.yaml has sqlite; set it, for example to \"/data/app.db\"")
		}
	case c.app.sqlite && (!strings.HasPrefix(path, "/data/") || strings.Contains(path, "..")):
		c.notice(dbKey, "%q is not under /data/, the volume: the database would be lost at the next deploy", path)
	case !c.app.sqlite && set:
		c.fail(dbKey, "is set but autoship.yaml has no sqlite; remove it, or add sqlite to autoship.yaml")
	}

	// start.sh accepts only the exact text "true".
	const emptyKey = "[env] ALLOW_EMPTY_ON_RESTORE_FAILURE"
	allow, set := value("ALLOW_EMPTY_ON_RESTORE_FAILURE")
	switch {
	case set && allow != "true" && allow != "false":
		c.fail(emptyKey, "is %q; only \"true\" or \"false\" is understood", allow)
	case c.app.allowEmpty && allow != "true":
		c.fail(emptyKey, "must be \"true\" because autoship.yaml has sqlite.allow_empty_on_restore_failure: true")
	case !c.app.allowEmpty && allow == "true":
		c.fail(emptyKey, "is \"true\" but autoship.yaml does not have sqlite.allow_empty_on_restore_failure: true")
	}
}

func (c *flyCheck) mounts() {
	if _, ok := c.fly["mount"]; ok {
		c.fail("mount", "is an old name for [[mounts]]; write [[mounts]]")
		return
	}
	mounts, ok := tables(c.fly["mounts"])
	if !ok {
		c.fail("mounts", "must be a [[mounts]] section")
		return
	}
	if !c.app.sqlite {
		if len(mounts) > 0 {
			c.fail("[[mounts]]", "is present but autoship.yaml has no sqlite; remove it, or add sqlite to autoship.yaml")
		}
		return
	}
	var data bool
	for _, m := range mounts {
		if m["destination"] == "/data" {
			data = true
		} else {
			c.notice("[[mounts]] destination", "%s is not checked; autoship apps use one mount, at /data", show(m["destination"]))
		}
	}
	if !data {
		c.fail("[[mounts]]", "has no mount with destination = \"/data\" but autoship.yaml has sqlite")
	}
}

func (c *flyCheck) httpService() {
	const checksKey = "[[http_service.checks]]"
	service, ok := c.fly["http_service"].(map[string]any)
	if !ok {
		c.fail("[http_service]", "is missing; it needs a %s with path = \"/healthz\"", checksKey)
		return
	}

	// flyctl takes [[http_service.checks]] only as a list, not a single table.
	checks, isList := service["checks"].([]any)
	var healthz bool
	for _, check := range checks {
		if m, ok := check.(map[string]any); ok && m["path"] == "/healthz" {
			healthz = true
		}
	}
	if !healthz {
		if _, present := service["checks"]; present && !isList {
			c.fail(checksKey, "must be written with double brackets, with path = \"/healthz\"")
		} else {
			c.fail(checksKey, "has no check with path = \"/healthz\"")
		}
	}

	// Overriding scale-to-zero is allowed, but never goes unseen.
	const override = "so this app does not use the default scale to zero"
	const stopKey = "[http_service] auto_stop_machines"
	switch v := service["auto_stop_machines"]; v {
	case "stop", true:
	case "suspend":
		c.notice(stopKey, "is \"suspend\" instead of \"stop\": idle machines are suspended, %s", override)
	case "off", false:
		c.notice(stopKey, "is %s: machines are never stopped, %s", show(v), override)
	case nil:
		c.notice(stopKey, "is missing, which Fly reads as \"off\": machines are never stopped, %s", override)
	default:
		c.fail(stopKey, "%s is not understood; write \"stop\", \"suspend\" or \"off\"", show(v))
	}

	const minKey = "[http_service] min_machines_running"
	switch v := service["min_machines_running"].(type) {
	case nil: // Fly's default is 0
	case int64:
		if v < 0 {
			c.fail(minKey, "is %d; it cannot be below 0", v)
		} else if v > 0 {
			c.notice(minKey, "is %d, %s", v, override)
		}
	default:
		c.fail(minKey, "%s is not understood; write a whole number", show(v))
	}

	const startKey = "[http_service] auto_start_machines"
	switch v := service["auto_start_machines"]; v {
	case nil, true: // Fly's default is true
	case false:
		c.notice(startKey, "is false: a stopped machine is not started by the next request")
	default:
		c.fail(startKey, "%s is not understood; write true or false", show(v))
	}
}

// tables reads a section that may be written as [x] or [[x]]. It is false for
// anything else.
func tables(v any) ([]map[string]any, bool) {
	switch v := v.(type) {
	case nil:
		return nil, true
	case map[string]any:
		return []map[string]any{v}, true
	case []any:
		var out []map[string]any
		for _, e := range v {
			m, ok := e.(map[string]any)
			if !ok {
				return nil, false
			}
			out = append(out, m)
		}
		return out, true
	}
	return nil, false
}
