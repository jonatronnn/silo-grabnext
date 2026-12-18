package grabnext

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"
)

func ptr(v int) *int { return &v }

// playing is the season 1 finale (S01E08) unless a test changes it.
func playing() Session {
	return Session{SessionID: "session-1", MediaType: "series", SeriesName: "Example", SeasonNumber: ptr(1), EpisodeNumber: ptr(8), UserID: "10", Username: "Account", ProfileID: "profile-1", ProfileName: "Viewer"}
}

type command struct {
	Name         string `json:"name"`
	SeriesID     int    `json:"seriesId"`
	SeasonNumber int    `json:"seasonNumber"`
	EpisodeIDs   []int  `json:"episodeIds"`
}

type fakeSonarr struct {
	server       *httptest.Server
	episodes     []Episode
	series       []map[string]any
	queued       []map[string]any
	commands     []command
	monitor      [][]int
	seriesWrites []map[string]any
	failCommand  bool
	failTags     bool
}

func aired() string   { return "2020-01-01T00:00:00Z" }
func unaired() string { return "2999-01-01T00:00:00Z" }

func newSonarr(t *testing.T) *fakeSonarr {
	t.Helper()
	f := &fakeSonarr{
		series: []map[string]any{{"id": 12, "title": "Example", "monitored": false, "tags": []int{3}, "qualityProfileId": 7, "seasons": []map[string]any{
			{"seasonNumber": 0, "monitored": false}, {"seasonNumber": 1, "monitored": true}, {"seasonNumber": 2, "monitored": false}, {"seasonNumber": 3, "monitored": false},
		}}},
		episodes: []Episode{
			{ID: 9, Season: 0, Number: 1, AirDateUTC: aired()},
			{ID: 17, Season: 1, Number: 7, HasFile: true, AirDateUTC: aired()}, {ID: 18, Season: 1, Number: 8, HasFile: true, AirDateUTC: aired()},
			{ID: 22, Season: 2, Number: 2, AirDateUTC: aired()}, {ID: 21, Season: 2, Number: 1, AirDateUTC: aired()},
			{ID: 31, Season: 3, Number: 1, AirDateUTC: unaired()},
		},
	}
	f.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Api-Key") != "sonarr-secret" {
			t.Error("missing Sonarr authentication")
			w.WriteHeader(401)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.Method + " " + r.URL.Path {
		case "GET /sonarr/api/v3/system/status":
			json.NewEncoder(w).Encode(map[string]any{"version": "4"})
		case "GET /sonarr/api/v3/series":
			json.NewEncoder(w).Encode(f.series)
		case "GET /sonarr/api/v3/tag":
			if f.failTags {
				w.WriteHeader(500)
				return
			}
			json.NewEncoder(w).Encode([]map[string]any{{"id": 3, "label": "packs"}})
		case "GET /sonarr/api/v3/episode":
			if r.URL.Query().Get("seriesId") != "12" {
				t.Error("wrong series ID")
			}
			json.NewEncoder(w).Encode(f.episodes)
		case "PUT /sonarr/api/v3/series/12":
			var v map[string]any
			json.NewDecoder(r.Body).Decode(&v)
			f.seriesWrites = append(f.seriesWrites, v)
			w.Write([]byte(`{}`))
		case "PUT /sonarr/api/v3/episode/monitor":
			var v struct {
				EpisodeIDs []int `json:"episodeIds"`
				Monitored  bool  `json:"monitored"`
			}
			json.NewDecoder(r.Body).Decode(&v)
			if !v.Monitored {
				t.Error("must monitor")
			}
			f.monitor = append(f.monitor, v.EpisodeIDs)
			w.Write([]byte(`[]`))
		case "GET /sonarr/api/v3/queue":
			json.NewEncoder(w).Encode(map[string]any{"records": f.queued})
		case "POST /sonarr/api/v3/command":
			if f.failCommand {
				w.WriteHeader(503)
				return
			}
			var v command
			json.NewDecoder(r.Body).Decode(&v)
			f.commands = append(f.commands, v)
			w.WriteHeader(201)
			w.Write([]byte(`{"id":1}`))
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL)
			w.WriteHeader(404)
		}
	}))
	t.Cleanup(f.server.Close)
	return f
}
func (f *fakeSonarr) client() Sonarr {
	return Sonarr{Name: "Sonarr", URL: f.server.URL + "/sonarr/", APIKey: "sonarr-secret", Client: NewHTTPClient()}
}
func (f *fakeSonarr) mutated() bool {
	return len(f.monitor) > 0 || len(f.seriesWrites) > 0 || len(f.commands) > 0
}

