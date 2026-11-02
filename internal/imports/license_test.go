package imports

import "testing"

func TestNormalizeLicense(t *testing.T) {
	tests := []struct {
		raw       string
		id        string
		importOK  bool
		publishOK bool
	}{
		{"Creative Commons — Attribution", "CC-BY-4.0", true, true},
		{"CC BY-SA 4.0", "CC-BY-SA-4.0", true, true},
		{"CC BY-NC-ND", "CC-BY-NC-ND-4.0", true, true},
		{"CC0 1.0", "CC0-1.0", true, true},
		{"Public Domain", "CC0-1.0", true, true},
		{"Standard Digital File License", "SDFL", false, false},
		{"Personal Use Only", "personal-use", true, false},
		{"All Rights Reserved", "all-rights-reserved", false, false},
		{"Unknown", "unknown", false, false},
		{"", "unknown", false, false},
	}
	for _, tc := range tests {
		got := NormalizeLicense(tc.raw)
		if got.ID != tc.id || got.ImportAllowed != tc.importOK || got.PublishAllowed != tc.publishOK {
			t.Errorf("%q: got id=%q import=%v publish=%v, want id=%q import=%v publish=%v",
				tc.raw, got.ID, got.ImportAllowed, got.PublishAllowed, tc.id, tc.importOK, tc.publishOK)
		}
	}
}
