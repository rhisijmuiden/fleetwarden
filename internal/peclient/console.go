package peclient

import (
	"bufio"
	"fmt"
	"io"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/rhisijmuiden/fleetwarden/internal/osdproto"
)

// Console is a full-screen text interface with ANSI colours (the WinPE
// console supports virtual terminal sequences once enabled).
type Console struct {
	Out  io.Writer
	Lang string // en or nl
	// Shell offers the command prompt on the error screen.
	Shell bool

	in     *bufio.Reader
	lines  chan string
	once   sync.Once
	accent string // ANSI colour sequence
	header string
	mu     sync.Mutex
}

// NewConsole makes the interface.
func NewConsole(in io.Reader, out io.Writer, lang, accent string) *Console {
	c := &Console{Out: out, Lang: lang, in: bufio.NewReader(in), accent: ansiColor(accent, "\x1b[38;2;230;0;126m")}
	return c
}

func ansiColor(hex, def string) string {
	hex = strings.TrimPrefix(hex, "#")
	if len(hex) != 6 {
		return def
	}
	v, err := strconv.ParseUint(hex, 16, 32)
	if err != nil {
		return def
	}
	return fmt.Sprintf("\x1b[38;2;%d;%d;%dm", v>>16, (v>>8)&0xff, v&0xff)
}

const (
	reset = "\x1b[0m"
	bold  = "\x1b[1m"
	dim   = "\x1b[2m"
	red   = "\x1b[38;2;239;68;68m"
	green = "\x1b[38;2;34;197;94m"
)

// readLine reads input in the background so a countdown can watch for it.
func (c *Console) readLine() <-chan string {
	c.once.Do(func() {
		c.lines = make(chan string)
		go func() {
			for {
				s, err := c.in.ReadString('\n')
				if err != nil && s == "" {
					close(c.lines)
					return
				}
				c.lines <- strings.TrimSpace(s)
			}
		}()
	})
	return c.lines
}

func (c *Console) prompt(label string) string {
	fmt.Fprintf(c.Out, "\n  %s%s%s ", c.accent, label, reset)
	s, ok := <-c.readLine()
	if !ok {
		return ""
	}
	return s
}

func (c *Console) clear() {
	fmt.Fprint(c.Out, "\x1b[2J\x1b[H")
	fmt.Fprint(c.Out, c.header)
}

// Header sets the top of every screen.
func (c *Console) Header(cfg osdproto.Config, hw osdproto.Hardware, code string) {
	name := cfg.ProductName
	if name == "" {
		name = "FleetWarden"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "\n  %s%s■ %s%s  %s%s%s\n", c.accent, bold, name, reset, dim, c.T("osDeployment"), reset)
	fmt.Fprintf(&b, "  %s%s%s\n\n", dim, strings.Repeat("─", 72), reset)
	model := strings.TrimSpace(hw.Manufacturer + " " + hw.Model)
	if model != "" {
		fmt.Fprintf(&b, "  %-14s %s\n", c.T("machine"), model)
	}
	if hw.Serial != "" {
		fmt.Fprintf(&b, "  %-14s %s\n", c.T("serial"), hw.Serial)
	}
	if len(hw.MACs) > 0 {
		fmt.Fprintf(&b, "  %-14s %s\n", "MAC", hw.MACs[0])
	}
	if code != "" {
		fmt.Fprintf(&b, "  %-14s %s%s%s%s\n", c.T("code"), c.accent, bold, code, reset)
	}
	fmt.Fprintf(&b, "  %s%s%s\n", dim, strings.Repeat("─", 72), reset)
	c.mu.Lock()
	c.header = b.String()
	c.mu.Unlock()
}

// Status shows a title and a detail.
func (c *Console) Status(title, detail string) {
	c.clear()
	fmt.Fprintf(c.Out, "\n  %s%s%s\n", bold, title, reset)
	for _, l := range strings.Split(detail, "\n") {
		if l != "" {
			fmt.Fprintf(c.Out, "  %s\n", l)
		}
	}
}

var stepOrder = map[string]int{"partition": 0, "download": 1, "apply": 2, "drivers": 3, "finish": 4, "reboot": 5}

// Progress shows the install steps with a bar for the current one.
func (c *Console) Progress(step string, pct int, detail string) {
	c.clear()
	fmt.Fprintf(c.Out, "\n  %s%s%s\n\n", bold, c.T("installing"), reset)
	cur := stepOrder[step]
	for _, s := range osdproto.Steps {
		i := stepOrder[s]
		mark, col := "○", dim
		switch {
		case i < cur:
			mark, col = "✓", green
		case i == cur:
			mark, col = "●", c.accent
		}
		fmt.Fprintf(c.Out, "  %s%s %s%s\n", col, mark, c.T("step."+s), reset)
	}
	width := 50
	fill := pct * width / 100
	fmt.Fprintf(c.Out, "\n  %s%s%s%s %3d%%\n", c.accent, strings.Repeat("█", fill), dim+strings.Repeat("░", width-fill), reset, pct)
	if detail != "" {
		fmt.Fprintf(c.Out, "  %s%s%s\n", dim, detail, reset)
	}
}

