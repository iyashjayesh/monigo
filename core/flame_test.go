package core

import (
	"os"
	"path/filepath"
	"runtime"
	"runtime/pprof"
	"strings"
	"testing"
	"time"

	"github.com/google/pprof/profile"
	"github.com/iyashjayesh/monigo/models"
)

// fakeProfile builds a heap-shaped profile from stacks written root first,
// which is how a flame graph reads, e.g. {"main", "a", "b"}. Each stack gets
// the matching value for inuse_space; alloc_space is set to 1000x so a test
// that reads the wrong sample type gets obviously wrong numbers.
func fakeProfile(stacks [][]string, values []int64) *profile.Profile {
	p := &profile.Profile{
		SampleType: []*profile.ValueType{
			{Type: "alloc_space", Unit: "bytes"},
			{Type: "inuse_space", Unit: "bytes"},
		},
		PeriodType: &profile.ValueType{Type: "space", Unit: "bytes"},
	}
	funcs := map[string]*profile.Function{}
	locs := map[string]*profile.Location{}
	locFor := func(name string) *profile.Location {
		if l := locs[name]; l != nil {
			return l
		}
		fn := &profile.Function{ID: uint64(len(funcs) + 1), Name: name, Filename: name + ".go"}
		funcs[name] = fn
		p.Function = append(p.Function, fn)
		l := &profile.Location{ID: uint64(len(locs) + 1), Line: []profile.Line{{Function: fn, Line: 1}}}
		locs[name] = l
		p.Location = append(p.Location, l)
		return l
	}
	for i, stack := range stacks {
		s := &profile.Sample{Value: []int64{values[i] * 1000, values[i]}}
		// pprof stores locations leaf first.
		for j := len(stack) - 1; j >= 0; j-- {
			s.Location = append(s.Location, locFor(stack[j]))
		}
		p.Sample = append(p.Sample, s)
	}
	return p
}

// writeProfile writes p to a temp file and returns metrics pointing both
// profile paths at it.
func writeProfile(t *testing.T, p *profile.Profile) *models.FunctionMetrics {
	t.Helper()
	path := filepath.Join(t.TempDir(), "fake.prof")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := p.Write(f); err != nil {
		t.Fatalf("writing profile: %v", err)
	}
	return &models.FunctionMetrics{MemProfileFilePath: path, CPUProfileFilePath: path}
}

func flame(t *testing.T, kind string, m *models.FunctionMetrics) models.FlameGraph {
	t.Helper()
	g, err := FunctionFlameGraph("main.work", kind, m)
	if err != nil {
		t.Fatalf("FunctionFlameGraph: %v", err)
	}
	return g
}

// child finds a direct child by name, failing the test when it is absent.
func child(t *testing.T, n *models.FlameNode, name string) *models.FlameNode {
	t.Helper()
	for _, c := range n.Children {
		if c.Name == name {
			return c
		}
	}
	var names []string
	for _, c := range n.Children {
		names = append(names, c.Name)
	}
	t.Fatalf("%s has no child %q (children: %v)", n.Name, name, names)
	return nil
}

func TestFlameGraphMergesStacksRootFirst(t *testing.T) {
	m := writeProfile(t, fakeProfile([][]string{
		{"main", "a", "b"},
		{"main", "a", "c"},
		{"main", "d"},
	}, []int64{10, 30, 60}))

	g := flame(t, FlameProfileMem, m)
	if g.Root == nil {
		t.Fatalf("no root; note = %q", g.Note)
	}
	if g.Total != 100 || g.Root.Value != 100 {
		t.Errorf("total = %d, root = %d, want 100", g.Total, g.Root.Value)
	}

	main := child(t, g.Root, "main")
	if main.Value != 100 {
		t.Errorf("main = %d, want 100", main.Value)
	}
	if got := []string{main.Children[0].Name, main.Children[1].Name}; got[0] != "d" || got[1] != "a" {
		t.Errorf("main's children = %v, want widest first: [d a]", got)
	}
	a := child(t, main, "a")
	if a.Value != 40 {
		t.Errorf("a = %d, want 40 (b 10 + c 30)", a.Value)
	}
	if child(t, a, "c").Value != 30 || child(t, a, "b").Value != 10 {
		t.Errorf("a's children have the wrong values: %+v", a.Children)
	}
}

