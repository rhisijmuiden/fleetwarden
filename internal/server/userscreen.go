package server

// The user's view of patch jobs: the progress screen (and whether it is
// locked) and the restart deadline, from the patch policy of the group.

import (
	"context"
	"time"

	"github.com/rhisijmuiden/fleetwarden/internal/agentproto"
	"github.com/rhisijmuiden/fleetwarden/internal/store"
)

// maxRestartDelay is the longest restart deadline a policy may set.
const maxRestartDelay = 72 * time.Hour

func userScreenDeadline(u store.UserScreen) agentproto.RestartDeadline {
	return agentproto.RestartDeadline{MaxMinutes: u.RestartMaxHours * 60, WarnMinutes: u.RestartWarnMinutes, FinalMinutes: u.RestartFinalMinutes}
}

// validUserScreen fills in missing values and checks the rest.
func validUserScreen(u *store.UserScreen) bool {
	def := defaultUserScreen()
	if u.Screen == "" {
		u.Screen = def.Screen
	}
	if u.Lock == "" {
		u.Lock = def.Lock
	}
	if u.RestartMaxHours == 0 {
		u.RestartMaxHours = def.RestartMaxHours
	}
	if u.RestartWarnMinutes == 0 {
		u.RestartWarnMinutes = def.RestartWarnMinutes
	}
	if u.RestartFinalMinutes == 0 {
		u.RestartFinalMinutes = def.RestartFinalMinutes
	}
	return agentproto.ValidScreen(u.Screen) && agentproto.ValidLock(u.Lock) && u.RestartMaxHours >= 1 &&
		time.Duration(u.RestartMaxHours)*time.Hour <= maxRestartDelay && u.RestartWarnMinutes < u.RestartMaxHours*60 && userScreenDeadline(*u).Valid()
}

// userScreenJob adds the progress screen and restart deadline to a job.
// The deadline policy travels as "prompt" plus Deadline, so agents that do
// not know it yet still ask before restarting.
func (s *Server) userScreenJob(ctx context.Context, job *agentproto.PatchInstall, p store.PatchPolicy, deviceID string, drivers []agentproto.DriverInstall) {
	u := p.UserScreen
	if !validUserScreen(&u) {
		u = defaultUserScreen()
	}
	if p.Reboot == agentproto.RebootDeadline {
		d := userScreenDeadline(u)
		job.Reboot, job.Deadline = agentproto.RebootPrompt, &d
	}
	if u.Screen == agentproto.ScreenOff || (len(job.Updates) == 0 && len(drivers) == 0) {
		return
	}
	job.Screen = &agentproto.PatchScreen{Mode: u.Screen}
	if u.Screen != agentproto.ScreenFullscreen {
		return
	}
	switch u.Lock {
	case agentproto.LockAlways:
		job.Screen.Lock = true
	case agentproto.LockFeature, agentproto.LockReboot:
		want := map[string]bool{}
		for _, id := range job.Updates {
			want[id] = true
		}
		if u.Lock == agentproto.LockReboot {
			for _, d := range drivers {
				job.Screen.Lock = job.Screen.Lock || d.Kind == agentproto.DriverKindFirmware
			}
		}
		rows, err := s.st.DevicePatches(ctx, deviceID)
		if err != nil {
			return
		}
		for _, r := range rows {
			if !want[r.UpdateID] {
				continue
			}
			if (u.Lock == agentproto.LockFeature && r.Category == agentproto.CategoryFeature) || (u.Lock == agentproto.LockReboot && r.Reboot) {
				job.Screen.Lock = true
			}
		}
	}
}