func TestRemainingAndNextSeason(t *testing.T) {
	f := newSonarr(t)
	if got := RemainingInSeason(f.episodes, 1, 7); got != 1 {
		t.Fatalf("remaining after E07 = %d", got)
	}
	if got := RemainingInSeason(f.episodes, 1, 8); got != 0 {
		t.Fatalf("remaining after finale = %d", got)
	}
	next, eps := NextSeason(f.episodes, 1)
	if next != 2 || len(eps) != 2 || eps[0].ID != 21 || eps[1].ID != 22 {
		t.Fatalf("next season: %d %+v", next, eps)
	}
	// A gap in season numbers still finds the next real season.
	if next, _ := NextSeason([]Episode{{ID: 5, Season: 4, Number: 1}}, 1); next != 4 {
		t.Fatalf("gap: %d", next)
	}
	if next, _ := NextSeason(f.episodes, 3); next != 0 {
		t.Fatal("found a season after the last one")
	}
}

func TestFinaleMonitorsNextSeasonAndRequestsSeasonPack(t *testing.T) {
	f := newSonarr(t)
	recent := map[string]time.Time{}
	cfg := Config{TriggerEpisodes: 1, IncludeTags: "packs"}
	result, err := f.client().SeasonPack(context.Background(), playing(), cfg, time.Now(), recent)
	if err != nil {
		t.Fatal(err)
	}
	if !result.SeasonSearch || result.NextSeason != 2 || !reflect.DeepEqual(result.Monitored, []int{21, 22}) {
		t.Fatalf("result: %+v", result)
	}
	if len(f.commands) != 1 || f.commands[0].Name != "SeasonSearch" || f.commands[0].SeriesID != 12 || f.commands[0].SeasonNumber != 2 {
		t.Fatalf("commands: %+v", f.commands)
	}
	if len(f.seriesWrites) != 1 {
		t.Fatalf("series writes: %d", len(f.seriesWrites))
	}
	written := f.seriesWrites[0]
	if written["monitored"] != true || written["qualityProfileId"] != float64(7) {
		t.Fatalf("series fields changed: %+v", written)
	}
	want := map[float64]bool{0: false, 1: true, 2: true, 3: false}
	for _, raw := range written["seasons"].([]any) {
		s := raw.(map[string]any)
		if s["monitored"] != want[s["seasonNumber"].(float64)] {
			t.Fatalf("season flags: %+v", written["seasons"])
		}
	}
	if _, err = f.client().SeasonPack(context.Background(), playing(), cfg, time.Now(), recent); err != nil {
		t.Fatal(err)
	}
	if len(f.commands) != 1 {
		t.Fatal("duplicate season search within cooldown")
	}
	if _, err = f.client().SeasonPack(context.Background(), playing(), cfg, time.Now().Add(SearchCooldown), recent); err != nil || len(f.commands) != 2 {
		t.Fatal("season search not retried after cooldown")
	}
}

func TestTriggerWindow(t *testing.T) {
	for _, tc := range []struct {
		name            string
		episode, window int
		want            bool
	}{
		{"finale only, finale", 8, 1, true},
		{"finale only, penultimate", 7, 1, false},
		{"last two, penultimate", 7, 2, true},
		{"last two, earlier", 6, 2, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newSonarr(t)
			session := playing()
			session.EpisodeNumber = ptr(tc.episode)
			if _, err := f.client().SeasonPack(context.Background(), session, Config{TriggerEpisodes: tc.window}, time.Now(), map[string]time.Time{}); err != nil {
				t.Fatal(err)
			}
			if f.mutated() != tc.want {
				t.Fatalf("triggered = %v, want %v", f.mutated(), tc.want)
			}
		})
	}
}

