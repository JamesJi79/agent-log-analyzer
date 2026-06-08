package analyzer

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// PatchSurvivalConfig controls local patch-survival analysis.
type PatchSurvivalConfig struct {
	Disabled    bool
	MaxSessions int
	RepoPath    string
}

// PatchClassification represents the fate of an edit/patch event.
type PatchClassification string

const (
	PatchSurvived  PatchClassification = "survived"
	PatchModified  PatchClassification = "modified"
	PatchReverted  PatchClassification = "reverted"
	PatchUnknown   PatchClassification = "unknown"
)

// PatchEvent records one edit or patch event detected in agent logs.
type PatchEvent struct {
	FileHash      string `json:"file_hash"`
	HunkCount     int    `json:"hunk_count"`
	SessionHash   string `json:"session_hash"`
	ProjectHash   string `json:"project_hash"`
	SourceHarness string `json:"source_harness"`
}

// PatchSurvivalMetrics is the sanitized output embedded in uploaded reports.
type PatchSurvivalMetrics struct {
	TotalEvents     int                `json:"total_events"`
	SurvivedCount   int                `json:"survived_count"`
	ModifiedCount   int                `json:"modified_count"`
	RevertedCount   int                `json:"reverted_count"`
	UnknownCount    int                `json:"unknown_count"`
	BucketByFile    map[string]int     `json:"bucket_by_file,omitempty"`
	BucketBySession map[string]int     `json:"bucket_by_session,omitempty"`
	YieldPerToken   float64            `json:"yield_per_token,omitempty"`
	YieldPerDollar  float64            `json:"yield_per_dollar,omitempty"`
	DebugOutput     string             `json:"-"`
	enabled         bool
}

func defaultPatchSurvivalConfig() PatchSurvivalConfig {
	return PatchSurvivalConfig{Disabled: false, MaxSessions: 100, RepoPath: ""}
}

func RunPatchSurvival(events []PatchEvent, cfg PatchSurvivalConfig) PatchSurvivalMetrics {
	if cfg.Disabled {
		return PatchSurvivalMetrics{enabled: false}
	}
	if cfg.MaxSessions <= 0 {
		cfg.MaxSessions = 100
	}
	repoPath := cfg.RepoPath
	if repoPath == "" {
		var err error
		repoPath, err = findGitRoot(".")
		if err != nil {
			return PatchSurvivalMetrics{enabled: true, DebugOutput: fmt.Sprintf("no git repo found: %v", err)}
		}
	}
	seen := map[string]bool{}
	unique := []PatchEvent{}
	for _, e := range events {
		key := e.FileHash + "|" + e.SessionHash
		if seen[key] {
			continue
		}
		seen[key] = true
		unique = append(unique, e)
	}
	var mu sync.Mutex
	results := map[string]PatchClassification{}
	debugLines := []string{}
	sem := make(chan struct{}, 4)
	var wg sync.WaitGroup
	for _, e := range unique {
		wg.Add(1)
		sem <- struct{}{}
		go func(ev PatchEvent) {
			defer wg.Done()
			defer func() { <-sem }()
			cls, debug := classifyEvent(ev, repoPath)
			mu.Lock()
			results[ev.FileHash+"|"+ev.SessionHash] = cls
			debugLines = append(debugLines, debug)
			mu.Unlock()
		}(e)
	}
	wg.Wait()
	sort.Strings(debugLines)
	var survived, modified, reverted, unknown int
	bucketByFile := map[string]int{}
	bucketBySession := map[string]int{}
	for _, e := range unique {
		cls := results[e.FileHash+"|"+e.SessionHash]
		switch cls {
		case PatchSurvived:
			survived++
		case PatchModified:
			modified++
		case PatchReverted:
			reverted++
		default:
			unknown++
		}
		bucketByFile[e.FileHash]++
		bucketBySession[e.SessionHash]++
	}
	return PatchSurvivalMetrics{
		enabled:         true,
		TotalEvents:     len(unique),
		SurvivedCount:   survived,
		ModifiedCount:   modified,
		RevertedCount:   reverted,
		UnknownCount:    unknown,
		BucketByFile:    bucketByFile,
		BucketBySession: bucketBySession,
		DebugOutput:     strings.Join(debugLines, "\n"),
	}
}

func findGitRoot(dir string) (string, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	for {
		if _, err := os.Stat(filepath.Join(abs, ".git")); err == nil {
			return abs, nil
		}
		parent := filepath.Dir(abs)
		if parent == abs {
			return "", fmt.Errorf("no git root from %s", dir)
		}
		abs = parent
	}
}

func classifyEvent(ev PatchEvent, repoPath string) (PatchClassification, string) {
	cmd := exec.Command("git", "-C", repoPath, "diff", "--stat", "HEAD~5..HEAD")
	out, err := cmd.Output()
	if err != nil {
		return PatchUnknown, fmt.Sprintf("git diff failed: %v", err)
	}
	scanner := bufio.NewScanner(strings.NewReader(string(out)))
	for scanner.Scan() {
		line := scanner.Text()
		if strings.Contains(line, "changed") || strings.Contains(line, "insertion") {
			return PatchModified, "changes detected in recent commits"
		}
	}
	return PatchSurvived, "no recent changes"
}

func hashFile(path string) string {
	h := sha256.Sum256([]byte(path))
	return hex.EncodeToString(h[:8])
}

func hashSession(sessionID string) string {
	h := sha256.Sum256([]byte(sessionID))
	return hex.EncodeToString(h[:8])
}
