package grabnext

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"
)

// SearchCooldown suppresses a repeated search for the same season. Season
// packs are large and often slow to appear, so this is longer than an
// episode cooldown; Sonarr's RSS sync keeps watching monitored episodes.
const SearchCooldown = 6 * time.Hour

type Sonarr struct {
	Name, URL, APIKey string
	Client            *http.Client
}
type series struct {
	ID              int    `json:"id"`
	Title           string `json:"title"`
	AlternateTitles []struct {
		Title string `json:"title"`
	} `json:"alternateTitles"`
	Tags []int `json:"tags"`
}
type Episode struct {
	ID         int    `json:"id"`
	Season     int    `json:"seasonNumber"`
	Number     int    `json:"episodeNumber"`
	HasFile    bool   `json:"hasFile"`
	Monitored  bool   `json:"monitored"`
	AirDateUTC string `json:"airDateUtc"`
}
type Result struct {
	Instance   string `json:"instance"`
	Series     string `json:"series"`
	Playing    string `json:"playing"`
	NextSeason int    `json:"next_season,omitempty"`
	Reason     string `json:"reason"`
	Monitored  []int  `json:"monitored_episode_ids,omitempty"`
	// SeasonSearch is true when a SeasonSearch (season pack) was requested.
	SeasonSearch bool  `json:"season_search,omitempty"`
	Searched     []int `json:"searched_episode_ids,omitempty"`
}

func (s Sonarr) call(ctx context.Context, method, path string, body, out any) error {
	return request(ctx, s.Client, s.URL, s.APIKey, s.Name, method, "/api/v3/"+path, body, out)
}

func (s Sonarr) Check(ctx context.Context) error {
	return s.call(ctx, "GET", "system/status", nil, &map[string]any{})
}

// findSeries returns the single series matching the title or an alternate
// title, along with its raw resource so a PUT preserves every other field.
func (s Sonarr) findSeries(ctx context.Context, title string) (*series, map[string]any, string, error) {
	var all []json.RawMessage
	if err := s.call(ctx, "GET", "series", nil, &all); err != nil {
		return nil, nil, "", err
	}
	var found *series
	var resource map[string]any
	for _, raw := range all {
		var v series
		if err := json.Unmarshal(raw, &v); err != nil {
			return nil, nil, "", fmt.Errorf("%s returned invalid series", s.Name)
		}
		match := strings.EqualFold(strings.TrimSpace(v.Title), strings.TrimSpace(title))
		for _, a := range v.AlternateTitles {
			match = match || strings.EqualFold(strings.TrimSpace(a.Title), strings.TrimSpace(title))
		}
		if !match {
			continue
		}
		if found != nil {
			return nil, nil, "ambiguous series title; skipped", nil
		}
		found = &v
		if err := json.Unmarshal(raw, &resource); err != nil {
			return nil, nil, "", fmt.Errorf("decode series resource")
		}
	}
	if found == nil {
		return nil, nil, "series not found", nil
	}
	return found, resource, "", nil
}

func (s Sonarr) tagFiltered(ctx context.Context, found *series, cfg Config) (bool, error) {
	if len(list(cfg.IncludeTags))+len(list(cfg.ExcludeTags)) == 0 {
		return false, nil
	}
	var tags []struct {
		ID    int    `json:"id"`
		Label string `json:"label"`
	}
	if err := s.call(ctx, "GET", "tag", nil, &tags); err != nil {
		return false, err
	}
	var labels []string
	for _, t := range tags {
		for _, id := range found.Tags {
			if id == t.ID {
				labels = append(labels, t.Label)
			}
		}
	}
	return matches(list(cfg.ExcludeTags), labels...) || (len(list(cfg.IncludeTags)) > 0 && !matches(list(cfg.IncludeTags), labels...)), nil
}

