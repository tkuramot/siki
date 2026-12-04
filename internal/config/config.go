// Package config parses and validates siki.yaml (§8). It does no I/O, so the
// core can depend on it.
package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"slices"

	"go.yaml.in/yaml/v3"

	"github.com/tkuramot/siki/internal/name"
)

// Config is a parsed siki.yaml (§8).
type Config struct {
	Name     string
	Pipeline []string
	Declarations
}

// Declarations are the milestones, resources, and limits of siki.yaml, which
// siki project load makes those in effect (D22).
type Declarations struct {
	Milestones []string
	Resources  []Resource // in declaration order, which acquire relies on (§4.4)
	Limits     Limits
}

// Resource is a declared resource, its capacity, and the units of it reserved
// for high-priority tasks (§4.4, D23). Its JSON is the resource.declared
// payload, a public contract (§5.3, §11.1).
type Resource struct {
	Name     string `json:"name"`
	Capacity int    `json:"capacity"`
	Reserved int    `json:"reserved"`
}

// Limits are the limits of siki.yaml. Its JSON is the limits.set payload,
// a public contract (§5.3, §11.1).
type Limits struct {
	SpeculationDepth int `json:"speculation_depth" yaml:"speculation_depth"`
}

// DefaultLimits are the limits of a siki.yaml that sets none. siki.yaml and
// limits.set are decoded into them, so a limit either leaves out, or a later
// version adds, keeps its default (§11.1).
func DefaultLimits() Limits { return Limits{SpeculationDepth: 1} }

type rawConfig struct {
	Name       string   `yaml:"name"`
	Pipeline   []string `yaml:"pipeline"`
	Milestones []string `yaml:"milestones"`
	Resources  []struct {
		Name     string `yaml:"name"`
		Capacity int    `yaml:"capacity"`
		Reserved int    `yaml:"reserved"`
	} `yaml:"resources"`
	Limits Limits `yaml:"limits"`
}

// Parse decodes and validates siki.yaml. Unknown keys are an error.
func Parse(data []byte) (*Config, error) {
	raw := rawConfig{Limits: DefaultLimits()}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&raw); err != nil && !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("parse siki.yaml: %w", err)
	}
	if err := checkSingleDocument(dec); err != nil {
		return nil, fmt.Errorf("parse siki.yaml: %w", err)
	}

	c := &Config{
		Name:     raw.Name,
		Pipeline: raw.Pipeline,
		Declarations: Declarations{
			Milestones: raw.Milestones,
			Limits:     raw.Limits,
		},
	}
	if !name.Valid(c.Name) {
		return nil, fmt.Errorf("siki.yaml: name %q must match [a-z0-9-]+", c.Name)
	}
	if len(c.Pipeline) == 0 || c.Pipeline[0] == "" {
		return nil, errors.New("siki.yaml: pipeline is required")
	}
	for i, m := range c.Milestones {
		if !name.Valid(m) {
			return nil, fmt.Errorf("siki.yaml: milestone %q must match [a-z0-9-]+", m)
		}
		if slices.Contains(c.Milestones[:i], m) {
			return nil, fmt.Errorf("siki.yaml: milestone %s declared twice", m)
		}
	}
	for _, r := range raw.Resources {
		if !name.Valid(r.Name) {
			return nil, fmt.Errorf("siki.yaml: resource %q must match [a-z0-9-]+", r.Name)
		}
		if c.ResourceIndex(r.Name) >= 0 {
			return nil, fmt.Errorf("siki.yaml: resource %s declared twice", r.Name)
		}
		if r.Capacity < 1 {
			return nil, fmt.Errorf("siki.yaml: resource %s: capacity must be a positive integer", r.Name)
		}
		// Below capacity, so a normal-priority request can always be granted eventually (D23).
		if r.Reserved < 0 || r.Reserved >= r.Capacity {
			return nil, fmt.Errorf("siki.yaml: resource %s: reserved must be at least 0 and below capacity", r.Name)
		}
		c.Resources = append(c.Resources, Resource{Name: r.Name, Capacity: r.Capacity, Reserved: r.Reserved})
	}
	if c.Limits.SpeculationDepth < 0 {
		return nil, errors.New("siki.yaml: limits.speculation_depth must not be negative")
	}
	return c, nil
}

// ChangedKeys returns the siki.yaml keys whose values differ between d and
// from: milestones and resources in order, then limits (D22).
func (d *Declarations) ChangedKeys(from *Declarations) []string {
	var keys []string
	if !slices.Equal(d.Milestones, from.Milestones) {
		keys = append(keys, "milestones")
	}
	if !slices.Equal(d.Resources, from.Resources) {
		keys = append(keys, "resources")
	}
	if d.Limits != from.Limits {
		keys = append(keys, "limits")
	}
	return keys
}

// ResourceIndex returns the declaration index of the named resource, or -1 if it is not declared.
func (d *Declarations) ResourceIndex(resource string) int {
	return slices.IndexFunc(d.Resources, func(r Resource) bool { return r.Name == resource })
}

// Bound returns how many holders the named resource may have before a request
// from a task of the given priority waits: its capacity, less its reserved
// units unless the task is high priority (§4.4). It is 0 if the resource is
// not declared.
func (d *Declarations) Bound(resource string, high bool) int {
	i := d.ResourceIndex(resource)
	switch {
	case i < 0:
		return 0
	case high:
		return d.Resources[i].Capacity
	}
	return d.Resources[i].Capacity - d.Resources[i].Reserved
}

// CheckDeclared rejects any resource not declared, so a typo cannot name a
// resource that limits nothing (§4.4).
func (d *Declarations) CheckDeclared(resources []string) error {
	for _, r := range resources {
		if d.ResourceIndex(r) < 0 {
			return fmt.Errorf("resource %q is not declared", r)
		}
	}
	return nil
}

// HasMilestone reports whether m is declared.
func (d *Declarations) HasMilestone(m string) bool {
	return slices.Contains(d.Milestones, m)
}

// checkSingleDocument rejects documents after the first, which Decode would
// otherwise ignore without a word.
func checkSingleDocument(dec *yaml.Decoder) error {
	switch err := dec.Decode(new(yaml.Node)); {
	case err == nil:
		return errors.New("more than one document")
	case errors.Is(err, io.EOF):
		return nil
	default:
		return err
	}
}
