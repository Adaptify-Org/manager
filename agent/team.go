package agent

import (
	"errors"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strings"
	"time"

	"manager/internal/services"
)

// Agentfile defines one reusable agent without a deployment or an Identity.
// Model drivers require an explicit provider/model and private connection.
// Satisfies: S1.9.1.
type Agentfile struct {
	Volumes     []string `yaml:"volumes,omitempty" json:"volumes,omitempty"`
	Version     int      `yaml:"version" json:"version"`
	Driver      string   `yaml:"driver" json:"driver"`
	PackRepeats bool     `yaml:"pack_repeats,omitempty" json:"pack_repeats,omitempty"`
	Workflow    string   `yaml:"workflow,omitempty" json:"workflow,omitempty"`
	Model       string   `yaml:"model,omitempty" json:"model,omitempty"`
	Timeout     int      `yaml:"timeout_seconds,omitempty" json:"timeout_seconds,omitempty"`
	// Output is the most of one shell command's output an answer shows.
	// Zero keeps Manager's default, services.ShellOutput.
	Output      int                 `yaml:"output_bytes,omitempty" json:"output_bytes,omitempty"`
	Skills      map[string]string   `yaml:"skills" json:"skills,omitempty"`
	Permissions []string            `yaml:"permissions" json:"permissions,omitempty"`
	MCP         map[string][]string `yaml:"mcp" json:"mcp,omitempty"`
}

type Role struct {
	Brief       string   `yaml:"brief" json:"brief"`
	Permissions []string `yaml:"permissions" json:"permissions,omitempty"`
}

type Network struct {
	Services []string `yaml:"services" json:"services"`
}

type Actor struct {
	Strategy  string `yaml:"strategy,omitempty" json:"strategy,omitempty"`
	Timeout   string `yaml:"timeout,omitempty" json:"timeout,omitempty"`
	Instances bool   `yaml:"instances,omitempty" json:"instances,omitempty"`

	Volumes    []string  `yaml:"volumes,omitempty" json:"volumes,omitempty"`
	Limits     *Limits   `yaml:"limits,omitempty" json:"limits,omitempty"`
	Identity   string    `yaml:"identity" json:"identity"`
	Role       string    `yaml:"role" json:"role"`
	Connection string    `yaml:"connection,omitempty" json:"connection,omitempty"`
	Agentfile  string    `yaml:"agentfile" json:"agentfile,omitempty"`
	Driver     string    `yaml:"driver" json:"driver,omitempty"`
	Networks   []string  `yaml:"networks" json:"networks,omitempty"`
	Agent      Agentfile `yaml:"-" json:"agent"`
}

// boundActor is the form in which approval keys hash an Actor: the names
// an Actor had when approvals were first remembered. It keeps
// runner_instances, because hashing the new name would change every key
// and lose each remembered approval. Go converts an Actor to it only while
// both list the same fields, so a field added to Actor must be added here.
type boundActor struct {
	Strategy  string `json:"strategy,omitempty"`
	Timeout   string `json:"timeout,omitempty"`
	Instances bool   `json:"runner_instances,omitempty"`

	Volumes    []string  `json:"volumes,omitempty"`
	Limits     *Limits   `json:"limits,omitempty"`
	Identity   string    `json:"identity"`
	Role       string    `json:"role"`
	Connection string    `json:"connection,omitempty"`
	Agentfile  string    `json:"agentfile,omitempty"`
	Driver     string    `json:"driver,omitempty"`
	Networks   []string  `json:"networks,omitempty"`
	Agent      Agentfile `json:"agent"`
}

// Bound answers the Actor in the form approval keys hash.
func (a Actor) Bound() any { return boundActor(a) }

// Lifetime governs an attached Docker Agent between requests. The Agentfile
// and limits independently control the duration of a request.
// Satisfies: S1.3.2.
func (a Actor) Lifetime() string {
	if a.Strategy == "" {
		return "always"
	}
	return a.Strategy
}

