package imports

import (
	"strings"
	"unicode"
)

// License is a normalized model license.
type License struct {
	Raw            string `json:"raw"`
	ID             string `json:"id"`
	Name           string `json:"name"`
	URL            string `json:"url"`
	ImportAllowed  bool   `json:"importAllowed"`
	PublishAllowed bool   `json:"publishAllowed"`
	Note           string `json:"note"`
}

// NormalizeLicense maps provider license strings to a small canonical set.
// The instance is personal and non-commercial, so non-commercial Creative
// Commons licenses are accepted; licenses that forbid copying or are unknown
// are not.
func NormalizeLicense(raw string) License {
	original := strings.TrimSpace(raw)
	key := licenseKey(original)
	l := License{Raw: original, Name: original}
	if key == "" {
		l.ID = "unknown"
		l.Name = "Unknown license"
		l.Note = "This model has no recognizable license. Import is blocked until the license can be verified."
		return l
	}
	switch {
	case strings.Contains(key, "cc0"), strings.Contains(key, "publicdomain"), strings.Contains(key, "public domain"), key == "pdm":
		return License{Raw: original, ID: "CC0-1.0", Name: "CC0 1.0", URL: "https://creativecommons.org/publicdomain/zero/1.0/", ImportAllowed: true, PublishAllowed: true}
	case strings.Contains(key, "standarddigitalfile"):
		l.ID = "SDFL"
		l.Name = "Standard Digital File License"
		l.Note = "This license does not allow redistributing the digital file, so it cannot be imported."
		return l
	case strings.Contains(key, "personaluse"), strings.Contains(key, "noredistribution"), strings.Contains(key, "nosharing"):
		l.ID = "personal-use"
		l.Name = "Personal use only"
		l.ImportAllowed = true
		l.PublishAllowed = false
		l.Note = "This license allows personal copies only. The import will stay private and cannot be published."
		return l
	case strings.Contains(key, "allrightsreserved"), strings.Contains(key, "copyright"), strings.Contains(key, "commercialuse"), strings.Contains(key, "commercial"):
		l.ID = "all-rights-reserved"
		l.Name = "All rights reserved"
		l.Note = "This license does not permit copying the model into another library."
		return l
	case strings.Contains(key, "custom"), strings.Contains(key, "other"), strings.Contains(key, "nolicense"), strings.Contains(key, "unknown"):
		l.ID = "unknown"
		l.Name = "Custom or unknown license"
		l.Note = "The license could not be recognized. Import is blocked."
		return l
	}
	if id, name, url, ok := creativeCommonsLicense(key); ok {
		return License{Raw: original, ID: id, Name: name, URL: url, ImportAllowed: true, PublishAllowed: true}
	}
	switch {
	case strings.Contains(key, "gpl"):
		return License{Raw: original, ID: "GPL", Name: "GNU GPL", URL: "https://www.gnu.org/licenses/", ImportAllowed: true, PublishAllowed: true}
	case strings.Contains(key, "bsd"):
		return License{Raw: original, ID: "BSD", Name: "BSD", ImportAllowed: true, PublishAllowed: true}
	case strings.Contains(key, "apache"):
		return License{Raw: original, ID: "Apache-2.0", Name: "Apache 2.0", URL: "https://www.apache.org/licenses/LICENSE-2.0", ImportAllowed: true, PublishAllowed: true}
	case strings.Contains(key, "mit"):
		return License{Raw: original, ID: "MIT", Name: "MIT", ImportAllowed: true, PublishAllowed: true}
	}
	l.ID = "unknown"
	l.Note = "The license could not be recognized. Import is blocked."
	return l
}

func creativeCommonsLicense(key string) (id, name, url string, ok bool) {
	if !strings.Contains(key, "cc") && !strings.Contains(key, "creativecommons") && !strings.Contains(key, "creative commons") {
		return "", "", "", false
	}
	code := key
	code = strings.TrimPrefix(code, "creativecommons")
	code = strings.TrimPrefix(code, "cc")
	nc := strings.Contains(code, "nc") || strings.Contains(code, "noncommercial")
	nd := strings.Contains(code, "nd") || strings.Contains(code, "noderiv")
	sa := strings.Contains(code, "sa") || strings.Contains(code, "sharealike")
	switch {
	case nc && nd:
		return "CC-BY-NC-ND-4.0", "CC BY-NC-ND 4.0", "https://creativecommons.org/licenses/by-nc-nd/4.0/", true
	case nc && sa:
		return "CC-BY-NC-SA-4.0", "CC BY-NC-SA 4.0", "https://creativecommons.org/licenses/by-nc-sa/4.0/", true
	case nc:
		return "CC-BY-NC-4.0", "CC BY-NC 4.0", "https://creativecommons.org/licenses/by-nc/4.0/", true
	case sa && nd:
		// Not a real CC combination; treat it as the stricter NoDerivatives.
		return "CC-BY-ND-4.0", "CC BY-ND 4.0", "https://creativecommons.org/licenses/by-nd/4.0/", true
	case sa:
		return "CC-BY-SA-4.0", "CC BY-SA 4.0", "https://creativecommons.org/licenses/by-sa/4.0/", true
	case nd:
		return "CC-BY-ND-4.0", "CC BY-ND 4.0", "https://creativecommons.org/licenses/by-nd/4.0/", true
	default:
		return "CC-BY-4.0", "CC BY 4.0", "https://creativecommons.org/licenses/by/4.0/", true
	}
}

func licenseKey(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}
