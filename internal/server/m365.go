package server

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/rhisijmuiden/fleetwarden/internal/agentproto"
	"github.com/rhisijmuiden/fleetwarden/internal/m365"
	"github.com/rhisijmuiden/fleetwarden/internal/store"
)

// Microsoft 365 Apps: packages with source m365 install from the Office CDN
// with the Office Deployment Tool. The server reads Microsoft's release feed
// every few hours; packages whose updates FleetWarden manages follow their
// channel after a delay, and a new target puts their ongoing deployments'
// devices back in the queue (detection skips devices already there).

var m365ReleasesURL = m365.ReleasesURL

const m365RefreshEvery = 6 * time.Hour

type m365State struct {
	mu      sync.Mutex
	rel     m365.Releases
	fetched time.Time
	tried   time.Time
	err     string
	running bool
}

func (s *Server) m365Releases() (m365.Releases, time.Time, string) {
	s.m365.mu.Lock()
	defer s.m365.mu.Unlock()
	return s.m365.rel, s.m365.fetched, s.m365.err
}

// m365Tick refreshes the release feed when due, then moves followed targets.
func (s *Server) m365Tick() {
	s.m365.mu.Lock()
	due := !s.m365.running && s.now().Sub(s.m365.tried) >= m365RefreshEvery
	if due {
		s.m365.running, s.m365.tried = true, s.now()
	}
	s.m365.mu.Unlock()
	if !due {
		return
	}
	s.bgWG.Add(1)
	go func() {
		defer s.bgWG.Done()
		ctx, cancel := context.WithTimeout(s.bgCtx, 2*time.Minute)
		defer cancel()
		s.refreshM365(ctx)
	}()
}

func (s *Server) refreshM365(ctx context.Context) {
	rel, err := m365.FetchReleases(ctx, &http.Client{Timeout: time.Minute}, m365ReleasesURL)
	s.m365.mu.Lock()
	s.m365.running = false
	if err != nil {
		s.m365.err = err.Error()
	} else {
		s.m365.rel, s.m365.fetched, s.m365.err = rel, s.now(), ""
	}
	s.m365.mu.Unlock()
	if err != nil {
		s.log.Warn("office releases", "err", err)
		return
	}
	if err := s.followM365(ctx); err != nil {
		s.log.Warn("office packages", "err", err)
	}
}

// followM365 sets the target of packages that follow their channel.
func (s *Server) followM365(ctx context.Context) error {
	pkgs, err := s.st.ListSoftwarePackages(ctx, store.Scope{All: true})
	if err != nil {
		return err
	}
	for _, p := range pkgs {
		c := p.Office
		if p.Source != store.SourceM365 || c == nil || c.Updates != m365.UpdatesFleetWarden || c.Version != "" {
			continue
		}
		target := s.m365Target(*c)
		if target == "" || target == c.Target {
			continue
		}
		c.Target, p.Version = target, target
		if err := s.st.UpdateSoftwarePackage(ctx, p); err != nil {
			return err
		}
		n, err := s.st.RequeuePackageJobs(ctx, p.ID)
		if err != nil {
			return err
		}
		s.log.Info("office package follows its channel", "package", p.Name, "version", target, "devices", n)
	}
	return nil
}

// m365Target is the build a FleetWarden-managed config brings devices to:
// the pinned version, or the newest one out for DelayDays ("" when the
// feed is not loaded yet).
func (s *Server) m365Target(c m365.Config) string {
	if c.Version != "" {
		return c.Version
	}
	rel, _, _ := s.m365Releases()
	return rel.Follow(c.Channel, c.DelayDays, s.now())
}

// validM365 checks the Microsoft 365 part of a package.
func (s *Server) validM365(p *store.SoftwarePackage) string {
	p.Platform, p.InstallerKind = "windows", agentproto.KindODT
	p.WingetID, p.FileSHA256, p.FileName, p.FileSize, p.AptPackage, p.AnyHash = "", "", "", 0, "", true
	p.InstallArgs, p.ProductCode, p.DetectRules, p.SuccessCodes, p.RebootCodes = "", "", nil, nil, nil
	if p.Office == nil {
		return m365.ErrProducts.Error()
	}
	c := p.Office
	c.Normalize()
	if c.Updates == m365.UpdatesFleetWarden {
		if t := s.m365Target(*c); t != "" {
			c.Target = t
		}
	}
	if err := c.Check(); err != nil {
		return err.Error()
	}
	p.Version = c.Target
	if p.DetectName == "" {
		p.DetectName = m365DisplayName(c.Products)
	}
	if p.TimeoutMinutes == 60 {
		p.TimeoutMinutes = 120 // a first install downloads a few GB
	}
	return ""
}

// m365DisplayName is how Apps & features names the main product.
func m365DisplayName(products []string) string {
	if len(products) == 0 {
		return "Microsoft 365"
	}
	switch p := products[0]; {
	case m365.Suite(p):
		return "Microsoft 365 Apps"
	case strings.HasPrefix(p, "Visio"):
		return "Microsoft Visio"
	default:
		return "Microsoft Project"
	}
}

// m365Installer is what the agent runs for a Microsoft 365 package.
func (s *Server) m365Installer(p store.SoftwarePackage) (agentproto.Installer, *agentproto.Detect, error) {
	if p.Office == nil {
		return agentproto.Installer{}, nil, errors.New("the package has no Microsoft 365 configuration")
	}
	c := *p.Office
	if c.Updates == m365.UpdatesFleetWarden && c.Target == "" {
		return agentproto.Installer{}, nil, errors.New("the Office release list is not loaded yet; FleetWarden retries")
	}
	in := agentproto.Installer{Kind: agentproto.KindODT, URL: agentproto.ODTURL, AnyHash: true, FileName: "setup.exe", Config: c.XML()}
	return in, &agentproto.Detect{Rules: c.DetectRules()}, nil
}

// ---- API ----

type m365ChannelInfo struct {
	Channel  string         `json:"channel"`
	Releases []m365.Release `json:"releases"`
}

// handleM365Releases lists the newest builds per channel.
func (s *Server) handleM365Releases(w http.ResponseWriter, r *http.Request) {
	rel, fetched, errText := s.m365Releases()
	out := []m365ChannelInfo{}
	for _, ch := range m365.Channels {
		list := rel[ch]
		if len(list) > 8 {
			list = list[:8]
		}
		if list == nil {
			list = []m365.Release{}
		}
		out = append(out, m365ChannelInfo{Channel: ch, Releases: list})
	}
	var at *time.Time
	if !fetched.IsZero() {
		at = &fetched
	}
	writeJSON(w, http.StatusOK, map[string]any{"channels": out, "fetchedAt": at, "error": errText,
		"products": m365.Products, "apps": m365.Apps})
}

// handleM365Preview returns configuration.xml and the detection rules of a config.
func (s *Server) handleM365Preview(w http.ResponseWriter, r *http.Request) {
	var c m365.Config
	if !decode(w, r, &c) {
		return
	}
	c.Normalize()
	if c.Updates == m365.UpdatesFleetWarden {
		c.Target = s.m365Target(c)
	}
	if err := c.Check(); err != nil {
		apiError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"xml": c.XML(), "detectRules": c.DetectRules(), "target": c.Target})
}

// packageChangedForDevices reports whether devices with the old package
// need it again: a new version (for Microsoft 365 the target build).
func packageChangedForDevices(old, p store.SoftwarePackage) bool {
	return old.ID != 0 && old.Version != p.Version && p.Version != ""
}
