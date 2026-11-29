// Package config parses and validates siki.yaml (§8). It does no I/O, so the
// core can depend on it.
package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"

	"go.yaml.in/yaml/v3"

	"github.com/tkuramot/siki/internal/name"
)

// Config is a parsed siki.yaml (§8).
type Config struct {
	Name                string
	Pipeline            []string
	Milestones          []string
	Resources           []Resource // in declaration order, which acquire relies on (§4.4)
	MaxSpeculationDepth int
}

// Resource is a declared resource and its capacity.
type Resource struct {
	Name     string
	Capacity int
}

const defaultMaxSpeculationDepth = 1

type rawConfig struct {
	Name       string    `yaml:"name"`
	Pipeline   []string  `yaml:"pipeline"`
	Milestones []string  `yaml:"milestones"`
	Resources  yaml.Node `yaml:"resources"`
	Limits     struct {
		MaxSpeculationDepth *int `yaml:"max_speculation_depth"`
	} `yaml:"limits"`
}

// Parse decodes and validates siki.yaml. Unknown keys are an error.
func Parse(data []byte) (*Config, error) {
	var raw rawConfig
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&raw); err != nil && !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("parse siki.yaml: %w", err)
	}

	c := &Config{
		Name:                raw.Name,
		Pipeline:            raw.Pipeline,
		Milestones:          raw.Milestones,
		MaxSpeculationDepth: defaultMaxSpeculationDepth,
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
	resources, err := parseResources(&raw.Resources)
	if err != nil {
		return nil, err
	}
	c.Resources = resources
	if d := raw.Limits.MaxSpeculationDepth; d != nil {
		if *d < 0 {
			return nil, errors.New("siki.yaml: limits.max_speculation_depth must not be negative")
		}
		c.MaxSpeculationDepth = *d
	}
	return c, nil
}

// parseResources reads the resources mapping, keeping declaration order.
func parseResources(n *yaml.Node) ([]Resource, error) {
	if n.Kind == 0 {
		return nil, nil
	}
	if n.Kind != yaml.MappingNode {
		return nil, fmt.Errorf("siki.yaml line %d: resources must be a mapping of name to capacity", n.Line)
	}
	var rs []Resource
	for i := 0; i < len(n.Content); i += 2 {
		key, val := n.Content[i], n.Content[i+1]
		if !name.Valid(key.Value) {
			return nil, fmt.Errorf("siki.yaml: resource %q must match [a-z0-9-]+", key.Value)
		}
		if slices.ContainsFunc(rs, func(r Resource) bool { return r.Name == key.Value }) {
			return nil, fmt.Errorf("siki.yaml: resource %s declared twice", key.Value)
		}
		capacity, err := strconv.Atoi(val.Value)
		if err != nil || val.Kind != yaml.ScalarNode || capacity < 1 {
			return nil, fmt.Errorf("siki.yaml: resource %s: capacity must be a positive integer", key.Value)
		}
		rs = append(rs, Resource{Name: key.Value, Capacity: capacity})
	}
	return rs, nil
}

// ResourceIndex returns the declaration index of the named resource, or -1 if it is not declared.
func (c *Config) ResourceIndex(resource string) int {
	return slices.IndexFunc(c.Resources, func(r Resource) bool { return r.Name == resource })
}

// Capacity returns the capacity of the named resource, or 0 if it is not declared.
func (c *Config) Capacity(resource string) int {
	if i := c.ResourceIndex(resource); i >= 0 {
		return c.Resources[i].Capacity
	}
	return 0
}

// CheckDeclared rejects an empty list or any resource not declared, so a typo
// cannot name a resource that limits nothing (§4.4).
func (c *Config) CheckDeclared(resources []string) error {
	if len(resources) == 0 {
		return errors.New("no resource named")
	}
	for _, r := range resources {
		if c.ResourceIndex(r) < 0 {
			return fmt.Errorf("resource %q is not declared in siki.yaml", r)
		}
	}
	return nil
}

// HasMilestone reports whether m is declared.
func (c *Config) HasMilestone(m string) bool {
	return slices.Contains(c.Milestones, m)
}
