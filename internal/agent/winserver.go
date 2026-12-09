package agent

import (
	"context"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/rhisijmuiden/fleetwarden/internal/agentproto"
	"github.com/rhisijmuiden/fleetwarden/internal/modules"
)

// Windows Server management: roles and features, a pending restart and
// watched services. The server decides which devices are servers and sends
// them a ServerConfig; an agent that never got one does nothing here.

// maxRestartTries is how often in a row the watcher starts a stopped service
// before it waits for someone to fix it.
const maxRestartTries = 3

type winServerState struct {
	// out reuses the session plumbing of the security status: the sender of
	// the current session, running actions and one report at a time.
	out securityState

	mu      sync.Mutex
	cfg     *agentproto.ServerConfig // nil: not a managed server
	watcher bool                     // the watch loop runs
	// seen is the last state the watcher saw per service, tries the starts
	// since it stopped.
	seen  map[string]string
	tries map[string]int
}

func (a *Agent) serverConfig() *agentproto.ServerConfig {
	a.winServer.mu.Lock()
	defer a.winServer.mu.Unlock()
	return a.winServer.cfg
}

// handleServerConfig stores the watched services and starts the watcher.
func (a *Agent) handleServerConfig(e *agentproto.Envelope) {
	var c agentproto.ServerConfig
	if err := e.Decode(&c); err != nil {
		return
	}
	watch := make([]agentproto.WatchedService, 0, len(c.Watch))
	for _, w := range c.Watch {
		if validServiceName(w.Name) && len(watch) < agentproto.MaxWatched {
			watch = append(watch, w)
		}
	}
	c.Watch = watch
	s := &a.winServer
	s.mu.Lock()
	// A new server, or new services to watch: send their state right away.
	changed := s.cfg == nil || !slices.Equal(s.cfg.Watch, c.Watch)
	s.cfg = &c
	start := !s.watcher
	s.watcher = true
	// Forget services that are no longer watched.
	for name := range s.seen {
		if !slices.ContainsFunc(watch, func(w agentproto.WatchedService) bool { return strings.EqualFold(w.Name, name) }) {
			delete(s.seen, name)
			delete(s.tries, name)
		}
	}
	s.mu.Unlock()
	if start {
		go a.watchServices(a.runCtx())
	}
	if changed {
		a.handleServerRequest()
	}
}

// collectServerReport gathers the report with the platform collector or the
// one a test set, and adds the watched services.
func (a *Agent) collectServerReport(ctx context.Context) agentproto.ServerReport {
	a.winServer.out.collecting.Lock()
	defer a.winServer.out.collecting.Unlock()
	collect := a.Server
	if collect == nil {
		collect = collectServer
	}
	cctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	rep, err := collect(cctx)
	if err != nil {
		rep.Errors = append(rep.Errors, err.Error())
	}
	rep.CollectedAt = time.Now().UTC()
	if rep.Features == nil {
		rep.Features = []agentproto.ServerFeature{}
	}
	rep.Services = []agentproto.WatchedServiceState{}
	if cfg := a.serverConfig(); cfg != nil && len(cfg.Watch) > 0 {
		list, err := a.manageBackend().Services(cctx)
		if err != nil {
			rep.Errors = append(rep.Errors, "services: "+err.Error())
		} else {
			for _, w := range cfg.Watch {
				rep.Services = append(rep.Services, watchedState(list, w.Name))
			}
		}
	}
	return rep
}

func watchedState(list []agentproto.Service, name string) agentproto.WatchedServiceState {
	for _, s := range list {
		if strings.EqualFold(s.Name, name) {
			return agentproto.WatchedServiceState{Name: s.Name, DisplayName: s.DisplayName, State: s.State, StartType: s.StartType}
		}
	}
	return agentproto.WatchedServiceState{Name: name, State: agentproto.ServiceEventMissing}
}

// sendServer sends a report after the inventory, on managed servers only.
func (a *Agent) sendServer(ctx context.Context, send func(string, any)) {
	if a.serverConfig() == nil {
		return
	}
	rep := a.collectServerReport(ctx)
	send(agentproto.TypeServerReport, rep)
	a.Log.Info("server status sent", "features", len(rep.Features), "pendingReboot", rep.PendingReboot)
}

// handleServerRequest sends a fresh report in the background.
func (a *Agent) handleServerRequest() {
	go func() {
		rep := a.collectServerReport(a.runCtx())
		a.winServer.out.deliver(agentproto.TypeServerReport, rep)
	}()
}

