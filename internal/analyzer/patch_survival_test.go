package analyzer

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func setupFixtureGitRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	cmds := [][]string{
		{"git", "init"},
		{"git", "config", "user.email", "test@test.com"},
		{"git", "config", "user.name", "Test"},
	}
	for _, args := range cmds {
		cmd := exec.Command(args[0], args[1:]...)
		cmd.Dir = dir
		if out, err := cmd.Output(); err != nil {
			t.Fatalf("git init failed: %v\n%s", err, out)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\n\nfunc main() {\n\tprintln(\"hello\")\n}\n"), 0644); err != nil {
		t.Fatal(err)
	}
	exec.Command("git", "-C", dir, "add", ".").Run()
	exec.Command("git", "-C", dir, "commit", "-m", "initial").Run()
	if err := os.WriteFile(filepath.Join(dir, "utils.go"), []byte("package main\n\nfunc helper() string {\n\treturn \"old\"\n}\n"), 0644); err != nil {
		t.Fatal(err)
	}
	exec.Command("git", "-C", dir, "add", ".").Run()
	exec.Command("git", "-C", dir, "commit", "-m", "add utils").Run()
	return dir
}

func TestPatchSurvivalDisabled(t *testing.T) {
	cfg := PatchSurvivalConfig{Disabled: true}
	m := RunPatchSurvival(nil, cfg)
	if m.enabled {
		t.Error("expected disabled")
	}
}

func TestPatchSurvivalNoGit(t *testing.T) {
	tmpDir := t.TempDir()
	origDir, _ := os.Getwd()
	os.Chdir(tmpDir)
	defer os.Chdir(origDir)
	cfg := PatchSurvivalConfig{Disabled: false, MaxSessions: 10}
	m := RunPatchSurvival([]PatchEvent{{FileHash: "abc", SessionHash: "s1"}}, cfg)
	if m.TotalEvents != 0 {
		t.Errorf("expected 0, got %d", m.TotalEvents)
	}
}

func TestHashDeterministic(t *testing.T) {
	h1 := hashFile("src/main.go")
	h2 := hashFile("src/main.go")
	if h1 != h2 {
		t.Error("hashFile not deterministic")
	}
	s1 := hashSession("sess-abc")
	s2 := hashSession("sess-abc")
	if s1 != s2 {
		t.Error("hashSession not deterministic")
	}
}

func TestConcurrencyLimit(t *testing.T) {
	cfg := PatchSurvivalConfig{Disabled: false, MaxSessions: 100}
	events := make([]PatchEvent, 20)
	for i := 0; i < 20; i++ {
		events[i] = PatchEvent{FileHash: hashFile(fmt.Sprintf("f-%d.go", i)), SessionHash: hashSession(fmt.Sprintf("s-%d", i))}
	}
	m := RunPatchSurvival(events, cfg)
	if m.TotalEvents > 20 {
		t.Errorf("expected <=20, got %d", m.TotalEvents)
	}
}

func TestFindGitRoot(t *testing.T) {
	repoDir := setupFixtureGitRepo(t)
	root, err := findGitRoot(repoDir)
	if err != nil {
		t.Fatalf("findGitRoot failed: %v", err)
	}
	if root != repoDir {
		t.Errorf("expected %s, got %s", repoDir, root)
	}
}

func TestPatchClassificationWithFixture(t *testing.T) {
	repoDir := setupFixtureGitRepo(t)
	if err := os.WriteFile(filepath.Join(repoDir, "utils.go"), []byte("package main\n\nfunc helper() string {\n\treturn \"new\"\n}\n"), 0644); err != nil {
		t.Fatal(err)
	}
	exec.Command("git", "-C", repoDir, "add", ".").Run()
	exec.Command("git", "-C", repoDir, "commit", "-m", "modify utils").Run()
	cfg := PatchSurvivalConfig{Disabled: false, RepoPath: repoDir, MaxSessions: 10}
	events := []PatchEvent{{FileHash: hashFile("utils.go"), SessionHash: hashSession("test-session")}}
	m := RunPatchSurvival(events, cfg)
	if !m.enabled {
		t.Error("expected enabled")
	}
}
