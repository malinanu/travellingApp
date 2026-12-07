package rkeys

import "testing"

func TestKAlwaysPrefixed(t *testing.T) {
	cases := []struct {
		parts []string
		want  string
	}{
		{[]string{"places", "all"}, "spotto:places:all"},
		{[]string{"categories", "all"}, "spotto:categories:all"},
		{[]string{"rl", "global", "1.2.3.4"}, "spotto:rl:global:1.2.3.4"},
		{[]string{"rl", "", "user1"}, "spotto:rl:user1"},
	}
	for _, tc := range cases {
		got := K(tc.parts...)
		if got != tc.want {
			t.Fatalf("K(%v) = %q, want %q", tc.parts, got, tc.want)
		}
		if !HasPrefix(got) {
			t.Fatalf("K(%v) = %q missing %q prefix", tc.parts, got, Prefix)
		}
	}
}
