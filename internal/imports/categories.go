package imports

import (
	"context"
	"strings"

	"myprintables/internal/store"
)

var categoryAliases = map[string]string{
	"3d printers":            "3d-printers",
	"3d printing":            "3d-printers",
	"art":                    "art-design",
	"art design":             "art-design",
	"art & design":           "art-design",
	"costumes":               "costumes-accessories",
	"costumes accessories":   "costumes-accessories",
	"costumes & accessories": "costumes-accessories",
	"fashion":                "fashion",
	"gadgets":                "gadgets",
	"healthcare":             "healthcare",
	"health care":            "healthcare",
	"hobby":                  "hobby-makers",
	"hobby makers":           "hobby-makers",
	"hobby & makers":         "hobby-makers",
	"tools":                  "hobby-makers",
	"household":              "household",
	"home":                   "household",
	"learning":               "learning",
	"education":              "learning",
	"seasonal":               "seasonal-designs",
	"seasonal designs":       "seasonal-designs",
	"sports":                 "sports-outdoor",
	"sports outdoor":         "sports-outdoor",
	"sports & outdoor":       "sports-outdoor",
	"tabletop":               "tabletop-miniatures",
	"tabletop miniatures":    "tabletop-miniatures",
	"miniatures":             "tabletop-miniatures",
	"toys":                   "toys-games",
	"toys games":             "toys-games",
	"toys & games":           "toys-games",
	"games":                  "toys-games",
	"world":                  "world-scans",
	"world scans":            "world-scans",
	"world & scans":          "world-scans",
	"scans":                  "world-scans",
}

// MapCategory finds an internal category by display name or slug. It returns
// an empty ID when there is no confident match; the editor can fix it later.
func MapCategory(ctx context.Context, st *store.Store, name string) (string, string) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", ""
	}
	cats, err := st.Categories(ctx)
	if err != nil {
		return "", ""
	}
	key := strings.ToLower(strings.Join(strings.Fields(name), " "))
	slug := categoryAliases[key]
	if slug == "" {
		slug = strings.ToLower(strings.ReplaceAll(key, " ", "-"))
	}
	for _, c := range cats {
		if c.Slug == slug || strings.EqualFold(c.Name, name) {
			return c.ID, c.Name
		}
	}
	for _, c := range cats {
		if strings.Contains(strings.ToLower(c.Name), key) || strings.Contains(key, strings.ToLower(c.Name)) {
			return c.ID, c.Name
		}
	}
	return "", ""
}
