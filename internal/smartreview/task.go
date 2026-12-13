// Package smartreview holds the SMART review AI task.
package smartreview

import "github.com/giovi321/panopticon/internal/ai"

// Task is the name of the AI task. It is registered with the router in
// package ai, with the share key below and a need for an answer in the call.
const Task = ai.TaskSmartReview

// Setting keys of the task.
const (
	// CapShareKey is the share of a target's daily cap the task may
	// spend. It does not limit a target without a daily cap (for example an
	// ssh-agent target whose runner reports no cost).
	CapShareKey = "ai.tasks.smart-review.cap_share"
	// ModelKey is the model hint sent with a review; empty uses the target's own.
	ModelKey = "ai.tasks.smart-review.model"
)

const (
	// SeedMetaKey marks a database whose task list was seeded or already had one.
	SeedMetaKey = "ai_task_seeded_smart_review"
	// SeedTarget is the id of the target the list is seeded with.
	SeedTarget = "claudecode"
)

// TaskStore is the part of the store Seed uses.
type TaskStore interface {
	MetaDone(key string) (bool, error)
	SetMeta(key, value string) error
	TaskTargets() (map[string][]string, error)
	PutTaskTargets(task string, ids []string, actor, via string) error
}

// Seed gives the task the target SeedTarget once per database. It does
// nothing when the key is set. A task that already has targets is left alone
// and the key is set. Without a target of that id in targetIDs nothing is
// stored and the key stays unset, so a target that appears later seeds the list.
func Seed(st TaskStore, targetIDs []string) error {
	if done, err := st.MetaDone(SeedMetaKey); err != nil || done {
		return err
	}
	lists, err := st.TaskTargets()
	if err != nil {
		return err
	}
	if len(lists[Task]) == 0 {
		found := false
		for _, id := range targetIDs {
			found = found || id == SeedTarget
		}
		if !found {
			return nil
		}
		if err := st.PutTaskTargets(Task, []string{SeedTarget}, "panopticon", "cli"); err != nil {
			return err
		}
	}
	return st.SetMeta(SeedMetaKey, "1")
}