func TestPreferSingleEpisodes(t *testing.T) {
	f := newSonarr(t)
	r, err := f.client().SeasonPack(context.Background(), playing(), Config{TriggerEpisodes: 1, PreferEpisodes: true}, time.Now(), map[string]time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	if r.SeasonSearch || !reflect.DeepEqual(r.Searched, []int{21, 22}) || !reflect.DeepEqual(f.monitor, [][]int{{21, 22}}) {
		t.Fatalf("result: %+v", r)
	}
	if len(f.commands) != 1 || f.commands[0].Name != "EpisodeSearch" || !reflect.DeepEqual(f.commands[0].EpisodeIDs, []int{21, 22}) {
		t.Fatalf("commands: %+v", f.commands)
	}
}

func TestAiringSeason(t *testing.T) {
	for _, searchAiring := range []bool{false, true} {
		f := newSonarr(t)
		f.episodes[3].AirDateUTC = unaired() // S02E02 not out yet
		r, err := f.client().SeasonPack(context.Background(), playing(), Config{TriggerEpisodes: 1, SearchAiring: searchAiring}, time.Now(), map[string]time.Time{})
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(f.monitor, [][]int{{21, 22}}) || r.SeasonSearch {
			t.Fatalf("airing season should be monitored without a pack search: %+v", r)
		}
		if !searchAiring && len(f.commands) != 0 {
			t.Fatal("searched an airing season with the option off")
		}
		if searchAiring && (len(f.commands) != 1 || f.commands[0].Name != "EpisodeSearch" || !reflect.DeepEqual(f.commands[0].EpisodeIDs, []int{21})) {
			t.Fatalf("aired-episode search: %+v", f.commands)
		}
	}
}

func TestSkipsAvailableQueuedAndLastSeason(t *testing.T) {
	for _, name := range []string{"available", "queued", "no next season", "unknown air date"} {
		t.Run(name, func(t *testing.T) {
			f := newSonarr(t)
			session := playing()
			switch name {
			case "available":
				f.episodes[3].HasFile, f.episodes[4].HasFile = true, true
			case "queued":
				f.queued = []map[string]any{{"episodeId": 22}}
			case "no next season":
				session.SeasonNumber, session.EpisodeNumber = ptr(3), ptr(1)
			case "unknown air date":
				f.episodes[4].AirDateUTC = ""
			}
			if _, err := f.client().SeasonPack(context.Background(), session, Config{TriggerEpisodes: 1}, time.Now(), map[string]time.Time{}); err != nil {
				t.Fatal(err)
			}
			if len(f.commands) != 0 {
				t.Fatalf("searched: %+v", f.commands)
			}
			if (name == "available" || name == "no next season") && f.mutated() {
				t.Fatal("changed Sonarr with nothing to fetch")
			}
		})
	}
}

func TestTagFilters(t *testing.T) {
	for _, tc := range []struct {
		name, include, exclude string
		fail                   bool
	}{
		{"include miss", "unknown", "", false}, {"exclude wins", "packs", "PACKS", false}, {"tag API fails", "packs", "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newSonarr(t)
			f.failTags = tc.fail
			_, err := f.client().SeasonPack(context.Background(), playing(), Config{TriggerEpisodes: 1, IncludeTags: tc.include, ExcludeTags: tc.exclude}, time.Now(), map[string]time.Time{})
			if (err != nil) != tc.fail {
				t.Fatalf("unexpected error %v", err)
			}
			if f.mutated() {
				t.Fatal("filtered series was modified")
			}
		})
	}
}

func TestFailedSearchCanRetry(t *testing.T) {
	f := newSonarr(t)
	f.failCommand = true
	recent := map[string]time.Time{}
	_, err := f.client().SeasonPack(context.Background(), playing(), Config{TriggerEpisodes: 1}, time.Now(), recent)
	if err == nil || len(recent) != 0 {
		t.Fatal("failure recorded as successful")
	}
	f.failCommand = false
	_, err = f.client().SeasonPack(context.Background(), playing(), Config{TriggerEpisodes: 1}, time.Now(), recent)
	if err != nil || len(f.commands) != 1 {
		t.Fatalf("retry failed: %v", err)
	}
}

func TestSeriesMatching(t *testing.T) {
	for _, name := range []string{"missing", "ambiguous", "alternate"} {
		t.Run(name, func(t *testing.T) {
			f := newSonarr(t)
			switch name {
			case "missing":
				f.series = nil
			case "ambiguous":
				f.series = append(f.series, f.series[0])
			case "alternate":
				f.series[0]["title"] = "Canonical"
				f.series[0]["alternateTitles"] = []map[string]any{{"title": "Example"}}
			}
			_, err := f.client().SeasonPack(context.Background(), playing(), Config{TriggerEpisodes: 1}, time.Now(), map[string]time.Time{})
			if err != nil {
				t.Fatal(err)
			}
			if (len(f.commands) > 0) != (name == "alternate") {
				t.Fatalf("unexpected matching for %s", name)
			}
		})
	}
}

func TestUserFilters(t *testing.T) {
	for _, tc := range []struct {
		include, exclude string
		want             bool
	}{
		{"", "", true}, {"Viewer", "", true}, {"10", "", true}, {"profile-1", "", true}, {"someone", "", false}, {"Viewer", "10", false}, {"", "viewer", false},
	} {
		if got := (Config{IncludeUsers: tc.include, ExcludeUsers: tc.exclude}).permitsUser(playing()); got != tc.want {
			t.Errorf("%+v got %v", tc, got)
		}
	}
}

func TestHTTPRedactsCredentialsAndRejectsRedirect(t *testing.T) {
	var leaked bool
	destination := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { leaked = true }))
	defer destination.Close()
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, destination.URL, 302) }))
	defer origin.Close()
	err := request(context.Background(), NewHTTPClient(), origin.URL, "secret", "Sonarr", "GET", "/", nil, nil)
	if err == nil || leaked || strings.Contains(err.Error(), origin.URL) || strings.Contains(err.Error(), "secret") {
		t.Fatalf("redirect or redaction failure: %v", err)
	}
}
