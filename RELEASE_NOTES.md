# GrabNext 0.1.0

First release, adapted from CManson38's Prefetch plugin.

- Triggers when a viewer reaches a configurable progress (default 90%) on one of the last X episodes of a season (default 1, the finale).
- Monitors the next season in Sonarr and requests a SeasonSearch (season pack) once that season has fully aired.
- Seasons still airing are monitored for RSS, with an option to also search aired episodes.
- One or two Sonarr instances, user/profile filters and Sonarr tag filters.
- Listens for Silo's catalog session events (`session.started`, `paused`, `resumed`, `stopped`), and keeps the older event names for earlier Silo builds. A finished episode is judged from the `session.stopped` event itself.
- Supports Silo's **Check Connection** button on the settings page, which tests unsaved settings.
- Built on Silo plugin SDK v0.40.0.