// ChooseProfile lists the profiles.
func (c *Console) ChooseProfile(ps []osdproto.ProfileChoice) (int, bool) {
	for {
		c.clear()
		fmt.Fprintf(c.Out, "\n  %s%s%s\n\n", bold, c.T("chooseProfile"), reset)
		for i, p := range ps {
			join := "workgroup"
			if p.JoinType == "domain" {
				join = p.Domain
			}
			fmt.Fprintf(c.Out, "  %s%2d%s  %s%s%s\n      %s%s · %s%s\n", c.accent, i+1, reset, bold, p.Name, reset, dim, p.OS, join, reset)
			if p.Description != "" {
				fmt.Fprintf(c.Out, "      %s%s%s\n", dim, p.Description, reset)
			}
		}
		fmt.Fprintf(c.Out, "\n  %s%s%s\n", dim, c.T("quitHint"), reset)
		s := c.prompt(c.T("number") + ":")
		if strings.EqualFold(s, "q") {
			return 0, false
		}
		if n, err := strconv.Atoi(s); err == nil && n >= 1 && n <= len(ps) {
			return n - 1, true
		}
	}
}

// AskHostname asks for the computer name.
func (c *Console) AskHostname(suggest string) string {
	for {
		label := c.T("hostname")
		if suggest != "" {
			label += " [" + suggest + "]"
		}
		s := strings.ToUpper(c.prompt(label + ":"))
		if s == "" {
			s = suggest
		}
		if osdproto.ValidHostname(s) {
			return s
		}
		fmt.Fprintf(c.Out, "  %s%s%s\n", red, c.T("badHostname"), reset)
	}
}

// ChooseDisk lists the internal disks.
func (c *Console) ChooseDisk(ds []osdproto.Disk) (int, bool) {
	for {
		fmt.Fprintf(c.Out, "\n  %s%s%s\n", bold, c.T("chooseDisk"), reset)
		for i, d := range ds {
			fmt.Fprintf(c.Out, "  %s%2d%s  %s %d · %s · %s %s\n", c.accent, i+1, reset, c.T("disk"), d.Number, HumanBytes(d.SizeBytes), d.Bus, d.Model)
		}
		s := c.prompt(c.T("number") + ":")
		if strings.EqualFold(s, "q") {
			return 0, false
		}
		if n, err := strconv.Atoi(s); err == nil && n >= 1 && n <= len(ds) {
			return n - 1, true
		}
	}
}

// ConfirmErase asks the technician to type the computer name.
func (c *Console) ConfirmErase(d osdproto.Disk, hostname string) bool {
	fmt.Fprintf(c.Out, "\n  %s%s%s\n", red+bold, c.T("eraseWarning", d.Number, HumanBytes(d.SizeBytes), strings.TrimSpace(d.Bus+" "+d.Model)), reset)
	return strings.EqualFold(c.prompt(c.T("typeToConfirm", hostname)), hostname)
}

// Countdown waits; typing c (and Enter) cancels, Enter alone continues at once.
func (c *Console) Countdown(msg string, secs int) bool {
	fmt.Fprintf(c.Out, "\n  %s\n  %s%s%s\n", msg, dim, c.T("countdownHint"), reset)
	lines := c.readLine()
	t := time.NewTicker(time.Second)
	defer t.Stop()
	for left := secs; left > 0; left-- {
		fmt.Fprintf(c.Out, "\r  %s%3d s%s ", c.accent, left, reset)
		select {
		case s, ok := <-lines:
			if ok && strings.EqualFold(s, "c") {
				return false
			}
			return true
		case <-t.C:
		}
	}
	fmt.Fprintln(c.Out)
	return true
}

// Failure shows an error and asks what to do.
func (c *Console) Failure(msg string) string {
	choices := c.T("failureChoicesNoShell")
	if c.Shell {
		choices = c.T("failureChoices")
	}
	fmt.Fprintf(c.Out, "\n  %s%s%s\n  %s\n\n  %s\n", red+bold, c.T("problem"), reset, msg, choices)
	for {
		switch strings.ToLower(c.prompt(">")) {
		case "r", "":
			return "retry"
		case "c":
			if c.Shell {
				return "shell"
			}
		case "q":
			return "reboot"
		}
	}
}

// T translates.
func (c *Console) T(key string, args ...any) string {
	tbl := textsEN
	if c.Lang == "nl" {
		tbl = textsNL
	}
	s, ok := tbl[key]
	if !ok {
		s, ok = textsEN[key]
		if !ok {
			s = key
		}
	}
	if len(args) > 0 {
		return fmt.Sprintf(s, args...)
	}
	return s
}

