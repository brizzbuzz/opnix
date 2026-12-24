package systemd

import (
	"cmp"
	"fmt"
	"maps"
	"os"
	"slices"

	"github.com/brizzbuzz/opnix/internal/config"
	"github.com/brizzbuzz/opnix/internal/errors"
)

// Each changed output depends on all of its units. Outputs sharing a unit
// share one dispatch outcome, including when recovery overrides a restart.
type changePlan struct {
	units   map[string]*plannedUnit
	pending []observation
}

type plannedUnit struct {
	action   ServiceAction
	changed  bool
	accepted bool
}

type observation struct {
	hash     SecretHash
	required []*plannedUnit
}

// ProcessOutputChanges dispatches planned service actions before acknowledging
// any changed content. Acceptance is not proof that a service finished its job.
func (m *Manager) ProcessOutputChanges(outputs []Output) error {
	if !m.config.Enable {
		return nil
	}
	plan, err := m.planChanges(outputs)
	if err != nil {
		return err
	}
	dispatchErr := m.dispatch(plan)
	// Even in strict mode, earlier independent dispatches may have succeeded.
	if !m.dryRun && len(plan.pending) != 0 {
		if err := m.hashStore.acknowledge(plan.pending); err != nil {
			if dispatchErr == nil && !m.config.ErrorHandling.ContinueOnError {
				return err
			}
			fmt.Fprintf(os.Stderr, "WARNING: Failed to save hash store: %v\n", err)
		}
	}
	return dispatchErr
}

func (m *Manager) planChanges(outputs []Output) (*changePlan, error) {
	plan := &changePlan{units: make(map[string]*plannedUnit)}
	// Preserve restart precedence and break ties independently of input order.
	ordered := slices.Clone(outputs)
	slices.SortFunc(ordered, func(a, b Output) int {
		return cmp.Or(cmp.Compare(a.Path, b.Path), cmp.Compare(a.Name, b.Name))
	})
	for _, output := range ordered {
		actions, err := m.ExtractServiceActions(config.Secret{Services: output.Services}, output.Name)
		if err != nil {
			if !m.config.ErrorHandling.ContinueOnError {
				return nil, err
			}
			fmt.Fprintf(os.Stderr, "WARNING: Failed to extract service actions for %s: %v\n", output.Name, err)
			continue
		}
		// Unchanged outputs still participate in failed-unit recovery.
		for _, action := range actions {
			if plan.units[action.Name] == nil {
				plan.units[action.Name] = &plannedUnit{}
			}
		}
		if output.Path == "" {
			continue
		}
		var pending observation
		tracking := m.config.ChangeDetection.Enable && m.hashStore != nil
		if tracking {
			hash, changed, err := m.hashStore.observe(output.Path)
			if err != nil {
				if !m.config.ErrorHandling.ContinueOnError {
					return nil, err
				}
				fmt.Fprintf(os.Stderr, "WARNING: Failed to check changes for %s: %v\n", output.Name, err)
				continue
			}
			if !changed {
				continue
			}
			pending.hash = hash
		}
		for _, action := range actions {
			unit := plan.units[action.Name]
			if !unit.changed || (action.Restart && !unit.action.Restart) {
				unit.action = action
			}
			unit.changed = true
			pending.required = append(pending.required, unit)
		}
		if tracking {
			plan.pending = append(plan.pending, pending)
		}
	}
	return plan, nil
}

func (m *Manager) dispatch(plan *changePlan) error {
	for _, name := range slices.Sorted(maps.Keys(plan.units)) {
		unit := plan.units[name]
		recoverService, statusErr := m.shouldRecoverService(name)
		if statusErr != nil {
			if !m.config.ErrorHandling.ContinueOnError {
				return statusErr
			}
			// Preserve best-effort dispatch for changed outputs. Without status
			// we cannot know whether a recovery start was required.
			fmt.Fprintf(os.Stderr, "WARNING: Failed to determine recovery state for %s: %v\n", name, statusErr)
		}
		action := unit.action
		if recoverService {
			action = ServiceAction{Name: name, Start: true}
		} else if !unit.changed {
			continue
		}
		if err := m.executeServiceAction(action); err != nil {
			if !m.config.ErrorHandling.ContinueOnError {
				return errors.ServiceError("Executing service action", name, "start/restart/reload", err)
			}
			fmt.Fprintf(os.Stderr, "WARNING: Service action failed for %s: %v\n", name, err)
			continue
		}
		unit.accepted = statusErr == nil
	}
	return nil
}

// acknowledge advances only accepted outputs. Keep memory at the durable
// checkpoint if replacement fails.
func (hs *HashStore) acknowledge(pending []observation) error {
	next := HashStore{filePath: hs.filePath}
	for _, output := range pending {
		entry := output.hash
		if slices.ContainsFunc(output.required, func(unit *plannedUnit) bool { return !unit.accepted }) {
			// Some consumers may have loaded the intermediate value. Retry
			// even if the file reverts to its last acknowledged bytes.
			previous, known := hs.Hashes[entry.Path]
			if !known || previous.Pending {
				continue // Missing and already-pending entries retry automatically.
			}
			entry = previous
			entry.Pending = true
		}
		if next.Hashes == nil {
			next.Hashes = maps.Clone(hs.Hashes)
		}
		next.Hashes[entry.Path] = entry
	}
	if next.Hashes == nil {
		return nil
	}
	if err := next.save(); err != nil {
		return err
	}
	hs.Hashes = next.Hashes
	return nil
}
