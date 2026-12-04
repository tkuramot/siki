package config

import (
	"slices"
	"testing"
)

func TestParse(t *testing.T) {
	tests := []struct {
		name    string
		yaml    string
		wantErr bool
	}{
		{name: "minimal", yaml: "name: p\npipeline: [./pipeline]"},
		{name: "full", yaml: "name: p\npipeline: [sh, -c, x]\nmilestones: [ready]\nresources: [{name: a, capacity: 1}]\nlimits: {speculation_depth: 0}"},
		{name: "second document", yaml: "name: p\npipeline: [x]\n---\nname: q", wantErr: true},
		{name: "unknown key", yaml: "name: p\npipeline: [x]\nhooks: {}", wantErr: true},
		{name: "unknown limits key", yaml: "name: p\npipeline: [x]\nlimits: {depth: 1}", wantErr: true},
		{name: "missing name", yaml: "pipeline: [x]", wantErr: true},
		{name: "bad name", yaml: "name: P\npipeline: [x]", wantErr: true},
		{name: "missing pipeline", yaml: "name: p", wantErr: true},
		{name: "zero capacity", yaml: "name: p\npipeline: [x]\nresources: [{name: a, capacity: 0}]", wantErr: true},
		{name: "missing capacity", yaml: "name: p\npipeline: [x]\nresources: [{name: a}]", wantErr: true},
		{name: "non-integer capacity", yaml: "name: p\npipeline: [x]\nresources: [{name: a, capacity: many}]", wantErr: true},
		{name: "bad resource name", yaml: "name: p\npipeline: [x]\nresources: [{name: A, capacity: 1}]", wantErr: true},
		{name: "reserved", yaml: "name: p\npipeline: [x]\nresources: [{name: a, capacity: 2, reserved: 1}]"},
		{name: "reserved at capacity", yaml: "name: p\npipeline: [x]\nresources: [{name: a, capacity: 2, reserved: 2}]", wantErr: true},
		{name: "negative reserved", yaml: "name: p\npipeline: [x]\nresources: [{name: a, capacity: 2, reserved: -1}]", wantErr: true},
		{name: "unknown resource key", yaml: "name: p\npipeline: [x]\nresources: [{name: a, capacity: 1, max: 2}]", wantErr: true},
		{name: "duplicate resource", yaml: "name: p\npipeline: [x]\nresources: [{name: a, capacity: 1}, {name: a, capacity: 2}]", wantErr: true},
		{name: "resources as mapping", yaml: "name: p\npipeline: [x]\nresources: {a: 1}", wantErr: true},
		{name: "bad milestone name", yaml: "name: p\npipeline: [x]\nmilestones: [Ready]", wantErr: true},
		{name: "duplicate milestone", yaml: "name: p\npipeline: [x]\nmilestones: [ready, ready]", wantErr: true},
		{name: "negative depth", yaml: "name: p\npipeline: [x]\nlimits: {speculation_depth: -1}", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Parse([]byte(tt.yaml))
			if (err != nil) != tt.wantErr {
				t.Errorf("Parse err = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

func TestParseKeepsResourceOrder(t *testing.T) {
	c, err := Parse([]byte("name: p\npipeline: [x]\nresources: [{name: zeta, capacity: 1}, {name: alpha, capacity: 6}, {name: mid, capacity: 2, reserved: 1}]"))
	if err != nil {
		t.Fatal(err)
	}
	want := []Resource{{"zeta", 1, 0}, {"alpha", 6, 0}, {"mid", 2, 1}}
	if !slices.Equal(c.Resources, want) {
		t.Errorf("resources = %v, want %v", c.Resources, want)
	}
	if c.Limits.SpeculationDepth != 1 {
		t.Errorf("default limits.speculation_depth = %d, want 1", c.Limits.SpeculationDepth)
	}
}

// A limit siki.yaml leaves out keeps its default; one it sets, even to 0, is kept.
func TestParseLimitsDefaults(t *testing.T) {
	tests := []struct {
		limits string
		want   int
	}{
		{limits: "", want: 1},
		{limits: "limits:", want: 1},
		{limits: "limits: {}", want: 1},
		{limits: "limits: {speculation_depth: 0}", want: 0},
		{limits: "limits: {speculation_depth: 3}", want: 3},
	}
	for _, tt := range tests {
		c, err := Parse([]byte("name: p\npipeline: [x]\n" + tt.limits))
		if err != nil {
			t.Fatalf("%q: %v", tt.limits, err)
		}
		if c.Limits.SpeculationDepth != tt.want {
			t.Errorf("%q: speculation_depth = %d, want %d", tt.limits, c.Limits.SpeculationDepth, tt.want)
		}
	}
}
