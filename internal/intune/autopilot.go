package intune

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// Windows Autopilot registration (part 2): a hardware hash is posted as an
// importedWindowsAutopilotDeviceIdentity, polled until Microsoft finished
// the import, and the imported record is then deleted as Microsoft advises.
// Registered identities (windowsAutopilotDeviceIdentity) get a group tag and
// user through updateDeviceProperties, or are deleted.

const importedPath = "/deviceManagement/importedWindowsAutopilotDeviceIdentities"

// Import states of Microsoft (deviceImportStatus).
const (
	ImportUnknown  = "unknown"
	ImportPending  = "pending"
	ImportPartial  = "partial"
	ImportComplete = "complete"
	ImportError    = "error"
)

// AutopilotImport is what FleetWarden posts for one device.
type AutopilotImport struct {
	Serial       string
	Hash         string // base64, as the agent read it
	GroupTag     string
	AssignedUser string // UPN or empty
	// ImportID is sent as importId and names this registration at
	// Microsoft: a post that may have reached Graph is looked up by it
	// before it is sent again, so a registration is imported once. Empty:
	// no lookup (not idempotent).
	ImportID string
	// MayExist says an earlier call with this ImportID may have reached
	// Graph (the caller lost its answer): it is looked up before posting.
	MayExist bool
}

// ImportState is the state of an imported identity.
type ImportState struct {
	Status    string // deviceImportStatus
	ErrorCode int    // deviceErrorCode
	ErrorName string // deviceErrorName, e.g. ZtdDeviceAssignedToOtherTenant
}

// ErrBadHash is returned for a hash that is not base64.
var ErrBadHash = errors.New("hardware hash is not base64")

// segment checks an ID that goes into a Graph path.
func segment(id string) (string, error) {
	if id == "" || strings.ContainsAny(id, "/?#%\\ \t\r\n") {
		return "", fmt.Errorf("invalid Graph id %q", id)
	}
	return url.PathEscape(id), nil
}

// ImportAutopilot posts a device to Autopilot and returns the id of the
// imported identity.
func (c *Client) ImportAutopilot(ctx context.Context, d AutopilotImport) (string, error) {
	if _, err := base64.StdEncoding.DecodeString(d.Hash); err != nil || d.Hash == "" {
		return "", ErrBadHash
	}
	body, err := json.Marshal(map[string]any{
		"@odata.type":               "#microsoft.graph.importedWindowsAutopilotDeviceIdentity",
		"groupTag":                  d.GroupTag,
		"serialNumber":              d.Serial,
		"productKey":                "",
		"importId":                  d.ImportID,
		"hardwareIdentifier":        d.Hash,
		"assignedUserPrincipalName": d.AssignedUser,
		"state": map[string]any{
			"@odata.type":          "microsoft.graph.importedWindowsAutopilotDeviceIdentityState",
			"deviceImportStatus":   ImportPending,
			"deviceRegistrationId": "",
			"deviceErrorCode":      0,
			"deviceErrorName":      "",
		},
	})
	if err != nil {
		return "", err
	}
	var recheck recheckFunc
	if d.ImportID != "" {
		recheck = func(ctx context.Context) ([]byte, bool, error) {
			id, err := c.findImport(ctx, d.ImportID)
			if err != nil || id == "" {
				return nil, false, err
			}
			ans, err := json.Marshal(map[string]string{"id": id})
			return ans, err == nil, err
		}
	}
	var res []byte
	found := false
	if d.MayExist && recheck != nil {
		if res, found, err = recheck(ctx); err != nil {
			return "", err
		}
	}
	if !found {
		if res, err = c.doChecked(ctx, http.MethodPost, c.graph+importedPath, body, recheck); err != nil {
			return "", err
		}
	}
	var out struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(res, &out); err != nil || out.ID == "" {
		return "", fmt.Errorf("Microsoft Graph answer without import id")
	}
	return out.ID, nil
}

