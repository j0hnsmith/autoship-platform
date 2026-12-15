package validate

import (
	"os"
	"strings"
	"testing"
)

// Each case changes one thing in testdata/registry/full.yaml, which is valid.
func TestRegistryRefuses(t *testing.T) {
	full, err := os.ReadFile("../../testdata/registry/full.yaml")
	if err != nil {
		t.Fatal(err)
	}
	const extraKeys = "unknown key; the keys allowed here are "
	tests := []struct {
		name, old, new string
		want           string // the whole message, after "r.yaml:"
	}{
		{"a token beside the IDs", "    fly_org: some-org\n", "    fly_org: some-org\n    fly_token: abc\n",
			"7: namespaces.personal.fly_token: " + extraKeys + "apps, cloudflare, fly_org, github"},
		{"a key in an app", "        fly_app: shop\n", "        fly_app: shop\n        secret_key: abc\n",
			"19: namespaces.personal.apps[shop].secret_key: " + extraKeys + "access, backup_bucket, domain, fly_app, github_repo, name, status"},
		{"a key in cloudflare", "      zones: []\n", "      zones: []\n      api_token: abc\n",
			"41: namespaces.batterysense.cloudflare.api_token: " + extraKeys + "access_team_domain, account_id, zones"},
		{"another namespace", "  batterysense:\n", "  other: {}\n  batterysense:\n",
			"32: namespaces.other: " + extraKeys + "batterysense, personal"},
		{"a token as a name", "fly_org: some-org", "fly_org: FlyV1 fm2_abc",
			"6: namespaces.personal.fly_org: is not valid; want 1 to 63 lowercase letters, digits and dashes, with no dash at the start or end"},
		{"owner ID is text", "id: 1001", "id: someone",
			"5: namespaces.personal.github.id: must be a whole number, not text; want a GitHub numeric ID"},
		{"owner ID in quotes", "id: 1001", `id: "1001"`,
			"5: namespaces.personal.github.id: must be a whole number, not text; want a GitHub numeric ID"},
		{"repo ID is zero", "id: 2001", "id: 0",
			"17: namespaces.personal.apps[shop].github_repo.id: is not valid; want a GitHub numeric ID"},
		{"owner is not a login", "owner: someone", "owner: some_one",
			"4: namespaces.personal.github.owner: is not valid; want a GitHub user or organisation login"},
		{"repo without owner", "name: someone/shop", "name: shop",
			"16: namespaces.personal.apps[shop].github_repo.name: is not valid; want a GitHub repo as owner/name"},
		{"account ID too short", `"0123456789abcdef0123456789abcdef"`, `"0123456789abcdef"`,
			"8: namespaces.personal.cloudflare.account_id: is not valid; want a Cloudflare ID: 32 characters 0-9 and a-f, in quotes"},
		{"team domain", "someone.cloudflareaccess.com", "someone.example.com",
			"9: namespaces.personal.cloudflare.access_team_domain: is not valid; want a Cloudflare Access team domain, <team>.cloudflareaccess.com"},
		{"zone name", "name: example.com", "name: example",
			"11: namespaces.personal.cloudflare.zones[0].name: is not valid; want a full lowercase hostname such as example.co.uk"},
		{"bucket", "shop-backup", "Shop_Backup",
			"19: namespaces.personal.apps[shop].backup_bucket: is not valid; want a bucket name: 3 to 63 lowercase letters, digits, dots and dashes; or \"\" for an app without a database"},
		{"wildcard domain", "domain: shop.example.com", `domain: "*.example.com"`,
			"20: namespaces.personal.apps[shop].domain: is not valid; want a full lowercase hostname such as complaints.batterysense.co.uk, or \"\" for an app without its own domain"},
		{"sso without domain", "domain: shop.example.com", `domain: ""`,
			"20: namespaces.personal.apps[shop].domain: access sso needs a domain in Cloudflare, so domain cannot be empty"},
		{"unknown status", "status: active", "status: paused",
			"22: namespaces.personal.apps[shop].status: is not allowed; use active or retiring"},
		{"unknown access", "access: public", "access: private",
			"30: namespaces.personal.apps[old-site].access: is not allowed; use public or sso or TODO"},
		{"tailnet", "access: public", "access: tailnet",
			"30: namespaces.personal.apps[old-site].access: \"tailnet\" is not supported yet; use public or sso or TODO"},
		{"empty instead of TODO", "fly_org: some-org", "fly_org:",
			"6: namespaces.personal.fly_org: must be text, not empty; want 1 to 63 lowercase letters, digits and dashes, with no dash at the start or end"},
		{"missing field", "        fly_app: shop\n", "",
			"14: namespaces.personal.apps[shop].fly_app: is missing"},
		{"field written twice", "fly_org: some-org", "fly_org: some-org\n    fly_org: x",
			"7: namespaces.personal.fly_org: the key is written twice (first on line 6)"},
		{"app listed twice", "name: old-site", "name: shop",
			"23: namespaces.personal.apps[shop].name: the same app name is already used by namespaces.personal.apps[shop].name (line 14)"},
		{"Fly app listed twice", "fly_app: old-site-1", "fly_app: shop",
			"27: namespaces.personal.apps[old-site].fly_app: the same Fly app is already used by namespaces.personal.apps[shop].fly_app (line 18)"},
		{"repo ID listed twice", "id: 2002", "id: 2001",
			"26: namespaces.personal.apps[old-site].github_repo.id: the same GitHub repo ID is already used by namespaces.personal.apps[shop].github_repo.id (line 17)"},
		{"shared bucket", `backup_bucket: ""`, "backup_bucket: shop-backup",
			"28: namespaces.personal.apps[old-site].backup_bucket: the same backup bucket is already used by namespaces.personal.apps[shop].backup_bucket (line 19)"},
		{"shared Fly org", "fly_org: company-org", "fly_org: some-org",
			"36: namespaces.batterysense.fly_org: the same Fly org is already used by namespaces.personal.fly_org (line 6)"},
		{"repo of another owner", "name: someone/shop", "name: Some-Company/shop",
			"16: namespaces.personal.apps[shop].github_repo.name: the repo's owner is not the GitHub owner of namespace personal"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if strings.Count(string(full), tt.old) == 0 {
				t.Fatalf("%q is not in full.yaml", tt.old)
			}
			r := &Report{}
			registry("r.yaml", []byte(strings.Replace(string(full), tt.old, tt.new, 1)), r)
			if got, want := strings.Join(r.Errors, "\n"), "r.yaml:"+tt.want; got != want {
				t.Errorf("errors:\n%s\nwant:\n%s", got, want)
			}
		})
	}
}

// A key pasted into the registry by mistake must not be copied into a log.
func TestRegistryDoesNotRepeatValues(t *testing.T) {
	full, err := os.ReadFile("../../testdata/registry/full.yaml")
	if err != nil {
		t.Fatal(err)
	}
	const secret = "Not_A_Real_Key"
	for _, old := range []string{"someone/shop", "some-org", "shop-backup", "active", "2001", "example.com\n"} {
		r := &Report{}
		registry("r.yaml", []byte(strings.Replace(string(full), old, secret+"\n", 1)), r)
		if len(r.Errors) == 0 {
			t.Errorf("%q replaced: accepted", old)
		}
		if strings.Contains(strings.Join(r.Errors, "\n"), secret) {
			t.Errorf("%q replaced: the message repeats the value: %v", old, r.Errors)
		}
	}
}