// The flame graph and the text report must describe the same measurement.
// fakeProfile makes alloc_space 1000x inuse_space, so reading the wrong index
// is a thousandfold error rather than a subtle one.
func TestFlameGraphUsesTheTextReportsSampleType(t *testing.T) {
	p := fakeProfile([][]string{{"main", "a"}}, []int64{7})
	m := writeProfile(t, p)

	g := flame(t, FlameProfileMem, m)
	if g.SampleType != "inuse_space" || g.Unit != "bytes" || g.Total != 7 {
		t.Errorf("got %s/%s total %d, want inuse_space/bytes total 7", g.SampleType, g.Unit, g.Total)
	}
	if report := renderProfileReport(m.MemProfileFilePath, "text"); !strings.Contains(report, "Type: inuse_space") {
		t.Errorf("text report disagrees about the sample type:\n%s", report)
	}

	// And when the profile names a default, both follow it.
	p.DefaultSampleType = "alloc_space"
	m = writeProfile(t, p)
	g = flame(t, FlameProfileMem, m)
	if g.SampleType != "alloc_space" || g.Total != 7000 {
		t.Errorf("with DefaultSampleType: got %s total %d, want alloc_space total 7000", g.SampleType, g.Total)
	}
	if report := renderProfileReport(m.MemProfileFilePath, "text"); !strings.Contains(report, "Type: alloc_space") {
		t.Errorf("text report disagrees about the default sample type:\n%s", report)
	}
}

func TestFlameGraphDropsSlivers(t *testing.T) {
	m := writeProfile(t, fakeProfile([][]string{
		{"main", "big"},
		{"main", "tiny"}, // 0.05% of the total, under flameMinFraction
	}, []int64{19990, 10}))

	g := flame(t, FlameProfileMem, m)
	main := child(t, g.Root, "main")
	for _, c := range main.Children {
		if c.Name == "tiny" {
			t.Errorf("a frame at 0.05%% of the total was kept")
		}
	}
	// Its value is not lost: it stays in the parent, as self cost.
	if main.Value != 20000 {
		t.Errorf("main = %d, want 20000 including the dropped frame", main.Value)
	}
}

func TestFlameGraphKeepsRecursionAsNesting(t *testing.T) {
	m := writeProfile(t, fakeProfile([][]string{{"main", "walk", "walk", "walk"}}, []int64{5}))

	n := child(t, flame(t, FlameProfileMem, m).Root, "main")
	for depth := 1; depth <= 3; depth++ {
		n = child(t, n, "walk")
		if n.Value != 5 {
			t.Errorf("walk at depth %d = %d, want 5", depth, n.Value)
		}
	}
	if len(n.Children) != 0 {
		t.Errorf("innermost walk has children: %+v", n.Children)
	}
}

func TestFlameGraphBoundsDepth(t *testing.T) {
	stack := []string{}
	for range 300 {
		stack = append(stack, "recurse")
	}
	g := flame(t, FlameProfileMem, writeProfile(t, fakeProfile([][]string{stack}, []int64{1})))

	depth := 0
	for n := g.Root; len(n.Children) > 0; n = n.Children[0] {
		depth++
	}
	if depth != flameMaxDepth {
		t.Errorf("tree is %d frames deep, want it capped at %d", depth, flameMaxDepth)
	}
}

// An inlined call shares a Location with its caller; pprof lists the inlined
// (innermost) function first. The flame graph has to put the caller above it.
func TestFlameGraphOrdersInlinedFrames(t *testing.T) {
	outer := &profile.Function{ID: 1, Name: "main.outer"}
	inner := &profile.Function{ID: 2, Name: "main.inlined"}
	loc := &profile.Location{ID: 1, Line: []profile.Line{{Function: inner}, {Function: outer}}}
	p := &profile.Profile{
		SampleType: []*profile.ValueType{{Type: "inuse_space", Unit: "bytes"}},
		Function:   []*profile.Function{outer, inner},
		Location:   []*profile.Location{loc},
		Sample:     []*profile.Sample{{Location: []*profile.Location{loc}, Value: []int64{3}}},
	}

	g := flame(t, FlameProfileMem, writeProfile(t, p))
	child(t, child(t, g.Root, "main.outer"), "main.inlined")
}

func TestFlameGraphExplainsAnEmptyCPUProfile(t *testing.T) {
	p := &profile.Profile{
		SampleType: []*profile.ValueType{{Type: "samples", Unit: "count"}, {Type: "cpu", Unit: "nanoseconds"}},
		PeriodType: &profile.ValueType{Type: "cpu", Unit: "nanoseconds"},
		Period:     int64(10 * time.Millisecond),
	}
	g := flame(t, FlameProfileCPU, writeProfile(t, p))

	if g.Root != nil {
		t.Errorf("an empty profile produced a tree: %+v", g.Root)
	}
	if !strings.Contains(g.Note, "samples every 10ms") || !strings.Contains(g.Note, "does not mean the function used no CPU") {
		t.Errorf("note does not explain the empty CPU profile: %q", g.Note)
	}
	if g.SampleType != "cpu" || g.Unit != "nanoseconds" {
		t.Errorf("sample type = %s/%s, want cpu/nanoseconds even when empty", g.SampleType, g.Unit)
	}
}

