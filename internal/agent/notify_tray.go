package agent

import (
	"bufio"
	"context"
	"encoding/json"
	"log/slog"
	"net"
	"slices"
	"sync"
	"time"

	"github.com/rhisijmuiden/fleetwarden/internal/agentproto"
)

// The tray protocol: one JSON object per line over a local connection (a
// named pipe on Windows).
//
//	tray  -> agent  {"type":"hello","lang":"nl-NL"}
//	agent -> tray   {"type":"prompt","prompt":{...Prompt}}
//	tray  -> agent  {"type":"answer","id":"12-1","postpone":true}
//	agent -> tray   {"type":"close","id":"12-1"}
//
// Browser updates close and reopen programs in the user's session:
//
//	agent -> tray   {"type":"close-apps","id":"browsers-7","apps":[...CloseApp],"timeoutSeconds":30}
//	tray  -> agent  {"type":"apps-closed","id":"browsers-7","closed":["chrome"]}
//	agent -> tray   {"type":"launch-apps","id":"browsers-7"}
//
// Remote control: a "remote" prompt is answered with allow true or false;
// while a session runs every tray shows a banner whose button ends it.
//
//	agent -> tray   {"type":"remote-active","id":"<session>","prompt":{...Prompt}}
//	tray  -> agent  {"type":"remote-stop","id":"<session>"}
//	agent -> tray   {"type":"remote-ended","id":"<session>"}
//
// Self-service: the tray's window asks for the catalog and sends the user's
// requests; the agent forwards them to the server (with the user of the
// tray's session) and answers with the reply, which carries the new catalog.
//
//	tray  -> agent  {"type":"ss","id":"3","op":"install","itemId":7,"reason":"..."}
//	agent -> tray   {"type":"ss-reply","id":"3","reply":{...SelfServiceReply}}
//
// Chat: the agent shows a chat with the IT department in every tray; the
// user answers with {"type":"ss","op":"chat","text":"..."}. A tray that
// connects while a chat is open gets it too.
//
//	agent -> tray   {"type":"chat","chat":{...ChatState}}
//
// Progress, activity and restarts (see userscreen.go): the progress screen
// of a running job, short notifications, and the restart plan of the
// deadline policy, which the user answers.
//
//	agent -> tray   {"type":"progress","progress":{...ProgressState}}
//	agent -> tray   {"type":"progress-end","id":"12"}
//	agent -> tray   {"type":"activity","activity":{...Activity}}
//	agent -> tray   {"type":"restart-plan","restart":{...RestartPlan}}
//	agent -> tray   {"type":"restart-plan-end","id":"12"}
//	tray  -> agent  {"type":"restart","id":"12","op":"now|at|ack","at":"2026-12-09T22:00:00Z"}
//
// Every connected tray shows the prompt; the first answer counts. A tray
// that connects while a prompt is open gets it too.
type trayMsg struct {
	Type     string  `json:"type"`
	Prompt   *Prompt `json:"prompt,omitempty"`
	ID       string  `json:"id,omitempty"`
	Postpone bool    `json:"postpone,omitempty"`
	Allow    bool    `json:"allow,omitempty"`
	Lang     string  `json:"lang,omitempty"`
	// close-apps, apps-closed
	Apps           []CloseApp `json:"apps,omitempty"`
	Closed         []string   `json:"closed,omitempty"`
	TimeoutSeconds int        `json:"timeoutSeconds,omitempty"`
	// ss, ss-reply
	Op     string                       `json:"op,omitempty"`
	ItemID int64                        `json:"itemId,omitempty"`
	Reason string                       `json:"reason,omitempty"`
	Help   *agentproto.HelpRequest      `json:"help,omitempty"`
	Text   string                       `json:"text,omitempty"`
	Reply  *agentproto.SelfServiceReply `json:"reply,omitempty"`
	// LogoRev is the logo the tray has (ss).
	LogoRev string `json:"logoRev,omitempty"`
	// chat
	Chat *agentproto.ChatState `json:"chat,omitempty"`
	// progress, activity, restart-plan, restart
	Progress *ProgressState `json:"progress,omitempty"`
	Activity *Activity      `json:"activity,omitempty"`
	Restart  *RestartPlan   `json:"restart,omitempty"`
	At       string         `json:"at,omitempty"`
}

