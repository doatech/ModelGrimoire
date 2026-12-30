package safepath

import "testing"

// Drives and shares compare like any other folder, case and all.
func TestInsideOnWindows(t *testing.T) {
	cases := []struct {
		root, p string
		want    bool
	}{
		{`C:\Models`, `c:\models\loras`, true},
		{`C:\`, `C:\Models`, true},
		{`D:\Models`, `C:\Models`, false},
		{`\\nas\share`, `\\NAS\Share\loras`, true},
		{`\\nas\share`, `\\nas\shared`, false},
	}
	for _, c := range cases {
		if got := Inside(c.root, c.p); got != c.want {
			t.Errorf("Inside(%q, %q) = %v, want %v", c.root, c.p, got, c.want)
		}
	}
}