var textsEN = map[string]string{
	"osDeployment":          "OS deployment",
	"machine":               "Machine",
	"serial":                "Serial",
	"code":                  "Code",
	"starting":              "Starting",
	"driversLoaded":         "%d driver packages loaded",
	"network":               "Waiting for the network",
	"noNetwork":             "No network connection (is a network driver missing?)",
	"connecting":            "Connecting to the server",
	"serverUnreachable":     "The server cannot be reached",
	"invalidKey":            "This boot medium was revoked or has expired. Download a new one in the web interface.",
	"updateFailed":          "Could not update the client",
	"knownStart":            "This machine is registered as %s. Windows will be installed and the disk erased.",
	"waiting":               "Waiting for approval",
	"waitApproval":          "Approve this machine in the web interface under OS deployment.\nCode: %s",
	"rejected":              "The installation was rejected or canceled in the web interface.",
	"done":                  "Already installed",
	"removeMedium":          "Remove the boot medium and restart.",
	"sessionEnded":          "The session ended (the boot medium was revoked).",
	"chooseProfile":         "Choose what to install",
	"quitHint":              "q: stop and restart",
	"number":                "Number",
	"hostname":              "Computer name",
	"badHostname":           "Use 1-15 letters, digits or hyphens.",
	"chooseDisk":            "Choose the disk for Windows",
	"disk":                  "Disk",
	"noDisk":                "No internal disk was found. A storage driver (RAID, VMD, NVMe) may be missing from the boot medium.",
	"eraseWarning":          "Everything on disk %d (%s, %s) will be erased.",
	"typeToConfirm":         "Type %s to confirm:",
	"countdownHint":         "Enter: start now · c + Enter: cancel",
	"problem":               "Something went wrong",
	"failureChoices":        "r: try again · c: command prompt · q: stop and restart",
	"failureChoicesNoShell": "r: try again · q: stop and restart",
	"installing":            "Installing Windows",
	"partitioning":          "Disk %d (%s)",
	"applying":              "Applying the image",
	"finishing":             "Answer file, agent and boot files",
	"restarting":            "Done. The machine restarts into Windows setup.",
	"step.partition":        "Prepare the disk",
	"step.download":         "Download Windows",
	"step.apply":            "Apply the image",
	"step.drivers":          "Add drivers",
	"step.finish":           "Agent and settings",
	"step.reboot":           "Restart",
}

var textsNL = map[string]string{
	"osDeployment":          "OS-installatie",
	"machine":               "Machine",
	"serial":                "Serienummer",
	"code":                  "Code",
	"starting":              "Opstarten",
	"driversLoaded":         "%d driverpakketten geladen",
	"network":               "Wachten op het netwerk",
	"noNetwork":             "Geen netwerkverbinding (ontbreekt er een netwerkdriver?)",
	"connecting":            "Verbinden met de server",
	"serverUnreachable":     "De server is niet bereikbaar",
	"invalidKey":            "Dit opstartmedium is ingetrokken of verlopen. Download een nieuw medium in de webinterface.",
	"updateFailed":          "De client kon niet worden bijgewerkt",
	"knownStart":            "Deze machine is geregistreerd als %s. Windows wordt geïnstalleerd en de schijf gewist.",
	"waiting":               "Wachten op goedkeuring",
	"waitApproval":          "Keur deze machine goed in de webinterface onder OS-installatie.\nCode: %s",
	"rejected":              "De installatie is afgewezen of geannuleerd in de webinterface.",
	"done":                  "Al geïnstalleerd",
	"removeMedium":          "Haal het opstartmedium eruit en start opnieuw op.",
	"sessionEnded":          "De sessie is beëindigd (het opstartmedium is ingetrokken).",
	"chooseProfile":         "Kies wat je wilt installeren",
	"quitHint":              "q: stoppen en opnieuw opstarten",
	"number":                "Nummer",
	"hostname":              "Computernaam",
	"badHostname":           "Gebruik 1-15 letters, cijfers of streepjes.",
	"chooseDisk":            "Kies de schijf voor Windows",
	"disk":                  "Schijf",
	"noDisk":                "Geen interne schijf gevonden. Mogelijk ontbreekt er een opslagdriver (RAID, VMD, NVMe) op het opstartmedium.",
	"eraseWarning":          "Alles op schijf %d (%s, %s) wordt gewist.",
	"typeToConfirm":         "Typ %s om te bevestigen:",
	"countdownHint":         "Enter: nu starten · c + Enter: annuleren",
	"problem":               "Er ging iets mis",
	"failureChoices":        "r: opnieuw proberen · c: opdrachtprompt · q: stoppen en opnieuw opstarten",
	"failureChoicesNoShell": "r: opnieuw proberen · q: stoppen en opnieuw opstarten",
	"installing":            "Windows installeren",
	"partitioning":          "Schijf %d (%s)",
	"applying":              "Image toepassen",
	"finishing":             "Antwoordbestand, agent en opstartbestanden",
	"restarting":            "Klaar. De machine start opnieuw op in Windows Setup.",
	"step.partition":        "Schijf voorbereiden",
	"step.download":         "Windows downloaden",
	"step.apply":            "Image toepassen",
	"step.drivers":          "Drivers toevoegen",
	"step.finish":           "Agent en instellingen",
	"step.reboot":           "Opnieuw opstarten",
}
