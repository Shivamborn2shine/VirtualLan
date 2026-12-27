package transfer

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
)

const resumeDirName = ".vlan-resume"

// ResumeState persists chunk/pack completion for crash- and pause-safe transfers.
type ResumeState struct {
	mu             sync.Mutex
	path           string
	TransferID     string          `json:"transferId"`
	TotalWorkItems uint32          `json:"totalWorkItems"`
	BytesDone      int64           `json:"bytesDone"`
	Completed      map[uint32]bool `json:"completed"`
	PartPaths      map[int]string  `json:"partPaths"`
	DestPaths      map[int]string  `json:"destPaths"`
	dirty          bool
}

func resumeStatePath(saveDir, transferID string) string {
	return filepath.Join(saveDir, resumeDirName, transferID+".json")
}

// LoadOrCreateResumeState loads an existing resume state file or initializes a new one.
func LoadOrCreateResumeState(saveDir, transferID string, totalWorkItems uint32) (*ResumeState, bool, error) {
	p := resumeStatePath(saveDir, transferID)
	if data, err := os.ReadFile(p); err == nil {
		var rs ResumeState
		if jerr := json.Unmarshal(data, &rs); jerr == nil && rs.TransferID == transferID {
			rs.path = p
			if rs.Completed == nil {
				rs.Completed = make(map[uint32]bool)
			}
			if rs.PartPaths == nil {
				rs.PartPaths = make(map[int]string)
			}
			if rs.DestPaths == nil {
				rs.DestPaths = make(map[int]string)
			}
			return &rs, true, nil
		}
	}

	rs := &ResumeState{
		path:           p,
		TransferID:     transferID,
		TotalWorkItems: totalWorkItems,
		Completed:      make(map[uint32]bool),
		PartPaths:      make(map[int]string),
		DestPaths:      make(map[int]string),
		dirty:          true,
	}
	return rs, false, nil
}

// IsDone returns whether workID is already verified and saved.
func (rs *ResumeState) IsDone(workID uint32) bool {
	rs.mu.Lock()
	defer rs.mu.Unlock()
	return rs.Completed[workID]
}

// MarkDone marks workID complete and adds its byte count.
func (rs *ResumeState) MarkDone(workID uint32, bytes int64) bool {
	rs.mu.Lock()
	defer rs.mu.Unlock()
	if rs.Completed[workID] {
		return false
	}
	rs.Completed[workID] = true
	rs.BytesDone += bytes
	rs.dirty = true
	return true
}

// DoneCount returns number of completed work items.
func (rs *ResumeState) DoneCount() int {
	rs.mu.Lock()
	defer rs.mu.Unlock()
	return len(rs.Completed)
}

// CompletedList returns all completed work IDs.
func (rs *ResumeState) CompletedList() []uint32 {
	rs.mu.Lock()
	defer rs.mu.Unlock()
	out := make([]uint32, 0, len(rs.Completed))
	for k, v := range rs.Completed {
		if v {
			out = append(out, k)
		}
	}
	return out
}

// Bytes returns total verified bytes completed so far.
func (rs *ResumeState) Bytes() int64 {
	rs.mu.Lock()
	defer rs.mu.Unlock()
	return rs.BytesDone
}

// Flush atomically writes resume state to disk if dirty.
func (rs *ResumeState) Flush() error {
	rs.mu.Lock()
	if !rs.dirty {
		rs.mu.Unlock()
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(rs.path), 0o755); err != nil {
		rs.mu.Unlock()
		return err
	}
	data, err := json.Marshal(rs)
	if err != nil {
		rs.mu.Unlock()
		return err
	}
	rs.dirty = false
	target := rs.path
	rs.mu.Unlock()

	tmp := target + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, target)
}

// Delete removes the resume state file once transfer finishes cleanly.
func (rs *ResumeState) Delete() {
	rs.mu.Lock()
	p := rs.path
	rs.mu.Unlock()
	_ = os.Remove(p)
}
