package usage

import (
	"encoding/json"
	"os"
	"reflect"
	"slices"
	"testing"
	"time"
)

func TestDecode_ProtocolVectors(t *testing.T) {
	raw, err := os.ReadFile("../protocol/daemon/testdata/vectors/usage.json")
	if err != nil {
		t.Fatal(err)
	}
	var vectors struct {
		Valid []struct {
			Name    string
			StartAt int64
			Data    []byte
			Points  []struct {
				StartAt, EndAt, MemoryBytes int64
				CPUPercent                  float64
			}
		}
		Invalid []struct {
			Name string
			Data []byte
		}
	}
	if err := json.Unmarshal(raw, &vectors); err != nil {
		t.Fatal(err)
	}
	if len(vectors.Valid) == 0 || len(vectors.Invalid) == 0 {
		t.Fatal("no vectors")
	}
	for _, v := range vectors.Valid {
		got, err := Decode(Chunk{StartAt: v.StartAt, Data: v.Data})
		if err != nil || len(got) != len(v.Points) {
			t.Fatalf("%s: %d points, %v", v.Name, len(got), err)
		}
		for i, p := range v.Points {
			if diff := got[i].CPUPercent - p.CPUPercent; got[i].StartAt != p.StartAt || got[i].EndAt != p.EndAt ||
				got[i].MemoryBytes != p.MemoryBytes || diff > 1e-9 || diff < -1e-9 {
				t.Errorf("%s: point %d = %+v, want %+v", v.Name, i, got[i], p)
			}
		}
	}
	for _, v := range vectors.Invalid {
		if _, err := Decode(Chunk{Data: v.Data}); err == nil {
			t.Errorf("%s: decoded", v.Name)
		}
	}
}

