// Package epm is Endpoint Management: policies that an administrator builds
// with a wizard, step by step (device control, a standard workstation, a
// security baseline, ...). A policy keeps the answers of each step; the
// server compiles them into ordinary configurations (see agentproto
// ConfigItem) and one configuration profile, so agents apply, check and
// repair them like every other configuration.
//
// A step belongs to a module: when that module is switched off, the wizard
// does not offer the step and the server refuses to compile it.
//
// Adding a step: register it in an init function in a file of its own,
// with the same key in web/src/pages/endpoint/steps.tsx.
package epm

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"sync"
)

// Module keys used by the built-in steps.
const (
	ModuleEndpoint = "endpoint-management"
	ModuleSecurity = "security"
	ModuleBrowsers = "browsers"
	ModuleSoftware = "software"
	ModuleServer   = "windows-server"
)

// Device kinds a policy can target. An empty kind targets every device.
const (
	KindWorkstation = "workstation"
	KindServer      = "server"
)

// ValidKind reports whether a policy can target kind.
func ValidKind(kind string) bool {
	return kind == "" || kind == KindWorkstation || kind == KindServer
}

// Output is one configuration a step makes.
type Output struct {
	// Part names the configuration within the step when a step makes more
	// than one (empty for the first); it keeps the same configuration when
	// the policy changes.
	Part     string
	Type     string // an agentproto configuration type
	Settings any
}

// Step is one page of the policy wizard.
type Step struct {
	Key string
	// Label names the step in English in the names of its configurations
	// ("<policy> · <label>"); Labels names the parts of a step that makes
	// more than one.
	Label     string
	Labels    map[string]string
	Module    string
	Platforms []string
	// Kinds limits the step to policies that target these device kinds;
	// empty offers it to every policy.
	Kinds []string
	// Order sets where the step's configurations apply: lower first.
	Order int
	// Compile turns the answers of the step into configurations. It
	// returns ErrInvalid (wrapped) for answers that cannot be used; the
	// server checks the settings of each output again.
	Compile func(platform string, raw json.RawMessage) ([]Output, error)
}

// ErrInvalid marks answers that cannot be used.
var ErrInvalid = errors.New("invalid answers")

var (
	mu    sync.RWMutex
	steps = map[string]Step{}
)

// Register adds a step. It panics on a duplicate key.
func Register(s Step) {
	mu.Lock()
	defer mu.Unlock()
	if _, ok := steps[s.Key]; ok {
		panic("epm: step registered twice: " + s.Key)
	}
	steps[s.Key] = s
}

// Steps returns every step, in order.
func Steps() []Step {
	mu.RLock()
	defer mu.RUnlock()
	out := make([]Step, 0, len(steps))
	for _, s := range steps {
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Order != out[j].Order {
			return out[i].Order < out[j].Order
		}
		return out[i].Key < out[j].Key
	})
	return out
}

// Lookup returns a step by its key.
func Lookup(key string) (Step, bool) {
	mu.RLock()
	defer mu.RUnlock()
	s, ok := steps[key]
	return s, ok
}

// Compiled is one configuration of a policy.
type Compiled struct {
	Step     string
	Label    string
	Part     string
	Type     string
	Settings json.RawMessage
	Order    int
}

// Key identifies the configuration within its policy.
func (c Compiled) Key() string {
	if c.Part == "" {
		return c.Step
	}
	return c.Step + "/" + c.Part
}

// StepError says which step has a problem.
type StepError struct {
	Step string
	Err  error
}

func (e *StepError) Error() string { return e.Step + ": " + e.Err.Error() }
func (e *StepError) Unwrap() error { return e.Err }

// Compile turns the answers of a policy (step key -> answers) into
// configurations for a platform and a device kind ("" for every kind).
// moduleOn tells whether a module is switched on.
func Compile(platform, kind string, answers map[string]json.RawMessage, moduleOn func(string) bool) ([]Compiled, error) {
	var out []Compiled
	keys := make([]string, 0, len(answers))
	for k := range answers {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		s, ok := Lookup(k)
		if !ok {
			return nil, &StepError{k, fmt.Errorf("%w: unknown step", ErrInvalid)}
		}
		if !slices.Contains(s.Platforms, platform) {
			return nil, &StepError{k, fmt.Errorf("%w: not available on %s", ErrInvalid, platform)}
		}
		if len(s.Kinds) > 0 && !slices.Contains(s.Kinds, kind) {
			return nil, &StepError{k, ErrWrongKind}
		}
		if moduleOn != nil && !moduleOn(s.Module) {
			return nil, &StepError{k, ErrModuleOff}
		}
		outs, err := s.Compile(platform, answers[k])
		if err != nil {
			return nil, &StepError{k, err}
		}
		for _, o := range outs {
			raw, err := json.Marshal(o.Settings)
			if err != nil {
				return nil, &StepError{k, err}
			}
			label := s.Label
			if l := s.Labels[o.Part]; l != "" {
				label = l
			}
			out = append(out, Compiled{Step: k, Label: label, Part: o.Part, Type: o.Type, Settings: raw, Order: s.Order})
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Order < out[j].Order })
	return out, nil
}

// ErrWrongKind: the step is not for the device kind the policy targets.
var ErrWrongKind = fmt.Errorf("%w: not for this kind of device", ErrInvalid)

// ErrModuleOff: the step's module is switched off.
var ErrModuleOff = errors.New("the module of this step is switched off")

// decode reads answers strictly.
func decode(raw json.RawMessage, v any) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	return nil
}

func invalid(format string, args ...any) error {
	return fmt.Errorf("%w: "+format, append([]any{ErrInvalid}, args...)...)
}
