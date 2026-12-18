package version

import "testing"

func TestNativeOrdering(t *testing.T) {
	for _, c := range []struct {
		eco, a, b string
		n         int
	}{
		{"rpm", "1.0^git", "1.0.1", -1},
		{"rpm", "1.0", "1.0^git", -1},
		{"dnf", "1.0_2", "1.0.2", 0},
		{"apt", "1.0A", "1.0a", -1},
		{"arch", "1.0rc1", "1.0", -1},
		{"pacman", "1.0", "1.0-2", 0},
		{"arch", "1.0a", "1.0.a", -1},
		{"arch", "1.0.a", "1.0", 1},
		{"arch", "1.0..1", "1.0.1", 1},
		{"arch", "1.0_beta", "1.0", 1},
		{"arch", "1.0beta", "1.0", -1},
		{"arch", "1.0-1.1", "1.0-1", 1},
	} {
		if Compare(c.eco, c.a, c.b) != c.n || Compare(c.eco, c.b, c.a) != -c.n {
			t.Error(c)
		}
	}
}
func FuzzNativeCompare(f *testing.F) {
	f.Add("1.0~rc1", "1.1")
	f.Fuzz(func(t *testing.T, a, b string) {
		for _, e := range []string{"apt", "rpm", "arch"} {
			if Compare(e, a, b) != -Compare(e, b, a) {
				t.Fatal(e, a, b)
			}
		}
	})
}