// trayHub implements Notifier for tray apps that connect to the agent.
type trayHub struct {
	log *slog.Logger
	// sessions lists the sessions with a logged-on user; launch starts the
	// tray app in one. Both are optional.
	sessions func() []uint32
	launch   func(session uint32) error
	// session returns the session of a connected tray (0 when unknown).
	session func(c net.Conn) uint32
	// user returns the account (DOMAIN\name) of a connected tray; nil
	// leaves it empty.
	user func(c net.Conn) string
	// console returns the session shown on the physical console. When set,
	// a remote-control prompt goes only to the tray in that session and only
	// its answer counts: another signed-in user (RDP, fast user switching)
	// must not be able to allow control of somebody else's screen.
	console func() uint32
	// joinWait is how long Ask waits for a launched tray to connect.
	joinWait time.Duration
	// grace is the extra time a tray gets after the countdown to answer.
	grace time.Duration

	mu       sync.Mutex
	clients  map[*trayClient]struct{}
	joined   chan struct{} // closed when a tray says hello
	current  *Prompt
	answers  chan trayAnswer
	closed   chan trayMsg
	launched map[uint32]time.Time
	// remote holds the running remote sessions with a banner.
	remote map[string]remoteBanner
	// selfService forwards self-service requests to the server.
	selfService func(ctx context.Context, req agentproto.SelfServiceRequest) agentproto.SelfServiceReply
	// chat is the last chat state while the chat is open.
	chat *agentproto.ChatState
	// progress and restart are shown to trays that connect later.
	progress   *ProgressState
	restart    *RestartPlan
	restartAns chan RestartAnswer
}

type remoteBanner struct {
	prompt Prompt
	stop   func()
}

type trayAnswer struct {
	m trayMsg
	c *trayClient
}

type trayClient struct {
	conn    net.Conn
	session uint32
	user    string
	lang    string
	wmu     sync.Mutex
}

func newTrayHub(log *slog.Logger) *trayHub {
	return &trayHub{
		log: log, joinWait: 30 * time.Second, grace: 15 * time.Second,
		clients: map[*trayClient]struct{}{}, joined: make(chan struct{}),
		answers: make(chan trayAnswer, 16), closed: make(chan trayMsg, 16), launched: map[uint32]time.Time{}, remote: map[string]remoteBanner{},
		restartAns: make(chan RestartAnswer, 16),
	}
}

func (c *trayClient) send(m trayMsg) error {
	b, err := json.Marshal(m)
	if err != nil {
		return err
	}
	c.wmu.Lock()
	defer c.wmu.Unlock()
	_ = c.conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
	_, err = c.conn.Write(append(b, '\n'))
	return err
}

// Serve accepts tray connections until ctx ends or the listener fails.
func (h *trayHub) Serve(ctx context.Context, l net.Listener) {
	go func() {
		<-ctx.Done()
		_ = l.Close()
	}()
	for {
		conn, err := l.Accept()
		if err != nil {
			if ctx.Err() == nil && h.log != nil {
				h.log.Warn("tray listener stopped", "err", err)
			}
			return
		}
		go h.handle(conn)
	}
}

