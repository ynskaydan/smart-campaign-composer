package segment

import "testing"

// All is the only fragment that is not made from a rule. It holds no value.
func TestAll(t *testing.T) {
	f := All()
	if f.SQL != "TRUE" || len(f.Args) != 0 {
		t.Fatalf("All() = %+v", f)
	}
}
