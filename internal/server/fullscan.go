package server

import (
	"context"
	"net/http"

	"github.com/rhisijmuiden/fleetwarden/internal/agentproto"
	"github.com/rhisijmuiden/fleetwarden/internal/modules"
	"github.com/rhisijmuiden/fleetwarden/internal/store"
)

// fullScan asks an online agent for everything it reports: inventory
// (hardware and installed software), missing updates and drivers, security
// status and BIOS. A new device gets one when it first connects. It reports
// whether the agent was reached.
func (s *Server) fullScan(ctx context.Context, d store.Device) bool {
	if !s.hub.send(d.ID, agentproto.TypeInventoryRequest, nil) {
		return false
	}
	if s.patchModuleOn(d.Platform) && s.hub.send(d.ID, agentproto.TypePatchScan, nil) {
		_ = s.st.MarkPatchScanRequested(ctx, d.ID)
	}
	if s.mods.On(modules.Security) {
		s.hub.send(d.ID, agentproto.TypeSecurityRequest, nil)
	}
	if s.mods.On(modules.DeviceMgmt) {
		s.hub.send(d.ID, agentproto.TypeBIOSRequest, nil)
	}
	s.log.Info("full scan requested", "device", d.ID, "host", d.Hostname)
	return true
}

func (s *Server) handleFullScan(w http.ResponseWriter, r *http.Request) {
	d, ok := s.deviceInScope(w, r)
	if !ok {
		return
	}
	if !s.fullScan(r.Context(), d) {
		apiError(w, http.StatusConflict, "device_offline")
		return
	}
	s.audit(r, "device.full-scan", d.Hostname, true, nil)
	w.WriteHeader(http.StatusAccepted)
}