func (a Actor) validateLifetime() error {
	if a.Agent.Driver != "docker-agent" && (a.Strategy != "" || a.Timeout != "") {
		return errors.New("strategy and timeout require docker-agent")
	}
	switch a.Lifetime() {
	case "always", "on-demand":
		if a.Timeout != "" {
			return errors.New("timeout requires strategy idle")
		}
	case "idle":
		if d, err := time.ParseDuration(a.Timeout); err != nil || d <= 0 {
			return errors.New("idle requires a positive timeout such as 30m")
		}
	default:
		return errors.New("expected strategy always, on-demand or idle")
	}
	return nil
}

// Team holds registrations only. Start is a request for this invocation.
type Team struct {
	Limits      *Limits             `yaml:"limits,omitempty" json:"limits,omitempty"`
	Roles       map[string]Role     `yaml:"roles" json:"roles"`
	Identities  map[string]struct{} `yaml:"identities" json:"identities"`
	Assignments map[string][]string `yaml:"assignments" json:"assignments"`
	Networks    map[string]Network  `yaml:"networks" json:"networks"`
	Actors      map[string]Actor    `yaml:"actors" json:"actors"`
}

// NewTeam allocates an empty registry of definitions.
func NewTeam() Team {
	return Team{
		Roles:       make(map[string]Role),
		Identities:  make(map[string]struct{}),
		Assignments: make(map[string][]string),
		Networks:    make(map[string]Network),
		Actors:      make(map[string]Actor),
	}
}

// Names appear in paths, labels and history: 63 characters, as a DNS
// label, hold any real one. A provider prefix of 32 characters and a model
// ID of 128 hold any an engine lists.
var namePattern = regexp.MustCompile("^[a-zA-Z0-9][a-zA-Z0-9_-]{0,62}$")

// ValidName reports whether name may name an Actor.
func ValidName(name string) bool { return namePattern.MatchString(name) }

var modelPattern = regexp.MustCompile("^[a-z][a-z0-9_-]{0,31}/[a-zA-Z0-9][a-zA-Z0-9_.-]{0,127}$")

func checkNames[V any](kind string, names map[string]V) error {
	for name := range names {
		if !namePattern.MatchString(name) {
			return fmt.Errorf("invalid %s name %q", kind, name)
		}
	}
	return nil
}

func permissions(names []string) error {
	for _, p := range names {
		if p != "skills.read" && p != "mcp.call" {
			return fmt.Errorf("unsupported permission %q", p)
		}
	}
	return nil
}

// ModelTask reports whether Manager can start this Actor to answer a question.
func (a Agentfile) ModelTask() bool {
	return a.Driver == "docker-agent" || a.Driver == "claude-code" || a.Driver == "codex-cli"
}

// A client must never silently select a different provider for an Actor.
func (a Agentfile) validModel() bool {
	if !a.ModelTask() {
		return a.Model == ""
	}
	if !ValidModel(a.Model) {
		return false
	}
	provider, _, _ := strings.Cut(a.Model, "/")
	switch a.Driver {
	case "claude-code":
		return provider == "anthropic"
	case "codex-cli":
		return provider == "openai"
	default:
		return true
	}
}

// EffectiveWorkflow resolves omitted settings, including existing registrations.
// A workflow guides a model; it does not select a driver or grant access.
// Satisfies: S1.9.4.
func (a Agentfile) EffectiveWorkflow() string {
	if a.ModelTask() && a.Workflow == "" {
		return "freehand"
	}
	return a.Workflow
}

// ValidModel accepts the same native provider/model syntax in an
// Agentfile and a private Docker Agent model selection.
func ValidModel(model string) bool { return modelPattern.MatchString(model) }

