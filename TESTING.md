# Testing

`go test ./...` covers:

- Season-end trigger window (finale only, last two, earlier episodes ignored) and the watched-percentage threshold, including unknown durations and early stops.
- Next-season selection: skips specials, handles gaps in season numbers, stops after the last season.
- Monitoring: series and next season monitored, other seasons' flags and all other series fields preserved, missing episodes monitored individually.
- Searches: SeasonSearch only when the next season has fully aired (EpisodeSearch of its missing episodes when single episodes are preferred); airing seasons monitored only, or aired episodes searched when enabled; no search when already available, queued, or searched within 6 hours; failed searches stay retryable.
- Series matching (alternate titles, missing, ambiguous), user/profile and tag filters, two Sonarr instances with independent retry, concurrent events, `session.stopped` payloads (threshold, completed, malformed), session state events, the settings-page connection check, Silo session pagination, URL validation, redirect refusal and credential redaction.
- `main_test.go` builds the real plugin binary, validates its manifest and event subscriptions, and drives it over the SDK's gRPC transport through a below-threshold stop, a threshold crossing and one season-pack search.

Not yet installed on a live Silo server.
