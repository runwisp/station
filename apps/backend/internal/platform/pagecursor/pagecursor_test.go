package pagecursor

import (
	"errors"
	"testing"
)

func TestRoundTripAndSortMismatch(t *testing.T) {
	c := Encode("name.asc", "nightly", int64(42), "01J")
	var name, id string
	var n int64
	if err := Decode(c, "name.asc", &name, &n, &id); err != nil {
		t.Fatal(err)
	}
	if name != "nightly" || n != 42 || id != "01J" {
		t.Fatalf("got %q %d %q", name, n, id)
	}
	for _, bad := range []struct{ raw, sort string }{
		{c, "name.desc"},
		{"not base64!", "name.asc"},
		{Encode("name.asc", "only one"), "name.asc"},
		{Encode("name.asc", 1, 2, 3), "name.asc"},
	} {
		if err := Decode(bad.raw, bad.sort, &name, &n, &id); !errors.Is(err, ErrInvalid) {
			t.Errorf("Decode(%q, %q) = %v, want ErrInvalid", bad.raw, bad.sort, err)
		}
	}
}

func TestDecodeEmptyIsFirstPage(t *testing.T) {
	name := "kept"
	if err := Decode("", "name.asc", &name); err != nil || name != "kept" {
		t.Fatalf("Decode(\"\") = %v, name %q; want nil, unchanged", err, name)
	}
}

func TestSetTotalCaps(t *testing.T) {
	var p Page
	p.SetTotal(new(CountCap + 1))
	if *p.Total != CountCap || !p.TotalCapped {
		t.Fatalf("got %d capped=%v", *p.Total, p.TotalCapped)
	}
}
