package systemd

import (
	"cmp"
	"maps"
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
	_, err := m.ApplyOutputChanges(outputs)
	return err
}

// Outcome counts distinct service actions and failures without retaining identifiers.
type Outcome struct {
	Accepted, Pending, Recovery                                 int
	ObservationErrors, StatusErrors, DispatchErrors, SaveErrors int
}

// ApplyOutputChanges returns partial progress even when strict dispatch stops early.
func (m *Manager) ApplyOutputChanges(outputs []Output) (Outcome, error) {
	var outcome Outcome
	if !m.config.Enable {
		return outcome, nil
	}
	plan, err := m.planChanges(outputs, &outcome)
	if err != nil {
		return outcome, err
	}
	dispatchErr := m.dispatch(plan, &outcome)
	for _, unit := range plan.units {
		if unit.accepted {
			outcome.Accepted++
		} else if unit.changed || unit.action.Start {
			outcome.Pending++
		}
	}
	// Even in strict mode, earlier independent dispatches may have succeeded.
	if !m.dryRun && len(plan.pending) != 0 {
		if err := m.hashStore.acknowledge(plan.pending); err != nil {
			outcome.SaveErrors++
			if dispatchErr == nil && !m.config.ErrorHandling.ContinueOnError {
				return outcome, err
			}
		}
	}
	return outcome, dispatchErr
}

func (m *Manager) planChanges(outputs []Output, outcome *Outcome) (*changePlan, error) {
	plan := &changePlan{units: make(map[string]*plannedUnit)}
	// Preserve restart precedence and break ties independently of input order.
	declarations := make(config.ServiceDeclarations)
	ordered := slices.Clone(outputs)
	slices.SortFunc(ordered, func(a, b Output) int {
		return cmp.Or(cmp.Compare(a.Path, b.Path), cmp.Compare(a.Name, b.Name))
	})
	for _, output := range ordered {
		actions, err := declarations.Parse(output.Services, m.config.RestartOnChange)
		if err != nil {
			return nil, err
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
				outcome.ObservationErrors++
				if !m.config.ErrorHandling.ContinueOnError {
					return nil, err
				}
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
				unit.action.ServicePolicy = action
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

func (m *Manager) dispatch(plan *changePlan, outcome *Outcome) error {
	for _, name := range slices.Sorted(maps.Keys(plan.units)) {
		unit := plan.units[name]
		status, statusErr := m.getServiceStatus(name)
		if statusErr != nil {
			outcome.StatusErrors++
			if !m.config.ErrorHandling.ContinueOnError {
				return statusErr
			}
			// A best-effort action cannot acknowledge an unknown recovery state.
		}
		recovery := status.ActiveState == "failed" || (status.ActiveState == "inactive" && status.Result == "dependency")
		if recovery || (unit.changed && unit.action.StartOnChange && status.ActiveState == "inactive") {
			unit.action = ServiceAction{ServicePolicy: config.ServicePolicy{Name: name}, Start: true}
		} else if !unit.changed {
			continue
		}
		if err := m.executeServiceAction(unit.action); err != nil {
			outcome.DispatchErrors++
			if !m.config.ErrorHandling.ContinueOnError {
				return errors.ServiceError("Executing service action", name, "start/restart/reload", err)
			}
			continue
		}
		unit.accepted = statusErr == nil && !m.dryRun
		if recovery && unit.accepted {
			outcome.Recovery++
		}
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
