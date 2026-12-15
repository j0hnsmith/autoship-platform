package validate

import "testing"

func TestDefaultRegionMatchesSchema(t *testing.T) {
	if got := lookup(autoshipSchema.raw, []string{"properties", "region", "default"}); got != defaultRegion {
		t.Errorf("the schema's default region is %v, the code's %q", got, defaultRegion)
	}
}

func TestAppNameMatchesSchemas(t *testing.T) {
	for _, got := range []any{
		lookup(autoshipSchema.raw, []string{"properties", "name", "pattern"}),
		lookup(namespacesSchema.raw, []string{"$defs", "slug", "pattern"}),
	} {
		if got != appName.String() {
			t.Errorf("a schema's pattern for app names is %v, the code's %s", got, appName)
		}
	}
}

func TestParseMB(t *testing.T) {
	for v, want := range map[any]int64{
		int64(256): 256, "256": 256, "256mb": 256, "256MB": 256, "256 MiB": 256, "256m": 256,
		"1gb": 1024, "2G": 2048, "1 gib": 1024,
	} {
		if got, ok := parseMB(v); !ok || got != want {
			t.Errorf("parseMB(%#v) = %d, %v; want %d", v, got, ok, want)
		}
	}
	for _, v := range []any{"", "mb", "0.5gb", "-256", "256kb", "256b", "256ib", "256  mb", 256.0, true, nil} {
		if got, ok := parseMB(v); ok {
			t.Errorf("parseMB(%#v) = %d; want it refused", v, got)
		}
	}
}