// SeasonPack runs when a session is playing one of the last episodes of a
// season. It monitors the next season and, once that season has fully aired,
// asks Sonarr for a SeasonSearch, which prefers season packs, or an
// EpisodeSearch of its missing episodes when single episodes are preferred.
func (s Sonarr) SeasonPack(ctx context.Context, session Session, cfg Config, now time.Time, recent map[string]time.Time) (Result, error) {
	season, number := *session.SeasonNumber, *session.EpisodeNumber
	r := Result{Instance: s.Name, Series: session.SeriesName, Playing: fmt.Sprintf("S%02dE%02d", season, number)}
	found, resource, skip, err := s.findSeries(ctx, session.SeriesName)
	if err != nil || skip != "" {
		r.Reason = skip
		return r, err
	}
	if filtered, err := s.tagFiltered(ctx, found, cfg); err != nil || filtered {
		if filtered {
			r.Reason = "excluded by tags"
		}
		return r, err
	}
	var episodes []Episode
	if err := s.call(ctx, "GET", fmt.Sprintf("episode?seriesId=%d", found.ID), nil, &episodes); err != nil {
		return r, err
	}
	if remaining := RemainingInSeason(episodes, season, number); remaining >= cfg.TriggerEpisodes {
		r.Reason = fmt.Sprintf("not in the last %d episode(s) of season %d (%d still to come)", cfg.TriggerEpisodes, season, remaining)
		return r, nil
	}
	next, nextEpisodes := NextSeason(episodes, season)
	if next == 0 {
		r.Reason = "no later season known to Sonarr yet"
		return r, nil
	}
	r.NextSeason = next
	var missing []Episode
	for _, e := range nextEpisodes {
		if !e.HasFile {
			missing = append(missing, e)
		}
	}
	if len(missing) == 0 {
		r.Reason = fmt.Sprintf("season %d already available", next)
		return r, nil
	}

	// Monitor the series and the next season only. Every other field of the
	// series resource, including other seasons' flags, is sent back unchanged.
	changed := false
	if monitored, _ := resource["monitored"].(bool); !monitored {
		resource["monitored"] = true
		changed = true
	}
	if seasons, ok := resource["seasons"].([]any); ok {
		for _, raw := range seasons {
			entry, ok := raw.(map[string]any)
			if !ok {
				continue
			}
			if n, _ := entry["seasonNumber"].(float64); int(n) == next {
				if m, _ := entry["monitored"].(bool); !m {
					entry["monitored"] = true
					changed = true
				}
			}
		}
	}
	if changed {
		if err := s.call(ctx, "PUT", fmt.Sprintf("series/%d", found.ID), resource, nil); err != nil {
			return r, err
		}
	}
	// SeasonSearch only looks for monitored episodes, so monitor each missing
	// episode explicitly rather than relying on the season flag propagating.
	for _, e := range missing {
		r.Monitored = append(r.Monitored, e.ID)
	}
	if err := s.call(ctx, "PUT", "episode/monitor", map[string]any{"episodeIds": r.Monitored, "monitored": true}, nil); err != nil {
		return r, err
	}

	recentKey := fmt.Sprintf("%s:%d:%d", s.Name, found.ID, next)
	if last, ok := recent[recentKey]; ok && now.Sub(last) < SearchCooldown {
		r.Reason = fmt.Sprintf("season %d monitored; searched recently", next)
		return r, nil
	}
	var queue struct {
		Records []struct {
			EpisodeID int `json:"episodeId"`
		} `json:"records"`
	}
	if err := s.call(ctx, "GET", fmt.Sprintf("queue?page=1&pageSize=10000&includeUnknownSeriesItems=false&seriesIds=%d", found.ID), nil, &queue); err != nil {
		return r, err
	}
	queued := map[int]bool{}
	for _, q := range queue.Records {
		queued[q.EpisodeID] = true
	}
	var aired []int
	fullyAired := true
	for _, e := range missing {
		if queued[e.ID] {
			r.Reason = fmt.Sprintf("season %d monitored; already downloading", next)
			return r, nil
		}
	}
	for _, e := range nextEpisodes {
		air, err := time.Parse(time.RFC3339, e.AirDateUTC)
		if err != nil || air.After(now) {
			fullyAired = false
			continue
		}
		if !e.HasFile {
			aired = append(aired, e.ID)
		}
	}

	switch {
	case fullyAired && cfg.PreferEpisodes:
		if err := s.call(ctx, "POST", "command", map[string]any{"name": "EpisodeSearch", "episodeIds": aired}, nil); err != nil {
			return r, err
		}
		r.Searched = aired
		r.Reason = fmt.Sprintf("season %d monitored and single-episode search submitted", next)
	case fullyAired:
		if err := s.call(ctx, "POST", "command", map[string]any{"name": "SeasonSearch", "seriesId": found.ID, "seasonNumber": next}, nil); err != nil {
			return r, err
		}
		r.SeasonSearch = true
		r.Reason = fmt.Sprintf("season %d monitored and season pack search submitted", next)
	case cfg.SearchAiring && len(aired) > 0:
		if err := s.call(ctx, "POST", "command", map[string]any{"name": "EpisodeSearch", "episodeIds": aired}, nil); err != nil {
			return r, err
		}
		r.Searched = aired
		r.Reason = fmt.Sprintf("season %d still airing; monitored and searched aired episodes", next)
	default:
		r.Reason = fmt.Sprintf("season %d monitored; still airing, so Sonarr will pick episodes up from RSS", next)
		return r, nil
	}
	recent[recentKey] = now
	return r, nil
}

// RemainingInSeason counts known regular episodes after the playing one in
// the same season. 0 means the playing episode is the last known episode.
func RemainingInSeason(episodes []Episode, season, number int) int {
	n := 0
	for _, e := range episodes {
		if e.Season == season && e.Number > number {
			n++
		}
	}
	return n
}

// NextSeason finds the lowest regular season after the given one that Sonarr
// has episodes for. Specials (season 0) are never chosen.
func NextSeason(episodes []Episode, season int) (int, []Episode) {
	next := 0
	for _, e := range episodes {
		if e.ID > 0 && e.Season > season && e.Season > 0 && e.Number > 0 && (next == 0 || e.Season < next) {
			next = e.Season
		}
	}
	if next == 0 {
		return 0, nil
	}
	var out []Episode
	for _, e := range episodes {
		if e.ID > 0 && e.Season == next && e.Number > 0 {
			out = append(out, e)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Number < out[j].Number })
	return next, out
}
