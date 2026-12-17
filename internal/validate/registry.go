package validate

import (
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/j0hnsmith/autoship-platform/schema"
)

var namespacesSchema = mustSchema(schema.Namespaces, false)

// RegistryApp is one app in the namespaces registry.
type RegistryApp struct {
	Namespace string
	Name      string
	Status    string // active or retiring

	// FlyApp is "" while it is still to be filled in.
	FlyApp string

	// BackupBucket is "" when the app has no database, and also when the bucket
	// is still to be filled in: ask IsBlank("backup_bucket").
	BackupBucket string

	// BackupMaxAge is how old the newest backup may be; 0 means no limit.
	BackupMaxAge time.Duration

	// Blanks are the app's keys still to be filled in, such as fly_app or
	// github_repo.id, in alphabetical order.
	Blanks []string
}

// IsBlank says whether a key of the app is still to be filled in.
func (a RegistryApp) IsBlank(key string) bool { return slices.Contains(a.Blanks, key) }

// Registry checks a namespaces registry file, lists its blanks and returns its
// apps, in file order within each namespace. Blanks are not errors; the caller
// decides whether they are acceptable. There are no apps when there are errors.
func Registry(file string) ([]RegistryApp, *Report) {
	r := &Report{}
	data := readFile(file, r)
	if data == nil {
		return nil, r
	}
	return registry(file, data, r), r
}

func registry(file string, data []byte, r *Report) []RegistryApp {
	d := parseYAML(file, data, r)
	if d == nil {
		return nil
	}
	namespacesSchema.check(d, r)
	if len(r.Errors) == 0 {
		checkRegistry(d, r)
	}
	for _, path := range d.blanks() {
		r.Blanks = append(r.Blanks, d.at(path)+": "+d.label(path))
	}
	if len(r.Errors) > 0 {
		return nil
	}
	return registryApps(d)
}

// registryApps reads the apps of a registry that has no errors.
func registryApps(d *document) []RegistryApp {
	var out []RegistryApp
	for _, ns := range namespaceNames {
		apps, _ := lookup(d.root, []string{"namespaces", ns, "apps"}).([]any)
		for i, v := range apps {
			m := v.(map[string]any)
			a := RegistryApp{Namespace: ns, Name: m["name"].(string), Status: m["status"].(string)}
			if fly := m["fly_app"].(string); fly != blank {
				a.FlyApp = fly
			}
			if bucket := m["backup_bucket"].(string); bucket != blank {
				a.BackupBucket = bucket
			}
			if age, ok := m["backup_max_age"].(string); ok {
				a.BackupMaxAge, _ = time.ParseDuration(age) // checked by checkRegistry
			}
			prefix := []string{"namespaces", ns, "apps", strconv.Itoa(i)}
			for _, path := range d.blanks() {
				if len(path) > len(prefix) && slices.Equal(path[:len(prefix)], prefix) {
					a.Blanks = append(a.Blanks, strings.Join(path[len(prefix):], "."))
				}
			}
			sort.Strings(a.Blanks)
			out = append(out, a)
		}
	}
	return out
}

var namespaceNames = []string{"personal", "batterysense"}

// checkRegistry checks what a JSON Schema cannot: that nothing is listed
// twice, that each repo belongs to its namespace's GitHub owner, and that an age
// limit is above zero.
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

	for _, ns := range namespaceNames {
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

			age := in("apps", n, "backup_max_age")
			if s, ok := lookup(d.root, age).(string); ok {
				if limit, err := time.ParseDuration(s); err != nil || limit <= 0 {
					r.errorf("%s: %s: is not valid; want a duration above zero, such as 48h, or leave it out for no limit", d.at(age), d.label(age))
				}
			}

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

// blanks returns the path of every value that is still TODO, in file order.
func (d *document) blanks() [][]string {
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
	var paths [][]string
	for _, f := range found {
		paths = append(paths, f.path)
	}
	return paths
}
