# Settings, navigation and scan recovery

## Wide view

```text
Metadatarr     Libraries   Missing logos   Subtitles   Jobs 2   Settings     Theme  Sign out

Settings
Providers    Preferences    Administration

Providers
┌ TMDB ──────────────────────────────────────┐
│ Token       [••••••••••••]    [Save token] │
└────────────────────────────────────────────┘
  fanart.tv · OpenSubtitles.com · AI assist
  ▸ AI models
Preferences
  Subtitle studio · Artwork languages · Checks
Administration
  Plex webhook
┌ Logging ───────────────────────────────────┐
│ Log level (applied at next restart)        │
│ [debug ▾] [Save]                          │
│ Log level saved.                           │
└────────────────────────────────────────────┘
```

Saving Logging preserves the masked TMDB draft. Each edited field reports
“Saving…” followed by success or an inline error. Failed saves leave the
draft available to retry. An environment-managed field displays its variable
and stays read-only. When loading settings, show “Loading…”. A failed load
offers Retry. With no saved token, show “not configured” and an empty input.
Opening AI models reveals the existing model controls.

## Narrow view

```text
Metadatarr
                Theme  Sign out
Libraries    Missing logos
Subtitles    Jobs ?   Settings

Settings
Providers    Preferences
Administration

Providers
┌ TMDB ───────────────────────┐
│ Token      [••••••••••••]   │
│ [Save token]                │
│ Couldn’t save. Try again.   │
└─────────────────────────────┘
```

The navigation wraps as needed. On keyboard focus the first link reads “Skip
to content”. A failed Jobs poll replaces the badge with a question mark
labelled “Job status unavailable”. A successful poll restores the count
or hides the badge at zero.

## Libraries, wide and narrow

```text
Libraries                                 [Scan all]
Reading all libraries from Plex…             13 / 20
[=====================             ]
Status unavailable. Last updated 12:34:56.
Retrying…                            [Refresh status]
```

```text
Libraries          [Scan all]
Reading from Plex…   13 / 20
[===============         ]
Status unavailable.
Last updated 12:34:56.
Retrying…
[Refresh status]
```

Loading → no libraries yet or existing results → Scan all → progress.
When an update fails, retain the last progress and library cards. Initial
failure omits the timestamp. While status is unknown, disable scan starts.
Refresh status or automatic retry reads the current state without starting
a scan. On recovery, remove the warning and resume progress or show results.
