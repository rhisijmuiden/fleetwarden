package agent

import (
	"context"
	"regexp"
	"sort"
	"time"

	"github.com/rhisijmuiden/fleetwarden/internal/agentproto"
)

// biosPasswordRE is what the agent accepts as a BIOS password: letters,
// digits and a few symbols every vendor and the BIOS keyboard (US layout)
// accept. Commas, semicolons and colons separate fields in the Lenovo
// interface and are never allowed.
var biosPasswordRE = regexp.MustCompile(`^[A-Za-z0-9!#$%*+\-.=?@_]{4,32}$`)

// collectBIOSReport gathers the report with the platform collector or the
// one a test set.
func (a *Agent) collectBIOSReport(ctx context.Context) agentproto.BIOSReport {
	a.bios.collecting.Lock()
	defer a.bios.collecting.Unlock()
	collect := a.BIOS
	if collect == nil {
		collect = collectBIOS
	}
	cctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	rep, err := collect(cctx)
	if err != nil {
		rep.Errors = append(rep.Errors, err.Error())
	}
	rep.CollectedAt = time.Now().UTC()
	if rep.Settings == nil {
		rep.Settings = []agentproto.BIOSSetting{}
	}
	sort.SliceStable(rep.Settings, func(i, j int) bool { return rep.Settings[i].Name < rep.Settings[j].Name })
	return rep
}

func (a *Agent) sendBIOS(ctx context.Context, send func(string, any)) {
	rep := a.collectBIOSReport(ctx)
	send(agentproto.TypeBIOSReport, rep)
	a.Log.Info("bios status sent", "interface", rep.Interface, "settings", len(rep.Settings), "errors", len(rep.Errors))
}

// handleBIOSRequest sends a fresh report in the background.
func (a *Agent) handleBIOSRequest() {
	go func() {
		rep := a.collectBIOSReport(a.runCtx())
		a.bios.deliver(agentproto.TypeBIOSReport, rep)
	}()
}

// handleBIOSAction sets, changes or removes the BIOS administrator
// password, then reports the result and a fresh status. The passwords stay
// in memory only for the run.
func (a *Agent) handleBIOSAction(e *agentproto.Envelope) {
	var act agentproto.BIOSAction
	if err := e.Decode(&act); err != nil || act.ID <= 0 {
		return
	}
	var results []agentproto.BIOSSettingResult
	status := func(state, code, msg string) {
		st := agentproto.BIOSActionStatus{ID: act.ID, State: state, Code: code, Message: msg, Results: results}
		if !a.bios.deliver(agentproto.TypeBIOSActionStatus, st) && state != agentproto.BIOSActionRunning {
			// The outcome must reach the server, or it cannot tell which
			// password the BIOS has: keep it for the next session.
			a.bios.mu.Lock()
			a.biosOutbox = append(a.biosOutbox, st)
			a.bios.mu.Unlock()
		}
	}
	switch act.Action {
	case agentproto.BIOSSetPassword:
		if !biosPasswordRE.MatchString(act.New) || (act.Current != "" && !biosPasswordRE.MatchString(act.Current)) {
			status(agentproto.BIOSActionFailed, agentproto.BIOSCodeInvalid, "invalid password")
			return
		}
	case agentproto.BIOSClearPassword:
		if !biosPasswordRE.MatchString(act.Current) {
			status(agentproto.BIOSActionFailed, agentproto.BIOSCodeInvalid, "invalid password")
			return
		}
		act.New = ""
	case agentproto.BIOSSetSettings:
		if act.Current != "" && !biosPasswordRE.MatchString(act.Current) {
			status(agentproto.BIOSActionFailed, agentproto.BIOSCodeInvalid, "invalid password")
			return
		}
		if len(act.Settings) == 0 || len(act.Settings) > 200 {
			status(agentproto.BIOSActionFailed, "", "no settings")
			return
		}
		for _, st := range act.Settings {
			if !agentproto.BIOSSettingNameRE.MatchString(st.Name) || !agentproto.BIOSSettingValueRE.MatchString(st.Value) {
				status(agentproto.BIOSActionFailed, agentproto.BIOSCodeInvalidValue, "invalid setting "+truncate(st.Name, 100))
				return
			}
		}
		act.New = ""
	default:
		status(agentproto.BIOSActionFailed, "", "unknown action "+act.Action)
		return
	}
	a.bios.mu.Lock()
	if a.bios.running == nil {
		a.bios.running = map[int64]bool{}
	}
	if a.bios.running[act.ID] {
		a.bios.mu.Unlock()
		return // sent again after a reconnect
	}
	a.bios.running[act.ID] = true
	a.bios.mu.Unlock()
	go func() {
		// The ID stays in running: an action is never run twice by this
		// process, even when the server sends it again after a reconnect.
		status(agentproto.BIOSActionRunning, "", "")
		run := a.BIOSRun
		if run == nil {
			run = runBIOSAction
		}
		ctx, cancel := context.WithTimeout(a.runCtx(), 5*time.Minute)
		res := run(ctx, act)
		cancel()
		for i := range res.Results {
			res.Results[i].Message = truncate(scrubSecrets(res.Results[i].Message, act.Current), 300)
		}
		results = res.Results
		if res.OK {
			a.Log.Info("bios action done", "action", act.Action)
			status(agentproto.BIOSActionCompleted, "", truncate(res.Message, 500))
		} else {
			a.Log.Warn("bios action failed", "action", act.Action, "code", res.Code, "err", res.Message)
			status(agentproto.BIOSActionFailed, res.Code, truncate(res.Message, 500))
		}
		rep := a.collectBIOSReport(a.runCtx())
		a.bios.deliver(agentproto.TypeBIOSReport, rep)
	}()
}

// flushBIOSOutbox sends the action results a lost session did not carry.
func (a *Agent) flushBIOSOutbox() {
	a.bios.mu.Lock()
	list := a.biosOutbox
	a.biosOutbox = nil
	a.bios.mu.Unlock()
	for i, st := range list {
		if !a.bios.deliver(agentproto.TypeBIOSActionStatus, st) {
			a.bios.mu.Lock()
			a.biosOutbox = append(a.biosOutbox, list[i:]...)
			a.bios.mu.Unlock()
			return
		}
	}
}
