package grouprules

import (
	"errors"
	"strings"
	"testing"
)

func win11() DeviceFacts {
	return DeviceFacts{
		Platform: "windows", Kind: "workstation", OSName: "Windows 11 Pro", OSVersion: "10.0.22631", OSBuild: "22631.4460",
		Hostname: "PC-SALES-01", Domain: "corp.example", DomainJoined: true, OU: "OU=Sales,DC=corp,DC=example",
		Manufacturer: "Dell Inc.", Model: "Latitude 5440", LoggedInUser: "CORP\\jan", AgentVersion: "1.4.2",
		RemoteIP: "203.0.113.7", LocalIPs: []string{"10.1.2.15", "fe80::1%eth0", "2001:db8::15/64"},
	}
}

func rules(match string, conds ...Condition) Rules { return Rules{Match: match, Conditions: conds} }

func cond(field, op, value string) Condition { return Condition{Field: field, Op: op, Value: value} }

func mustCompile(t *testing.T, r Rules) *Compiled {
	t.Helper()
	c, err := Compile(r)
	if err != nil {
		t.Fatalf("compile %+v: %v", r, err)
	}
	return c
}

func TestMatchConditions(t *testing.T) {
	d := win11()
	cases := []struct {
		c    Condition
		want bool
	}{
		{cond("subnet", "in", "10.1.2.0/24"), true},
		{cond("subnet", "in", "10.9.0.0/16, 203.0.113.0/24"), true}, // remote IP
		{cond("subnet", "notIn", "10.1.2.0/24"), false},
		{cond("subnet", "in", "2001:db8::/32"), true},
		{cond("localIp", "in", "203.0.113.7"), false}, // that is the remote IP
		{cond("remoteIp", "in", "203.0.113.7"), true},
		{cond("remoteIp", "notIn", "10.0.0.0/8"), true},
		{cond("localIp", "in", "10.1.2.15"), true},
		{cond("platform", "eq", "Windows"), true},
		{cond("platform", "ne", "linux"), true},
		{cond("kind", "eq", "server"), false},
		{cond("osName", "contains", "windows 11"), true},
		{cond("osName", "notContains", "server"), true},
		{cond("hostname", "startsWith", "pc-"), true},
		{cond("hostname", "endsWith", "-01"), true},
		{cond("hostname", "regex", `^pc-sales-\d+$`), true},
		{cond("hostname", "regex", `^srv`), false},
		{cond("domainJoined", "eq", "true"), true},
		{cond("domainJoined", "ne", "true"), false},
		{cond("ou", "contains", "ou=sales"), true},
		{cond("manufacturer", "eq", "dell inc."), true},
		{cond("model", "startsWith", "Latitude"), true},
		{cond("loggedInUser", "endsWith", "\\jan"), true},
		{cond("osVersion", "versionGte", "10.0.22000"), true},
		{cond("osVersion", "versionLt", "10.0.22000"), false},
		{cond("osBuild", "versionGt", "22631.982"), true},
		{cond("osBuild", "versionEq", "22631.4460"), true},
		{cond("osBuild", "versionLte", "22631"), false},
		{cond("agentVersion", "versionLt", "1.10.0"), true},
	}
	for _, tc := range cases {
		c := mustCompile(t, rules("all", tc.c))
		if got := c.Match(d); got != tc.want {
			t.Errorf("%+v: got %v, want %v", tc.c, got, tc.want)
		}
	}
}

func TestMatchAllAny(t *testing.T) {
	d := win11()
	yes, no := cond("platform", "eq", "windows"), cond("kind", "eq", "server")
	if !mustCompile(t, rules("all", yes, yes)).Match(d) || mustCompile(t, rules("all", yes, no)).Match(d) {
		t.Error("all")
	}
	if !mustCompile(t, rules("any", no, yes)).Match(d) || mustCompile(t, rules("any", no, no)).Match(d) {
		t.Error("any")
	}
	if !mustCompile(t, rules("", yes)).Match(d) {
		t.Error("empty match is all")
	}
	var nilC *Compiled
	if nilC.Match(d) {
		t.Error("nil matches nothing")
	}
}

func TestEmptyFacts(t *testing.T) {
	d := DeviceFacts{Platform: "linux"}
	if mustCompile(t, rules("all", cond("osBuild", "versionLt", "99999"))).Match(d) {
		t.Error("a missing version never matches")
	}
	if mustCompile(t, rules("all", cond("subnet", "in", "0.0.0.0/0"))).Match(d) {
		t.Error("no IPs is never in a subnet")
	}
	if !mustCompile(t, rules("all", cond("subnet", "notIn", "10.0.0.0/8"))).Match(d) {
		t.Error("no IPs is not in a subnet")
	}
	if !mustCompile(t, rules("all", cond("domainJoined", "eq", "false"))).Match(d) {
		t.Error("domainJoined false")
	}
}

