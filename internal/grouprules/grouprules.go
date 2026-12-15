// Package grouprules holds the rules of dynamic device groups: a device is a
// member of a dynamic group when its facts (platform, OS, network, ...) match
// the group's conditions. Rules are checked and compiled once (when a group is
// saved) and evaluated in Go for every device.
package grouprules

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/netip"
	"regexp"
	"strings"
)

// Limits of a rule set.
const (
	MaxConditions = 20
	MaxValueLen   = 200
)

// Match modes.
const (
	MatchAll = "all"
	MatchAny = "any"
)

// Fields a condition can test.
const (
	FieldSubnet       = "subnet" // any local IP or the remote IP
	FieldLocalIP      = "localIp"
	FieldRemoteIP     = "remoteIp"
	FieldPlatform     = "platform"
	FieldKind         = "kind"
	FieldOSName       = "osName"
	FieldOSVersion    = "osVersion"
	FieldOSBuild      = "osBuild"
	FieldHostname     = "hostname"
	FieldDomain       = "domain"
	FieldDomainJoined = "domainJoined"
	FieldOU           = "ou"
	FieldManufacturer = "manufacturer"
	FieldModel        = "model"
	FieldLoggedInUser = "loggedInUser"
	FieldAgentVersion = "agentVersion"
)

// Operators.
const (
	OpIn          = "in"
	OpNotIn       = "notIn"
	OpEq          = "eq"
	OpNe          = "ne"
	OpContains    = "contains"
	OpNotContains = "notContains"
	OpStartsWith  = "startsWith"
	OpEndsWith    = "endsWith"
	OpRegex       = "regex"
	OpVersionGte  = "versionGte"
	OpVersionLte  = "versionLte"
	OpVersionGt   = "versionGt"
	OpVersionLt   = "versionLt"
	OpVersionEq   = "versionEq"
)

// Rules is the rule set of a dynamic group as stored in device_groups.rules.
type Rules struct {
	Match      string      `json:"match"`
	Conditions []Condition `json:"conditions"`
}

// Condition is one test on a device fact.
type Condition struct {
	Field string `json:"field"`
	Op    string `json:"op"`
	Value string `json:"value"`
}

// DeviceFacts are the device values rules can test.
type DeviceFacts struct {
	Platform     string
	Kind         string
	OSName       string
	OSVersion    string
	OSBuild      string
	Hostname     string
	Domain       string
	DomainJoined bool
	OU           string
	Manufacturer string
	Model        string
	LoggedInUser string
	AgentVersion string
	RemoteIP     string
	LocalIPs     []string
}

// Error is a validation error; Detail says what is wrong.
type Error struct{ Detail string }

func (e *Error) Error() string { return "invalid rules: " + e.Detail }

func bad(format string, a ...any) error { return &Error{Detail: fmt.Sprintf(format, a...)} }

var ipFields = map[string]bool{FieldSubnet: true, FieldLocalIP: true, FieldRemoteIP: true}

var textFields = map[string]bool{
	FieldPlatform: true, FieldKind: true, FieldOSName: true, FieldOSVersion: true, FieldOSBuild: true, FieldHostname: true,
	FieldDomain: true, FieldDomainJoined: true, FieldOU: true, FieldManufacturer: true, FieldModel: true,
	FieldLoggedInUser: true, FieldAgentVersion: true,
}

var textOps = map[string]bool{
	OpEq: true, OpNe: true, OpContains: true, OpNotContains: true, OpStartsWith: true, OpEndsWith: true, OpRegex: true,
	OpVersionGte: true, OpVersionLte: true, OpVersionGt: true, OpVersionLt: true, OpVersionEq: true,
}

var enumValues = map[string][]string{
	FieldPlatform:     {"windows", "linux", "macos"},
	FieldKind:         {"workstation", "server", "hypervisor"},
	FieldDomainJoined: {"true", "false"},
}

// Parse reads rules from JSON. Unknown keys are refused.
func Parse(raw []byte) (Rules, error) {
	var r Rules
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&r); err != nil {
		return r, bad("not valid rules JSON")
	}
	return r, nil
}

// Normalize trims the values and fills in the default match mode. Compile
// calls it; call it before storing rules.
func (r Rules) Normalize() Rules {
	out := Rules{Match: strings.TrimSpace(r.Match), Conditions: make([]Condition, 0, len(r.Conditions))}
	if out.Match == "" {
		out.Match = MatchAll
	}
	for _, c := range r.Conditions {
		out.Conditions = append(out.Conditions, Condition{Field: strings.TrimSpace(c.Field), Op: strings.TrimSpace(c.Op), Value: strings.TrimSpace(c.Value)})
	}
	return out
}

