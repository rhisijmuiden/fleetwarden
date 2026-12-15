package server

import (
	"encoding/json"
	"testing"

	"github.com/rhisijmuiden/fleetwarden/internal/epm"
	"github.com/rhisijmuiden/fleetwarden/internal/store"
)

// The Remote Desktop, Defender and local group steps make configurations
// that pass the same checks as configurations made by hand.
func TestStandaloneStepsValidate(t *testing.T) {
	answers := map[string]json.RawMessage{
		"remoteDesktop": json.RawMessage(`{"enabled":true,"requireNla":true,"users":["anna","AzureAD\\bob@contoso.com"],"allowFrom":"LocalSubnet, 10.8.0.0/24","profiles":["private","domain"]}`),
		"defender": json.RawMessage(`{"realtime":true,"behavior":true,"scanDownloads":true,"scriptScanning":true,"pua":"block","cloudLevel":"high","networkProtection":"block",
			"scanDay":"daily","scanType":"quick","scanTime":"12:30","updateFirst":true,"catchUp":true,"scanArchives":true,"scanRemovable":true,"updateHours":4,"lockLocal":true,
			"excludePaths":["C:\\Data","%ProgramData%\\App\\cache"],"excludeExtensions":["log"],"excludeProcesses":["C:\\Program Files\\App\\app.exe"]}`),
		"admins": json.RawMessage(`{"members":["beheer"],"groups":[{"group":"eventLogReaders","members":["anna"]},{"group":"custom","name":"Kassa","members":["kassa1"]}]}`),
	}
	out, err := epm.Compile("windows", epm.KindWorkstation, answers, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(out) != 5 {
		t.Fatalf("compiled %d configurations", len(out))
	}
	for _, c := range out {
		cfg := store.Configuration{Name: "x · " + c.Label, Type: c.Type, Platform: "windows", Settings: c.Settings}
		if bad := validateConfig(&cfg); bad != "" {
			t.Errorf("%s: %s (%s)", c.Key(), bad, c.Settings)
		}
	}
}
