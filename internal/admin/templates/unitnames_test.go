package templates

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/sdrahn/custos/internal/admin/admintest"
)

// A promoted category acts without an approval: a template's permission
// to change a unit's state in a category names the units it is for, or a
// promotion would let the agent start poweroff.target or restart another
// agent's unit. The shipped ones are for services only, and for no
// instance of a template (security review 1.0, E1).
func TestCategorisedUnitChangesNameTheirUnits(t *testing.T) {
	files, err := filepath.Glob(admintest.Repo("templates", "*", "permissions.yaml"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no shipped permissions: %v", err)
	}
	found := 0
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		var perms []map[string]any
		if err := yaml.Unmarshal(b, &perms); err != nil {
			t.Fatalf("%s: %v", f, err)
		}
		for _, p := range perms {
			if p["server"] != "systemd" || p["tool"] != "change_unit_state" || p["category"] == nil {
				continue
			}
			found++
			args, _ := p["args"].(map[string]any)
			name, _ := args["name"].(string)
			if !strings.HasPrefix(name, "^") || !strings.HasSuffix(name, "$") {
				t.Errorf("%s: change_unit_state in category %v: args.name %q is not an anchored pattern", f, p["category"], name)
				continue
			}
			re, err := regexp.Compile(name)
			if err != nil {
				t.Errorf("%s: args.name: %v", f, err)
				continue
			}
			for _, unit := range []string{"nginx.service", "php-fpm.service", "systemd-resolved.service"} {
				if !re.MatchString(unit) {
					t.Errorf("%s: args.name %q does not match %s", f, name, unit)
				}
			}
			for _, unit := range []string{
				"poweroff.target", "rescue.target", "nginx.socket", "fstrim.timer",
				"agent@other.service", "agent-schedule@other_x.service", "agent-openshell@other.service",
				"getty@tty1.service", "nginx.service\nrescue.target", "rescue.target\nnginx.service", "", ".service",
			} {
				if re.MatchString(unit) {
					t.Errorf("%s: args.name %q matches %q", f, name, unit)
				}
			}
		}
	}
	if found < 3 {
		t.Errorf("%d categorised change_unit_state permissions in the shipped templates, want service-doctor's, chain-fixer's and patch-pilot's", found)
	}
}
