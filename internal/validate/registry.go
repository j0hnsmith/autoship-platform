package validate

import (
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/j0hnsmith/autoship-platform/schema"
)

var namespacesSchema = mustSchema(schema.Namespaces, false)

// Registry checks a namespaces registry file and lists its blanks. Blanks are
// not errors; the caller decides whether they are acceptable.
func Registry(file string) *Report {
	r := &Report{}
	if data := readFile(file, r); data != nil {
		registry(file, data, r)
	}
	return r
}

func registry(file string, data []byte, r *Report) {
	d := parseYAML(file, data, r)
	if d == nil {
		return
	}
	namespacesSchema.check(d, r)
	if len(r.Errors) == 0 {
		checkRegistry(d, r)
	}
	d.blanks(r)
}

// checkRegistry checks what a JSON Schema cannot: that nothing is listed twice
// and that each repo belongs to its namespace's GitHub owner.
func checkRegistry(d *document, r *Report) {
	seen := map[string][]string{}
	unique := func(what string, path ...string) {
		v := lookup(d.root, path)
		if v == blank || v == "" {
			return
		}
		key := what + " " + strings.ToLower(fmt.Sprint(v))
		if first, ok := seen[key]; ok {
			r.errorf("%s: %s: the same %s is already used by %s (line %d)",
				d.at(path), d.label(path), what, d.label(first), d.lines[pointer(first)])
			return
		}
		seen[key] = path
	}

	for _, ns := range []string{"personal", "batterysense"} {
		in := func(path ...string) []string { return append([]string{"namespaces", ns}, path...) }
		unique("GitHub owner", in("github", "owner")...)
		unique("GitHub owner ID", in("github", "id")...)
		unique("Fly org", in("fly_org")...)
		unique("Cloudflare account ID", in("cloudflare", "account_id")...)
		unique("Access team domain", in("cloudflare", "access_team_domain")...)

		zones, _ := lookup(d.root, in("cloudflare", "zones")).([]any)
		for i := range zones {
			n := strconv.Itoa(i)
			unique("zone name", in("cloudflare", "zones", n, "name")...)
			unique("zone ID", in("cloudflare", "zones", n, "id")...)
		}

		owner, _ := lookup(d.root, in("github", "owner")).(string)
		apps, _ := lookup(d.root, in("apps")).([]any)
		for i := range apps {
			n := strconv.Itoa(i)
			unique("app name", in("apps", n, "name")...)
			unique("GitHub repo", in("apps", n, "github_repo", "name")...)
			unique("GitHub repo ID", in("apps", n, "github_repo", "id")...)
			unique("Fly app", in("apps", n, "fly_app")...)
			unique("backup bucket", in("apps", n, "backup_bucket")...)
			unique("domain", in("apps", n, "domain")...)

			path := in("apps", n, "github_repo", "name")
			repo, _ := lookup(d.root, path).(string)
			if repo == blank || owner == blank {
				continue
			}
			if repoOwner, _, _ := strings.Cut(repo, "/"); !strings.EqualFold(repoOwner, owner) {
				r.errorf("%s: %s: the repo's owner is not the GitHub owner of namespace %s", d.at(path), d.label(path), ns)
			}
		}
	}
}

// blanks lists every value that is still TODO, in file order.
func (d *document) blanks(r *Report) {
	type entry struct {
		line int
		path []string
	}
	var found []entry
	var walk func(v any, path []string)
	walk = func(v any, path []string) {
		switch v := v.(type) {
		case string:
			if v == blank {
				found = append(found, entry{d.lines[pointer(path)], path})
			}
		case map[string]any:
			for k, e := range v {
				walk(e, append(append([]string{}, path...), k))
			}
		case []any:
			for i, e := range v {
				walk(e, append(append([]string{}, path...), strconv.Itoa(i)))
			}
		}
	}
	walk(d.root, nil)
	sort.Slice(found, func(i, j int) bool {
		if found[i].line != found[j].line {
			return found[i].line < found[j].line
		}
		return pointer(found[i].path) < pointer(found[j].path)
	})
	for _, f := range found {
		r.Blanks = append(r.Blanks, fmt.Sprintf("%s:%d: %s", d.file, f.line, d.label(f.path)))
	}
}