// Validate checks rules without keeping the result.
func (r Rules) Validate() error {
	_, err := Compile(r)
	return err
}

// Compiled is a checked rule set, ready to match devices.
type Compiled struct {
	any   bool
	conds []compiledCond
}

type compiledCond struct {
	field    string
	op       string
	value    string // lower case
	re       *regexp.Regexp
	prefixes []netip.Prefix
}

// Compile checks rules and prepares them for matching. It returns an *Error
// when the rules are not valid.
func Compile(r Rules) (*Compiled, error) {
	r = r.Normalize()
	if r.Match != MatchAll && r.Match != MatchAny {
		return nil, bad("match must be all or any")
	}
	if len(r.Conditions) == 0 {
		return nil, bad("at least one condition is needed")
	}
	if len(r.Conditions) > MaxConditions {
		return nil, bad("at most %d conditions", MaxConditions)
	}
	c := &Compiled{any: r.Match == MatchAny}
	for i, cond := range r.Conditions {
		cc, err := compileCond(cond)
		if err != nil {
			return nil, bad("condition %d: %s", i+1, err.(*Error).Detail)
		}
		c.conds = append(c.conds, cc)
	}
	return c, nil
}

func compileCond(c Condition) (compiledCond, error) {
	if c.Value == "" {
		return compiledCond{}, bad("value is empty")
	}
	if len(c.Value) > MaxValueLen {
		return compiledCond{}, bad("value is longer than %d characters", MaxValueLen)
	}
	cc := compiledCond{field: c.Field, op: c.Op, value: strings.ToLower(c.Value)}
	switch {
	case ipFields[c.Field]:
		if c.Op != OpIn && c.Op != OpNotIn {
			return cc, bad("operator %q is not allowed for %s", c.Op, c.Field)
		}
		p, err := ParseCIDRList(c.Value)
		if err != nil {
			return cc, err
		}
		cc.prefixes = p
	case textFields[c.Field]:
		if !textOps[c.Op] {
			return cc, bad("operator %q is not allowed for %s", c.Op, c.Field)
		}
		if vals, ok := enumValues[c.Field]; ok && (c.Op == OpEq || c.Op == OpNe) && !contains(vals, cc.value) {
			return cc, bad("%s must be one of %s", c.Field, strings.Join(vals, ", "))
		}
		if c.Field == FieldDomainJoined && c.Op != OpEq && c.Op != OpNe {
			return cc, bad("domainJoined only takes eq or ne")
		}
		if c.Op == OpRegex {
			re, err := regexp.Compile("(?i)" + c.Value)
			if err != nil {
				return cc, bad("regular expression: %v", err)
			}
			cc.re = re
		}
	default:
		return cc, bad("unknown field %q", c.Field)
	}
	return cc, nil
}

func contains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

// ParseCIDRList reads a comma separated list of CIDRs or plain addresses
// (IPv4 and IPv6). A plain address is a /32 or /128.
func ParseCIDRList(s string) ([]netip.Prefix, error) {
	var out []netip.Prefix
	for _, part := range strings.Split(s, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		p, err := ParsePrefix(part)
		if err != nil {
			return nil, bad("%q is not an IP address or CIDR", part)
		}
		out = append(out, p)
	}
	if len(out) == 0 {
		return nil, bad("no IP address or CIDR given")
	}
	return out, nil
}

// ParsePrefix reads one CIDR or plain address; the prefix is masked
// (10.1.2.3/24 becomes 10.1.2.0/24).
func ParsePrefix(s string) (netip.Prefix, error) {
	if strings.Contains(s, "/") {
		p, err := netip.ParsePrefix(s)
		if err != nil {
			return p, err
		}
		if p.Addr().Is4In6() {
			bits := p.Bits() - 96
			if bits < 0 {
				return p, fmt.Errorf("bad prefix")
			}
			p = netip.PrefixFrom(p.Addr().Unmap(), bits)
		}
		return p.Masked(), nil
	}
	a, err := netip.ParseAddr(s)
	if err != nil {
		return netip.Prefix{}, err
	}
	a = a.Unmap().WithZone("")
	return netip.PrefixFrom(a, a.BitLen()), nil
}

