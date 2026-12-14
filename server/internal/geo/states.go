package geo

import "strings"

// States lists the 36 canonical Indian state and union territory names.
var States = []string{
	"Andhra Pradesh", "Arunachal Pradesh", "Assam", "Bihar", "Chhattisgarh", "Goa", "Gujarat",
	"Haryana", "Himachal Pradesh", "Jharkhand", "Karnataka", "Kerala", "Madhya Pradesh",
	"Maharashtra", "Manipur", "Meghalaya", "Mizoram", "Nagaland", "Odisha", "Punjab",
	"Rajasthan", "Sikkim", "Tamil Nadu", "Telangana", "Tripura", "Uttar Pradesh", "Uttarakhand",
	"West Bengal", "Andaman and Nicobar Islands", "Chandigarh",
	"Dadra and Nagar Haveli and Daman and Diu", "Delhi", "Jammu and Kashmir", "Ladakh",
	"Lakshadweep", "Puducherry",
}

var stateLookup = buildStateLookup()

func normState(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	s = strings.ReplaceAll(s, "&", " and ")
	return strings.Join(strings.Fields(s), " ")
}

func buildStateLookup() map[string]string {
	m := make(map[string]string, len(States)+8)
	for _, s := range States {
		m[normState(s)] = s
	}
	aliases := map[string]string{
		"National Capital Territory of Delhi": "Delhi",
		"NCT of Delhi":                        "Delhi",
		"Orissa":                              "Odisha",
		"Pondicherry":                         "Puducherry",
		"Uttaranchal":                         "Uttarakhand",
		"Dadra and Nagar Haveli":              "Dadra and Nagar Haveli and Daman and Diu",
		"Daman and Diu":                       "Dadra and Nagar Haveli and Daman and Diu",
	}
	for k, v := range aliases {
		m[normState(k)] = v
	}
	return m
}

// CanonicalState maps a state name (any case, "&" or "and", known aliases) to
// its canonical name, or "" when it is not recognised.
func CanonicalState(name string) string {
	return stateLookup[normState(name)]
}
