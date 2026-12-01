package version

import "testing"

func TestParse(t *testing.T) {
	tests := []struct {
		in   string
		want Semver
		ok   bool
	}{
		{"1.2.3", Semver{1, 2, 3, ""}, true},
		{"v1.2.3", Semver{1, 2, 3, ""}, true},
		{"v0.10.0-rc.1", Semver{0, 10, 0, "rc.1"}, true},
		{"1.2.3+build.5", Semver{1, 2, 3, ""}, true},
		{"1.2.3-4-gabc1234", Semver{1, 2, 3, "4-gabc1234"}, true},
		{"dev", Semver{}, false},
		{"vm-test", Semver{}, false},
		{"ci", Semver{}, false},
		{"", Semver{}, false},
		{"1.2", Semver{}, false},
		{"01.2.3", Semver{}, false},
		{"1.2.3-", Semver{}, false},
		{"1.2.3-01", Semver{}, false},
		{"99999999999999999999.0.0", Semver{}, false},
	}
	for _, tt := range tests {
		got, ok := Parse(tt.in)
		if got != tt.want || ok != tt.ok {
			t.Errorf("Parse(%q) = %+v, %v; want %+v, %v", tt.in, got, ok, tt.want, tt.ok)
		}
	}
}

func TestParseRelease(t *testing.T) {
	for _, s := range []string{"1.2.3", "v1.2.3", "1.3.0-rc.1", "2.0.0-beta"} {
		if _, ok := ParseRelease(s); !ok {
			t.Errorf("ParseRelease(%q) = false, want a release", s)
		}
	}
	for _, s := range []string{"dev", "vm-test", "ci", "1.2.3-4-gabc1234", "v1.2.3-12-g0123abc-dirty", "1.2.3-dirty", "1.3.0-rc.1-2-gdeadbee"} {
		if v, ok := ParseRelease(s); ok {
			t.Errorf("ParseRelease(%q) = %v, want a development build", s, v)
		}
	}
}

func TestCompare(t *testing.T) {
	// In ascending order.
	ordered := []string{
		"0.9.9", "1.0.0-alpha", "1.0.0-alpha.1", "1.0.0-alpha.beta", "1.0.0-beta",
		"1.0.0-beta.2", "1.0.0-beta.11", "1.0.0-rc.1", "1.0.0", "1.0.1", "1.1.0", "1.10.0", "2.0.0",
	}
	for i, as := range ordered {
		a, _ := Parse(as)
		for j, bs := range ordered {
			b, _ := Parse(bs)
			want := 0
			if i < j {
				want = -1
			} else if i > j {
				want = 1
			}
			if got := Compare(a, b); got != want {
				t.Errorf("Compare(%s, %s) = %d, want %d", as, bs, got, want)
			}
		}
	}
	a, _ := Parse("v1.2.3")
	if a.String() != "1.2.3" {
		t.Errorf("String() = %q", a.String())
	}
	b, _ := Parse("1.2.3-rc.1+x")
	if b.String() != "1.2.3-rc.1" {
		t.Errorf("String() = %q", b.String())
	}
}