func (a Agentfile) validate() error {
	if a.Version != 1 || !a.ModelTask() && !slices.Contains([]string{"echo", "cortexos", "mcp", "harness"}, a.Driver) {
		return errors.New("expected Agentfile version 1 and driver docker-agent, claude-code, codex-cli, cortexos, mcp, harness or echo")
	}
	if !a.validModel() {
		return errors.New("model drivers require a matching provider/model; other drivers cannot set model")
	}
	if a.Workflow != "" && (!a.ModelTask() || a.Workflow != "freehand" && a.Workflow != "direct") {
		return errors.New("workflow requires a model driver and must be freehand or direct")
	}
	if a.PackRepeats && a.EffectiveWorkflow() != "freehand" {
		return errors.New("pack_repeats requires the freehand workflow")
	}
	if a.Timeout < 0 || int64(a.Timeout) > math.MaxInt64/int64(time.Second) || ((a.Driver == "echo" || a.Driver == "mcp" || a.Driver == "harness") && a.Timeout != 0) {
		return errors.New("timeout_seconds must be positive, within a Go duration, for a task driver")
	}
	// The tool server holds up to three times this for each command, so
	// it takes the bound of one request.
	if a.Output < 0 || a.Output > services.RequestLimit || a.Output != 0 && !a.ModelTask() {
		return fmt.Errorf("output_bytes must be between 1 and %d for a docker-agent driver", services.RequestLimit)
	}
	if a.ModelTask() || a.Driver == "mcp" || a.Driver == "harness" {
		if len(a.Skills) != 0 || slices.Contains(a.Permissions, "skills.read") {
			return errors.New("model clients only support Manager messaging")
		}
		for service := range a.MCP {
			if service != "manager" {
				return errors.New("model clients only support Manager messaging")
			}
		}
	} else if a.Driver != "echo" && (len(a.Permissions)+len(a.Skills)+len(a.MCP) != 0) {
		return errors.New("task drivers cannot grant Manager tools or skills")
	}
	if err := permissions(a.Permissions); err != nil {
		return err
	}
	if err := checkNames("skill", a.Skills); err != nil {
		return err
	}
	for name, body := range a.Skills {
		if strings.TrimSpace(body) == "" {
			return fmt.Errorf("empty skill %q", name)
		}
	}
	if tools := a.MCP["manager"]; slices.Contains(tools, "split") &&
		(!slices.Contains(tools, "shell") || (a.Driver != "claude-code" && a.Driver != "codex-cli")) {
		return errors.New("manager.split requires a native client with manager.shell")
	}
	if slices.Contains(a.MCP["manager"], "shell") && !a.ModelTask() {
		return errors.New("manager.shell requires a model task")
	}
	// A native harness is launched by the operator. Neither an Agentfile
	// nor a peer can grant host access, choose a login or wake it.
	if a.Driver == "harness" {
		tools := a.MCP["manager"]
		if !slices.Contains(tools, "inbox") || !slices.Contains(tools, "board") {
			return errors.New("harness requires manager.board and manager.inbox")
		}
		for _, tool := range tools {
			if !slices.Contains([]string{"list", "request", "board", "inbox"}, tool) {
				return errors.New("harness allows board, inbox, list and request only")
			}
		}
	} else if slices.Contains(a.MCP["manager"], "inbox") && !a.ModelTask() {
		return errors.New("manager.inbox requires a model task")
	}
	if tools := a.MCP["manager"]; slices.Contains(tools, "board") && !slices.Contains(tools, "inbox") {
		return errors.New("manager.board requires manager.inbox")
	}
	if tools := a.MCP["manager"]; slices.Contains(tools, "request") && slices.Contains(tools, "send") {
		return errors.New("choose manager.request for approval or manager.send for direct access")
	}
	for service, tools := range a.MCP {
		if !services.HasService(service) || len(tools) == 0 {
			return fmt.Errorf("unknown or empty service %q", service)
		}
		for _, tool := range tools {
			if !services.HasTool(service, tool) {
				return fmt.Errorf("unknown tool %s.%s", service, tool)
			}
		}
	}
	return nil
}

