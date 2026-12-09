package agent

// Parsing of the Windows BIOS scripts. It lives outside the windows build
// so the tests run on every platform.

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/rhisijmuiden/fleetwarden/internal/agentproto"
)

// stringList accepts a JSON array, a single string (PowerShell 5.1 turns a
// one-element array into its element in some cases) or null.
type stringList []string

func (l *stringList) UnmarshalJSON(b []byte) error {
	b = bytes.TrimSpace(b)
	if len(b) == 0 || string(b) == "null" {
		*l = nil
		return nil
	}
	if b[0] == '"' {
		var s string
		if err := json.Unmarshal(b, &s); err != nil {
			return err
		}
		*l = []string{s}
		return nil
	}
	if b[0] == '{' {
		// {"value":[...],"Count":n} from an array PowerShell wrapped.
		var w struct {
			Value []string `json:"value"`
		}
		if err := json.Unmarshal(b, &w); err != nil {
			return err
		}
		*l = w.Value
		return nil
	}
	var s []string
	if err := json.Unmarshal(b, &s); err != nil {
		return err
	}
	*l = s
	return nil
}

type winBIOSSetting struct {
	Name    string     `json:"name"`
	Value   string     `json:"value"`
	Options stringList `json:"options"`
	RO      bool       `json:"ro"`
}

// winBIOSSettings accepts the settings as an array or one object.
type winBIOSSettings []winBIOSSetting

func (l *winBIOSSettings) UnmarshalJSON(b []byte) error {
	b = bytes.TrimSpace(b)
	if len(b) == 0 || string(b) == "null" {
		return nil
	}
	if b[0] == '{' {
		var s winBIOSSetting
		if err := json.Unmarshal(b, &s); err != nil {
			return err
		}
		*l = winBIOSSettings{s}
		return nil
	}
	var s []winBIOSSetting
	err := json.Unmarshal(b, &s)
	*l = s
	return err
}

type winBIOS struct {
	Errors    stringList      `json:"errors"`
	Vendor    string          `json:"vendor"`
	Interface string          `json:"interface"`
	Admin     *bool           `json:"admin"`
	PowerOn   *bool           `json:"poweron"`
	Min       int             `json:"min"`
	Max       int             `json:"max"`
	First     bool            `json:"first"`
	Settings  winBIOSSettings `json:"settings"`
}

// lastJSONLine returns the last line of the output that looks like JSON;
// vendor providers sometimes write warnings first.
func lastJSONLine(out []byte) []byte {
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if l := strings.TrimSpace(lines[i]); strings.HasPrefix(l, "{") {
			return []byte(l)
		}
	}
	return nil
}

func parseWinBIOS(out []byte) (agentproto.BIOSReport, error) {
	line := lastJSONLine(out)
	if line == nil {
		return agentproto.BIOSReport{}, fmt.Errorf("bios status: no output: %s", truncate(string(out), 200))
	}
	var w winBIOS
	if err := json.Unmarshal(line, &w); err != nil {
		return agentproto.BIOSReport{}, fmt.Errorf("bios status: %w", err)
	}
	rep := agentproto.BIOSReport{Vendor: w.Vendor, Errors: w.Errors, Settings: []agentproto.BIOSSetting{}}
	switch w.Interface {
	case agentproto.BIOSInterfaceDell, agentproto.BIOSInterfaceHP, agentproto.BIOSInterfaceLenovo:
		rep.Interface = w.Interface
		rep.AdminPassword, rep.PowerOnPassword = w.Admin, w.PowerOn
		rep.PasswordMinLength, rep.PasswordMaxLength = max(w.Min, 0), max(w.Max, 0)
		rep.CanSetFirst = w.First
	}
	seen := map[string]bool{}
	for _, s := range w.Settings {
		name := strings.TrimSpace(s.Name)
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		var opts []string
		for _, o := range s.Options {
			if o = strings.TrimSpace(o); o != "" {
				opts = append(opts, o)
			}
		}
		value := strings.TrimSpace(s.Value)
		// HP marks the current value of a list with a star in Value
		// ("Disable,*Enable") when CurrentValue is empty.
		if len(opts) == 0 && (strings.Contains(value, ",*") || strings.HasPrefix(value, "*")) {
			for _, o := range strings.Split(value, ",") {
				if strings.HasPrefix(o, "*") {
					value = strings.TrimPrefix(o, "*")
				}
				opts = append(opts, strings.TrimPrefix(o, "*"))
			}
		}
		rep.Settings = append(rep.Settings, agentproto.BIOSSetting{Name: name, Value: value, Options: opts, ReadOnly: s.RO})
	}
	return rep, nil
}

// BIOSResult is the outcome of a BIOS password or settings change.
type BIOSResult struct {
	OK      bool   `json:"ok"`
	Code    string `json:"code"`
	Message string `json:"message"`
	// Results are the outcomes per setting of a settings change.
	Results []agentproto.BIOSSettingResult `json:"results,omitempty"`
}

func parseBIOSResult(out []byte) (BIOSResult, error) {
	line := lastJSONLine(out)
	if line == nil {
		return BIOSResult{}, errors.New("no result from the BIOS script")
	}
	// PowerShell 5.1 may write a list of one as a bare object.
	var raw struct {
		BIOSResult
		Results json.RawMessage `json:"results"`
	}
	if err := json.Unmarshal(line, &raw); err != nil {
		return BIOSResult{}, fmt.Errorf("bios result: %w", err)
	}
	r := raw.BIOSResult
	if t := bytes.TrimSpace(raw.Results); len(t) > 0 && string(t) != "null" {
		if t[0] == '{' {
			t = append(append([]byte{'['}, t...), ']')
		}
		if err := json.Unmarshal(t, &r.Results); err != nil {
			return BIOSResult{}, fmt.Errorf("bios result: %w", err)
		}
	}
	r.Code = biosCode(r.Code)
	for i := range r.Results {
		r.Results[i].Code = biosCode(r.Results[i].Code)
	}
	return r, nil
}

func biosCode(code string) string {
	switch code {
	case "", agentproto.BIOSCodeAccessDenied, agentproto.BIOSCodeNotSupported, agentproto.BIOSCodeFirstPassword, agentproto.BIOSCodeBusy,
		agentproto.BIOSCodeNoInterface, agentproto.BIOSCodeInvalid, agentproto.BIOSCodeInvalidValue, agentproto.BIOSCodeUnknownName:
		return code
	}
	return ""
}

// settingsOutcome sums up the results per setting: completed when all
// changed, otherwise failed with the first failure's code.
func settingsOutcome(results []agentproto.BIOSSettingResult) BIOSResult {
	res := BIOSResult{OK: true, Results: results}
	failed := 0
	for _, r := range results {
		if !r.OK {
			if failed == 0 {
				res.Code = r.Code
			}
			failed++
		}
	}
	if failed > 0 {
		res.OK = false
		res.Message = fmt.Sprintf("%d of %d settings not changed", failed, len(results))
	} else {
		res.Message = fmt.Sprintf("%d settings changed; most apply after a restart", len(results))
	}
	return res
}

// scrubSecrets replaces the passwords in a message, should a provider ever
// echo one.
func scrubSecrets(msg string, secrets ...string) string {
	for _, s := range secrets {
		if len(s) >= 3 {
			msg = strings.ReplaceAll(msg, s, "***")
		}
	}
	return msg
}
