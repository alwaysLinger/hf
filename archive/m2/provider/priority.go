package provider

type candidate struct {
	class    string
	priority int
}

// PriorityDefinition records the first registration order of each class.
// Values are immutable, so merging one configuration cannot change another.
type PriorityDefinition struct {
	entries []candidate
}

// NewPriorityDefinition creates a single candidate. Use 0 for PHP's default.
func NewPriorityDefinition(class string, priority int) PriorityDefinition {
	return PriorityDefinition{entries: []candidate{{class, priority}}}
}

// Merge retains each class's maximum priority without moving it to the end.
func (d PriorityDefinition) Merge(other PriorityDefinition) PriorityDefinition {
	entries := make([]candidate, len(d.entries), len(d.entries)+len(other.entries))
	copy(entries, d.entries)
	index := make(map[string]int, cap(entries))
	for i, entry := range entries {
		index[entry.class] = i
	}
	for _, entry := range other.entries {
		if i, ok := index[entry.class]; ok {
			entries[i].priority = max(entries[i].priority, entry.priority)
		} else {
			index[entry.class] = len(entries)
			entries = append(entries, entry)
		}
	}
	return PriorityDefinition{entries: entries}
}

// GetDependencies returns a detached snapshot of class priorities.
func (d PriorityDefinition) GetDependencies() map[string]int {
	out := make(map[string]int, len(d.entries))
	for _, e := range d.entries {
		out[e.class] = e.priority
	}
	return out
}

// GetDefinition returns the highest-priority class. PHP array_flip keeps
// the last distinct class on a tie, in original registration order.
func (d PriorityDefinition) GetDefinition() string {
	var best candidate
	for i, e := range d.entries {
		if i == 0 || e.priority >= best.priority {
			best = e
		}
	}
	return best.class
}
