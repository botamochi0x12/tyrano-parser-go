package loader

import "testing"

func TestBindMacroValue(t *testing.T) {
	args := map[string]string{"storage": "route_a.ks", "target": "*good_end"}
	cases := []struct {
		name     string
		value    string
		args     map[string]string
		want     string
		resolved bool
	}{
		{"percent placeholder bound", "%storage", args, "route_a.ks", true},
		{"mp reference bound", "&mp.target", args, "*good_end", true},
		// The engine's convertEntity gives an argument the call site omits
		// its default, and an empty string when it has none.
		{"percent placeholder unbound", "%missing", args, "", true},
		{"mp reference unbound", "&mp.missing", args, "&mp.missing", false},
		{"percent default used when unbound", "%missing|fallback.ks", args, "fallback.ks", true},
		{"percent default ignored when bound", "%storage|fallback.ks", args, "route_a.ks", true},
		// convertEntity splits on "|" and reads only the first two fields,
		// trimming both.
		{"only the first default is read", "%missing|a.ks|b.ks", args, "a.ks", true},
		{"name and default are trimmed", "% storage | fallback.ks ", args, "route_a.ks", true},
		{"default is trimmed", "%missing | fallback.ks ", args, "fallback.ks", true},
		{"runtime expression stays dynamic", "&f.next_storage", args, "&f.next_storage", false},
		{"literal passes through", "title.ks", args, "title.ks", true},
		{"empty passes through", "", args, "", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, resolved := bindMacroValue(tc.value, tc.args)
			if got != tc.want || resolved != tc.resolved {
				t.Errorf("bindMacroValue(%q) = (%q, %v), want (%q, %v)",
					tc.value, got, resolved, tc.want, tc.resolved)
			}
		})
	}
}

func TestBindMacroText(t *testing.T) {
	args := map[string]string{"name": "アリス", "text": "森へ行く"}
	cases := []struct {
		name     string
		value    string
		want     string
		resolved bool
	}{
		{"whole value bound", "%text", "森へ行く", true},
		{"placeholder embedded in a sentence", "%nameに会う", "アリスに会う", true},
		{"unbound placeholder kept verbatim", "%unknownに会う", "%unknownに会う", false},
		{"plain text passes through", "森へ行く", "森へ行く", true},
		{"bare percent is not a placeholder", "100% 達成", "100% 達成", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, resolved := bindMacroText(tc.value, args)
			if got != tc.want || resolved != tc.resolved {
				t.Errorf("bindMacroText(%q) = (%q, %v), want (%q, %v)",
					tc.value, got, resolved, tc.want, tc.resolved)
			}
		})
	}
}

// The engine's macro argument table is an empty object outside a macro, never
// absent, so a placeholder there is replaced like any other.
func TestBindMacroValue_OutsideAMacroAnOmittedArgumentIsEmptyToo(t *testing.T) {
	for value, want := range map[string]string{"%text": "", "%storage|title.ks": "title.ks"} {
		got, resolved := bindMacroValue(value, nil)
		if got != want || !resolved {
			t.Errorf("bindMacroValue(%q, nil) = (%q, %v), want (%q, true)", value, got, resolved, want)
		}
	}
}
