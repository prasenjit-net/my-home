package tasks

import (
	"fmt"
	"slices"
	"strings"
	"time"
)

type ClockOccurrence struct {
	TriggerID string     `json:"trigger_id"`
	DueAt     time.Time  `json:"due_at"`
	ExpiresAt *time.Time `json:"expires_at,omitempty"`
}

func (o ClockOccurrence) Key() string { return o.DueAt.UTC().Format(time.RFC3339Nano) }

// Missed treats the exact end of the grace period as eligible.
func (o ClockOccurrence) Missed(now time.Time) bool {
	return o.ExpiresAt != nil && now.After(*o.ExpiresAt)
}

func PlanClock(definition Definition, activatedAt time.Time, defaultGrace time.Duration) ([]ClockOccurrence, error) {
	if err := definition.Validate(); err != nil {
		return nil, err
	}
	if activatedAt.IsZero() || defaultGrace < 0 {
		return nil, fmt.Errorf("clock planning requires an activation time and nonnegative grace")
	}

	occurrences := make([]ClockOccurrence, 0, len(definition.Triggers))
	for _, trigger := range definition.Triggers {
		due := activatedAt.UTC()
		occurrence := ClockOccurrence{TriggerID: trigger.ID, DueAt: due}
		if trigger.Type == "timed_once" {
			if trigger.At != nil {
				due = trigger.At.UTC()
			} else {
				delay, _ := time.ParseDuration(trigger.After)
				due = due.Add(delay)
			}
			grace := defaultGrace
			if trigger.LateGrace != nil {
				grace, _ = time.ParseDuration(*trigger.LateGrace)
			}
			deadline := due.Add(grace)
			occurrence.DueAt = due
			occurrence.ExpiresAt = &deadline
		}
		occurrences = append(occurrences, occurrence)
	}
	slices.SortFunc(occurrences, func(a, b ClockOccurrence) int {
		if order := a.DueAt.Compare(b.DueAt); order != 0 {
			return order
		}
		return strings.Compare(a.TriggerID, b.TriggerID)
	})
	return occurrences, nil
}
