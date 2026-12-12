package agent

import (
	"path/filepath"
	"slices"
	"testing"
)

// TestOfferedPackages: only files Windows lists for the update (leaf and
// name) are added as packages, in a stable order.
func TestOfferedPackages(t *testing.T) {
	leaves := map[string][]string{
		"leaf-b": {filepath.Join("1", "ndp481-kb1.cab"), filepath.Join("2", "evil.cab")},
		"leaf-a": {filepath.Join("3", "NDP48-KB1.cab")},
		"":       {filepath.Join("4", "other.msu")},
	}
	offered := map[string]bool{
		OfferedKey("LEAF-B", "NDP481-KB1.CAB"): true,
		OfferedKey("leaf-a", "ndp48-kb1.cab"):  true,
		OfferedKey("leaf-a", "other.msu"):      true, // listed under another leaf
	}
	got := offeredPackages(leaves, offered)
	want := []string{filepath.Join("3", "NDP48-KB1.cab"), filepath.Join("1", "ndp481-kb1.cab")}
	if !slices.Equal(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}
}
