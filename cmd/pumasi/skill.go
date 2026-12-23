//go:build darwin || linux

package main

import (
	"cmp"
	"crypto/sha256"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

//go:embed SKILL.md
var skill string

// skillsFile keeps where the skill was installed and what was written there,
// so that a new build can renew it and leave alone what someone has edited.
func skillsFile() string { return filepath.Join(baseDir(), "skills.json") }

func sum(b []byte) string { return fmt.Sprintf("%x", sha256.Sum256(b)) }

func installedSkills() (map[string]string, error) {
	m := map[string]string{}
	b, err := os.ReadFile(skillsFile())
	if errors.Is(err, os.ErrNotExist) {
		return m, nil
	}
	if err == nil {
		err = json.Unmarshal(b, &m)
	}
	return m, err
}

func saveSkills(m map[string]string) error {
	b, _ := json.MarshalIndent(m, "", "  ")
	if err := os.MkdirAll(baseDir(), 0o700); err != nil {
		return err
	}
	return os.WriteFile(skillsFile(), b, 0o600)
}

const skillUsage = "usage: pumasi skill                    print it\n       pumasi skill install [DIR]      DIR/pumasi/SKILL.md (default: Claude Code's directory for all your projects)\n       pumasi skill update             renew the installed ones"

// runSkill prints the skill, puts it where an agent finds it, or renews it.
func runSkill(args []string) error {
	switch {
	case len(args) == 0:
		fmt.Print(skill)
		return nil
	case args[0] == "install" && len(args) <= 2:
		home, _ := os.UserHomeDir()
		dir := filepath.Join(cmp.Or(os.Getenv("CLAUDE_CONFIG_DIR"), filepath.Join(home, ".claude")), "skills")
		if len(args) == 2 {
			dir = args[1]
		}
		return installSkill(dir)
	case args[0] == "update" && len(args) == 1:
		return updateSkills()
	}
	return errors.New(skillUsage)
}

func installSkill(dir string) error {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	if r, err := filepath.EvalSymlinks(dir); err == nil {
		dir = r // two names of one directory are one place
	}
	p := filepath.Join(dir, "pumasi", "SKILL.md")
	m, err := installedSkills()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(p, []byte(skill), 0o644); err != nil {
		return err
	}
	m[p] = sum([]byte(skill))
	if err := saveSkills(m); err != nil {
		return err
	}
	fmt.Println("wrote", p)
	return nil
}

func updateSkills() error {
	m, err := installedSkills()
	if err != nil {
		return err
	}
	for p, wrote := range m {
		b, err := os.ReadFile(p)
		switch {
		case errors.Is(err, os.ErrNotExist):
			delete(m, p) // removed by hand
		case err != nil:
			return err
		case string(b) == skill:
			m[p] = sum(b)
		case sum(b) != wrote:
			fmt.Printf("%s was edited and is left as it is; `pumasi skill install` writes the new one\n", p)
		default:
			if err := os.WriteFile(p, []byte(skill), 0o644); err != nil {
				return err
			}
			m[p] = sum([]byte(skill))
			fmt.Println("renewed", p)
		}
	}
	return saveSkills(m)
}