func TestFlameGraphSkipsZeroValueSamples(t *testing.T) {
	g := flame(t, FlameProfileMem, writeProfile(t, fakeProfile([][]string{{"main", "freed"}}, []int64{0})))
	if g.Root != nil {
		t.Errorf("samples holding nothing produced a tree: %+v", g.Root)
	}
	if g.Note == "" {
		t.Error("no note explains the empty graph")
	}
}

func TestFlameGraphReadsTheRequestedProfile(t *testing.T) {
	mem := writeProfile(t, fakeProfile([][]string{{"main", "allocates"}}, []int64{1}))
	cpu := writeProfile(t, fakeProfile([][]string{{"main", "spins"}}, []int64{1}))
	m := &models.FunctionMetrics{MemProfileFilePath: mem.MemProfileFilePath, CPUProfileFilePath: cpu.CPUProfileFilePath}

	child(t, child(t, flame(t, FlameProfileMem, m).Root, "main"), "allocates")
	child(t, child(t, flame(t, FlameProfileCPU, m).Root, "main"), "spins")
}

func TestFlameGraphWithoutAProfileSaysWhy(t *testing.T) {
	corrupt := filepath.Join(t.TempDir(), "corrupt.prof")
	if err := os.WriteFile(corrupt, []byte("not a profile"), 0o600); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name string
		m    *models.FunctionMetrics
		want string
	}{
		{"no metrics", nil, "No profile was captured"},
		{"no path", &models.FunctionMetrics{}, "No profile was captured"},
		{"file gone", &models.FunctionMetrics{MemProfileFilePath: filepath.Join(t.TempDir(), "gone.prof")}, "No profile on disk"},
		{"corrupt", &models.FunctionMetrics{MemProfileFilePath: corrupt}, "Could not parse the profile"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := flame(t, FlameProfileMem, tc.m)
			if g.Root != nil {
				t.Errorf("got a tree: %+v", g.Root)
			}
			if !strings.Contains(g.Note, tc.want) {
				t.Errorf("note = %q, want it to contain %q", g.Note, tc.want)
			}
		})
	}
}

func TestFlameGraphRejectsBadRequests(t *testing.T) {
	m := &models.FunctionMetrics{}
	if _, err := FunctionFlameGraph("main.work", "goroutine", m); err == nil {
		t.Error("an unknown profile kind was accepted")
	}
	for _, name := range []string{"", "-output=/tmp/x", "name; rm -rf /", "name $(id)"} {
		if _, err := FunctionFlameGraph(name, FlameProfileMem, m); err == nil {
			t.Errorf("invalid name %q was accepted", name)
		}
	}
}

// heapSink keeps the test's allocation live across the GC, so it is still in
// use when the heap profile is written.
var heapSink [][]byte

// A real heap profile, as TraceFunction writes it, not a hand-built one: the
// claim that memory profiles always have something to draw rests on what the
// runtime actually produces.
func TestFlameGraphOfARealHeapProfile(t *testing.T) {
	runtime.MemProfileRate = 1
	t.Cleanup(func() { runtime.MemProfileRate = 512 * 1024; heapSink = nil })

	for range 64 {
		heapSink = append(heapSink, make([]byte, 64<<10))
	}
	runtime.GC()

	path := filepath.Join(t.TempDir(), "mem.prof")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := pprof.WriteHeapProfile(f); err != nil {
		t.Fatal(err)
	}
	f.Close()

	g := flame(t, FlameProfileMem, &models.FunctionMetrics{MemProfileFilePath: path})
	if g.Root == nil {
		t.Fatalf("a real heap profile drew nothing; note = %q", g.Note)
	}
	if g.SampleType != "inuse_space" || g.Unit != "bytes" {
		t.Errorf("sample type = %s/%s, want inuse_space/bytes", g.SampleType, g.Unit)
	}
	if g.Total < 64*64<<10 {
		t.Errorf("total = %d bytes, want at least the %d this test holds", g.Total, 64*64<<10)
	}

	// Every node is at least as wide as its children together: the invariant
	// the renderer relies on to lay children out inside their parent.
	var check func(n *models.FlameNode, depth int)
	found := false
	check = func(n *models.FlameNode, depth int) {
		var sum int64
		for _, c := range n.Children {
			sum += c.Value
			check(c, depth+1)
		}
		if sum > n.Value {
			t.Errorf("%s (depth %d): children sum to %d, more than its own %d", n.Name, depth, sum, n.Value)
		}
		if strings.HasSuffix(n.Name, "TestFlameGraphOfARealHeapProfile") {
			found = true
		}
	}
	check(g.Root, 0)
	if !found {
		t.Error("the test's own allocation site is not in the flame graph")
	}
}
