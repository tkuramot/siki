// Package project resolves which project a command acts on and ties its
// siki.yaml to its state directory (§7, §8).
package project

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/tkuramot/siki/internal/config"
	"github.com/tkuramot/siki/internal/name"
)

// ConfigFile is the name of a project's configuration file.
const ConfigFile = "siki.yaml"

// Project is a resolved project: its configuration and where its state lives.
type Project struct {
	Config     *config.Config
	ConfigPath string // absolute path of siki.yaml
	StateDir   StateDir
}

// Dir is the directory of siki.yaml, where pipelines run.
func (p *Project) Dir() string { return filepath.Dir(p.ConfigPath) }

// PipelineCommand returns the pipeline command as run starts it in Dir: a
// relative path in its first word is resolved against Dir, and a bare name is
// left to be found in PATH (§6.1).
func (p *Project) PipelineCommand() []string {
	cmd := slices.Clone(p.Config.Pipeline)
	if strings.Contains(cmd[0], "/") && !filepath.IsAbs(cmd[0]) {
		cmd[0] = filepath.Join(p.Dir(), cmd[0])
	}
	return cmd
}

// StateHome returns the directory holding every project's state:
// $XDG_STATE_HOME/siki, by default ~/.local/state/siki.
func StateHome(getenv func(string) string) (string, error) {
	if dir := getenv("XDG_STATE_HOME"); dir != "" {
		return filepath.Join(dir, "siki"), nil
	}
	home := getenv("HOME")
	if home == "" {
		return "", errors.New("neither XDG_STATE_HOME nor HOME is set")
	}
	return filepath.Join(home, ".local", "state", "siki"), nil
}

// Names returns the projects that --project can name: the state directories
// in stateHome that record a siki.yaml, sorted by name.
func Names(stateHome string) ([]string, error) {
	entries, err := os.ReadDir(stateHome)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("list projects: %w", err)
	}
	var names []string
	for _, e := range entries {
		if !e.IsDir() || !name.Valid(e.Name()) {
			continue
		}
		if path, err := StateDir(filepath.Join(stateHome, e.Name())).readConfigPath(); err == nil && path != "" {
			names = append(names, e.Name())
		}
	}
	return names, nil
}

// Resolve finds the project a command acts on: the one named projectName if
// it is not empty, else the nearest siki.yaml from cwd upward (§7). The
// caller passes --project, falling back to $SIKI_PROJECT.
func Resolve(projectName, cwd, stateHome string) (*Project, error) {
	configPath, err := locate(projectName, cwd, stateHome)
	if err != nil {
		return nil, err
	}
	p, err := load(configPath, stateHome)
	if err != nil {
		return nil, err
	}
	recorded, err := p.StateDir.readConfigPath()
	if err != nil {
		return nil, err
	}
	switch recorded {
	case "":
		return nil, fmt.Errorf("project %s is not initialized; run siki project init in %s", p.Config.Name, p.Dir())
	case p.ConfigPath:
		return p, nil
	default:
		return nil, p.errBelongsElsewhere(recorded)
	}
}

// locate returns the siki.yaml of the named project, or the nearest one from cwd.
func locate(projectName, cwd, stateHome string) (string, error) {
	if projectName == "" {
		return findConfig(cwd)
	}
	if !name.Valid(projectName) {
		return "", fmt.Errorf("project name %q must match [a-z0-9-]+", projectName)
	}
	path, err := StateDir(filepath.Join(stateHome, projectName)).readConfigPath()
	if err != nil {
		return "", err
	}
	if path == "" {
		return "", fmt.Errorf("project %s is not initialized; run siki project init next to its siki.yaml", projectName)
	}
	return path, nil
}

// Init writes a template siki.yaml in dir unless one exists, creates the
// state directory, and records the siki.yaml it belongs to. It refuses when
// the state directory belongs to another siki.yaml, unless force is set (§8).
func Init(dir, stateHome string, force bool) (*Project, error) {
	configPath := filepath.Join(dir, ConfigFile)
	if _, err := os.Stat(configPath); errors.Is(err, fs.ErrNotExist) {
		if err := os.WriteFile(configPath, []byte(template(filepath.Base(dir))), 0o644); err != nil {
			return nil, fmt.Errorf("write %s: %w", configPath, err)
		}
	}
	p, err := load(configPath, stateHome)
	if err != nil {
		return nil, err
	}
	recorded, err := p.StateDir.readConfigPath()
	if err != nil {
		return nil, err
	}
	if recorded != "" && recorded != p.ConfigPath && !force {
		return nil, p.errBelongsElsewhere(recorded)
	}
	if err := p.StateDir.writeConfigPath(p.ConfigPath); err != nil {
		return nil, fmt.Errorf("project %s: %w", p.Config.Name, err)
	}
	return p, nil
}

func load(configPath, stateHome string) (*Project, error) {
	data, err := os.ReadFile(configPath)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", configPath, err)
	}
	cfg, err := config.Parse(data)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", configPath, err)
	}
	return &Project{
		Config:     cfg,
		ConfigPath: configPath,
		StateDir:   StateDir(filepath.Join(stateHome, cfg.Name)),
	}, nil
}

func (p *Project) errBelongsElsewhere(recorded string) error {
	return fmt.Errorf("project %s belongs to %s, not %s; if siki.yaml moved, run siki project init --force next to it",
		p.Config.Name, recorded, p.ConfigPath)
}

// findConfig returns the absolute path of the nearest siki.yaml from dir upward.
func findConfig(dir string) (string, error) {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	for {
		path := filepath.Join(dir, ConfigFile)
		if _, err := os.Stat(path); err == nil {
			return path, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", fmt.Errorf("no %s found here or in any parent directory; use --project or run siki project init", ConfigFile)
		}
		dir = parent
	}
}

func template(dirName string) string {
	return fmt.Sprintf(`name: %s
pipeline: [./pipeline]
milestones: []
resources: []
limits:
  speculation_depth: 1
`, templateName(dirName))
}

// templateName turns a directory name into a valid project name.
func templateName(dirName string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(dirName) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		} else if !strings.HasSuffix(b.String(), "-") {
			b.WriteByte('-')
		}
	}
	if s := strings.Trim(b.String(), "-"); s != "" {
		return s
	}
	return "project"
}
