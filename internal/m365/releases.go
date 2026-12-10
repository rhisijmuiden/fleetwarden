package m365

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"time"
)

// ReleasesURL lists the builds per channel (Microsoft's public feed).
const ReleasesURL = "https://clients.config.office.net/releases/v1.0/OfficeReleases"

// Release is one build of a channel.
type Release struct {
	Version   string    `json:"version"` // 16.0.x.y
	Name      string    `json:"name"`    // 2611
	Available time.Time `json:"available"`
}

// Releases are the builds per channel, newest first.
type Releases map[string][]Release

// FetchReleases reads the feed.
func FetchReleases(ctx context.Context, c *http.Client, url string) (Releases, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("office releases: %s", resp.Status)
	}
	return ParseReleases(io.LimitReader(resp.Body, 8<<20))
}

// ParseReleases reads the feed's JSON.
func ParseReleases(r io.Reader) (Releases, error) {
	var feed []struct {
		ChannelID string `json:"channelId"`
		Versions  []struct {
			Legacy  string    `json:"legacyVersion"`
			Release string    `json:"releaseVersion"`
			Date    time.Time `json:"availabilityDate"`
		} `json:"officeVersions"`
	}
	if err := json.NewDecoder(r).Decode(&feed); err != nil {
		return nil, fmt.Errorf("office releases: %w", err)
	}
	out := Releases{}
	for _, ch := range feed {
		var list []Release
		for _, v := range ch.Versions {
			if ValidVersion(v.Legacy) {
				list = append(list, Release{Version: v.Legacy, Name: v.Release, Available: v.Date})
			}
		}
		sort.SliceStable(list, func(i, j int) bool { return list[i].Available.After(list[j].Available) })
		if len(list) > 0 {
			out[ch.ChannelID] = list
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("office releases: no channels")
	}
	return out, nil
}

// Follow returns the newest build of channel that has been available for
// at least delayDays at now; "" when none.
func (r Releases) Follow(channel string, delayDays int, now time.Time) string {
	cut := now.AddDate(0, 0, -delayDays)
	for _, rel := range r[channel] {
		if !rel.Available.After(cut) {
			return rel.Version
		}
	}
	return ""
}
