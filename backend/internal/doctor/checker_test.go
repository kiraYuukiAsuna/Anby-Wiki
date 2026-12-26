package doctor

import (
	"testing"

	"github.com/anby/wiki/backend/internal/projection"
)

func TestChecksCoverRegisteredPageProjections(t *testing.T) {
	registry, _ := projection.NewPageRegistry(nil, nil, nil)
	checked := make(map[string]bool)
	for _, check := range projectionChecks {
		if _, ok := registry.Builder(check.name); !ok || checked[check.name] {
			t.Errorf("unregistered or duplicate projection check %q", check.name)
		}
		checked[check.name] = true
	}
	for _, builder := range registry.Builders() {
		if !checked[builder.Type()] {
			t.Errorf("missing projection check for %q", builder.Type())
		}
	}
}
