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

// Project is a resolved project: its name, its siki.yaml, and where its
// state lives. Its configuration is read only by the commands that need it
// (ReadConfig, §8).
type Project struct {
	Name       string
	ConfigPath string // absolute path of siki.yaml
	StateDir   StateDir
}

// Dir is the directory of siki.yaml, where pipelines run.
func (p *Project) Dir() string { return filepath.Dir(p.ConfigPath) }

// ReadConfig parses siki.yaml. It fails if the file now names another project,
// since the state directory belongs to the name it was resolved by.
func (p *Project) ReadConfig() (*config.Config, error) {
	cfg, err := parseConfig(p.ConfigPath)
	if err != nil {
		return nil, err
	}
	if cfg.Name != p.Name {
		return nil, fmt.Errorf("%s names project %s, not %s; restore name: %s to keep project %s, or run siki project init next to it to start project %s",
			p.ConfigPath, cfg.Name, p.Name, p.Name, p.Name, cfg.Name)
	}
	return cfg, nil
}

// PipelineCommand returns the pipeline command of cfg as run starts it in Dir:
// a relative path in its first word is resolved against Dir, and a bare name
// is left to be found in PATH (§6.1).
func (p *Project) PipelineCommand(cfg *config.Config) []string {
	cmd := slices.Clone(cfg.Pipeline)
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
	if projectName != "" {
		return resolveNamed(projectName, stateHome)
	}
	configPath, err := findConfig(cwd)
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
		return nil, fmt.Errorf("project %s is not initialized; run siki project init in %s", p.Name, p.Dir())
	case p.ConfigPath:
		return p, nil
	default:
		return nil, p.errBelongsElsewhere(recorded)
	}
}

// resolveNamed resolves a project by name from its config-path alone. It does
// not parse siki.yaml, so a human's half-saved edit cannot fail a pipeline (§8).
func resolveNamed(projectName, stateHome string) (*Project, error) {
	if !name.Valid(projectName) {
		return nil, fmt.Errorf("project name %q must match [a-z0-9-]+", projectName)
	}
	dir := StateDir(filepath.Join(stateHome, projectName))
	path, err := dir.readConfigPath()
	if err != nil {
		return nil, err
	}
	if path == "" {
		return nil, fmt.Errorf("project %s is not initialized; run siki project init next to its siki.yaml", projectName)
	}
	return &Project{Name: projectName, ConfigPath: path, StateDir: dir}, nil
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
		return nil, fmt.Errorf("project %s: %w", p.Name, err)
	}
	return p, nil
}

// load parses siki.yaml for its name and returns the project it names.
func load(configPath, stateHome string) (*Project, error) {
	cfg, err := parseConfig(configPath)
	if err != nil {
		return nil, err
	}
	return &Project{
		Name:       cfg.Name,
		ConfigPath: configPath,
		StateDir:   StateDir(filepath.Join(stateHome, cfg.Name)),
	}, nil
}

func parseConfig(configPath string) (*config.Config, error) {
	data, err := os.ReadFile(configPath)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", configPath, err)
	}
	cfg, err := config.Parse(data)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", configPath, err)
	}
	return cfg, nil
}

func (p *Project) errBelongsElsewhere(recorded string) error {
	return fmt.Errorf("project %s belongs to %s, not %s; if siki.yaml moved, run siki project init --force next to it",
		p.Name, recorded, p.ConfigPath)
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
