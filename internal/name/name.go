// Package name validates the identifiers siki accepts: project names, task IDs,
// milestone and resource names (§4, §8), and vars and outputs keys (§4.1).
package name

import "regexp"

var (
	namePattern = regexp.MustCompile(`^[a-z0-9-]+$`)
	keyPattern  = regexp.MustCompile(`^[a-z0-9_-]+$`)
)

// Valid reports whether s is a valid project name, task ID, milestone, or resource name.
func Valid(s string) bool { return namePattern.MatchString(s) }

// ValidKey reports whether s is a valid vars or outputs key.
func ValidKey(s string) bool { return keyPattern.MatchString(s) }
