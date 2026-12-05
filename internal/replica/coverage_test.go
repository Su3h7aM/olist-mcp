package replica

import "testing"

func TestEverySyncedResourceHasItsOwnLabel(t *testing.T) {
	seen := map[string]bool{}
	for _, resource := range SyncedResources() {
		if resource.Label == "" || resource.Label == resource.Name || seen[resource.Label] {
			t.Errorf("resource %q has the label %q", resource.Name, resource.Label)
		}
		seen[resource.Label] = true
	}
}
