package secrets

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/brizzbuzz/opnix/internal/config"
)

func TestInspectOutputs(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "existing"), nil, 0000); err != nil {
		t.Fatal(err)
	}
	for link, target := range map[string]string{"ordinary": "existing", "dangling": "missing", "template": "existing"} {
		if err := os.Symlink(target, filepath.Join(dir, link)); err != nil {
			t.Fatal(err)
		}
	}
	cfg := &config.Config{
		PathTemplate: "{file}",
		Secrets: []config.Secret{
			{Variables: map[string]string{"file": "ordinary"}},
			{Path: "dangling"},
			{Path: "subdir/missing", Kind: config.SecretKindFile},
		},
		Templates: []config.Template{{Path: "template"}, {Path: filepath.Join(dir, "existing")}},
	}
	want := OutputAvailability{Present: 2, Missing: 1, Unknown: 2}
	if got := InspectOutputs(cfg, dir); got != want {
		t.Fatalf("availability = %+v, want %+v", got, want)
	}
	if _, err := os.Stat(filepath.Join(dir, "subdir")); !os.IsNotExist(err) {
		t.Fatal("inspection created an output directory")
	}
}
