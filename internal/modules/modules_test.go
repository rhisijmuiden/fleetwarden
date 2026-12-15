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
	s.Set(map[string]bool{Remote: false, Security: true, "nope": false, MacOS: false})
	if s.On(Remote) || !s.On(Security) {
		t.Errorf("remote=%v security=%v", s.On(Remote), s.On(Security))
	}
	// Planned modules stay on until they are built.
	if !s.On(MacOS) {
		t.Error("planned module switched off")
	}
	if !s.AnyOn(Remote, Security) || s.AnyOn(Remote) {
		t.Error("AnyOn")
	}
	if en := s.Enabled(); slices.Contains(en, Remote) || !slices.Contains(en, MacOS) || !slices.Contains(en, WindowsUpdate) {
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

func TestDefaultOff(t *testing.T) {
	var s State
	if s.On(Intune) || !IsDefaultOff(Intune) || IsDefaultOff(Remote) {
		t.Fatal("intune must be off by default")
	}
	if slices.Contains(s.Enabled(), Intune) {
		t.Error("intune listed as enabled")
	}
	var nilState *State
	if nilState.On(Intune) {
		t.Error("nil state: intune on")
	}
	// A stored false for a default-off module changes nothing.
	s.Set(map[string]bool{Intune: false})
	if s.On(Intune) {
		t.Error("intune on after false")
	}
	s.Set(map[string]bool{Intune: true, Remote: false})
	if !s.On(Intune) || s.On(Remote) || !s.On(Security) {
		t.Errorf("intune=%v remote=%v security=%v", s.On(Intune), s.On(Remote), s.On(Security))
	}
	if !slices.Contains(s.Enabled(), Intune) {
		t.Error("intune not listed as enabled")
	}
	// A stored true for a normal module is a no-op.
	s.Set(map[string]bool{Remote: true})
	if !s.On(Remote) || s.On(Intune) {
		t.Error("reset")
	}
}

func TestOverrides(t *testing.T) {
	on := map[string]bool{}
	for _, d := range Available() {
		on[d.Key] = !d.DefaultOff
	}
	if got := Overrides(func(k string) bool { return on[k] }); len(got) != 0 {
		t.Errorf("defaults stored: %v", got)
	}
	on[Remote], on[Intune] = false, true
	got := Overrides(func(k string) bool { return on[k] })
	if len(got) != 2 || got[Remote] || !got[Intune] {
		t.Errorf("overrides: %v", got)
	}
}
