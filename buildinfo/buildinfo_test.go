package buildinfo

import "testing"

func TestString(t *testing.T) {
	oldV, oldC := Version, Commit
	t.Cleanup(func() { Version, Commit = oldV, oldC })

	Version, Commit = "v1.2.0", "3f9c2ab9d1e0"
	if got := String(); got != "1.2.0 (3f9c2ab)" {
		t.Fatalf("String() = %q", got)
	}
	Version, Commit = "dev", ""
	if got := String(); got != "dev" {
		t.Fatalf("String() = %q", got)
	}
}
