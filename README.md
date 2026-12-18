# GrabNext for Silo

When a Silo user finishes a season, trigger Sonarr to monitor and search for the next season — as a season pack or individual episodes.

The plugin watches Silo playback sessions. When a viewer reaches a set progress (default **90%**) on one of the **last X episodes** of a season (default **1**, the finale), it:

1. monitors the next season in Sonarr, and
2. if that season has finished airing, sends Sonarr a **SeasonSearch**, which looks for season packs first and falls back to single episodes.

If the next season is still airing, it is monitored so Sonarr grabs episodes from RSS as they release. You can optionally also search the episodes that have already aired.

Adapted from [CManson38's Prefetch plugin](https://github.com/CManson38/silo-plugin-sonarr-prefetch), which prefetches the next N episodes; this plugin shares its Silo plumbing, filters and safety behaviour, and swaps the episode window for a season-end trigger.

## Install

You need a Silo server with plugin support and a working Sonarr with indexers and a download client. The series must already exist in Sonarr.

**From my plugin catalog** (recommended): in Silo open **Administration → Plugins → Repositories → Add repository** and use

```text
https://raw.githubusercontent.com/jonatronnn/silo-plugins/main/catalog.json
```

This adds GrabNext and my other Silo plugins ([silo-plugins](https://github.com/jonatronnn/silo-plugins)), and Silo offers new releases as updates.

**From this repository only:** add this URL the same way instead:

```text
https://raw.githubusercontent.com/jonatronnn/silo-grabnext/main/index.json
```

**From a ZIP:** download `grabnext-<version>-linux-amd64.zip` (or the arm64 / darwin build matching the machine running Silo) from Releases, then **Administration → Plugins → Install from a file**. Upload the ZIP as-is.

Then:

1. Open **GrabNext** settings and fill them in, leaving **Enable** off.
2. Press **Check Connection** on the settings page. It tests the values on screen, before you save, against Silo and each Sonarr. Older Silo builds without that button can use **GrabNext status → Test connections** instead.
3. Enable, save, and watch a finale past the threshold. Check the status page and Sonarr **Activity**.

## Settings

| Setting | Value |
| --- | --- |
| Silo admin API key | An API key owned by an **administrator**, scopes left **empty**. The plugin reads `GET /api/v2/admin/sessions`. |
| Sonarr URL / API key | e.g. `http://sonarr:8989` and **Settings → General → Security → API Key**. Base paths are supported. |
| 4K Sonarr URL / API key | Optional second instance. Both or neither. Each instance acts wherever it has the series. |
| Trigger on the last X episodes | 1–10, default 1. `1` = finale only. `2` = penultimate or finale. Counts the episodes Sonarr knows in the playing season. |
| Watched progress to trigger (%) | 0–100, default 90. The triggering episode must reach this position. `0` triggers on start. |
| Search episodes of a season still airing | Off by default. Off: an airing next season is only monitored. On: also run an episode search for its aired, missing episodes. |
| Grab single episodes instead of a season pack | Off by default. Off: a next season that has finished airing gets a `SeasonSearch`. On: an `EpisodeSearch` for each of its missing episodes instead. |
| Include / exclude users | Account ID, username, profile ID or profile name. Empty include = everyone. Exclusions win. |
| Include / exclude Sonarr tags | Tag labels. Empty include = all series. Exclusions win. |

Lists accept commas or one entry per line; matching ignores case.

## When GrabNext checks

GrabNext listens for Silo's playback events:

- `session.stopped`: the event carries the finished episode, how long was watched and whether Silo counted it as completed, so GrabNext checks that episode directly. A completed episode counts as 100% watched, even if it was resumed part-way through.
- `session.started`, `session.paused`, `session.resumed`: GrabNext reads Silo's live sessions and checks each playing episode's position.
- `playback_sessions_changed`, `sessions.replaced`: the names older Silo builds sent before the event catalog. Kept so those builds still work; current builds ignore them.

## What happens on a trigger

For each eligible session and each Sonarr instance:

1. Find the series by title or alternate title (ambiguous or missing matches are skipped).
2. Apply user and tag filters.
3. Check the playing episode is within the last X known episodes of its season.
4. Pick the next regular season Sonarr has episodes for (specials are never chosen). If none, or all of it is already on disk, stop.
5. Monitor the series and that season, and monitor each of its missing episodes. Every other series setting and every other season's monitoring flag is left as it was.
6. Skip the search if any of those episodes is already in Sonarr's queue or this season was searched in the last 6 hours.
7. If every episode of the season has aired: `SeasonSearch`, or `EpisodeSearch` its missing episodes if single episodes are preferred. Otherwise monitor only, or `EpisodeSearch` the aired ones if that option is on.

Example: with the defaults, finishing 90% of *Example* S01E08 (the finale) with S02 fully aired and missing sends Sonarr a season-pack search for S02. With X = 2, reaching 90% on S01E07 does the same.

Notes:

- The trigger relies on Sonarr knowing the season's full episode list. If a season is mid-air and Sonarr only lists the episodes announced so far, the latest known episode counts as the "finale"; normally there is no later season yet, so nothing happens.
- If Sonarr hasn't refreshed the series and doesn't know the next season exists, the status page will say "no later season known to Sonarr yet".
- Session/episode work is remembered for 15 minutes and season searches for 6 hours, in memory. A restart clears this; the queue check still prevents duplicate grabs once a download has started.

## Build and test

Requires Go 1.26+ and Python 3. Uses `github.com/Silo-Server/silo-plugin-sdk v0.40.0`.

```sh
go mod tidy        # first time, to refresh go.sum
go test ./...
go vet ./...
python3 scripts/build.py
python3 scripts/check_release.py
```

`scripts/build.py` writes static binaries and uploadable ZIPs for linux/amd64, linux/arm64 and darwin/arm64 to `dist/`. Pushing a tag matching `manifest.json`'s version (e.g. `v0.1.0`) runs CI, publishes a GitHub release and updates the root `index.json` so the repository URL above works.

To release without pushing a tag, open **Actions → Create release → Run workflow** on `main` and enter the version from `manifest.json`. It runs the same tests and build, creates the `v<version>` tag and the release, and updates `index.json`.

## License

MIT. Original Prefetch plugin © CManson38.
