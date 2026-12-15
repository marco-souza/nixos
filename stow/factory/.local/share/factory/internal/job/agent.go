package job

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

// AgentRecord describes one agent run, in run/<base>.agent.json.
type AgentRecord struct {
	Base       string `json:"base"`
	Window     string `json:"window,omitempty"`
	Role       string `json:"role,omitempty"`
	Parent     string `json:"parent,omitempty"`
	SessionID  string `json:"sessionId,omitempty"`
	Harness    string `json:"harness,omitempty"`
	Kind       string `json:"kind,omitempty"`
	Output     string `json:"output,omitempty"`
	Assignment string `json:"assignment,omitempty"`
	System     string `json:"system,omitempty"`
	Task       string `json:"task,omitempty"`
	Script     string `json:"script,omitempty"`
	Log        string `json:"log,omitempty"`
	Done       string `json:"done,omitempty"`
	Cwd        string `json:"cwd,omitempty"`
}

// SaveAgentRecord writes a to file through <file>.tmp and a rename.
func SaveAgentRecord(file string, a AgentRecord) error {
	data, err := json.MarshalIndent(a, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(file), 0o750); err != nil {
		return err
	}
	tmp := file + ".tmp"
	if err := os.WriteFile(tmp, append(data, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, file)
}

// LoadAgentRecord reads an agent record.
func LoadAgentRecord(file string) (AgentRecord, error) {
	data, err := os.ReadFile(file)
	if err != nil {
		return AgentRecord{}, err
	}
	var a AgentRecord
	if err := json.Unmarshal(data, &a); err != nil {
		return AgentRecord{}, fmt.Errorf("%s: %w", file, err)
	}
	return a, nil
}

// LatestAgentRecord is the newest record by mtime that match accepts.
func LatestAgentRecord(p Paths, match func(AgentRecord) bool) (AgentRecord, bool) {
	files, _ := filepath.Glob(filepath.Join(p.RunDir, "*.agent.json"))
	var best AgentRecord
	var bestTime int64
	found := false
	for _, f := range files {
		info, err := os.Stat(f)
		if err != nil {
			continue
		}
		a, err := LoadAgentRecord(f)
		if err != nil || !match(a) {
			continue
		}
		if mt := info.ModTime().UnixNano(); !found || mt > bestTime {
			best, bestTime, found = a, mt, true
		}
	}
	return best, found
}
