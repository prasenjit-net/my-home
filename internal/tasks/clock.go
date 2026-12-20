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

// PlanClock returns the first occurrence of each clock trigger for a task
// activated at activatedAt. Event triggers have no planned occurrences.
func PlanClock(definition Definition, activatedAt time.Time, defaultGrace time.Duration) ([]ClockOccurrence, error) {
	if err := definition.Validate(); err != nil {
		return nil, err
	}
	if activatedAt.IsZero() || defaultGrace < 0 {
		return nil, fmt.Errorf("clock planning requires an activation time and nonnegative grace")
	}

	occurrences := make([]ClockOccurrence, 0, len(definition.Triggers))
	for _, trigger := range definition.Triggers {
		var due time.Time
		switch trigger.Type {
		case "immediate":
			occurrences = append(occurrences, ClockOccurrence{TriggerID: trigger.ID, DueAt: activatedAt.UTC()})
			continue
		case "timed_once":
			if trigger.At != nil {
				due = trigger.At.UTC()
			} else {
				delay, _ := time.ParseDuration(trigger.After)
				due = activatedAt.UTC().Add(delay)
			}
		case "interval", "calendar":
			var ok bool
			if due, ok = NextOccurrence(trigger, activatedAt, activatedAt.Add(-time.Nanosecond)); !ok {
				continue
			}
		default:
			continue
		}
		occurrences = append(occurrences, clockOccurrence(trigger, due, defaultGrace))
	}
	slices.SortFunc(occurrences, func(a, b ClockOccurrence) int {
		if order := a.DueAt.Compare(b.DueAt); order != 0 {
			return order
		}
		return strings.Compare(a.TriggerID, b.TriggerID)
	})
	return occurrences, nil
}

func clockOccurrence(trigger Trigger, due time.Time, defaultGrace time.Duration) ClockOccurrence {
	deadline := due.Add(trigger.grace(defaultGrace))
	return ClockOccurrence{TriggerID: trigger.ID, DueAt: due.UTC(), ExpiresAt: &deadline}
}

// NextOccurrence returns the first due instant of a recurring trigger strictly
// after the given time. Intervals without a start are anchored at activation.
func NextOccurrence(trigger Trigger, activatedAt, after time.Time) (time.Time, bool) {
	switch trigger.Type {
	case "interval":
		every, err := time.ParseDuration(trigger.Every)
		if err != nil || every <= 0 {
			return time.Time{}, false
		}
		base := activatedAt.UTC().Add(every)
		if trigger.Start != nil {
			base = trigger.Start.UTC()
		}
		if after.Before(base) {
			return base, true
		}
		steps := after.Sub(base)/every + 1
		return base.Add(steps * every), true
	case "calendar":
		return nextCalendar(trigger, after)
	}
	return time.Time{}, false
}

// nextCalendar walks local dates in the trigger's time zone. A local time that
// a daylight-saving change skips does not occur that day; a local time that
// repeats occurs once, at its first instant.
func nextCalendar(trigger Trigger, after time.Time) (time.Time, bool) {
	location, err := time.LoadLocation(trigger.TimeZone)
	if err != nil {
		return time.Time{}, false
	}
	var hour, minute int
	if _, err := fmt.Sscanf(trigger.Time, "%d:%d", &hour, &minute); err != nil {
		return time.Time{}, false
	}
	days := make(map[time.Weekday]bool, len(trigger.Days))
	for _, day := range trigger.Days {
		days[weekdays[day]] = true
	}
	local := after.In(location)
	for offset := 0; offset < 15; offset++ {
		date := time.Date(local.Year(), local.Month(), local.Day()+offset, 12, 0, 0, 0, location)
		if len(days) > 0 && !days[date.Weekday()] {
			continue
		}
		candidate, ok := localInstant(date.Year(), date.Month(), date.Day(), hour, minute, location)
		if ok && candidate.After(after) {
			return candidate.UTC(), true
		}
	}
	return time.Time{}, false
}

func localInstant(year int, month time.Month, day, hour, minute int, location *time.Location) (time.Time, bool) {
	instant := time.Date(year, month, day, hour, minute, 0, 0, location)
	matches := func(t time.Time) bool {
		local := t.In(location)
		return local.Year() == year && local.Month() == month && local.Day() == day && local.Hour() == hour && local.Minute() == minute
	}
	if !matches(instant) {
		return time.Time{}, false
	}
	for _, earlier := range []time.Duration{-2 * time.Hour, -time.Hour, -30 * time.Minute} {
		if candidate := instant.Add(earlier); matches(candidate) {
			return candidate, true
		}
	}
	return instant, true
}

// DescribeTrigger summarizes a trigger for lists and agent replies.
func DescribeTrigger(trigger Trigger) string {
	switch trigger.Type {
	case "immediate":
		return "immediately"
	case "timed_once":
		if trigger.At != nil {
			return "once at " + trigger.At.UTC().Format(time.RFC3339)
		}
		return "once, " + trigger.After + " after activation"
	case "interval":
		text := "every " + trigger.Every
		if trigger.Start != nil {
			text += " from " + trigger.Start.UTC().Format(time.RFC3339)
		}
		return text
	case "calendar":
		days := "every day"
		if len(trigger.Days) > 0 {
			days = "on " + strings.Join(trigger.Days, ", ")
		}
		return fmt.Sprintf("%s at %s (%s)", days, trigger.Time, trigger.TimeZone)
	case "ha_state_changed":
		text := "when " + trigger.EntityID + " changes"
		if len(trigger.From) > 0 {
			text += " from " + strings.Join(trigger.From, "/")
		}
		if len(trigger.To) > 0 {
			text += " to " + strings.Join(trigger.To, "/")
		}
		if trigger.Cooldown != "" {
			text += ", at most once per " + trigger.Cooldown
		}
		return text
	}
	return trigger.Type + " trigger"
}
