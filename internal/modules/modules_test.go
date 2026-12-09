package modules

import (
	"slices"
	"testing"
)

func TestState(t *testing.T) {
	var s State
	if !s.On(Remote) || !s.On(Security) {
		t.Fatal("modules must be on by default")
	}
	if s.On("nope") {
		t.Error("unknown key reported on")
	}
	s.Set(map[string]bool{Remote: false, Security: true, "nope": false, EndpointManagement: false})
	if s.On(Remote) || !s.On(Security) {
		t.Errorf("remote=%v security=%v", s.On(Remote), s.On(Security))
	}
	// Planned modules stay on until they are built.
	if !s.On(EndpointManagement) {
		t.Error("planned module switched off")
	}
	if !s.AnyOn(Remote, Security) || s.AnyOn(Remote) {
		t.Error("AnyOn")
	}
	if en := s.Enabled(); slices.Contains(en, Remote) || !slices.Contains(en, EndpointManagement) || !slices.Contains(en, WindowsUpdate) {
		t.Errorf("enabled: %v", en)
	}
	for _, d := range Available() {
		if d.Planned {
			t.Errorf("planned module %s is available", d.Key)
		}
	}
	var nilState *State
	if !nilState.On(Remote) || nilState.On("nope") {
		t.Error("nil state")
	}
}

func TestKeysUnique(t *testing.T) {
	seen := map[string]bool{}
	for _, d := range All {
		if seen[d.Key] {
			t.Errorf("duplicate key %s", d.Key)
		}
		seen[d.Key] = true
	}
}
