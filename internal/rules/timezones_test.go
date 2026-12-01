package rules

import (
	"sort"
	"testing"
	"time"
	_ "time/tzdata"
)

func TestTimezoneCatalog(t *testing.T) {
	groups := TimezoneGroups("")
	if len(groups) < 10 {
		t.Fatalf("expected multiple areas, got %d", len(groups))
	}

	seen := map[string]bool{}
	total := 0
	for i, group := range groups {
		if group.Area == "" {
			t.Error("empty area")
		}
		if len(group.Zones) == 0 {
			t.Errorf("area %q has no zones", group.Area)
		}
		if !sort.StringsAreSorted(group.Zones) {
			t.Errorf("zones in %q are not sorted", group.Area)
		}
		if i == len(groups)-1 && group.Area != utcArea {
			t.Errorf("last area = %q, want %q", group.Area, utcArea)
		}
		for _, zone := range group.Zones {
			if seen[zone] {
				t.Errorf("duplicate zone %q", zone)
			}
			seen[zone] = true
			if _, err := time.LoadLocation(zone); err != nil {
				t.Errorf("zone %q does not load: %v", zone, err)
			}
		}
		total += len(group.Zones)
	}
	if total < 400 {
		t.Errorf("catalog has %d zones, want at least 400", total)
	}

	want := []string{
		"Europe/Lisbon", "Asia/Kolkata", "America/Sao_Paulo",
		"Africa/Lagos", "Pacific/Auckland", "UTC", "Etc/UTC",
	}
	for _, zone := range want {
		if !seen[zone] {
			t.Errorf("catalog is missing %q", zone)
		}
	}
}

func TestTimezoneGroupsKeepsCurrent(t *testing.T) {
	cases := []string{
		"Europe/Lisbon", "Asia/Kolkata", "America/Sao_Paulo",
		"Africa/Lagos", "Pacific/Auckland", "UTC", "Etc/UTC",
		"US/Pacific", "Etc/GMT+5",
	}
	for _, current := range cases {
		found := false
		for _, group := range TimezoneGroups(current) {
			for _, zone := range group.Zones {
				if zone == current {
					found = true
				}
			}
		}
		if !found {
			t.Errorf("current zone %q is missing from the groups", current)
		}
	}
}

func TestTimezoneGroupsDoesNotDuplicateKnownCurrent(t *testing.T) {
	base := TimezoneGroups("")
	withCurrent := TimezoneGroups("Europe/Lisbon")
	if len(withCurrent) != len(base) {
		t.Fatalf("groups changed for a catalog zone: %d != %d", len(withCurrent), len(base))
	}
}