// ParseIP reads an address as agents report it: plain, with a zone or with
// a prefix length (192.168.1.5/24). ok is false for anything else.
func ParseIP(s string) (netip.Addr, bool) {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '/'); i >= 0 {
		s = s[:i]
	}
	a, err := netip.ParseAddr(s)
	if err != nil {
		return a, false
	}
	return a.Unmap().WithZone(""), true
}

// Match reports whether a device matches the rules.
func (c *Compiled) Match(f DeviceFacts) bool {
	if c == nil || len(c.conds) == 0 {
		return false
	}
	for _, cc := range c.conds {
		m := cc.match(f)
		if c.any && m {
			return true
		}
		if !c.any && !m {
			return false
		}
	}
	return !c.any
}

func (cc compiledCond) match(f DeviceFacts) bool {
	switch cc.field {
	case FieldSubnet, FieldLocalIP, FieldRemoteIP:
		var ips []string
		if cc.field != FieldRemoteIP {
			ips = append(ips, f.LocalIPs...)
		}
		if cc.field != FieldLocalIP {
			ips = append(ips, f.RemoteIP)
		}
		in := anyIn(ips, cc.prefixes)
		if cc.op == OpNotIn {
			return !in
		}
		return in
	}
	return cc.matchText(textFact(f, cc.field))
}

func anyIn(ips []string, prefixes []netip.Prefix) bool {
	for _, s := range ips {
		a, ok := ParseIP(s)
		if !ok {
			continue
		}
		for _, p := range prefixes {
			if p.Contains(a) {
				return true
			}
		}
	}
	return false
}

func textFact(f DeviceFacts, field string) string {
	switch field {
	case FieldPlatform:
		return f.Platform
	case FieldKind:
		return f.Kind
	case FieldOSName:
		return f.OSName
	case FieldOSVersion:
		return f.OSVersion
	case FieldOSBuild:
		return f.OSBuild
	case FieldHostname:
		return f.Hostname
	case FieldDomain:
		return f.Domain
	case FieldDomainJoined:
		if f.DomainJoined {
			return "true"
		}
		return "false"
	case FieldOU:
		return f.OU
	case FieldManufacturer:
		return f.Manufacturer
	case FieldModel:
		return f.Model
	case FieldLoggedInUser:
		return f.LoggedInUser
	case FieldAgentVersion:
		return f.AgentVersion
	}
	return ""
}

func (cc compiledCond) matchText(v string) bool {
	if cc.re != nil {
		return cc.re.MatchString(v)
	}
	lv := strings.ToLower(strings.TrimSpace(v))
	switch cc.op {
	case OpEq:
		return lv == cc.value
	case OpNe:
		return lv != cc.value
	case OpContains:
		return strings.Contains(lv, cc.value)
	case OpNotContains:
		return !strings.Contains(lv, cc.value)
	case OpStartsWith:
		return strings.HasPrefix(lv, cc.value)
	case OpEndsWith:
		return strings.HasSuffix(lv, cc.value)
	}
	// Version operators: a device without the value never matches.
	if lv == "" {
		return false
	}
	n := CompareVersions(lv, cc.value)
	switch cc.op {
	case OpVersionGte:
		return n >= 0
	case OpVersionLte:
		return n <= 0
	case OpVersionGt:
		return n > 0
	case OpVersionLt:
		return n < 0
	case OpVersionEq:
		return n == 0
	}
	return false
}

// CompareVersions compares dotted versions part by part ("10.0.22631" >
// "10.0.19045", "22631.4460" > "22631.982"). Numeric parts compare as numbers,
// other parts as text (case-insensitive); a missing part counts as 0. It
// returns -1, 0 or 1.
func CompareVersions(a, b string) int {
	pa, pb := versionParts(a), versionParts(b)
	for i := 0; i < len(pa) || i < len(pb); i++ {
		x, y := "0", "0"
		if i < len(pa) {
			x = pa[i]
		}
		if i < len(pb) {
			y = pb[i]
		}
		if n := comparePart(x, y); n != 0 {
			return n
		}
	}
	return 0
}

func versionParts(v string) []string {
	return strings.FieldsFunc(strings.ToLower(strings.TrimSpace(v)), func(r rune) bool {
		return r == '.' || r == '-' || r == '_' || r == '+' || r == ' '
	})
}

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func comparePart(x, y string) int {
	if isDigits(x) && isDigits(y) {
		x, y = strings.TrimLeft(x, "0"), strings.TrimLeft(y, "0")
		if len(x) != len(y) {
			if len(x) < len(y) {
				return -1
			}
			return 1
		}
	}
	return strings.Compare(x, y)
}