// handleServerAction installs or removes roles and features and reports the
// result and a fresh status.
func (a *Agent) handleServerAction(e *agentproto.Envelope) {
	var act agentproto.ServerAction
	if err := e.Decode(&act); err != nil || act.ID <= 0 {
		return
	}
	out := &a.winServer.out
	status := func(st agentproto.ServerActionStatus) {
		st.ID = act.ID
		out.deliver(agentproto.TypeServerActionStatus, st)
	}
	fail := func(msg string) {
		status(agentproto.ServerActionStatus{State: agentproto.ServerActionFailed, Message: msg})
	}
	if act.Action != agentproto.ServerInstallFeatures && act.Action != agentproto.ServerRemoveFeatures {
		fail("unknown action " + act.Action)
		return
	}
	if len(act.Names) == 0 || len(act.Names) > agentproto.MaxActionFeatures {
		fail("invalid feature list")
		return
	}
	for _, n := range act.Names {
		if !agentproto.ValidFeatureName(n) {
			fail("invalid feature name")
			return
		}
	}
	out.mu.Lock()
	if out.running == nil {
		out.running = map[int64]bool{}
	}
	if out.running[act.ID] {
		out.mu.Unlock()
		return // sent again after a reconnect
	}
	out.running[act.ID] = true
	out.mu.Unlock()
	go func() {
		defer func() {
			out.mu.Lock()
			delete(out.running, act.ID)
			out.mu.Unlock()
		}()
		status(agentproto.ServerActionStatus{State: agentproto.ServerActionRunning})
		run := a.ServerRun
		if run == nil {
			run = runServerAction
		}
		// Windows Installer and the servicing stack do one thing at a time.
		a.installMu.Lock()
		ctx, cancel := context.WithTimeout(a.runCtx(), 2*time.Hour)
		restart, msg, err := run(ctx, act)
		cancel()
		a.installMu.Unlock()
		if err != nil {
			a.Log.Warn("server action failed", "action", act.Action, "features", act.Names, "err", err)
			fail(truncate(err.Error(), 500))
		} else {
			a.Log.Info("server action done", "action", act.Action, "features", act.Names, "restartNeeded", restart)
			status(agentproto.ServerActionStatus{State: agentproto.ServerActionCompleted, Message: truncate(msg, 500), RestartNeeded: restart})
		}
		rep := a.collectServerReport(a.runCtx())
		out.deliver(agentproto.TypeServerReport, rep)
	}()
}

func (a *Agent) watchInterval() time.Duration {
	if a.WatchInterval > 0 {
		return a.WatchInterval
	}
	return time.Minute
}

// watchServices checks the watched services every interval for as long as
// the agent runs.
func (a *Agent) watchServices(ctx context.Context) {
	t := time.NewTicker(a.watchInterval())
	defer t.Stop()
	for {
		a.checkWatched(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// checkWatched compares the watched services with what it saw last time,
// starts the stopped ones that should run and reports the changes.
func (a *Agent) checkWatched(ctx context.Context) {
	cfg := a.serverConfig()
	if cfg == nil || len(cfg.Watch) == 0 || !a.moduleOn(modules.WindowsServer) {
		return
	}
	cctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	b := a.manageBackend()
	list, err := b.Services(cctx)
	if err != nil {
		a.Log.Warn("watched services", "err", err)
		return
	}
	s := &a.winServer
	for _, w := range cfg.Watch {
		cur := watchedState(list, w.Name)
		s.mu.Lock()
		if s.seen == nil {
			s.seen, s.tries = map[string]string{}, map[string]int{}
		}
		key := strings.ToLower(w.Name)
		prev, known := s.seen[key]
		tries := s.tries[key]
		s.mu.Unlock()

		state, event, msg := cur.State, "", ""
		switch {
		case cur.State == agentproto.ServiceEventMissing:
			if prev != agentproto.ServiceEventMissing {
				event = agentproto.ServiceEventMissing
			}
		case cur.State == "running" || cur.State == "starting":
			if known && (prev == "stopped" || prev == "failed" || prev == agentproto.ServiceEventRestartFailed) {
				event = agentproto.ServiceEventRecovered
			}
			tries = 0
		case cur.State == "stopped" || cur.State == "failed":
			switch {
			case !w.Restart:
				if prev != "stopped" && prev != "failed" {
					event = agentproto.ServiceEventStopped
				}
			case cur.StartType == "disabled":
				// Someone switched it off on purpose; say so once.
				if prev != "stopped" && prev != "failed" {
					event, msg = agentproto.ServiceEventStopped, "the service is disabled"
				}
			case tries < maxRestartTries:
				tries++
				if err := b.ServiceAction(cctx, cur.Name, agentproto.ServiceStart); err != nil {
					state = agentproto.ServiceEventRestartFailed
					if prev != agentproto.ServiceEventRestartFailed {
						event, msg = agentproto.ServiceEventRestartFailed, truncate(err.Error(), 300)
					}
				} else {
					state, event, tries = "running", agentproto.ServiceEventRestarted, 0
				}
			default:
				state = agentproto.ServiceEventRestartFailed
			}
		default: // starting, stopping, paused: wait for it to settle
			continue
		}
		s.mu.Lock()
		s.seen[key], s.tries[key] = state, tries
		s.mu.Unlock()
		if event != "" {
			a.Log.Info("watched service", "service", cur.Name, "event", event, "message", msg)
			s.out.deliver(agentproto.TypeServerServiceEvent, agentproto.ServerServiceEvent{Name: cur.Name, Event: event, Message: msg,
				At: time.Now().UTC()})
		}
	}
}
