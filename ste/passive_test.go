package ste

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// The passive repair names any actor after "by" as the subject, and keeps
// each emphasis delimiter around the words it marked.
func TestThePassiveRepairKeepsActorsAndMarkup(t *testing.T) {
	for in, want := range map[string]string{
		"The task is started by users.":        "Users start the task.",
		"The task is **started** by the gate.": "The gate **starts** the task.",
		"The task is started by **the gate**.": "**The gate** starts the task.",
		"**The task** is started by the gate.": "The gate starts **the task**.",
		"The task is started by __the gate__.": "__The gate__ starts the task.",
	} {
		got := FixSelected(in, func(id string) bool { return id == IDPassive })
		assert.Equal(t, want, got, in)
	}
}

// In "is passed by" the word "by" is a particle with no object, so the clause
// has no "by" phrase for the passive repair to move.
func TestThePassiveRepairLeavesAParticleByInPlace(t *testing.T) {
	for _, in := range []string{
		"A keeper that starts and ends before it answers is passed by on the next try (`host.passBy`): the gmux first, then the tmux too.",
		"A keeper that starts and ends with no answer more than once in a row is passed by too, while no program of the host has started (`host.passBy`).",
	} {
		got := FixSelected(in, func(id string) bool { return id == IDPassive })
		assert.Equal(t, in, got, in)
	}
}