// Validate checks a complete team including assignments and dormant Actors.
func (c Compose) Validate() error {
	if err := c.Limits.validate(); err != nil {
		return err
	}
	if c.Version != 1 {
		return errors.New("expected Compose version 1")
	}
	for _, err := range []error{
		checkNames("role", c.Roles), checkNames("identity", c.Identities),
		checkNames("network", c.Networks), checkNames("actor", c.Actors),
	} {
		if err != nil {
			return err
		}
	}
	for name, role := range c.Roles {
		if strings.TrimSpace(role.Brief) == "" {
			return fmt.Errorf("role %q needs a brief", name)
		}
		if err := permissions(role.Permissions); err != nil {
			return fmt.Errorf("role %s: %w", name, err)
		}
	}
	for id, roles := range c.Assignments {
		if _, ok := c.Identities[id]; !ok {
			return fmt.Errorf("unknown identity %q", id)
		}
		for _, role := range roles {
			if _, ok := c.Roles[role]; !ok {
				return fmt.Errorf("unknown role %q for %s", role, id)
			}
		}
	}
	for name, network := range c.Networks {
		for _, svc := range network.Services {
			if !services.HasService(svc) {
				return fmt.Errorf("network %s: unknown host service %q", name, svc)
			}
		}
	}
	for name, a := range c.Actors {
		if err := a.validateLifetime(); err != nil {
			return fmt.Errorf("actor %s: %w", name, err)
		}
		if a.Instances && !a.Agent.ModelTask() {
			return fmt.Errorf("actor %s: instances requires a model driver", name)
		}
		if err := a.Limits.validate(); err != nil {
			return fmt.Errorf("actor %s: %w", name, err)
		}
		if a.Limits != nil && !a.Agent.ModelTask() && a.Agent.Driver != "cortexos" {
			return fmt.Errorf("actor %s: limits require a task driver", name)
		}
		if !slices.Contains(c.Assignments[a.Identity], a.Role) {
			return fmt.Errorf("actor %s: %s is not assigned role %s", name, a.Identity, a.Role)
		}
		for _, network := range a.Networks {
			if _, ok := c.Networks[network]; !ok {
				return fmt.Errorf("actor %s: unknown network %q", name, network)
			}
		}
		if err := a.Agent.validate(); err != nil {
			return fmt.Errorf("actor %s: %w", name, err)
		}
		if err := a.ValidateVolumes(a.Volumes); err != nil {
			return fmt.Errorf("actor %s: %w", name, err)
		}
		if a.Agent.ModelTask() || a.Agent.Driver == "cortexos" {
			if !namePattern.MatchString(a.Connection) {
				return fmt.Errorf("actor %s: expected one named connection", name)
			}
		} else if a.Connection != "" {
			return fmt.Errorf("actor %s: %s cannot use a connection", name, a.Agent.Driver)
		}
		if a.Agent.Driver == "cortexos" && len(a.Networks) != 0 {
			return fmt.Errorf("actor %s: this driver cannot use Manager networks", name)
		}
		if a.Agent.Driver == "cortexos" && a.Role != "goldfish" {
			return fmt.Errorf("actor %s: only the CortexOS goldfish review type is supported", name)
		}
	}
	for _, name := range c.Start {
		if a, ok := c.Actors[name]; !ok {
			return fmt.Errorf("cannot start unknown actor %q", name)
		} else if a.Agent.Driver == "harness" {
			return fmt.Errorf("use manager actor for %s, remove it from start", name)
		} else if a.Agent.Driver == "mcp" {
			return fmt.Errorf("use manager mcp %s from the client, remove it from start", name)
		} else if a.Agent.Driver != "echo" && a.Agent.Driver != "docker-agent" {
			return fmt.Errorf("actor %s takes tasks with manager run, remove it from start", name)
		}
	}
	return nil
}
