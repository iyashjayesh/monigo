package core

import (
	"fmt"
	"os"
	"sort"
	"strings"

	"github.com/google/pprof/profile"
	"github.com/iyashjayesh/monigo/models"
)

// Flame graphs (issue #43).
//
// A flame graph is the profile's stacks merged into one tree, root first: each
// frame's width is the value of every sample that passed through it. The text
// report already parses the same files in-process (profile_report.go), so this
// reuses its frame walk and its choice of sample type -- the flame graph and
// the "text" report must never disagree about what a profile measured.

const (
	// FlameProfileMem and FlameProfileCPU are the profiles a flame graph can be
	// drawn from. Memory is the default: a heap profile always has data, while
	// a CPU profile of a short call usually has none (see emptyNote).
	FlameProfileMem = "mem"
	FlameProfileCPU = "cpu"

	// flameMinFraction drops frames worth less than this share of the total.
	// They would be under a pixel wide at any width the dashboard renders, and
	// a heap profile can hold thousands of them. Their value stays in their
	// parent, which then shows it as self cost, so nothing is lost from the
	// totals.
	flameMinFraction = 0.001

	// flameMaxDepth bounds the tree. Traced stacks seen so far are under 20
	// frames deep, but unbounded recursion in a profiled program would
	// otherwise produce a response as deep as its stack.
	flameMaxDepth = 128
)

// flameRootName labels the node that holds every sample.
const flameRootName = "total"

// FunctionFlameGraph builds the flame graph of one traced function's
// profile. kind is FlameProfileMem or FlameProfileCPU.
//
// The error is for a request that cannot be answered -- an unknown kind or a
// malformed name. A function with no profile, or a profile with no samples, is
// not an error: the returned graph has no Root and a Note saying why.
func FunctionFlameGraph(name, kind string, metrics *models.FunctionMetrics) (models.FlameGraph, error) {
	if kind != FlameProfileMem && kind != FlameProfileCPU {
		return models.FlameGraph{}, fmt.Errorf("unknown profile %q: want %q or %q", kind, FlameProfileMem, FlameProfileCPU)
	}
	if !validFunctionName(name) {
		return models.FlameGraph{}, fmt.Errorf("invalid function name %q", name)
	}

	graph := models.FlameGraph{FunctionName: name, Profile: kind}
	if metrics == nil {
		graph.Note = "No profile was captured for this function."
		return graph, nil
	}

	path := metrics.MemProfileFilePath
	if kind == FlameProfileCPU {
		path = metrics.CPUProfileFilePath
	}
	p, note := openProfile(path)
	if p == nil {
		graph.Note = note
		return graph, nil
	}

	idx := valueIndex(p)
	graph.SampleType = sampleTypeName(p, idx)
	if idx < len(p.SampleType) {
		graph.Unit = p.SampleType[idx].Unit
	}

	root := buildFlameTree(p, idx)
	if root == nil {
		graph.Note = strings.TrimSpace(emptyNote(p))
		return graph, nil
	}
	graph.Total = root.Value
	graph.Root = root
	return graph, nil
}

// openProfile reads and parses the profile at path. When it cannot, it
// returns nil and the sentence the text report would show in its place.
func openProfile(path string) (*profile.Profile, string) {
	if path == "" {
		return nil, "No profile was captured for this function."
	}
	f, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, "No profile on disk. Profiles are written only for sampled calls."
		}
		return nil, fmt.Sprintf("Could not open the profile: %v", err)
	}
	defer f.Close()

	p, err := profile.Parse(f)
	if err != nil {
		return nil, fmt.Sprintf("Could not parse the profile: %v", err)
	}
	return p, ""
}

// flameBuild is a node while samples are still being merged into the tree.
type flameBuild struct {
	name     string
	value    int64
	children map[string]*flameBuild
}

func (b *flameBuild) child(name string) *flameBuild {
	if b.children == nil {
		b.children = map[string]*flameBuild{}
	}
	c := b.children[name]
	if c == nil {
		c = &flameBuild{name: name}
		b.children[name] = c
	}
	return c
}

// buildFlameTree merges every sample's stack into one tree, root first. It
// returns nil when the profile has nothing to draw.
//
// Samples with no value for the chosen type are skipped rather than drawn as
// zero-width frames: a heap profile lists every allocation site still
// tracked, most of which hold nothing in use.
func buildFlameTree(p *profile.Profile, idx int) *models.FlameNode {
	root := &flameBuild{name: flameRootName}
	for _, s := range p.Sample {
		if idx >= len(s.Value) || s.Value[idx] <= 0 {
			continue
		}
		v := s.Value[idx]
		root.value += v

		// sampleFunctions is leaf first; a flame graph grows from the root.
		frames := sampleFunctions(s)
		node := root
		for i, depth := len(frames)-1, 0; i >= 0 && depth < flameMaxDepth; i, depth = i-1, depth+1 {
			node = node.child(frames[i])
			node.value += v
		}
	}
	if root.value == 0 {
		return nil
	}

	minValue := int64(float64(root.value) * flameMinFraction)
	return root.freeze(minValue)
}

// freeze converts the build tree into the response tree, dropping children
// below minValue and ordering siblings widest first, then by name, so the same
// profile always draws the same way.
func (b *flameBuild) freeze(minValue int64) *models.FlameNode {
	n := &models.FlameNode{Name: b.name, Value: b.value}
	for _, c := range b.children {
		if c.value < minValue {
			continue
		}
		n.Children = append(n.Children, c.freeze(minValue))
	}
	sort.Slice(n.Children, func(i, j int) bool {
		if n.Children[i].Value != n.Children[j].Value {
			return n.Children[i].Value > n.Children[j].Value
		}
		return n.Children[i].Name < n.Children[j].Name
	})
	return n
}

// validFunctionName rejects a name that cannot be a Go symbol. Names come from
// a query string; one with spaces or shell metacharacters signals a malformed
// request rather than a function that merely has no data.
func validFunctionName(name string) bool {
	return name != "" && !strings.HasPrefix(name, "-") && !strings.ContainsAny(name, ";&|$` \t\n")
}
