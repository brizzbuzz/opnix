package config

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"unicode"
)

// ServicePolicy describes the effective action for one output and unit.
// A nonempty signal replaces both restart and reload.
type ServicePolicy struct {
	Name          string
	Restart       bool
	StartOnChange bool
	Signal        string
	After         []string
}

// ServiceDeclarations tracks compatible policies across secrets and templates.
// Restart and reload can coexist; neither can substitute for a requested signal.
type ServiceDeclarations map[string]ServicePolicy

// Parse normalizes one output's list or object and checks earlier declarations.
func (seen ServiceDeclarations) Parse(raw any, restart bool) ([]ServicePolicy, error) {
	var entries map[string]any
	switch value := raw.(type) {
	case nil:
		return nil, nil
	case map[string]any:
		entries = value
	default:
		names, err := unitList(raw)
		if err != nil {
			return nil, fmt.Errorf("services: %w", err)
		}
		entries = make(map[string]any, len(names))
		for _, name := range names {
			entries[name] = nil
		}
	}

	var policies []ServicePolicy
	for _, name := range slices.Sorted(maps.Keys(entries)) {
		if !validUnit(name) {
			return nil, fmt.Errorf("invalid service name %q", name)
		}
		policy, err := parseService(name, entries[name], restart)
		if err != nil {
			return nil, fmt.Errorf("service %q: %w", name, err)
		}
		// systemctl accepts a service name with or without its suffix.
		key := strings.TrimSuffix(name, ".service")
		if prior, ok := seen[key]; ok {
			if prior.StartOnChange != policy.StartOnChange {
				return nil, fmt.Errorf("conflicting service actions for %q: all declarations must agree on startOnChange", key)
			}
			if prior.Signal != policy.Signal {
				return nil, fmt.Errorf("conflicting service actions for %q: use the same signal everywhere or use restart/reload", key)
			}
			policy.Name = prior.Name
		}
		seen[key] = policy
		policies = append(policies, policy)
	}
	return policies, nil
}

// Leave platform-specific signal availability to systemctl.
var signalSyntax = regexp.MustCompile(`(?i)^([a-z][a-z0-9]*|[0-9]+|(sig)?rt(min|max)[+-][0-9]+)$`)

func parseService(name string, raw any, restart bool) (ServicePolicy, error) {
	p := ServicePolicy{Name: name, Restart: restart, After: []string{"opnix-secrets.service"}}
	if raw == nil {
		return p, nil
	}
	options, ok := raw.(map[string]any)
	if !ok {
		return p, fmt.Errorf("expected an object or null")
	}
	for _, key := range slices.Sorted(maps.Keys(options)) {
		value := options[key]
		switch key {
		case "restart":
			if value != nil {
				p.Restart, ok = value.(bool)
				if !ok {
					return p, fmt.Errorf("restart must be a boolean")
				}
			}
		case "startOnChange":
			p.StartOnChange, ok = value.(bool)
			if !ok {
				return p, fmt.Errorf("startOnChange must be a boolean")
			}
		case "signal":
			if value != nil {
				p.Signal, ok = value.(string)
				if !ok || !signalSyntax.MatchString(p.Signal) {
					return p, fmt.Errorf("signal must be a nonempty signal name or number")
				}
			}
		case "after":
			if value != nil {
				after, err := unitList(value)
				if err != nil {
					return p, fmt.Errorf("after: %w", err)
				}
				p.After = after
			}
		default:
			return p, fmt.Errorf("unknown option %q", key)
		}
	}
	if p.Signal != "" {
		p.Restart = false
	}
	return p, nil
}

func validUnit(name string) bool {
	if name == "" || name == ".service" || strings.HasPrefix(name, "-") {
		return false
	}
	return !strings.ContainsAny(name, "/*?[]\x00") && strings.IndexFunc(name, unicode.IsSpace) == -1
}

func unitList(raw any) ([]string, error) {
	var names []string
	switch list := raw.(type) {
	case []string:
		names = list
	case []any:
		for i, item := range list {
			name, ok := item.(string)
			if !ok {
				return nil, fmt.Errorf("entry %d must be a unit name", i)
			}
			names = append(names, name)
		}
	default:
		return nil, fmt.Errorf("expected a list of unit names")
	}
	for i, name := range names {
		if !validUnit(name) {
			return nil, fmt.Errorf("invalid unit name at entry %d", i)
		}
	}
	return names, nil
}
