// Package hostname turns the names of clients into valid host names.
package hostname

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
)

const (
	maxLength      = 253
	maxLabelLength = 63
)

var (
	valid   = regexp.MustCompile(`^[a-z0-9]([a-z0-9.-]*[a-z0-9])?$`)
	allowed = regexp.MustCompile(`[a-z0-9-]`)
	invalid = regexp.MustCompile(`[^a-z0-9-]`)
)

// Rule replaces every match of Regex with Substitute, which can refer to groups as in regexp.Regexp.Expand.
type Rule struct {
	Regex      string
	Substitute string
}

// Converter converts names with a fixed list of rules.
type Converter struct {
	rules []rule
}

type rule struct {
	regex      *regexp.Regexp
	substitute string
}

// NewConverter returns a Converter that applies the rules in the order of their numbers.
func NewConverter(rules map[int]Rule) (*Converter, error) {
	var c Converter

	for _, n := range slices.Sorted(maps.Keys(rules)) {
		regex, err := regexp.Compile(rules[n].Regex)
		if err != nil {
			return nil, fmt.Errorf("converter %d: %w", n, err)
		}

		c.rules = append(c.rules, rule{regex: regex, substitute: rules[n].Substitute})
	}

	return &c, nil
}

// Convert returns name in lower case, with all rules applied and without the remaining invalid characters.
func (c *Converter) Convert(name string) string {
	name = strings.ToLower(name)
	for _, r := range c.rules {
		name = r.regex.ReplaceAllString(name, r.substitute)
	}

	return invalid.ReplaceAllString(name, "")
}

// Valid reports whether name can be served as a host name or a domain.
func Valid(name string) bool {
	if len(name) > maxLength || !valid.MatchString(name) {
		return false
	}

	for label := range strings.SplitSeq(name, ".") {
		if label == "" || len(label) > maxLabelLength {
			return false
		}
	}

	return true
}

// ValidSubstitute reports whether a substitute has at least one character that Convert keeps.
func ValidSubstitute(substitute string) bool {
	return allowed.MatchString(substitute)
}

// NormalizeDomain returns domain the way queries are looked up: in lower case and without outer dots.
func NormalizeDomain(domain string) string {
	return strings.ToLower(strings.Trim(domain, "."))
}