func (h *trayHub) handle(conn net.Conn) {
	defer conn.Close()
	c := &trayClient{conn: conn}
	if h.session != nil {
		c.session = h.session(conn)
	}
	if h.user != nil {
		c.user = h.user(conn)
	}
	sc := bufio.NewScanner(conn)
	sc.Buffer(make([]byte, 4096), 64<<10)
	registered := false
	defer func() {
		if registered {
			h.mu.Lock()
			delete(h.clients, c)
			h.mu.Unlock()
		}
	}()
	for sc.Scan() {
		var m trayMsg
		if json.Unmarshal(sc.Bytes(), &m) != nil {
			continue
		}
		switch m.Type {
		case "hello":
			if registered {
				continue
			}
			registered = true
			c.lang = m.Lang
			h.mu.Lock()
			h.clients[c] = struct{}{}
			delete(h.launched, c.session)
			cur := h.current
			close(h.joined)
			h.joined = make(chan struct{})
			banners := make([]trayMsg, 0, len(h.remote))
			for id, b := range h.remote {
				banners = append(banners, trayMsg{Type: "remote-active", ID: id, Prompt: &b.prompt})
			}
			if h.chat != nil {
				banners = append(banners, trayMsg{Type: "chat", Chat: h.chat})
			}
			if h.progress != nil {
				p := *h.progress
				banners = append(banners, trayMsg{Type: "progress", Progress: &p})
			}
			if h.restart != nil {
				p := *h.restart
				banners = append(banners, trayMsg{Type: "restart-plan", Restart: &p})
			}
			h.mu.Unlock()
			if cur != nil {
				_ = c.send(trayMsg{Type: "prompt", Prompt: cur})
			}
			for _, b := range banners {
				_ = c.send(b)
			}
		case "answer":
			if registered {
				select {
				case h.answers <- trayAnswer{m, c}:
				default:
				}
			}
		case "remote-stop":
			if registered {
				h.mu.Lock()
				b, ok := h.remote[m.ID]
				h.mu.Unlock()
				if ok && b.stop != nil {
					b.stop()
				}
			}
		case "restart":
			if registered {
				h.restartAnswer(m)
			}
		case "ss":
			if registered {
				go h.handleSelfService(c, m)
			}
		case "apps-closed":
			if registered {
				select {
				case h.closed <- m:
				default:
				}
			}
		}
	}
}

// Chat shows the chat in every connected tray and keeps it for trays that
// connect later while it is open. It returns the number of trays.
func (h *trayHub) Chat(c agentproto.ChatState) int {
	h.mu.Lock()
	if c.Open {
		cc := c
		h.chat = &cc
	} else {
		h.chat = nil
	}
	h.mu.Unlock()
	clients, _ := h.snapshot()
	n := 0
	for _, cl := range clients {
		if cl.send(trayMsg{Type: "chat", Chat: &c}) == nil {
			n++
		}
	}
	return n
}

// SetSelfService sets the function that forwards self-service requests.
func (h *trayHub) SetSelfService(fn func(ctx context.Context, req agentproto.SelfServiceRequest) agentproto.SelfServiceReply) {
	h.mu.Lock()
	h.selfService = fn
	h.mu.Unlock()
}

// handleSelfService forwards one request of a tray and sends the reply back.
// The agent names the user (from the pipe), never the tray.
func (h *trayHub) handleSelfService(c *trayClient, m trayMsg) {
	h.mu.Lock()
	fn := h.selfService
	h.mu.Unlock()
	var r agentproto.SelfServiceReply
	switch {
	case fn == nil:
		r.Error = agentproto.SelfServiceErrNoService
	case h.user != nil && c.user == "":
		r.Error = agentproto.SelfServiceErrNoUser
	default:
		ctx, cancel := context.WithTimeout(context.Background(), selfServiceTimeout+5*time.Second)
		r = fn(ctx, agentproto.SelfServiceRequest{Op: m.Op, User: c.user, Lang: c.lang, ItemID: m.ItemID, Reason: m.Reason, Help: m.Help, Text: m.Text, LogoRev: m.LogoRev})
		cancel()
	}
	r.RequestID = ""
	if err := c.send(trayMsg{Type: "ss-reply", ID: m.ID, Reply: &r}); err != nil && h.log != nil {
		h.log.Debug("self-service reply to tray", "err", err)
	}
}

func (h *trayHub) snapshot() ([]*trayClient, chan struct{}) {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]*trayClient, 0, len(h.clients))
	for c := range h.clients {
		out = append(out, c)
	}
	return out, h.joined
}

// launchMissing starts the tray app in sessions with a user but no tray. A
// session gets a new attempt at most once a minute.
func (h *trayHub) launchMissing() (users int) {
	if h.sessions == nil {
		return 0
	}
	sessions := h.sessions()
	clients, _ := h.snapshot()
	have := map[uint32]bool{}
	for _, c := range clients {
		have[c.session] = true
	}
	for _, s := range sessions {
		if have[s] || h.launch == nil {
			continue
		}
		h.mu.Lock()
		recent := time.Since(h.launched[s]) < time.Minute
		if !recent {
			h.launched[s] = time.Now()
		}
		h.mu.Unlock()
		if recent {
			continue
		}
		if err := h.launch(s); err != nil && h.log != nil {
			h.log.Warn("start tray app", "session", s, "err", err)
		}
	}
	return len(sessions)
}