func TestValidation(t *testing.T) {
	many := make([]Condition, MaxConditions+1)
	for i := range many {
		many[i] = cond("platform", "eq", "linux")
	}
	cases := []struct {
		name string
		r    Rules
		want string
	}{
		{"no conditions", rules("all"), "at least one"},
		{"too many", rules("all", many...), "at most"},
		{"bad match", rules("some", cond("platform", "eq", "linux")), "match"},
		{"unknown field", rules("all", cond("color", "eq", "red")), "unknown field"},
		{"empty value", rules("all", cond("hostname", "eq", "  ")), "empty"},
		{"long value", rules("all", cond("hostname", "eq", strings.Repeat("a", 201))), "longer"},
		{"in on text", rules("all", cond("hostname", "in", "10.0.0.0/8")), "not allowed"},
		{"eq on ip", rules("all", cond("subnet", "eq", "10.0.0.1")), "not allowed"},
		{"bad cidr", rules("all", cond("subnet", "in", "10.0.0.0/33")), "not an IP"},
		{"bad ip", rules("all", cond("remoteIp", "in", "example.com")), "not an IP"},
		{"bad regex", rules("all", cond("hostname", "regex", "(")), "regular expression"},
		{"bad platform", rules("all", cond("platform", "eq", "beos")), "one of"},
		{"bad kind", rules("all", cond("kind", "ne", "laptop")), "one of"},
		{"domainJoined contains", rules("all", cond("domainJoined", "contains", "t")), "only takes"},
		{"unknown op", rules("all", cond("hostname", "like", "x")), "not allowed"},
	}
	for _, tc := range cases {
		err := tc.r.Validate()
		var e *Error
		if !errors.As(err, &e) || !strings.Contains(e.Detail, tc.want) {
			t.Errorf("%s: got %v, want %q", tc.name, err, tc.want)
		}
	}
	if err := rules("any", cond("subnet", "in", "10.0.0.0/8,192.168.1.1, ::1")).Validate(); err != nil {
		t.Errorf("valid list: %v", err)
	}
}

func TestParse(t *testing.T) {
	r, err := Parse([]byte(`{"match":"any","conditions":[{"field":"kind","op":"eq","value":"server"}]}`))
	if err != nil || r.Match != "any" || len(r.Conditions) != 1 {
		t.Fatalf("parse: %+v %v", r, err)
	}
	if _, err := Parse([]byte(`{"match":"any","extra":1}`)); err == nil {
		t.Error("unknown key accepted")
	}
	if _, err := Parse([]byte(`[`)); err == nil {
		t.Error("bad JSON accepted")
	}
}

func TestCompareVersions(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"10.0.22631", "10.0.19045", 1},
		{"10.0.19045", "10.0.22631", -1},
		{"22631.4460", "22631.982", 1},
		{"1.2", "1.2.0", 0},
		{"1.02", "1.2", 0},
		{"1.10", "1.9", 1},
		{"2.0-beta", "2.0-alpha", 1},
		{"22.04", "22.04", 0},
		{"99999999999999999999.1", "99999999999999999998.9", 1},
		{"", "0", 0},
	}
	for _, tc := range cases {
		if got := CompareVersions(tc.a, tc.b); got != tc.want {
			t.Errorf("CompareVersions(%q, %q) = %d, want %d", tc.a, tc.b, got, tc.want)
		}
	}
}

func TestParsePrefix(t *testing.T) {
	cases := map[string]string{
		"10.1.2.3/24":         "10.1.2.0/24",
		"10.1.2.3":            "10.1.2.3/32",
		"2001:db8::1":         "2001:db8::1/128",
		"::ffff:10.0.0.1":     "10.0.0.1/32",
		"::ffff:10.0.0.0/104": "10.0.0.0/8",
	}
	for in, want := range cases {
		p, err := ParsePrefix(in)
		if err != nil || p.String() != want {
			t.Errorf("ParsePrefix(%q) = %v, %v; want %s", in, p, err, want)
		}
	}
	if _, ok := ParseIP("not-an-ip"); ok {
		t.Error("ParseIP accepted junk")
	}
	if a, ok := ParseIP("fe80::1%eth0"); !ok || a.Zone() != "" {
		t.Error("zone not stripped")
	}
}

// The presets offered in the group editor: a device can match several at once.
func TestWindowsPresets(t *testing.T) {
	win11 := DeviceFacts{Platform: "windows", OSName: "Microsoft Windows 11 Pro", OSVersion: "24H2", OSBuild: "26100.2605"}
	win10 := DeviceFacts{Platform: "windows", OSName: "Microsoft Windows 10 Enterprise", OSVersion: "22H2", OSBuild: "19045.5247"}
	srv := DeviceFacts{Platform: "windows", Kind: "server", OSName: "Microsoft Windows Server 2025 Standard", OSVersion: "24H2", OSBuild: "26100.2605"}
	cases := []struct {
		name  string
		rules Rules
		want  []bool // win11, win10, srv
	}{
		{"win11", Rules{Match: "all", Conditions: []Condition{{Field: "osName", Op: "contains", Value: "Windows 11"}}}, []bool{true, false, false}},
		{"win10", Rules{Match: "all", Conditions: []Condition{{Field: "osName", Op: "contains", Value: "Windows 10"}}}, []bool{false, true, false}},
		{"win11 24H2", Rules{Match: "all", Conditions: []Condition{{Field: "osName", Op: "contains", Value: "Windows 11"}, {Field: "osVersion", Op: "eq", Value: "24h2"}}}, []bool{true, false, false}},
		{"server 2025", Rules{Match: "all", Conditions: []Condition{{Field: "osName", Op: "contains", Value: "Windows Server 2025"}}}, []bool{false, false, true}},
		{"24H2 any edition", Rules{Match: "all", Conditions: []Condition{{Field: "osVersion", Op: "eq", Value: "24H2"}}}, []bool{true, false, true}},
	}
	for _, c := range cases {
		comp, err := Compile(c.rules)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		for i, f := range []DeviceFacts{win11, win10, srv} {
			if got := comp.Match(f); got != c.want[i] {
				t.Errorf("%s: device %d match = %v, want %v", c.name, i, got, c.want[i])
			}
		}
	}
}
