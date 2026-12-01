package rules

import (
	_ "embed"
	"sort"
	"strings"
)

//go:embed zone.tab
var zoneTab string

const utcArea = "Etc/UTC"

// TimezoneGroup is one area of the IANA zone catalog.
type TimezoneGroup struct {
	Area  string
	Zones []string
}

var catalogTimezones = parseZoneTab(zoneTab)

// TimezoneGroups returns the IANA zones grouped by area. The current zone is
// always present, even when it is a legacy alias that is not in zone.tab.
func TimezoneGroups(current string) []TimezoneGroup {
	groups := cloneTimezoneGroups(catalogTimezones)
	current = strings.TrimSpace(current)
	if current == "" {
		return groups
	}

	for _, group := range groups {
		for _, zone := range group.Zones {
			if zone == current {
				return groups
			}
		}
	}

	area := "Other"
	if i := strings.IndexByte(current, '/'); i > 0 {
		area = current[:i]
	}
	if area == "Etc" {
		area = utcArea
	}
	for i := range groups {
		if groups[i].Area == area {
			groups[i].Zones = appendUnique(groups[i].Zones, current)
			sort.Strings(groups[i].Zones)
			return groups
		}
	}
	return append(groups, TimezoneGroup{Area: area, Zones: []string{current}})
}

func parseZoneTab(data string) []TimezoneGroup {
	byArea := map[string][]string{}
	for _, line := range strings.Split(data, "\n") {
		line = strings.TrimRight(line, "\r")
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Split(line, "\t")
		if len(fields) < 3 {
			continue
		}
		name := strings.TrimSpace(fields[2])
		if name == "" {
			continue
		}
		area := name
		if i := strings.IndexByte(name, '/'); i > 0 {
			area = name[:i]
		}
		byArea[area] = appendUnique(byArea[area], name)
	}
	byArea[utcArea] = appendUnique(byArea[utcArea], "UTC")
	byArea[utcArea] = appendUnique(byArea[utcArea], "Etc/UTC")

	areas := make([]string, 0, len(byArea))
	for area := range byArea {
		if area != utcArea {
			areas = append(areas, area)
		}
	}
	sort.Strings(areas)
	areas = append(areas, utcArea)

	groups := make([]TimezoneGroup, 0, len(areas))
	for _, area := range areas {
		zones := byArea[area]
		sort.Strings(zones)
		groups = append(groups, TimezoneGroup{Area: area, Zones: zones})
	}
	return groups
}

func cloneTimezoneGroups(groups []TimezoneGroup) []TimezoneGroup {
	out := make([]TimezoneGroup, len(groups))
	for i, group := range groups {
		out[i] = TimezoneGroup{Area: group.Area, Zones: append([]string(nil), group.Zones...)}
	}
	return out
}

func appendUnique(list []string, value string) []string {
	for _, existing := range list {
		if existing == value {
			return list
		}
	}
	return append(list, value)
}