func TestBlock(t *testing.T) {
	b := Block{Seconds: List{60, 60, 0}, CoreSeconds: List{240, 240}, MemoryTotal: List{123456, 0}}
	b.Use("id:a").Add(Use{CPU: List{1234, 0, 5}, Memory: List{0, 98765}, Peak: List{7, 9}, Runs: List{1234}}, nil)
	b.Use("id:a").Add(Use{CPU: List{0, 1}, Peak: List{8, 8}}, nil)
	const ulidKey = "id:01JC8Y7W5K3M9P2Q4R6S8T0V1X"
	b.Use(ulidKey).Add(Use{CPU: List{0, 0, 9996}}, nil)
	b.Use("name:idle").Add(Use{}, nil)
	data, err := b.Encode()
	if err != nil {
		t.Fatal(err)
	}
	got, err := DecodeBlock(data)
	if err != nil {
		t.Fatal(err)
	}
	want := Block{Seconds: List{60, 60, 0}, CoreSeconds: List{240, 240, 0}, MemoryTotal: List{123456, 0, 0}, Series: map[string]*Use{
		"id:a":  {CPU: List{1230, 1, 5}, Memory: List{0, 98800, 0}, Peak: List{8, 9, 0}, Runs: List{1234, 0, 0}},
		ulidKey: {CPU: List{0, 0, 10000}, Memory: List{0, 0, 0}, Peak: List{0, 0, 0}, Runs: List{0, 0, 0}},
	}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
	if b.Series["id:a"].CPU[0] != 1234 {
		t.Error("encoding rounded the block itself")
	}
	for _, broken := range [][]byte{nil, []byte("{}"), data[:len(data)/2]} {
		if _, err := DecodeBlock(broken); err == nil {
			t.Errorf("decoded %q", broken)
		}
	}
}

func TestRounded(t *testing.T) {
	in := List{0, 1, 999, 1000, 1234, 1235, 9994, 9996, 99950, 1e13, 123456789012345}
	want := List{0, 1, 999, 1000, 1230, 1240, 9990, 10000, 100000, 1e13, 123000000000000}
	if got := Rounded(in); !slices.Equal(got, want) {
		t.Errorf("rounded to %v, want %v", got, want)
	}
}

func TestBlock_Fold(t *testing.T) {
	b := Block{Series: map[string]*Use{
		Host: {}, Other: {CPU: List{1}}, "id:big": {CPU: List{9e6}}, "id:memory": {Memory: List{9 << 30}},
		"id:small": {CPU: List{10}, Peak: List{4}}, "id:tiny": {CPU: List{0, 5}, Peak: List{3}},
	}}
	b.Fold(4)
	if len(b.Series) != 4 || b.Series["id:big"] == nil || b.Series["id:memory"] == nil ||
		!reflect.DeepEqual(*b.Series[Other], Use{CPU: List{11, 5}, Peak: List{4}}) {
		t.Errorf("folded to %+v", b.Series)
	}
}

func TestGrid(t *testing.T) {
	// The hour's clock change makes this day 23 hours long.
	loc, err := time.LoadLocation("Europe/Bratislava")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 3, 29, 15, 0, 30, 0, loc)
	for _, tc := range []struct {
		r           Range
		coarse      bool
		n           int
		first, last time.Time
	}{
		{Hour, true, 60, time.Date(2026, 3, 29, 14, 1, 0, 0, loc), time.Date(2026, 3, 29, 15, 1, 0, 0, loc)},
		{Day, false, 96, time.Date(2026, 3, 28, 14, 15, 0, 0, loc), time.Date(2026, 3, 29, 15, 15, 0, 0, loc)},
		{Day, true, 24, time.Date(2026, 3, 28, 15, 0, 0, 0, loc), time.Date(2026, 3, 29, 16, 0, 0, 0, loc)},
		{Week, false, 28, time.Date(2026, 3, 22, 18, 0, 0, 0, loc), time.Date(2026, 3, 29, 18, 0, 0, 0, loc)},
		{Month, false, 30, time.Date(2026, 2, 28, 0, 0, 0, 0, loc), time.Date(2026, 3, 30, 0, 0, 0, 0, loc)},
		{Quarter, true, 90, time.Date(2025, 12, 30, 0, 0, 0, 0, loc), time.Date(2026, 3, 30, 0, 0, 0, 0, loc)},
		{Year, true, 53, time.Date(2025, 3, 24, 0, 0, 0, 0, loc), time.Date(2026, 3, 30, 0, 0, 0, 0, loc)},
	} {
		e := tc.r.Edges(now, loc, tc.coarse)
		if len(e) != tc.n+1 || e[0] != tc.first.UnixMilli() || e[tc.n] != tc.last.UnixMilli() {
			t.Errorf("%d h: %d cells from %v to %v", tc.r, len(e)-1, time.UnixMilli(e[0]).In(loc), time.UnixMilli(e[len(e)-1]).In(loc))
		}
		if !slices.IsSorted(e) {
			t.Errorf("%d h: edges out of order", tc.r)
		}
	}

	at := time.Date(2026, 3, 1, 10, 0, 0, 0, time.UTC)
	g := NewGrid([]int64{at.UnixMilli(), at.Add(5 * time.Minute).UnixMilli(), at.Add(10 * time.Minute).UnixMilli()})
	// From 20 s into the minute before the grid to a minute after it.
	b := Block{Seconds: List{40, 60, 60, 60, 60, 60, 60, 60, 60, 60, 60, 60}}
	b.Use(Host).CPU = List{1, 1, 1, 1, 1, 1, 10, 10, 10, 10, 10, 10}
	g.Fill("r1", at.Add(-40*time.Second).UnixMilli(), time.Minute, b)
	if got := g.Runners["r1"]; !slices.Equal(got.Seconds, List{300, 300}) || !slices.Equal(got.Series[Host].CPU, List{5, 50}) {
		t.Errorf("filled %+v, %+v", got.Seconds, got.Series[Host])
	}
}

func TestTotals_Row(t *testing.T) {
	at := time.Date(2026, 3, 31, 23, 59, 0, 0, time.UTC)
	if got := Hourly.Row(at.In(time.FixedZone("", 7200))); !got.Equal(time.Date(2026, 3, 31, 0, 0, 0, 0, time.UTC)) {
		t.Errorf("hourly row %v", got)
	}
	if got := Daily.Row(at); !got.Equal(time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)) {
		t.Errorf("daily row %v", got)
	}
}

func TestDownsample(t *testing.T) {
	var in []Point
	for i := range int64(1000) {
		in = append(in, Point{StartAt: i, EndAt: i + 1, CPUPercent: float64(i % 2), MemoryBytes: i})
	}
	in = append(in, Point{StartAt: 5000, EndAt: 5001}) // after a gap
	out := Downsample(in, 100)
	if len(out) > 201 || out[len(out)-2].EndAt != 1000 || out[len(out)-1].StartAt != 5000 {
		t.Fatalf("%d points, last %+v", len(out), out[len(out)-2:])
	}
	if out[0].CPUPercent < 0.4 || out[0].CPUPercent > 0.6 || out[0].MemoryBytes != out[0].EndAt-1 {
		t.Errorf("first %+v", out[0])
	}
}
