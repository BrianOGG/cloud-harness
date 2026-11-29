package storage

// SessionWorktree is absent for existing, shared and CLI per-run sessions.
type SessionWorktree struct {
	BaseSHA    string `json:"base_sha"`
	Branch     string `json:"branch"`
	Path       string `json:"worktree_path"`
	State      string `json:"state"`
	TestResult string `json:"test_result,omitempty"`
}

func (w SessionWorktree) Closed() bool { return w.State == "merged" || w.State == "discarded" }

// WorktreeOwner identifies the metadata/branch owner. The on-disk binding
// must still be verified before accessing the checkout.
func (r Run) WorktreeOwner() string {
	if r.WorktreePath != "" && r.SessionID != "" && r.WorktreeBranch == "cloud-harness/"+r.SessionID {
		return r.SessionID
	}
	return r.ID
}

func (r Run) WorktreePathOr(shared string) string {
	if r.WorktreePath != "" {
		return r.WorktreePath
	}
	return shared
}