// Ask shows p on every tray and waits for the first answer. Without an
// answer before the countdown (plus a grace period) ends, the job goes
// ahead.
func (h *trayHub) Ask(ctx context.Context, p Prompt) (Answer, error) {
	users := h.launchMissing()
	consoleOnly := p.Kind == PromptRemote && h.console != nil
	var console uint32
	if consoleOnly {
		console = h.console()
	}
	filter := func(all []*trayClient) []*trayClient {
		if !consoleOnly {
			return all
		}
		out := all[:0]
		for _, c := range all {
			if c.session == console {
				out = append(out, c)
			}
		}
		return out
	}
	targets := func() []*trayClient {
		all, _ := h.snapshot()
		return filter(all)
	}
	if consoleOnly && h.sessions != nil {
		// Remote control views the console. With nobody signed in there
		// (only RDP users, or the logon screen) there is nobody to ask.
		signedIn := false
		for _, s := range h.sessions() {
			if s == console {
				signedIn = true
				break
			}
		}
		if !signedIn {
			return Answer{}, ErrNoUser
		}
	}
	if len(targets()) == 0 {
		all, _ := h.snapshot()
		if len(all) == 0 && h.sessions != nil && users == 0 {
			return Answer{}, ErrNoUser
		}
		t := time.NewTimer(h.joinWait)
	wait:
		for {
			// One snapshot for both, so a hello in between is not missed.
			all, joined := h.snapshot()
			if len(filter(all)) > 0 {
				break
			}
			select {
			case <-joined:
			case <-t.C:
				break wait
			case <-ctx.Done():
				t.Stop()
				return Answer{}, ctx.Err()
			}
		}
		t.Stop()
		if len(targets()) == 0 {
			return Answer{}, ErrNoTray
		}
	}

	h.mu.Lock()
	h.current = &p
drain: // stale answers of an earlier prompt
	for {
		select {
		case <-h.answers:
		default:
			break drain
		}
	}
	h.mu.Unlock()
	defer h.closePrompt(p.ID)
	asked := map[*trayClient]bool{}
	for _, c := range targets() {
		asked[c] = true
		if err := c.send(trayMsg{Type: "prompt", Prompt: &p}); err != nil {
			_ = c.conn.Close()
		}
	}

	t := time.NewTimer(time.Duration(p.CountdownSeconds)*time.Second + h.grace)
	defer t.Stop()
	for {
		select {
		case a := <-h.answers:
			if a.m.ID != p.ID {
				continue
			}
			if consoleOnly && (a.c.session != console || !asked[a.c]) {
				if h.log != nil {
					h.log.Warn("ignored a remote-control answer from another session", "session", a.c.session, "user", a.c.user)
				}
				continue
			}
			return Answer{Postpone: a.m.Postpone && p.CanPostpone, Answered: true, Allow: a.m.Allow, User: a.c.user}, nil
		case <-t.C:
			return Answer{}, nil
		case <-ctx.Done():
			return Answer{}, ctx.Err()
		}
	}
}

func (h *trayHub) closePrompt(id string) {
	h.mu.Lock()
	h.current = nil
	h.mu.Unlock()
	clients, _ := h.snapshot()
	for _, c := range clients {
		_ = c.send(trayMsg{Type: "close", ID: id})
	}
}

// CloseApps asks every connected tray to close the apps in its session and
// collects which ones were open and are now closed.
func (h *trayHub) CloseApps(ctx context.Context, id string, apps []CloseApp, wait time.Duration) []string {
	clients, _ := h.snapshot()
drain:
	for {
		select {
		case <-h.closed:
		default:
			break drain
		}
	}
	sent := 0
	for _, c := range clients {
		if c.send(trayMsg{Type: "close-apps", ID: id, Apps: apps, TimeoutSeconds: int(wait / time.Second)}) == nil {
			sent++
		}
	}
	var out []string
	t := time.NewTimer(wait + h.grace)
	defer t.Stop()
	for got := 0; got < sent; {
		select {
		case m := <-h.closed:
			if m.ID != id {
				continue
			}
			got++
			for _, k := range m.Closed {
				if !slices.Contains(out, k) {
					out = append(out, k)
				}
			}
		case <-t.C:
			return out
		case <-ctx.Done():
			return out
		}
	}
	return out
}

