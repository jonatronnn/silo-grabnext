package grabnext

import (
	"context"
	"math"
	"testing"
)

func TestProgressThreshold(t *testing.T) {
	for _, tc := range []struct {
		name      string
		threshold int
		position  float64
		duration  *int
		want      bool
	}{
		{"disabled", 0, 0, nil, true},
		{"below", 90, 899.9, ptr(1000), false},
		{"boundary", 90, 900, ptr(1000), true},
		{"completed", 100, 1000, ptr(1000), true},
		{"position exceeds duration", 100, 1001, ptr(1000), true},
		{"unknown duration", 90, 950, nil, false},
		{"zero duration", 90, 950, ptr(0), false},
		{"negative position", 10, -1, ptr(1000), false},
		{"invalid position", 10, math.NaN(), ptr(1000), false},
		{"infinite position", 10, math.Inf(1), ptr(1000), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			session := Session{PositionSeconds: tc.position, FileDuration: tc.duration}
			if got := session.reachedProgress(tc.threshold); got != tc.want {
				t.Fatalf("reachedProgress = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestNothingHappensUntilThreshold(t *testing.T) {
	f := newSonarr(t)
	p := NewProcessor(nil)
	cfg := Config{Enabled: true, TriggerEpisodes: 1, MinWatchedPercent: 90, SonarrURL: f.server.URL + "/sonarr", SonarrAPIKey: "sonarr-secret"}
	session := playing()
	session.FileDuration = ptr(1000)
	session.PositionSeconds = 899
	results, err := p.Process(context.Background(), cfg, session)
	if err != nil || len(results) != 0 || f.mutated() || len(p.processed) != 0 {
		t.Fatalf("work performed below threshold: %+v %v", results, err)
	}
	session.PositionSeconds = 900
	results, err = p.Process(context.Background(), cfg, session)
	if err != nil || len(results) != 1 || len(f.commands) != 1 || f.commands[0].Name != "SeasonSearch" {
		t.Fatalf("did not process threshold crossing: %+v %v", results, err)
	}
	if _, err = p.Process(context.Background(), cfg, session); err != nil || len(f.commands) != 1 {
		t.Fatal("repeated progress triggered another search")
	}
	// Another viewer finishing the same season inside the cooldown does not search again.
	other := session
	other.SessionID = "session-2"
	if _, err = p.Process(context.Background(), cfg, other); err != nil || len(f.commands) != 1 {
		t.Fatal("second session repeated the season search")
	}
}

func TestDefaults(t *testing.T) {
	cfg, err := DecodeConfig([]byte(`{"silo_api_key":"key","sonarr_url":"http://sonarr","sonarr_api_key":"key"}`))
	if err != nil || cfg.MinWatchedPercent != 90 || cfg.TriggerEpisodes != 1 || cfg.SearchAiring || cfg.PreferEpisodes {
		t.Fatalf("defaults: %+v %v", cfg, err)
	}
	explicit, err := DecodeConfig([]byte(`{"min_watched_percent":0,"trigger_episodes":2}`))
	if err != nil || explicit.MinWatchedPercent != 0 || explicit.TriggerEpisodes != 2 {
		t.Fatal("explicit values not preserved")
	}
	if _, err := DecodeConfig([]byte(`{"episodes_ahead":2}`)); err == nil {
		t.Fatal("accepted an unknown field")
	}
	for _, value := range []int{-1, 101} {
		cfg.MinWatchedPercent = value
		if cfg.Validate() == nil {
			t.Errorf("accepted threshold %d", value)
		}
	}
	cfg.MinWatchedPercent = 90
	for _, value := range []int{0, 11} {
		cfg.TriggerEpisodes = value
		if cfg.Validate() == nil {
			t.Errorf("accepted trigger window %d", value)
		}
	}
}
