package geo

import "strings"

var brandRules = []struct {
	brand string
	subs  []string
}{
	{"Jio", []string{"jio"}},
	{"Airtel", []string{"airtel", "bharti"}},
	{"BSNL", []string{"national internet backbone", "bsnl"}},
	{"MTNL", []string{"mahanagar telephone", "mtnl"}},
	{"Vi", []string{"vodafone", "idea cellular"}},
	{"ACT", []string{"atria convergence"}},
	{"Hathway", []string{"hathway"}},
	{"Excitel", []string{"excitel"}},
	{"Tata", []string{"tata"}},
	{"YOU Broadband", []string{"you broadband"}},
	{"Alliance", []string{"alliance broadband"}},
	{"RailTel", []string{"railtel"}},
}

// ISPBrand maps an AS organization name to a consumer-facing ISP brand. Names
// that match no rule are returned unchanged; an empty name is "Unknown ISP".
func ISPBrand(org string) string {
	lower := strings.ToLower(org)
	for _, r := range brandRules {
		for _, s := range r.subs {
			if strings.Contains(lower, s) {
				return r.brand
			}
		}
	}
	if strings.TrimSpace(org) == "" {
		return "Unknown ISP"
	}
	return org
}