// findImport returns the id of the imported identity with the given
// importId, "" when there is none. Graph documents no $filter on this
// collection, so it is read whole; it only holds imports that are not
// finished yet (FleetWarden deletes its own when they are).
func (c *Client) findImport(ctx context.Context, importID string) (string, error) {
	all, err := list[struct {
		ID       string `json:"id"`
		ImportID string `json:"importId"`
	}](ctx, c, importedPath)
	if err != nil {
		return "", err
	}
	for _, x := range all {
		if x.ImportID == importID && x.ID != "" {
			return x.ID, nil
		}
	}
	return "", nil
}

// AutopilotImportState reads the state of an imported identity.
func (c *Client) AutopilotImportState(ctx context.Context, id string) (ImportState, error) {
	seg, err := segment(id)
	if err != nil {
		return ImportState{}, err
	}
	res, err := c.get(ctx, c.graph+importedPath+"/"+seg)
	if err != nil {
		return ImportState{}, err
	}
	var out struct {
		State struct {
			Status    string `json:"deviceImportStatus"`
			ErrorCode int    `json:"deviceErrorCode"`
			ErrorName string `json:"deviceErrorName"`
		} `json:"state"`
	}
	if err := json.Unmarshal(res, &out); err != nil {
		return ImportState{}, fmt.Errorf("Microsoft Graph answer: %w", err)
	}
	return ImportState{Status: out.State.Status, ErrorCode: out.State.ErrorCode, ErrorName: clip(out.State.ErrorName, 100)}, nil
}

// DeleteAutopilotImport deletes an imported identity once Microsoft
// finished with it. A record that is already gone is not an error.
func (c *Client) DeleteAutopilotImport(ctx context.Context, id string) error {
	return c.deleteIgnoringMissing(ctx, importedPath, id)
}

// DeleteAutopilotDevice removes a device from Windows Autopilot.
func (c *Client) DeleteAutopilotDevice(ctx context.Context, autopilotID string) error {
	return c.deleteIgnoringMissing(ctx, autopilotPath, autopilotID)
}

func (c *Client) deleteIgnoringMissing(ctx context.Context, path, id string) error {
	seg, err := segment(id)
	if err != nil {
		return err
	}
	_, err = c.do(ctx, http.MethodDelete, c.graph+path+"/"+seg, nil)
	var ge *GraphError
	if errors.As(err, &ge) && ge.Status == http.StatusNotFound {
		return nil
	}
	return err
}

// UpdateAutopilotProperties sets the group tag and/or the assigned user of
// a registered Autopilot device; a nil value is not sent (stays as it is),
// an empty one clears it.
func (c *Client) UpdateAutopilotProperties(ctx context.Context, autopilotID string, groupTag, upn *string) error {
	seg, err := segment(autopilotID)
	if err != nil {
		return err
	}
	props := map[string]string{}
	if groupTag != nil {
		props["groupTag"] = *groupTag
	}
	if upn != nil {
		props["userPrincipalName"] = *upn
	}
	body, _ := json.Marshal(props)
	_, err = c.do(ctx, http.MethodPost, c.graph+autopilotPath+"/"+seg+"/updateDeviceProperties", body)
	return err
}

// importErrors words the common deviceErrorName values and FleetWarden's
// own codes. Any other name is shown with its code by ImportErrorText (and
// the web UI words errorCode in English and Dutch); Microsoft does not
// publish a complete list, so names are added here as they are met.
var importErrors = map[string]string{
	"ZtdDeviceAssignedToOtherTenant": "The device is registered in Autopilot by another organization; that organization (or the seller) must release it first.",
	"ZtdDeviceAlreadyAssigned":       "The device is already registered in Autopilot in this tenant.",
	"ZtdDeviceDuplicated":            "The device is in the import more than once.",
	"timeout":                        "Microsoft did not finish the import within 24 hours.",
	"forbidden":                      "The app registration lacks the permission " + PermServiceConfigWrite + ".",
	"bad_hash":                       "The hardware hash the agent sent is not valid.",
}

// ImportErrorText returns the plain words for an import error code.
func ImportErrorText(code string) string {
	if t, ok := importErrors[code]; ok {
		return t
	}
	if code == "" {
		return "Microsoft reported an error without a code."
	}
	return "Microsoft refused the import (" + code + ")."
}