// LaunchApps lets every tray open again what it closed for id.
func (h *trayHub) LaunchApps(_ context.Context, id string) {
	clients, _ := h.snapshot()
	for _, c := range clients {
		_ = c.send(trayMsg{Type: "launch-apps", ID: id})
	}
}

// RemoteActive shows a banner about a running remote session on every tray;
// its button calls stop.
func (h *trayHub) RemoteActive(id string, p Prompt, stop func()) {
	h.launchMissing()
	h.mu.Lock()
	h.remote[id] = remoteBanner{prompt: p, stop: stop}
	h.mu.Unlock()
	clients, _ := h.snapshot()
	for _, c := range clients {
		_ = c.send(trayMsg{Type: "remote-active", ID: id, Prompt: &p})
	}
}

// RemoteEnded removes the banner of a session.
func (h *trayHub) RemoteEnded(id string) {
	h.mu.Lock()
	_, ok := h.remote[id]
	delete(h.remote, id)
	h.mu.Unlock()
	if !ok {
		return
	}
	clients, _ := h.snapshot()
	for _, c := range clients {
		_ = c.send(trayMsg{Type: "remote-ended", ID: id})
	}
}

// broadcast sends m to every connected tray.
func (h *trayHub) broadcast(m trayMsg) {
	clients, _ := h.snapshot()
	for _, c := range clients {
		_ = c.send(m)
	}
}

// Progress shows the progress screen on every tray; nil hides it.
func (h *trayHub) Progress(p *ProgressState) {
	h.mu.Lock()
	old := h.progress
	if p != nil {
		cp := *p
		h.progress = &cp
	} else {
		h.progress = nil
	}
	h.mu.Unlock()
	if p == nil {
		if old != nil {
			h.broadcast(trayMsg{Type: "progress-end", ID: old.ID})
		}
		return
	}
	if old == nil {
		h.launchMissing()
	}
	cp := *p
	h.broadcast(trayMsg{Type: "progress", Progress: &cp})
}

// Activity shows a short notification on every tray.
func (h *trayHub) Activity(a Activity) {
	h.broadcast(trayMsg{Type: "activity", Activity: &a})
}

// RestartPlan shows the restart plan on every tray; nil removes it.
func (h *trayHub) RestartPlan(p *RestartPlan) {
	h.mu.Lock()
	old := h.restart
	if p != nil {
		cp := *p
		h.restart = &cp
	} else {
		h.restart = nil
	}
	h.mu.Unlock()
	if p == nil {
		if old != nil {
			h.broadcast(trayMsg{Type: "restart-plan-end", ID: old.ID})
		}
		return
	}
	h.launchMissing()
	cp := *p
	h.broadcast(trayMsg{Type: "restart-plan", Restart: &cp})
}

// RestartAnswers delivers the users' answers to restart plans.
func (h *trayHub) RestartAnswers() <-chan RestartAnswer { return h.restartAns }

func (h *trayHub) restartAnswer(m trayMsg) {
	h.mu.Lock()
	cur := h.restart
	h.mu.Unlock()
	if cur == nil || cur.ID != m.ID {
		return
	}
	ans := RestartAnswer{ID: m.ID}
	switch m.Op {
	case "now":
		ans.Now = true
	case "ack":
		ans.Ack = true
	case "at":
		t, err := time.Parse(time.RFC3339, m.At)
		if err != nil {
			return
		}
		ans.At = t
	default:
		return
	}
	select {
	case h.restartAns <- ans:
	default:
	}
}

// UserPresent reports whether a user is logged on (or, without session
// information, whether a tray is connected).
func (h *trayHub) UserPresent() bool {
	if h.sessions != nil {
		return h.launchMissing() > 0
	}
	clients, _ := h.snapshot()
	return len(clients) > 0
}

// progressID is the ID of the progress screen on display ("" for none).
func (h *trayHub) progressID() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.progress == nil {
		return ""
	}
	return h.progress.ID
}
